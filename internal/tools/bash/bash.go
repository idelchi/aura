package bash

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"text/template"
	"time"

	"github.com/MakeNowJust/heredoc/v2"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/internal/task"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/tmpl"
	"github.com/idelchi/godyl/pkg/env"
	"github.com/idelchi/godyl/pkg/path/file"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// DefaultTimeout is the default command timeout.
const DefaultTimeout = 15 * time.Second

// LimitedBuffer is an io.Writer that wraps bytes.Buffer with a byte-level cap.
// When max <= 0, writes pass through without capping.
// When the cap is reached, excess bytes are silently discarded.
type LimitedBuffer struct {
	buf bytes.Buffer
	max int
	hit bool
}

func (lb *LimitedBuffer) Write(p []byte) (int, error) {
	if lb.max <= 0 {
		return lb.buf.Write(p)
	}

	remaining := lb.max - lb.buf.Len()
	if remaining <= 0 {
		lb.hit = true

		return len(p), nil
	}

	if len(p) > remaining {
		lb.hit = true
		lb.buf.Write(p[:remaining])
		return len(p), nil
	}

	return lb.buf.Write(p)
}

func (lb *LimitedBuffer) String() string { return lb.buf.String() }
func (lb *LimitedBuffer) Len() int       { return lb.buf.Len() }
func (lb *LimitedBuffer) Capped() bool   { return lb.hit }

// execHandlerMiddleware returns a middleware that properly kills process groups on timeout.
func execHandlerMiddleware(killTimeout time.Duration) func(interp.ExecHandlerFunc) interp.ExecHandlerFunc {
	return func(_ interp.ExecHandlerFunc) interp.ExecHandlerFunc {
		return func(ctx context.Context, args []string) error {
			hc := interp.HandlerCtx(ctx)

			path, err := interp.LookPathDir(hc.Dir, hc.Env, args[0])
			if err != nil {
				fmt.Fprintln(hc.Stderr, err)

				return interp.ExitStatus(127)
			}

			return runCommand(ctx, newCommand(path, args, hc), hc, killTimeout)
		}
	}
}

// runCommand applies the same timeout and exit status handling to both shells.
func runCommand(ctx context.Context, cmd *exec.Cmd, hc interp.HandlerContext, killTimeout time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return handleExecError(ctx, hc, err)
	}

	pid := cmd.Process.Pid
	stop := context.AfterFunc(ctx, func() {
		if killTimeout > 0 {
			_ = killProcessGroup(pid, syscall.SIGTERM)
			time.Sleep(killTimeout)
		}
		_ = killProcessGroup(pid, syscall.SIGKILL)
	})
	defer stop()

	return handleExecError(ctx, hc, cmd.Wait())
}

// execEnv converts an expand.Environ to a []string for os/exec.
func execEnv(env expand.Environ) []string {
	var list []string

	env.Each(func(name string, vr expand.Variable) bool {
		if vr.Exported && vr.Kind == expand.String {
			list = append(list, name+"="+vr.String())
		}

		return true
	})

	return list
}

// Inputs defines the parameters for the Bash tool.
type Inputs struct {
	Command   string `json:"command"              jsonschema:"required,description=Shell command or script to execute"      validate:"required"`
	Workdir   string `json:"workdir,omitempty"    jsonschema:"description=Working directory to execute command in"`
	TimeoutMS int64  `json:"timeout_ms,omitempty" jsonschema:"description=Command timeout in milliseconds (default: 15000)"`
}

// Tool runs commands with the configured shell.
type Tool struct {
	tool.Base

	config.ToolBash

	Timeout time.Duration
	native  string

	mu        sync.Mutex
	tempFiles []string
}

