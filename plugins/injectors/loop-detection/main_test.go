package loop_detection

import (
	"testing"

	"github.com/idelchi/aura/sdk"
)

func TestUnavailableAttempts(t *testing.T) {
	ctx := sdk.BeforeChatContext{}
	ctx.PluginConfig = map[string]any{"unavailable_limit": 2}
	ctx.ToolHistory = []sdk.ToolCall{{Name: "Send", Error: "blocked"}, {Name: "Send", Error: "blocked"}}
	result, _ := BeforeChat(t.Context(), ctx)
	if result.Stop == "" {
		t.Fatal("blocked loop did not stop")
	}
	ctx.AvailableTools = []string{"Send"}
	result, _ = BeforeChat(t.Context(), ctx)
	if result.Stop != "" {
		t.Fatal("ordinary retryable failures stopped")
	}
}

// TestLoopDisabling preserves changed-argument retries and ordinary failures.
func TestLoopDisabling(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		enabled, different, failed bool
		want                       bool
	}{
		{name: "advisory"},
		{name: "repeated success", enabled: true, want: true},
		{name: "smaller tail", enabled: true, different: true},
		{name: "failed execution", enabled: true, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := sdk.AfterToolContext{}
			ctx.PluginConfig = map[string]any{"window": 2, "disable_tool": tc.enabled}
			ctx.ToolHistory = []sdk.ToolCall{{Name: "logs", ArgsJSON: `{"tail":50}`}, {Name: "logs", ArgsJSON: `{"tail":50}`}}
			if tc.different {
				ctx.ToolHistory[1].ArgsJSON = `{"tail":25}`
			}
			if tc.failed {
				ctx.ToolHistory[1].Error = "unavailable"
			}
			got, err := AfterToolExecution(t.Context(), ctx)
			if err != nil || (len(got.DisableTools) > 0) != tc.want {
				t.Fatalf("result=%+v err=%v", got, err)
			}
		})
	}
}

func TestProgress(t *testing.T) {
	for _, tc := range []struct {
		name         string
		first, last  sdk.ToolCall
		strict, warn bool
	}{
		{"progress", sdk.ToolCall{Result: "step 1"}, sdk.ToolCall{Result: "step 2"}, false, false},
		{"recovered", sdk.ToolCall{Error: "busy"}, sdk.ToolCall{Result: "ready"}, false, false},
		{"unchanged", sdk.ToolCall{Result: "busy"}, sdk.ToolCall{Result: "busy"}, false, true},
		{"strict retrieval", sdk.ToolCall{Result: "line 1"}, sdk.ToolCall{Result: "line 2"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := sdk.AfterToolContext{}
			ctx.ToolHistory = []sdk.ToolCall{tc.first, tc.last}
			ctx.PluginConfig = map[string]any{"disable_tool": tc.strict}
			result, err := AfterToolExecution(t.Context(), ctx)
			if err != nil || (result.Message != "") != tc.warn || (len(result.DisableTools) > 0) != tc.strict {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestToolWindow(t *testing.T) {
	ctx := sdk.AfterToolContext{}
	ctx.PluginConfig = map[string]any{"windows": map[string]any{"advance": 4}}
	for i := 1; i <= 4; i++ {
		ctx.ToolHistory = append(ctx.ToolHistory, sdk.ToolCall{Name: "advance", Result: "ok"})
		result, err := AfterToolExecution(t.Context(), ctx)
		if err != nil || (result.Message != "") != (i == 4) {
			t.Fatalf("call %d: %+v err=%v", i, result, err)
		}
	}
}

func TestFailedAttempts(t *testing.T) {
	bad := sdk.ToolCall{Name: "Read", ArgsJSON: "{}", Error: "missing path"}
	ctx := sdk.BeforeChatContext{}
	ctx.PluginConfig = map[string]any{"failure_limit": 3}
	for _, tc := range []struct {
		name      string
		middle    sdk.ToolCall
		exhausted bool
	}{
		{"identical", bad, true},
		{"different input", sdk.ToolCall{Name: "Read", ArgsJSON: `{"limit":1}`, Error: bad.Error}, false},
		{"different result", sdk.ToolCall{Name: "Read", ArgsJSON: "{}", Error: bad.Error, Result: "partial"}, false},
		{"success", sdk.ToolCall{Name: "Read", ArgsJSON: "{}"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx.ToolHistory = []sdk.ToolCall{bad, tc.middle, bad}
			got, err := BeforeChat(t.Context(), ctx)
			if err != nil || got.Stop != "" || (got.Request != nil && got.Request.Exhausted != "") != tc.exhausted {
				t.Fatalf("result=%+v err=%v", got, err)
			}
		})
	}
	ctx.ToolHistory = []sdk.ToolCall{bad, bad, bad}
	ctx.PluginConfig["failure_limit"] = 0
	if got, _ := BeforeChat(t.Context(), ctx); got.Request != nil {
		t.Fatal("disabled limit fired")
	}
}
