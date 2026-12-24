// Package headless provides a UI that prints events to stdout without user input.
package headless

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/fatih/color"

	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/pkg/llm/roles"
)

// Headless prints events to stdout without readline input.
type Headless struct {
	events         chan ui.Event
	status         ui.Status
	hints          ui.DisplayHints
	out            io.Writer
	stream         *ui.Stream
	line           ui.Line
	welcomed       bool
	tracker        ui.PartTracker
	lastErrorShown bool // Prevents double-display between MessageFinalized and AssistantDone
	spinnerTimer   *time.Timer
	lastStatus     string // Last printed status header — used to suppress duplicate status bars
}

// New creates a new Headless UI.
func New(terminal *os.File, log io.Writer) *Headless {
	out, stream := ui.Output(terminal, log)
	return &Headless{
		events: make(chan ui.Event, 100),
		out:    out,
		stream: stream,
	}
}

// Events returns the channel for receiving events.
func (h *Headless) Events() chan<- ui.Event {
	return h.events
}

// Input returns nil (headless has no user input).
func (h *Headless) Input() <-chan ui.UserInput { return nil }

// Actions returns nil (headless has no user actions).
func (h *Headless) Actions() <-chan ui.UserAction { return nil }

// Cancel returns nil (headless has no cancel mechanism).
func (h *Headless) Cancel() <-chan struct{} { return nil }

// SetHintFunc is a no-op for headless.
func (h *Headless) SetHintFunc(_ func(string) string) {}

// SetWorkdir is a no-op for headless.
func (h *Headless) SetWorkdir(_ string) {}

// Run consumes events and prints to stdout until context is cancelled.
func (h *Headless) Run(ctx context.Context) error {
	defer h.stream.Finish()
	defer h.stopSpinnerTimer()
	for {
		select {
		case <-ctx.Done():
			ui.DrainEvents(h.events)

			return ctx.Err()
		case event, ok := <-h.events:
			if !ok {
				return nil
			}

			h.processEvent(event)
		}
	}
}

// stopSpinnerTimer cancels any pending delayed status print.
func (h *Headless) stopSpinnerTimer() {
	if h.spinnerTimer != nil {
		h.spinnerTimer.Stop()

		h.spinnerTimer = nil
	}
}

