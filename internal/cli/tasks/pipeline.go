package tasks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/idelchi/aura/internal/assistant"
	"github.com/idelchi/aura/internal/cli/core"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/internal/task"
	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/pkg/tmpl"
	"github.com/idelchi/godyl/pkg/env"
	"github.com/idelchi/godyl/pkg/path/file"
	"github.com/idelchi/godyl/pkg/path/folder"

	"go.yaml.in/yaml/v4"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// execShell runs a single shell command via mvdan/sh, printing output to stdout/stderr.
// Returns error on non-zero exit (interp.ExitStatus) or interpreter failure.
func execShell(ctx context.Context, command string, extraEnv map[string]string) error {
	prog, err := syntax.NewParser().Parse(strings.NewReader(command), "hook")
	if err != nil {
		return err
	}

	e := env.Env(extraEnv)
	environ := e.MergedWith(env.FromEnv())

	runner, err := interp.New(
		interp.StdIO(nil, os.Stdout, os.Stderr),
		interp.Env(expand.ListEnviron(environ.AsSlice()...)),
	)
	if err != nil {
		return err
	}

	return runner.Run(ctx, prog)
}

// captureShell runs a shell command and returns its stdout as bytes.
func captureShell(ctx context.Context, command string, extraEnv map[string]string) ([]byte, error) {
	prog, err := syntax.NewParser().Parse(strings.NewReader(command), "foreach")
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer

	e := env.Env(extraEnv)
	environ := e.MergedWith(env.FromEnv())

	runner, err := interp.New(
		interp.StdIO(nil, &buf, os.Stderr),
		interp.Env(expand.ListEnviron(environ.AsSlice()...)),
	)
	if err != nil {
		return nil, err
	}

	if err := runner.Run(ctx, prog); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// runHooks executes shell commands sequentially, aborting on first failure.
// Each command is template-expanded with vars before shell execution.
func runHooks(
	w io.Writer,
	ctx context.Context,
	taskName, phase string,
	commands []string,
	verbose bool,
	vars any,
	extraEnv map[string]string,
) error {
	for i, cmd := range commands {
		label := fmt.Sprintf("task %q %s hook %d/%d", taskName, phase, i+1, len(commands))
		if err := runHook(w, ctx, label, cmd, verbose, vars, extraEnv); err != nil {
			return err
		}
	}

	return nil
}

// runHook expands and executes one shell hook with an unambiguous diagnostic label.
func runHook(w io.Writer, ctx context.Context, label, command string, verbose bool, vars any, extraEnv map[string]string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	expanded, err := expandCommand(command, vars)
	if err != nil {
		return fmt.Errorf("%s: expanding template: %w", label, err)
	}
	if verbose {
		fmt.Fprintf(w, "[%s] %s\n", label, expanded)
	}
	if err := execShell(ctx, expanded, extraEnv); err != nil {
		return fmt.Errorf("%s (%s): %w", label, expanded, err)
	}
	return nil
}

// runPostHooks runs every cleanup hook with a fresh, bounded context. Cleanup
// failures are joined rather than preventing later hooks from being attempted.
func runPostHooks(w io.Writer, ctx context.Context, t task.Task, verbose bool, vars any, extraEnv map[string]string) error {
	if len(t.Post) == 0 {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), t.PostDeadline())
	defer cancel()
	var failures []error
	for i, command := range t.Post {
		if err := cleanupCtx.Err(); err != nil {
			failures = append(failures, fmt.Errorf("task %q post deadline before hook %d: %w", t.Name, i+1, err))
			break
		}
		label := fmt.Sprintf("task %q post hook %d/%d", t.Name, i+1, len(t.Post))
		if err := runHook(w, cleanupCtx, label, command, verbose, vars, extraEnv); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// resolveItems reads iteration items from a foreach source.
// Relative file paths are resolved against the config home directory.
func resolveItems(
	ctx context.Context,
	fe *task.ForEach,
	configHome string,
	extraEnv map[string]string,
) ([]string, error) {
	var raw []byte

	if fe.File != "" {
		f := file.New(fe.File)
		if !f.IsAbs() {
			f = folder.New(configHome).WithFile(fe.File)
		}

		data, err := f.Read()
		if err != nil {
			return nil, fmt.Errorf("reading foreach file %q: %w", fe.File, err)
		}

		raw = data
	} else {
		data, err := captureShell(ctx, fe.Shell, extraEnv)
		if err != nil {
			return nil, fmt.Errorf("running foreach shell %q: %w", fe.Shell, err)
		}

		raw = data
	}

	lines := strings.Split(string(raw), "\n")

	items := lines[:0]
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			items = append(items, trimmed)
		}
	}

	return items, nil
}

