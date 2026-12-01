package required_tools

import (
	"strings"
	"testing"

	"github.com/idelchi/aura/sdk"
)

func TestCompletionRequiresReceipts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		history []sdk.ToolCall
		pending bool
		remind  bool
	}{
		{"missing", nil, false, true},
		{"failed", []sdk.ToolCall{{Name: "Review", Error: "offline"}}, false, true},
		{"another tool", []sdk.ToolCall{{Name: "Read"}}, false, true},
		{"successful", []sdk.ToolCall{{Name: "Review", Result: "receipt"}}, false, false},
		{"successful no-op", []sdk.ToolCall{{Name: "Review", Result: "suppressed"}}, false, false},
		{"recovered", []sdk.ToolCall{{Name: "Review", Error: "offline"}, {Name: "Review"}}, false, false},
		{"pending", nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := sdk.AfterResponseContext{Content: "I called Review and everything is fine."}
			ctx.Iteration, ctx.MaxSteps = 2, 6
			ctx.PluginConfig = map[string]any{"tools": []any{"Review"}}
			ctx.HasToolCalls, ctx.ToolHistory = tc.pending, tc.history
			result, err := AfterResponse(t.Context(), ctx)
			if err != nil || (result.Message != "") != tc.remind || result.Stop != "" {
				t.Fatalf("completion: %+v %v", result, err)
			}
		})
	}
}

func TestBudgetAndNewTurn(t *testing.T) {
	ctx := sdk.Context{MaxSteps: 6, Iteration: 6, PluginConfig: map[string]any{"tools": []string{"Review"}}}
	result, _ := AfterResponse(t.Context(), sdk.AfterResponseContext{Context: ctx})
	if result.Stop == "" || result.Message != "" {
		t.Fatal("no room for another call should fail")
	}
	ctx.Iteration = 7
	result, _ = BeforeChat(t.Context(), sdk.BeforeChatContext{Context: ctx})
	if result.Stop == "" {
		t.Fatal("wrap-up proceeded without the required receipt")
	}
	ctx.ToolHistory = []sdk.ToolCall{{Name: "Review"}}
	result, _ = BeforeChat(t.Context(), sdk.BeforeChatContext{Context: ctx})
	if result.Stop != "" {
		t.Fatal("successful final tool iteration blocked wrap-up")
	}
	ctx.Iteration, ctx.ToolHistory = 1, nil
	result, _ = AfterResponse(t.Context(), sdk.AfterResponseContext{Context: ctx})
	if result.Message == "" {
		t.Fatal("previous turn satisfied a new turn")
	}
	ctx.MaxSteps = -1
	result, _ = BeforeChat(t.Context(), sdk.BeforeChatContext{Context: ctx})
	if result.Stop == "" {
		t.Fatal("unbounded recovery accepted")
	}
}

func TestConfigurationAndDone(t *testing.T) {
	ctx := sdk.Context{MaxSteps: 6, Iteration: 1}
	result, _ := AfterResponse(t.Context(), sdk.AfterResponseContext{Context: ctx})
	if result.Message != "" || result.Stop != "" {
		t.Fatal("unconfigured plugin changed behavior")
	}
	for _, value := range []any{"Review", []any{7}, []string{""}} {
		ctx.PluginConfig = map[string]any{"tools": value}
		result, _ := BeforeChat(t.Context(), sdk.BeforeChatContext{Context: ctx})
		if result.Stop == "" {
			t.Fatalf("invalid config accepted: %v", value)
		}
	}
	ctx.PluginConfig = map[string]any{"tools": []string{"Review", "Done", "Review"}}
	blocked, _ := BeforeToolExecution(t.Context(), sdk.BeforeToolContext{Context: ctx, ToolName: "Done"})
	if !blocked.Block || !strings.Contains(blocked.Message, "Review") {
		t.Fatal("Done bypassed required tools")
	}
	ctx.ToolHistory = []sdk.ToolCall{{Name: "Review"}}
	blocked, _ = BeforeToolExecution(t.Context(), sdk.BeforeToolContext{Context: ctx, ToolName: "Done"})
	if blocked.Block {
		t.Fatal("Done prevented itself from satisfying the requirement")
	}
}
