package assistant

import (
	"testing"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/usage"
)

func TestHiddenReasoningIsNotToolUsage(t *testing.T) {
	for _, reported := range []int{0, 12743} {
		a := sessionAssistant(t, t.TempDir())
		recordEvents(t, a)
		a.agent.Provider = compactionRequestProbe{Provider: a.agent.Provider, chat: func(request.Request) (message.Message, usage.Usage, error) {
			return message.Message{Content: "Done."}, usage.Usage{Input: 100, Output: 12824, Reasoning: reported}, nil
		}}
		if err := a.ProcessInput(t.Context(), "Continue."); err != nil {
			t.Fatal(err)
		}
		history := a.builder.History()
		got := history[len(history)-1].Tokens
		if got.Total != 12824 || got.Thinking != reported || got.Tools != 0 {
			t.Errorf("reported reasoning %d: %+v", reported, got)
		}
	}
}