// resolveTaskEnv loads env_file entries and expands env values with runtime templates.
// Precedence: env > env_file > process env (process env is implicit via os.Environ at exec time).
func resolveTaskEnv(
	envFiles []string,
	rawEnv map[string]string,
	configHome string,
	baseVars any,
) (env.Env, error) {
	if len(envFiles) == 0 && len(rawEnv) == 0 {
		return nil, nil
	}

	result := make(env.Env)

	for _, p := range envFiles {
		ef := file.New(p)
		if !ef.IsAbs() {
			ef = folder.New(configHome).WithFile(p)
		}

		fileEnv, err := env.FromDotEnv(ef.Path())
		if err != nil {
			return nil, fmt.Errorf("loading env file %q: %w", p, err)
		}

		maps.Copy(result, fileEnv)
	}

	for k, v := range rawEnv {
		expanded, err := expandCommand(v, baseVars)
		if err != nil {
			return nil, fmt.Errorf("expanding env %q: %w", k, err)
		}

		result[k] = expanded
	}

	return result, nil
}

// expandCommand renders a command with shared assistant and task-local template data.
func expandCommand(cmd string, vars any) (string, error) {
	result, err := tmpl.Expand([]byte(cmd), vars)
	if err != nil {
		return "", err
	}

	return string(result), nil
}

type flow int

const (
	proceed flow = iota
	breakLoop
	exitTask
)

// runCommands executes a list of commands through the assistant, flushing events between each.
func runCommands(
	w io.Writer,
	ctx context.Context,
	asst *assistant.Assistant,
	u ui.UI,
	t task.Task,
	commands []string,
	verbose bool,
	vars map[string]string,
	extraEnv map[string]string,
	metrics *task.Metrics,
) (flow, error) {
	for i, cmd := range commands {
		if ctx.Err() != nil {
			return proceed, ctx.Err()
		}
		cmd, err := expandCommand(cmd, runtimeData(asst, t, vars))
		if err != nil {
			return proceed, fmt.Errorf("task %q command %d: expanding template: %w", t.Name, i+1, err)
		}

		if verbose {
			fmt.Fprintf(w, "[task:%s] [%d/%d] %s\n", t.Name, i+1, len(commands), cmd)
		}

		trimmed := strings.TrimSpace(cmd)
		switch trimmed {
		case "":
			continue
		case "/break", "/continue":
			if t.ForEach == nil || metrics == nil {
				return proceed, fmt.Errorf("task %q: %s requires a foreach item", t.Name, trimmed)
			}
			if trimmed == "/break" {
				return breakLoop, nil
			}
			return proceed, nil
		}

		// Shell commands run outside the assistant.
		if shell, ok := strings.CutPrefix(trimmed, "!"); ok {
			shell = strings.TrimSpace(shell)
			if shell == "" {
				return proceed, fmt.Errorf("task %q command %d: empty shell command after '!'", t.Name, i+1)
			}

			if err := execShell(ctx, shell, extraEnv); err != nil {
				return proceed, fmt.Errorf("task %q command %d (%s): %w", t.Name, i+1, cmd, err)
			}

			continue
		}

		stats := asst.SessionStats()
		before := stats.Snapshot()
		var inputErr error
		header, prompt, _ := strings.Cut(trimmed, "\n")
		if fields := strings.Fields(header); fields[0] == "/optional" {
			if len(fields) > 2 || strings.TrimSpace(prompt) == "" {
				return proceed, fmt.Errorf("task %q command %d: /optional [agent] requires a prompt on the next line", t.Name, i+1)
			}
			backup := ""
			if len(fields) == 2 {
				backup = fields[1]
			}
			inputErr = asst.ProcessOptional(ctx, prompt, backup)
		} else {
			inputErr = asst.ProcessInput(ctx, cmd)
		}
		// /resume can restore a large history. Never bill its prior work to this command.
		after := stats.Snapshot()
		if metrics != nil {
			metrics.Observe(before, after)
		}
		if err := inputErr; err != nil {
			return proceed, fmt.Errorf("task %q command %d (%s): %w", t.Name, i+1, cmd, err)
		}

		if ctx.Err() == nil {
			done := make(chan struct{})

			select {
			case u.Events() <- ui.Flush{Done: done}:
				select {
				case <-done:
				case <-ctx.Done():
				}
			case <-ctx.Done():
			}
		}

		if asst.ExitRequested() {
			return exitTask, nil
		}

		// A budget-exhausted turn may finish normally with one text-only response.
		// Tasks still need to run on_max_steps; slash commands that did not run
		// the model must not inherit the previous turn's exhausted counter.
		if after.Iterations > before.Iterations {
			steps := asst.Status().Steps
			if steps.Max > 0 && steps.Current > steps.Max {
				return proceed, fmt.Errorf("task %q command %d: %w (%d)", t.Name, i+1, assistant.ErrMaxSteps, steps.Max)
			}
		}
	}

	return proceed, nil
}

