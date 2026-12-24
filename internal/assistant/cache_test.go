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
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers"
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

// Compare the three actual provider requests rather than the rendered token estimate.
func TestCompactionChatPrefix(t *testing.T) {
	a := evidenceAssistant(t, 5, 65536)
	a.builder.AddUserMessage(t.Context(), "Read the file", 4)
	a.builder.InjectMessage(t.Context(), roles.User, "Temporary reminder.")
	a.builder.AddAssistantMessage(message.Message{Thinking: "earlier", Calls: []call.Call{{ID: "r", Name: "Read"}}})
	a.builder.AddToolResult(t.Context(), "Read", "r", "evidence", 5)
	a.builder.AddUserMessage(t.Context(), "Preserve this question.", 4)
	seen := probeUsage(a, func(n int, req request.Request) (message.Message, usage.Usage, error) {
		return message.Message{Content: "<summary>Summary.</summary>"}, usage.Usage{Input: 1000, Output: 3, Cache: usage.Cache{Read: 700}}, nil
	})
	if _, err := a.chat(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.CompactWith(t.Context(), true, 1); err != nil {
		t.Fatal(err)
	}
	if !a.session.afterCompaction {
		t.Fatal("missing next-request timing")
	}
	if _, err := a.chat(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 3 {
		t.Fatalf("got %d requests", len(*seen))
	}
	main, summary, next := (*seen)[0], (*seen)[1], (*seen)[2]
	if len(main.Tools) == 0 || !reflect.DeepEqual(main.Tools, summary.Tools) || !summary.DisableToolCalls || summary.Cache != nil {
		t.Fatalf("prefix lost tools or enabled execution: chat=%d summary=%d disabled=%v", len(main.Tools), len(summary.Tools), summary.DisableToolCalls)
	}
	end := len(main.Messages) - 1
	if len(summary.Messages) != end+1 || !reflect.DeepEqual(main.Messages[:end], summary.Messages[:end]) ||
		!strings.Contains(summary.Messages[end].Content, compactionRules()) || strings.Contains(summary.Messages.Render(), "Preserve this question.") {
		t.Fatalf("changed prefix or included preserved tail: %d chat messages, %d in summary", len(main.Messages), len(summary.Messages))
	}
	if next.DisableToolCalls || len(next.Messages) != 3 || !strings.Contains(next.Messages[1].Content, "Summary.") || strings.Contains(next.Messages[1].Content, "<summary>") ||
		next.Messages[2].Content != "Preserve this question." || strings.Contains(next.Messages.Render(), "Temporary reminder.") {
		t.Fatal("incorrect rebuilt conversation")
	}
	stats := a.SessionStats().Snapshot()
	if stats.SummaryUsage.Input != 1000 || stats.SummaryUsage.Cache.Read != 700 || stats.Tokens.In != 2000 || a.session.afterCompaction {
		t.Fatalf("main/summary accounting: %+v", stats)
	}
}

func TestCompactionPrefixFallback(t *testing.T) {
	for _, why := range []string{"overflow", "call", "parse", "markup", "ordinary reply", "disabled", "budget"} {
		t.Run(why, func(t *testing.T) {
			a := evidenceAssistant(t, 5, 65536)
			a.tokens.lastAPIInput = 1000
			readHistory(t, a, "complete result")
			a.builder.InjectMessage(t.Context(), roles.User, "Temporary reminder.")
			if why == "disabled" {
				a.cfg.Features.Compaction.ReusePrefix = new(false)
			}
			if why == "budget" {
				a.builder.History()[0].Content = evidence(200000)
			}
			seen := probe(a, func(_ int, req request.Request) (message.Message, error) {
				if req.DisableToolCalls {
					switch why {
					case "overflow":
						return message.Message{}, providers.ErrContextExhausted
					case "call":
						return message.Message{Calls: []call.Call{{Name: "Read"}}}, nil
					case "parse":
						return message.Message{}, tool.ErrToolCallParse
					case "ordinary reply":
						return message.Message{Content: "OK."}, nil
					case "markup":
						return message.Message{Content: "<tool_call>Read"}, nil
					default:
						t.Fatal("unexpected prefix attempt")
					}
				}
				if len(req.Tools) > 0 || strings.Contains(req.Messages.Render(), "Temporary reminder.") || toolContent(t, req) != "complete result" {
					t.Fatal("isolated fallback lost evidence or leaked chat context")
				}
				return message.Message{Content: "Summary."}, nil
			})
			if err := a.CompactWith(t.Context(), true, 0); err != nil {
				t.Fatal(err)
			}
			want := 2
			if why == "disabled" || why == "budget" {
				want = 1
			}
			if len(*seen) != want {
				t.Fatalf("%d calls, want %d", len(*seen), want)
			}
		})
	}
}

func TestCompactionRemovesEphemeralPairs(t *testing.T) {
	batch := message.Messages{
		{Role: roles.Assistant, Calls: []call.Call{{ID: "bad", Name: "Read"}, {ID: "ok", Name: "Read"}}},
		{Role: roles.Tool, ToolCallID: "bad", Type: message.Ephemeral, Content: "invalid"},
		{Role: roles.Tool, ToolCallID: "ok", Content: "valid"},
	}
	for _, msgs := range []message.Messages{batch.ForCompaction(100), batch.ForPreservation()} {
		if len(msgs) != 2 || len(msgs[0].Calls) != 1 || msgs[0].Calls[0].ID != "ok" || msgs[1].ToolCallID != "ok" || len(batch[0].Calls) != 2 {
			t.Fatal("lost a real result, left an orphaned call or mutated live history")
		}
	}
}
