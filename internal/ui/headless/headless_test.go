package headless_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/internal/ui/headless"
	"github.com/idelchi/aura/pkg/llm/part"
)

func TestHeadlessNeverApproves(t *testing.T) {
	h := headless.New(os.Stdout, nil)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- h.Run(ctx) }()

	// While running: nobody can approve a non-interactive run.
	confirm := make(chan ui.ConfirmAction, 1)
	h.Events() <- ui.ToolConfirmRequired{ToolName: "Bash", Response: confirm}

	select {
	case got := <-confirm:
		if got != ui.ConfirmDeny {
			t.Fatalf("headless answered %v, want denied", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("headless did not answer")
	}

	ask := make(chan string, 1)
	h.Events() <- ui.AskRequired{Question: "Which?", Options: []ui.AskOption{{Label: "first"}}, Response: ask}

	if got := <-ask; got != "" {
		t.Fatalf("headless answered %q, want dismissed", got)
	}

	cancel()
	<-done

	// After cancellation: queued prompts are drained the same way.
	late := make(chan ui.ConfirmAction, 1)
	h.Events() <- ui.ToolConfirmRequired{ToolName: "Bash", Response: late}

	cancelled, stop := context.WithCancel(t.Context())
	stop()
	h.Run(cancelled)

	if got := <-late; got != ui.ConfirmDeny {
		t.Fatalf("drained confirmation answered %v, want denied", got)
	}
}

func TestReportAfterStreamedText(t *testing.T) {
	out, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()

	for _, text := range []string{"reply", "reply\n"} {
		var log bytes.Buffer
		h := headless.New(out, &log)
		h.Events() <- ui.MessageStarted{}
		h.Events() <- ui.MessagePartAdded{Part: part.Part{Type: part.Content, Text: text}}
		h.Events() <- ui.CommandResult{Message: "After compaction"}
		close(h.Events())
		if err := h.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(log.String(), "reply\nAfter compaction\n") {
			t.Errorf("unexpected output %q", log.String())
		}
	}
}