// runTask executes a single task's commands through an assistant.
// When foreach is set, commands are expanded and executed per-item in a loop.
// Verbose controls whether progress lines like [task:name] are printed.
// cliWorkdir is the value of --workdir flag; when non-empty it takes precedence over task.Workdir.
// start skips the first N commands (no foreach) or N items (foreach).
func runTask(
	w io.Writer,
	ctx context.Context,
	asst *assistant.Assistant,
	u ui.UI,
	t task.Task,
	verbose bool,
	cliWorkdir string,
	start int,
) (taskErr error) {
	asst.ClearResponse()
	// Resume or prepare the task's named session. Names are exact: a prefix match
	// would continue a different task's conversation.
	if t.Session != "" {
		mgr := asst.SessionManager()

		if !mgr.Store().Exists(t.Session) {
			// First run — set eager name, auto-save will create it
			if err := mgr.SetName(t.Session); err != nil {
				return fmt.Errorf("task %q: setting session name %q: %w", t.Name, t.Session, err)
			}
		} else {
			sess, err := mgr.Resume(t.Session)
			if err != nil {
				return fmt.Errorf("task %q: resuming session %q: %w", t.Name, t.Session, err)
			}

			if err := asst.ResumeInitialSession(ctx, sess); err != nil {
				return fmt.Errorf("task %q: resuming session %q: %w", t.Name, t.Session, err)
			}
		}
	}

	// Initial agent/mode selection is resolved during session construction and resume.
	// Apply task features before changing the workdir so agent files use the project root.
	if t.Tools.IsSet() {
		if err := asst.FilterTools(t.Tools); err != nil {
			return fmt.Errorf("task %q: setting tools filter: %w", t.Name, err)
		}
	}

	// Resolve effective working directory AFTER agent setup.
	// Precedence: --workdir flag > task.workdir > WorkDir.
	effectiveWorkdir := core.WorkDir

	if t.Workdir != "" && cliWorkdir == "" {
		taskWd := folder.New(t.Workdir)
		if !taskWd.IsAbs() {
			taskWd = folder.New(effectiveWorkdir, t.Workdir)
		}

		if !taskWd.Exists() {
			return fmt.Errorf("task %q workdir %q: not a directory or does not exist", t.Name, taskWd)
		}

		effectiveWorkdir = taskWd.Path()
	}

	// Base template variables: task vars (defaults) → --set vars (CLI override).
	baseVars := maps.Clone(t.Vars)
	if baseVars == nil {
		baseVars = make(map[string]string)
	}

	maps.Copy(baseVars, asst.TemplateVars()) // --set overrides task vars

	baseVars["Workdir"] = effectiveWorkdir
	baseVars["LaunchDir"] = core.LaunchDir
	baseVars["Date"] = time.Now().Format("2006-01-02-15-04")

	// Resolve task-scoped environment variables.
	taskEnv, err := resolveTaskEnv(t.EnvFile, t.Env, asst.Paths().Home, runtimeData(asst, t, baseVars))
	if err != nil {
		return fmt.Errorf("task %q: %w", t.Name, err)
	}

	if len(taskEnv) > 0 {
		ctx = task.WithEnv(ctx, taskEnv)
	}

	// Merge expanded env into runtime template vars.
	maps.Copy(baseVars, taskEnv)

	if t.Features.Kind != 0 {
		var taskFeatures config.Features
		if err := t.Features.Load(&taskFeatures, yaml.WithKnownFields()); err != nil {
			return fmt.Errorf("task %q: decoding features: %w", t.Name, err)
		}
		// Fixed inputs resolve once against this run's shared runtime context,
		// after env resolution and before changing the agent's working directory.
		taskFeatures.ToolExecution.Bindings, err = taskFeatures.ToolExecution.Bindings.Expand(func(value string) (string, error) {
			return expandCommand(task.RuntimeTemplate(value), runtimeData(asst, t, baseVars))
		})
		if err != nil {
			return fmt.Errorf("task %q: %w", t.Name, err)
		}
		if err := asst.MergeFeatures(taskFeatures); err != nil {
			return fmt.Errorf("task %q: merging features: %w", t.Name, err)
		}
	}

	u.Events() <- ui.StatusChanged{Status: asst.Status()}
	u.Events() <- ui.DisplayHintsChanged{Hints: asst.DisplayHints()}
	if t.Workdir != "" && cliWorkdir == "" {
		if err := asst.SetWorkDir(effectiveWorkdir); err != nil {
			return fmt.Errorf("task %q: setting workdir: %w", t.Name, err)
		}
	}

	result := task.Result{Name: t.Name, TotalKnown: t.ForEach == nil}
	if t.ForEach == nil {
		result.Total = 1
	}

	// Cleanup belongs to this invocation, not to successful completion or the
	// lifetime of the scheduling daemon. Capture metadata at exit, after overrides.
	defer func() {
		result.Finish(taskErr)
		fmt.Fprintf(w, "[task:%s] %s\n", t.Name, result.Summary())
		data := runtimeData(asst, t, baseVars)
		data["Result"] = result
		taskErr = errors.Join(taskErr, runPostHooks(w, ctx, t, verbose, data, taskEnv))
	}()

	// Pre hooks — abort everything on failure.
	if err := runHooks(w, ctx, t.Name, "pre", t.Pre, verbose, runtimeData(asst, t, baseVars), taskEnv); err != nil {
		return err
	}

	// Foreach loop: resolve items, expand and run commands per item.
	if t.ForEach != nil {
		// Keep runtime expansion private to this run; the scheduler reuses the definition.
		foreach := *t.ForEach
		t.ForEach = &foreach

		// Template-expand foreach sources before resolving items.
		if t.ForEach.File != "" {
			expanded, err := expandCommand(t.ForEach.File, runtimeData(asst, t, baseVars))
			if err != nil {
				return fmt.Errorf("task %q: expanding foreach.file: %w", t.Name, err)
			}

			t.ForEach.File = expanded
		}

		if t.ForEach.Shell != "" {
			expanded, err := expandCommand(t.ForEach.Shell, runtimeData(asst, t, baseVars))
			if err != nil {
				return fmt.Errorf("task %q: expanding foreach.shell: %w", t.Name, err)
			}

			t.ForEach.Shell = expanded
		}

		items, err := resolveItems(ctx, t.ForEach, asst.Paths().Home, taskEnv)
		if err != nil {
			return fmt.Errorf("task %q: %w", t.Name, err)
		}

		if start > 0 {
			if start >= len(items) {
				return fmt.Errorf("task %q: --start %d out of range (%d items, valid: 0-%d)",
					t.Name, start, len(items), len(items)-1)
			}

			items = items[start:]
		}

		total := strconv.Itoa(len(items))
		result.Total, result.TotalKnown = len(items), true

		if verbose {
			fmt.Fprintf(w, "[task:%s] foreach: %d items, %d commands per item (timeout: %s)\n",
				t.Name, len(items), len(t.Commands), t.Timeout)
		}

		// Local signal handler for SIGINT during fresh-context mode.
		// When continue_on_error is true and the parent context is cancelled
		// programmatically, fresh per-item contexts retain its values and deadline.
		// Those fresh contexts can't detect a late SIGINT through the parent chain,
		// so this channel provides an independent abort signal.
		var abortCh <-chan struct{}

		if t.ForEach.ContinueOnError {
			ch := make(chan struct{})

			abortCh = ch

			localSigCh := make(chan os.Signal, 1)
			sigDone := make(chan struct{})

			signal.Notify(localSigCh, os.Interrupt, syscall.SIGTERM)

			go func() {
				select {
				case <-localSigCh:
					close(ch)
				case <-sigDone:
				}

				signal.Stop(localSigCh)
			}()

			defer close(sigDone)
		}

		var itemErrors []error

		for i, item := range items {
			// Check local abort channel first (catches late SIGINTs in fresh-context mode).
			if abortCh != nil {
				select {
				case <-abortCh:
					return fmt.Errorf("task %q interrupted at item %d/%d: %w", t.Name, i+1, len(items), context.Canceled)
				default:
				}
			}

			// Interrupts and deadlines stop the task. Other cancellations can recover
			// per item when continue_on_error is set, without extending the deadline.
			if ctx.Err() != nil {
				if errors.Is(ctx.Err(), context.DeadlineExceeded) ||
					errors.Is(context.Cause(ctx), core.ErrUserAbort) || !t.ForEach.ContinueOnError {
					return fmt.Errorf("task %q cancelled at item %d/%d: %w", t.Name, i+1, len(items), ctx.Err())
				}
			}

			// Detach recoverable cancellation while preserving values and deadline;
			// otherwise use the parent context directly.
			var (
				itemCtx    context.Context
				itemCancel context.CancelFunc
			)

			if ctx.Err() != nil {
				// Recoverable cancellation must not renew the task's time budget.
				if deadline, ok := ctx.Deadline(); ok {
					itemCtx, itemCancel = context.WithDeadline(context.WithoutCancel(ctx), deadline)
				} else {
					itemCtx, itemCancel = context.WithTimeout(context.WithoutCancel(ctx), t.Timeout)
				}

				if len(taskEnv) > 0 {
					itemCtx = task.WithEnv(itemCtx, taskEnv)
				}
			} else {
				itemCtx = ctx
				itemCancel = func() {}
			}

			vars := maps.Clone(baseVars)

			vars["Item"] = item
			vars["Index"] = strconv.Itoa(i)
			vars["Total"] = total

			if verbose {
				fmt.Fprintf(w, "[task:%s] [item %d/%d] %s\n", t.Name, i+1, len(items), item)
			}

			maxAttempts := 1

			if t.ForEach.Retries > 0 {
				maxAttempts = t.ForEach.Retries + 1
			}

			var lastErr error
			var action flow
			attempts := 0
			started := time.Now()
			metrics := task.Metrics{}

			for attempt := range maxAttempts {
				if attempt > 0 {
					if itemCtx.Err() != nil {
						break
					}

					if verbose {
						fmt.Fprintf(w, "[task:%s] [item %d/%d] retry %d/%d\n",
							t.Name, i+1, len(items), attempt, t.ForEach.Retries)
					}
				}

				attempts++
				asst.ClearResponse()
				action, lastErr = runCommands(w, itemCtx, asst, u, t, t.Commands, verbose, vars, taskEnv, &metrics)
				if lastErr == nil {
					break
				}

				if errors.Is(lastErr, assistant.ErrMaxSteps) && len(t.OnMaxSteps) > 0 {
					if err := runHooks(
						w,
						itemCtx,
						t.Name,
						"on_max_steps",
						t.OnMaxSteps,
						verbose,
						runtimeData(asst, t, vars),
						taskEnv,
					); err != nil {
						debug.Log("[tasks] on_max_steps hook error for %s: %v", t.Name, err)
					}
				}
			}

			itemCancel()
			recordItem(&result, item, attempts, lastErr, started, metrics)

			if lastErr != nil {
				if t.ForEach.ContinueOnError {
					fmt.Fprintf(w, "[task:%s] [item %d/%d] error (after %d attempts): %v\n",
						t.Name, i+1, len(items), attempts, lastErr)

					itemErrors = append(itemErrors, fmt.Errorf("item %d (%s): %w", i, item, lastErr))

					continue
				}

				return lastErr
			}
			if action == breakLoop || action == exitTask {
				break
			}
		}

		// Determine whether to skip finally (SIGINT = skip, programmatic = run).
		skipFinally := false

		if abortCh != nil {
			select {
			case <-abortCh:
				skipFinally = true
			default:
			}
		}

		// Finally commands run once after the loop.
		if len(t.Finally) > 0 && !skipFinally && !asst.ExitRequested() {
			if verbose {
				fmt.Fprintf(w, "[task:%s] finally: %d commands\n", t.Name, len(t.Finally))
			}

			var (
				finallyCtx    context.Context
				finallyCancel context.CancelFunc
			)

			if ctx.Err() != nil {
				if deadline, ok := ctx.Deadline(); ok {
					finallyCtx, finallyCancel = context.WithDeadline(context.WithoutCancel(ctx), deadline)
				} else {
					finallyCtx, finallyCancel = context.WithTimeout(context.WithoutCancel(ctx), t.Timeout)
				}

				if len(taskEnv) > 0 {
					finallyCtx = task.WithEnv(finallyCtx, taskEnv)
				}
			} else {
				finallyCtx = ctx
				finallyCancel = func() {}
			}

			_, err := runCommands(w, finallyCtx, asst, u, t, t.Finally, verbose, baseVars, taskEnv, nil)

			finallyCancel()

			if err != nil {
				return err
			}
		}

		if len(itemErrors) > 0 {
			return fmt.Errorf("task %q: %d/%d items failed: %w", t.Name, len(itemErrors), len(items), errors.Join(itemErrors...))
		}
	} else {
		// No foreach — render each command immediately before its execution.
		commands := t.Commands

		if start > 0 {
			if start >= len(commands) {
				return fmt.Errorf("task %q: --start %d out of range (%d commands, valid: 0-%d)",
					t.Name, start, len(commands), len(commands)-1)
			}

			commands = commands[start:]
		}

		if verbose {
			fmt.Fprintf(w, "[task:%s] executing %d commands (timeout: %s)\n", t.Name, len(commands), t.Timeout)
		}

		started := time.Now()
		metrics := task.Metrics{}
		if _, err := runCommands(w, ctx, asst, u, t, commands, verbose, baseVars, taskEnv, &metrics); err != nil {
			recordItem(&result, t.Name, 1, err, started, metrics)
			if errors.Is(err, assistant.ErrMaxSteps) && len(t.OnMaxSteps) > 0 {
				if hookErr := runHooks(
					w,
					ctx,
					t.Name,
					"on_max_steps",
					t.OnMaxSteps,
					verbose,
					runtimeData(asst, t, baseVars),
					taskEnv,
				); hookErr != nil {
					debug.Log("[tasks] on_max_steps hook error for %s: %v", t.Name, hookErr)
				}
			}

			return err
		}
		recordItem(&result, t.Name, 1, nil, started, metrics)
	}

	return nil
}