// New creates a new Bash tool with documentation.
func New(cfg config.ToolBash) *Tool {
	path := bashPath(cfg.Shell)
	description := "Run a command in a fresh embedded shell (mvdan/sh). Background jobs are local to this call."
	if path != "" || cfg.Shell == "bash" {
		description = "Run a command in a fresh Bash process. For a background server redirect stdin, stdout and stderr, then save $! to stop it later."
	}

	return &Tool{
		ToolBash: cfg,
		native:   path,
		Text: tool.Text{
			Description: description,
			Usage: heredoc.Doc(`
					Use for general shell commands when no dedicated tool fits.
					Avoid using Bash for file reading, writing, or editing.
					Pass the command directly without an extra shell wrapper.

					Keep ordinary commands short and focused; avoid arbitrary sleeps.
					Known builds or test suites may need a longer timeout_ms; allow realistic headroom for their expected runtime.
					Preserve the command's exit status when filtering output. A timeout can leave partial output.
					A successful tool call does not by itself mean the command succeeded.

					Output limits apply separately to bytes per stream and displayed lines.
					If truncated output includes a file path, use Read or Rg to inspect the saved output.
				`),
			Examples: heredoc.Doc(`
					{"command": "go build ."}
					{"command": "npm run build", "workdir": "frontend"}
					{"command": "go run .", "timeout_ms": 10000}
				`),
		},
	}
}

// bashPath resolves once so the tool description matches the interpreter.
func bashPath(shell string) string {
	if shell == "embedded" {
		return ""
	}

	path, err := exec.LookPath("bash")
	// Windows ships a WSL launcher called bash.exe. It runs in a different OS.
	if err != nil || runtime.GOOS == "windows" && strings.EqualFold(filepath.Dir(path), filepath.Join(os.Getenv("SystemRoot"), "System32")) {
		return ""
	}

	return path
}

// Name returns the tool's identifier.
func (t *Tool) Name() string {
	return "Bash"
}

// Close removes any temp files created during truncated output.
func (t *Tool) Close() {
	t.mu.Lock()

	files := t.tempFiles

	t.tempFiles = nil
	t.mu.Unlock()

	for _, f := range files {
		file.New(f).Remove()
	}
}

// Schema returns the provider-agnostic tool definition.
func (t *Tool) Schema() tool.Schema {
	return tool.GenerateSchema[Inputs](t)
}

// Execute rewrites the command before passing it to the selected shell.
func (t *Tool) Execute(ctx context.Context, args map[string]any) (string, error) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		return "", err
	}

	command := params.Command

	if t.Rewrite != "" {
		data := struct{ Command string }{command}

		tmpl, err := template.New("rewrite").Funcs(tmpl.FuncMap()).Parse(t.Rewrite)
		if err != nil {
			return "", fmt.Errorf("bash.rewrite template parse: %w", err)
		}

		var buf bytes.Buffer

		if err := tmpl.Execute(&buf, data); err != nil {
			return "", fmt.Errorf("bash.rewrite template exec: %w", err)
		}

		command = buf.String()
	}

	// Determine timeout
	timeout := t.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}

	if params.TimeoutMS > 0 {
		timeout = time.Duration(params.TimeoutMS) * time.Millisecond
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Capture stdout/stderr with byte-level cap.
	maxBytes := 0

	if t.Truncation.MaxOutputBytes != nil {
		maxBytes = *t.Truncation.MaxOutputBytes
	}

	stdout := &LimitedBuffer{max: maxBytes}
	stderr := &LimitedBuffer{max: maxBytes}

	// Wrap with streaming writer if a callback is present in context.
	var stdoutWriter, stderrWriter io.Writer = stdout, stderr

	if cb := tool.StreamCallbackFromContext(ctx); cb != nil {
		stdoutWriter = NewStreamingWriter(stdout, cb)
		stderrWriter = NewStreamingWriter(stderr, cb)
	}

	wd := tool.WorkDirFromContext(ctx)
	if params.Workdir != "" {
		wd = tool.ResolvePath(ctx, os.ExpandEnv(params.Workdir))
	}
	taskEnv := task.EnvFromContext(ctx)
	environ := taskEnv.MergedWith(env.FromEnv())
	err = t.run(execCtx, command, interp.HandlerContext{
		Dir: wd, Env: expand.ListEnviron(environ.AsSlice()...),
		Stdout: stdoutWriter, Stderr: stderrWriter,
	})

	// Capture cancellation before flushing output, even if the shell handled SIGTERM and exited cleanly.
	runErr := execCtx.Err()

	// Flush any remaining streaming output.
	if sw, ok := stdoutWriter.(*StreamingWriter); ok {
		sw.Flush()
	}

	if sw, ok := stderrWriter.(*StreamingWriter); ok {
		sw.Flush()
	}

	// Collect output
	output := stdout.String()

	if stderr.Len() > 0 {
		if output != "" {
			output += "\n"
		}

		output += "STDERR:\n" + stderr.String()
	}

	// Append byte-cap marker if either stream was capped.
	if stdout.Capped() || stderr.Capped() {
		output += fmt.Sprintf("\n[output capped at %d byte limit — full output not available]", maxBytes)
	}

	if runErr != nil {
		if ctx.Err() == nil {
			runErr = fmt.Errorf("command timed out after %v: %w", timeout, runErr)
		}

		return t.truncateOutput(output, t.Truncation), runErr
	}

	if err != nil {
		// command exited with a non-zero code (normal situation)
		if exitStatus, ok := errors.AsType[interp.ExitStatus](err); ok {
			output += fmt.Sprintf("\nEXIT CODE: %d", uint8(exitStatus))

			return t.truncateOutput(output, t.Truncation), nil
		}

		if errors.Is(err, exec.ErrWaitDelay) {
			return output, errors.New("shell exited with output pipes still open; check for a running process before retrying with redirected output")
		}

		return output, fmt.Errorf("command execution: %w", err)
	}

	return t.truncateOutput(output, t.Truncation), nil
}

