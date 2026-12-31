package loop_detection

import (
	"slices"
	"testing"

	"github.com/idelchi/aura/sdk"
)

func TestIdenticalSuccesses(t *testing.T) {
	call := sdk.ToolCall{Name: "Glob", ArgsJSON: `{"pattern":"tests/rules.gd"}`, Result: "tests/rules.gd"}
	for _, tc := range []struct {
		name   string
		limit  int
		backup string
	}{
		{"advisory", 0, "Backup"},
		{"same agent", 4, ""},
		{"handoff", 4, "Backup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := sdk.BeforeChatContext{Backup: tc.backup}
			ctx.PluginConfig = map[string]any{"success_limit": tc.limit}
			for i := 1; i <= 5; i++ {
				ctx.ToolHistory = append(ctx.ToolHistory, call)
				after, err := AfterToolExecution(t.Context(), sdk.AfterToolContext{Context: ctx.Context})
				wantMessage := i == 2 || i == tc.limit || (tc.limit == 0 && i > 2)
				if err != nil || (after.Message != "") != wantMessage {
					t.Fatalf("call %d: %+v err=%v", i, after, err)
				}
				if i == tc.limit {
					if !slices.Equal(after.DisableTools, []string{"Glob"}) || after.Role != sdk.RoleUser {
						t.Fatalf("restriction: %+v", after)
					}
				} else if len(after.DisableTools) > 0 {
					t.Fatalf("unexpected restriction: %+v", after)
				}
				before, err := BeforeChat(t.Context(), ctx)
				want := tc.limit > 0 && i >= tc.limit && tc.backup != ""
				if err != nil || before.Stop != "" || (before.Request != nil && before.Request.Exhausted != "") != want {
					t.Fatalf("call %d: %+v err=%v", i, before, err)
				}
			}
		})
	}
}

func TestSuccessLimitIndependentOfWarning(t *testing.T) {
	ctx := sdk.BeforeChatContext{Backup: "Backup"}
	ctx.PluginConfig = map[string]any{
		"window": 6, "success_limit": 2,
		"success_limits": map[string]any{"Read": 3, "Wait": 0},
	}
	call := sdk.ToolCall{Name: "Read", ArgsJSON: "{}", Result: "ok"}
	for _, tc := range []struct {
		middle sdk.ToolCall
		want   bool
	}{
		{sdk.ToolCall{Name: "Ls", ArgsJSON: "{}", Result: "ok"}, false},
		{sdk.ToolCall{Name: "Read", ArgsJSON: `{"path":"a"}`, Result: "ok"}, false},
		{sdk.ToolCall{Name: "Read", ArgsJSON: "{}", Result: "new"}, false},
		{sdk.ToolCall{Name: "Read", ArgsJSON: "{}", Result: "ok", Error: "busy"}, false},
		{call, true},
	} {
		ctx.ToolHistory = []sdk.ToolCall{call, tc.middle, call}
		after, _ := AfterToolExecution(t.Context(), sdk.AfterToolContext{Context: ctx.Context})
		before, _ := BeforeChat(t.Context(), ctx)
		if (len(after.DisableTools) > 0) != tc.want || (before.Request != nil) != tc.want {
			t.Fatalf("middle=%+v after=%+v before=%+v", tc.middle, after, before)
		}
	}
	wait := sdk.ToolCall{Name: "Wait", Result: "busy"}
	ctx.ToolHistory = []sdk.ToolCall{wait, wait, wait}
	if got, _ := BeforeChat(t.Context(), ctx); got.Request != nil {
		t.Fatal("per-tool opt-out ignored")
	}
}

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
