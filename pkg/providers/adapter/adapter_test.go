package adapter_test

import (
	"testing"

	"charm.land/fantasy"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers/adapter"
)

func TestStreamPreservesFullContextAndCacheUsage(t *testing.T) {
	for _, tc := range []struct {
		provider                 string
		input, read, write, want int64
	}{
		{"anthropic", 100, 700, 200, 1000},
		{"openai", 100, 900, 0, 1000},
		{"openrouter", 100, 900, 0, 1000},
		{"google", 1000, 900, 0, 1000},
		{"", 1000, 0, 0, 1000},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			_, got, err := adapter.StreamToMessage(func(yield func(fantasy.StreamPart) bool) {
				yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, Usage: fantasy.Usage{
					InputTokens: tc.input, OutputTokens: 50, CacheReadTokens: tc.read, CacheCreationTokens: tc.write,
				}})
			}, nil, tc.provider)
			want := usage.Usage{Input: int(tc.want), Output: 50, Cache: usage.Cache{Read: int(tc.read), Write: int(tc.write)}}
			if err != nil || got != want || got.Total() != 1050 {
				t.Fatalf("usage = %+v, err = %v; want %+v and total 1050", got, err, want)
			}
		})
	}
}

func TestReasoningUsage(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"google", "openai", "openrouter"} {
		used := fantasy.Usage{OutputTokens: 50, ReasoningTokens: 30}
		if provider == "google" {
			used.OutputTokens -= used.ReasoningTokens
		}
		var total usage.Usage
		total.Add(adapter.FromUsage(used, provider))
		if total.Output != 50 || total.Reasoning != 30 || total.Total() != 50 {
			t.Errorf("%s: %+v", provider, total)
		}
	}
}

// TestStreamReportsFinishReason carries the finish part's reason onto the message for
// every provider built on the Fantasy stream (OpenAI, Anthropic, Google, OpenRouter, Codex).
func TestStreamReportsFinishReason(t *testing.T) {
	for reason, want := range map[fantasy.FinishReason]message.Finish{
		fantasy.FinishReasonStop:          message.FinishStop,
		fantasy.FinishReasonLength:        message.FinishLength,
		fantasy.FinishReasonToolCalls:     message.FinishToolCalls,
		fantasy.FinishReasonContentFilter: message.FinishContentFilter,
		fantasy.FinishReasonError:         message.FinishError,
		fantasy.FinishReasonOther:         message.FinishOther,
		fantasy.FinishReasonUnknown:       message.FinishUnreported,
	} {
		parts := []fantasy.StreamPart{
			{Type: fantasy.StreamPartTypeTextDelta, Delta: "partial"},
			{Type: fantasy.StreamPartTypeFinish, FinishReason: reason, Usage: fantasy.Usage{InputTokens: 3, OutputTokens: 2}},
		}

		msg, used, err := adapter.StreamToMessage(func(yield func(fantasy.StreamPart) bool) {
			for _, part := range parts {
				if !yield(part) {
					return
				}
			}
		}, nil, "")
		if err != nil || msg.Content != "partial" || msg.Finish != want || used.Output != 2 {
			t.Fatalf("%q: content=%q finish=%q output=%d err=%v, want %q", reason, msg.Content, msg.Finish, used.Output, err, want)
		}
	}

	msg, _, err := adapter.StreamToMessage(func(func(fantasy.StreamPart) bool) {}, nil, "")
	if err != nil || msg.Finish != message.FinishUnreported {
		t.Fatalf("a stream without a finish part must stay unreported: %q %v", msg.Finish, err)
	}
}
