package bash_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/tools/bash"
)

//go:fix inline
func intPtr(n int) *int { return new(n) }

func TestExecuteEcho(t *testing.T) {
	t.Parallel()

	tool := bash.New(config.ToolBash{})

	out, err := tool.Execute(context.Background(), map[string]any{"command": "echo hello"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(out, "hello") {
		t.Errorf("output = %q, want it to contain %q", out, "hello")
	}
}

func TestExecuteExitCode(t *testing.T) {
	t.Parallel()

	tool := bash.New(config.ToolBash{})

	out, err := tool.Execute(context.Background(), map[string]any{"command": "exit 1"})
	if err != nil {
		t.Fatalf("Execute() error = %v, want nil (non-zero exit is not an error)", err)
	}

	if !strings.Contains(out, "EXIT CODE: 1") {
		t.Errorf("output = %q, want it to contain %q", out, "EXIT CODE: 1")
	}
}

func TestExecuteSyntaxError(t *testing.T) {
	t.Parallel()

	tool := bash.New(config.ToolBash{Shell: "embedded"})

	_, err := tool.Execute(context.Background(), map[string]any{"command": "if then"})
	if err == nil {
		t.Fatal("Execute() error = nil, want non-nil for syntax error")
	}

	if !strings.Contains(err.Error(), "syntax error") {
		t.Errorf("err = %q, want it to contain %q", err.Error(), "syntax error")
	}
}

func TestExecuteWorkdir(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	tool := bash.New(config.ToolBash{})

	out, err := tool.Execute(context.Background(), map[string]any{
		"command": "pwd",
		"workdir": dir,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(out, dir) {
		t.Errorf("output = %q, want it to contain %q", out, dir)
	}
}

func TestExecuteStderr(t *testing.T) {
	t.Parallel()

	tool := bash.New(config.ToolBash{})

	out, err := tool.Execute(context.Background(), map[string]any{"command": "echo err >&2"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(out, "STDERR:") {
		t.Errorf("output = %q, want it to contain %q", out, "STDERR:")
	}
}

func TestExecuteTimeout(t *testing.T) {
	t.Parallel()

	for _, shell := range []string{"embedded", "bash"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath("bash"); shell == "bash" && (err != nil || runtime.GOOS == "windows") {
				t.Skip("requires a Unix Bash installation")
			}
			tool := bash.New(config.ToolBash{Shell: shell})
			out, err := tool.Execute(t.Context(), map[string]any{
				"command":    "echo before; sleep 10",
				"timeout_ms": int64(250),
			})
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "250ms") {
				t.Fatalf("timeout error = %v", err)
			}
			if strings.TrimSpace(out) != "before" {
				t.Fatalf("partial output = %q", out)
			}
		})
	}
}

func TestTruncateOutputDisabled(t *testing.T) {
	t.Parallel()

	// nil MaxLines means truncation is disabled — full output must be returned.
	tool := bash.New(config.ToolBash{})

	out, err := tool.Execute(context.Background(), map[string]any{"command": "seq 1 50"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	// All 50 numbers must be present.
	for _, want := range []string{"1", "25", "50"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q (truncation should be disabled)", want)
		}
	}

	if strings.Contains(out, "truncated") {
		t.Errorf("output contains %q but truncation should be disabled", "truncated")
	}
}

func TestTruncateOutputBelowThreshold(t *testing.T) {
	t.Parallel()

	// 5 lines generated, MaxLines=10 — below threshold, full output expected.
	cfg := config.BashTruncation{
		MaxLines: new(10),
	}
	tool := bash.New(config.ToolBash{Truncation: cfg})

	out, err := tool.Execute(context.Background(), map[string]any{"command": "seq 1 5"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	for _, want := range []string{"1", "2", "3", "4", "5"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q (below threshold, should be full output)", want)
		}
	}

	if strings.Contains(out, "truncated") {
		t.Errorf("output contains %q but output is below threshold", "truncated")
	}
}

func TestTruncateOutputAboveThreshold(t *testing.T) {
	t.Parallel()

	// 20 lines generated, MaxLines=10, HeadLines=3, TailLines=3.
	// Expect head (1,2,3), tail (18,19,20), truncation notice, but NOT all middle lines.
	cfg := config.BashTruncation{
		MaxLines:  new(10),
		HeadLines: new(3),
		TailLines: new(3),
	}
	tool := bash.New(config.ToolBash{Truncation: cfg})

	out, err := tool.Execute(context.Background(), map[string]any{"command": "seq 1 20"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(out, "truncated") {
		t.Errorf("output = %q, want it to contain %q", out, "truncated")
	}

	// Head lines must be present (seq output: "1\n2\n3\n...").
	for _, want := range []string{"1\n", "2\n", "3\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing head line %q", want)
		}
	}

	// seq 1 20 ends with a trailing newline, so strings.Split yields 21 elements
	// (last is ""). With TailLines=3 the tail window is ["19", "20", ""], meaning
	// "19" and "20" are the last real numbers kept.
	for _, want := range []string{"19\n", "20\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing tail line %q", want)
		}
	}

	// Middle lines must NOT appear as isolated line values.
	// "10" and "11" sit well inside the truncated region and are not substrings
	// of any head/tail number (1–3, 19–20), so their absence is unambiguous.
	for _, absent := range []string{"\n10\n", "\n11\n"} {
		if strings.Contains(out, absent) {
			t.Errorf("output contains middle line %q but it should be truncated", absent)
		}
	}
}

func TestShellSelection(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, shell := range []string{"auto", "embedded", "bash"} {
		b := bash.New(config.ToolBash{Shell: shell})
		got, err := b.Execute(t.Context(), map[string]any{"command": "echo ok"})
		if shell == "bash" {
			if err == nil || !strings.Contains(err.Error(), "native Bash unavailable") {
				t.Fatalf("explicit Bash without executable: %q %v", got, err)
			}
		} else if err != nil || strings.TrimSpace(got) != "ok" {
			t.Fatalf("%s without Bash: %q %v", shell, got, err)
		}
	}
}

func TestNativeShell(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil || runtime.GOOS == "windows" {
		t.Skip("requires a Unix Bash installation")
	}
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "input"), []byte("world"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := bash.New(config.ToolBash{Shell: "auto", Rewrite: "export GREETING=hello\n{{ .Command }}"})
	got, err := b.Execute(t.Context(), map[string]any{
		"command": `[[ -n ${BASH_VERSION} ]] && echo "${GREETING} $(<input)"; exit 17`,
		"workdir": dir,
	})
	if err != nil || !strings.Contains(got, "hello world") || !strings.Contains(got, "EXIT CODE: 17") {
		t.Fatalf("rewrite, workdir and exit status: %q %v", got, err)
	}
	b = bash.New(config.ToolBash{Shell: "bash", Truncation: config.BashTruncation{MaxOutputBytes: new(3)}})
	got, err = b.Execute(t.Context(), map[string]any{"command": "printf abcdef"})
	if err != nil || !strings.HasPrefix(got, "abc\n[output capped") {
		t.Fatalf("byte limit: %q %v", got, err)
	}
}

func TestBackgroundProcessAcrossCalls(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil || runtime.GOOS == "windows" {
		t.Skip("requires a Unix Bash installation")
	}
	t.Parallel()
	b := bash.New(config.ToolBash{Shell: "bash"})
	got, err := b.Execute(t.Context(), map[string]any{"command": `sleep 10 </dev/null >/dev/null 2>&1 & echo "$!"`})
	pid, parseErr := strconv.Atoi(strings.TrimSpace(got))
	if err != nil || parseErr != nil || pid <= 1 {
		t.Fatalf("background PID: %q %v", got, err)
	}
	got, err = b.Execute(t.Context(), map[string]any{"command": fmt.Sprintf("kill -0 %d && kill %d", pid, pid)})
	if err != nil || got != "" {
		t.Fatalf("stop process: %q %v", got, err)
	}
}
