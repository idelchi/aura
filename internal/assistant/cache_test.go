package assistant

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/usage"
)

func TestOrdinaryTurnRetainsEarlierReminders(t *testing.T) {
	a := sessionAssistant(t, t.TempDir())
	recordEvents(t, a)
	a.builder.InjectMessage(t.Context(), roles.User, "Remember the pending work.")
	a.builder.AddUserMessage(t.Context(), "Intervening work.", 4)
	a.builder.InjectMessage(t.Context(), roles.User, "Remember the pending work.")
	a.tokens.lastInput = 20000 // Above the former 50% trim threshold, below 80% compaction.
	calls := 0
	a.agent.Provider = compactionRequestProbe{Provider: a.agent.Provider, chat: func(req request.Request) (message.Message, usage.Usage, error) {
		calls++
		if count := strings.Count(req.Messages.Render(), "Remember the pending work."); count != 2 {
			t.Fatalf("ordinary request rewrote history: got %d reminders, want 2", count)
		}
		return message.Message{Content: "Done."}, usage.Usage{Input: 20000, Output: 2}, nil
	}}
	if err := a.ProcessInput(t.Context(), "Continue."); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("requests = %d, want 1", calls)
	}
}

func TestCompactionOmitsRemindersWithoutRewritingLiveHistory(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			a := evidenceAssistant(t, 1, 200)
			a.builder.AddUserMessage(t.Context(), "Work to summarize.", 5)
			a.builder.InjectMessage(t.Context(), roles.User, "Remember the pending work.")
			a.builder.AddUserMessage(t.Context(), "Some intervening work.", 5)
			a.builder.InjectMessage(t.Context(), roles.User, "Remember the pending work.")
			before := slices.Clone(a.builder.History())
			cause := errors.New("summary unavailable")
			seen := probe(a, func(_ int, req request.Request) (message.Message, error) {
				if req.Cache == nil || *req.Cache {
					t.Error("one-off summary should not create a cache")
				}
				if count := strings.Count(req.Messages.Render(), "Remember the pending work."); count != 0 {
					t.Errorf("summary received %d synthetic reminders, want 0", count)
				}
				if !reflect.DeepEqual(before, a.builder.History()) {
					t.Error("preparing summary mutated live history")
				}
				if fail {
					return message.Message{}, cause
				}
				return message.Message{Content: "Summary."}, nil
			})
			err := a.CompactWith(t.Context(), true, 0)
			if fail {
				if !errors.Is(err, cause) {
					t.Fatalf("error = %v, want %v", err, cause)
				}
				if !reflect.DeepEqual(before, a.builder.History()) {
					t.Fatal("failed summary changed live history")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if len(*seen) != 1 {
				t.Fatalf("summary calls = %d, want 1", len(*seen))
			}
		})
	}
}