func (h *Headless) processEvent(event ui.Event) {
	// Cancel pending spinner timer on any non-spinner event.
	// This prevents stale status lines from printing after a tool completes
	// but before the next model response arrives.
	if _, isSpinner := event.(ui.SpinnerMessage); !isSpinner {
		h.stopSpinnerTimer()
	}

	h.stream.Before(event)

	switch e := event.(type) {
	case ui.MessageAdded:
		h.handleMessageAdded(e)
	case ui.MessageStarted:
		h.tracker.Reset()
	case ui.MessagePartAdded:
		if line := h.stream.Render(h.out, h.tracker.Added(e.Part), e.Part, h.hints, h.status.AssistantPrompt()); line != ui.LineUnchanged {
			h.line = line
		}
	case ui.MessagePartUpdated:
		if line := h.stream.Render(h.out, h.tracker.Updated(e.Part), e.Part, h.hints, h.status.AssistantPrompt()); line != ui.LineUnchanged {
			h.line = line
		}
	case ui.MessageFinalized:
		h.line = ui.LineStart
		h.tracker.Reset()

		if e.Message.Error != nil {
			ui.ErrorStyle.Fprintf(h.out, "\nError: %v\n", e.Message.Error)

			h.lastErrorShown = true
		} else {
			fmt.Fprintln(h.out)

			h.lastErrorShown = false
		}
	case ui.StatusChanged:
		h.status = e.Status

		// Print welcome message on first status change
		if !h.welcomed {
			fmt.Fprintln(h.out, h.status.WelcomeInfo())
			fmt.Fprintln(h.out)

			h.welcomed = true
		}

		if e.Status.Steps.Current == 0 {
			break
		}

		var statusParts []string

		if steps := e.Status.StepsDisplay(); steps != "" {
			statusParts = append(statusParts, steps)
		}

		if td := e.Status.TokensDisplay(); td != "" {
			statusParts = append(statusParts, td)
		}

		if len(statusParts) == 0 {
			break
		}

		header := fmt.Sprintf("[%s]", strings.Join(statusParts, " • "))

		if header == h.lastStatus {
			break
		}

		h.stream.Finish()
		h.lastStatus = header

		ui.ThinkingStyle.Fprintf(h.out, "\n%s\n", header)
	case ui.DisplayHintsChanged:
		h.hints = e.Hints
	case ui.WaitingForInput:
		// No-op for headless
	case ui.UserMessagesProcessed:
		// No-op for headless
	case ui.SessionRestored:
		// No-op for headless
	case ui.SlashCommandHandled:
		// No-op for headless
	case ui.TodoEditRequested:
		// No-op for headless
	case ui.SpinnerMessage:
		h.stopSpinnerTimer()

		if e.Text != "" {
			text := e.Text

			h.spinnerTimer = time.AfterFunc(2*time.Second, func() {
				fmt.Fprintf(color.Error, "[status] %s\n", text)
			})
		}
	case ui.ToolOutputDelta:
		h.stopSpinnerTimer()
		fmt.Fprintf(color.Error, "  %s\n", e.Line)
	case ui.PickerOpen:
		fmt.Fprint(h.out, e.Display())
	case ui.SyntheticInjected:
		ui.SyntheticStyle.Fprintf(h.out, "\n%s\n%s\n", e.Header, e.Content)
	case ui.CommandResult:
		if h.line == ui.LineOpen {
			fmt.Fprintln(h.out)
			h.line = ui.LineStart
		}
		h.handleCommandResult(e)
	case ui.AssistantDone:
		h.handleAssistantDone(e)
	case ui.ToolConfirmRequired:
		// Nobody can approve in a headless run: deny, visibly. Use --auto or an
		// auto policy pattern to let such calls run without approval.
		ui.ErrorStyle.Fprintf(h.out, "Denied %s (confirmation required; non-interactive run)\n", e.ToolName)
		e.Response <- ui.ConfirmDeny
	case ui.AskRequired:
		ui.ErrorStyle.Fprintf(h.out, "Dismissed question (non-interactive run): %s\n", e.Question)
		e.Response <- ""
	case ui.Flush:
		close(e.Done)
	}
}

func (h *Headless) handleMessageAdded(e ui.MessageAdded) {
	if e.Message.IsBookmark() {
		fmt.Fprintf(h.out, "\n--- %s ---\n", strings.TrimSpace(e.Message.Content))

		return
	}

	if e.Message.IsDisplayOnly() {
		ui.SyntheticStyle.Fprintf(h.out, "\n%s\n", strings.TrimSpace(e.Message.Content))

		return
	}

	if e.Message.Role == roles.User {
		ui.UserStyle.Fprintf(h.out, "%s%s\n", h.status.UserPrompt(), strings.TrimSpace(e.Message.Content))
	}
}

func (h *Headless) handleCommandResult(e ui.CommandResult) {
	if e.Command != "" {
		ui.UserStyle.Fprintf(h.out, "%s%s\n", h.status.UserPrompt(), e.Command)
	}

	if e.Error != nil {
		ui.ErrorStyle.Fprintf(h.out, "Error: %v\n", e.Error)
	} else if e.Message != "" {
		fmt.Fprintln(h.out, strings.TrimSpace(e.Message))
	}
}

func (h *Headless) handleAssistantDone(e ui.AssistantDone) {
	if e.Cancelled {
		fmt.Fprintln(h.out, "\n(cancelled)")
	} else if e.Error != nil && !h.lastErrorShown {
		ui.ErrorStyle.Fprintf(h.out, "\nError: %v\n", e.Error)
	}

	h.lastErrorShown = false
}