func (t *Tool) run(ctx context.Context, command string, hc interp.HandlerContext) error {
	const grace = time.Second

	if t.native == "" && t.Shell == "bash" {
		return errors.New("native Bash unavailable: install Bash on PATH or select tools.bash.shell=embedded")
	}
	if t.native != "" {
		cmd := newCommand(t.native, []string{"bash", "-c", command}, hc)
		// A background child may inherit the output pipes after Bash exits.
		cmd.WaitDelay = grace
		return runCommand(ctx, cmd, hc, grace)
	}

	script, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return fmt.Errorf("syntax error: %w", err)
	}
	opts := []interp.RunnerOption{
		interp.StdIO(nil, hc.Stdout, hc.Stderr),
		interp.Env(hc.Env),
		interp.ExecHandlers(execHandlerMiddleware(grace)),
	}
	if hc.Dir != "" {
		opts = append(opts, interp.Dir(hc.Dir))
	}
	runner, err := interp.New(opts...)
	if err != nil {
		return fmt.Errorf("creating shell runner: %w", err)
	}
	return runner.Run(ctx, script)
}

// truncateOutput middle-truncates output exceeding cfg.MaxLines.
// Keeps the first HeadLines and last TailLines, saving full output to a temp file.
// nil MaxLines means disabled (no truncation). Zero means exit-code only.
func (t *Tool) truncateOutput(output string, cfg config.BashTruncation) string {
	if cfg.MaxLines == nil {
		return output
	}

	maxLines := *cfg.MaxLines

	lines := strings.Split(output, "\n")
	if len(lines) <= maxLines {
		return output
	}

	headLines, tailLines := 0, 0

	if cfg.HeadLines != nil {
		headLines = *cfg.HeadLines
	}

	if cfg.TailLines != nil {
		tailLines = *cfg.TailLines
	}

	// Clamp to available lines.
	headLines = min(headLines, len(lines))
	tailLines = min(tailLines, len(lines)-headLines)

	// Save full output to temp file.
	filePath := "(temp file creation failed)"

	if tmp, err := file.CreateRandomInDir("", "aura-bash-output-*.txt"); err == nil {
		if writeErr := tmp.Write([]byte(output)); writeErr != nil {
			debug.Log("[bash] temp file write: %v", writeErr)
		} else {
			filePath = tmp.Path()
		}

		t.mu.Lock()

		t.tempFiles = append(t.tempFiles, tmp.Path())
		t.mu.Unlock()
	}

	omitted := len(lines) - headLines - tailLines

	var b strings.Builder

	if headLines > 0 {
		b.WriteString(strings.Join(lines[:headLines], "\n"))
		b.WriteByte('\n')
	}

	fmt.Fprintf(&b, "... (%d lines truncated, full output: %s) ...", omitted, filePath)

	if tailLines > 0 {
		b.WriteByte('\n')
		b.WriteString(strings.Join(lines[len(lines)-tailLines:], "\n"))
	}

	return b.String()
}
