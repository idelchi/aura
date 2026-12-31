package loop_detection

import (
	"context"
	"fmt"

	"github.com/idelchi/aura/sdk"
)

// AfterToolExecution warns about repeated calls and can disable a looping tool
// after identical successful executions. Failed calls remain retryable.
func AfterToolExecution(_ context.Context, ctx sdk.AfterToolContext) (sdk.Result, error) {
	n := len(ctx.ToolHistory)
	if n < 2 {
		return sdk.Result{}, nil
	}
	ref := ctx.ToolHistory[n-1]
	limit := threshold(ctx.Context, ref.Name, "success_limit")
	if ref.Error == "" && repeated(ctx.ToolHistory, limit) {
		if repeated(ctx.ToolHistory, limit+1) {
			return sdk.Result{}, nil
		}
		return sdk.Result{
			Role:         sdk.RoleUser,
			DisableTools: []string{ref.Name},
			Message: fmt.Sprintf("%s returned the same result for %d identical calls. It is disabled for this turn. "+
				"Use the result you have, try another tool or report what remains unverified.", ref.Name, limit),
		}, nil
	}

	window := threshold(ctx.Context, ref.Name, "window")
	if window < 2 {
		window = 2
	}

	if n < window {
		return sdk.Result{}, nil
	}

	// Strict retrieval budgets count successful calls even if the source changed.
	if disable, _ := ctx.PluginConfig["disable_tool"].(bool); disable && ref.Error == "" {
		for _, call := range ctx.ToolHistory[n-window : n-1] {
			if call.Name != ref.Name || call.ArgsJSON != ref.ArgsJSON || call.Error != "" {
				return sdk.Result{}, nil
			}
		}
		return sdk.Result{
			Message:      fmt.Sprintf("The tool %q repeated the same executed call %d times and is disabled for this turn. Assess the evidence already returned. Execution with omitted output is not readable evidence. If evidence is insufficient, state that limitation; do not claim missing work was completed.", ref.Name, window),
			Prefix:       "[SYSTEM FEEDBACK]: ",
			DisableTools: []string{ref.Name},
		}, nil
	}

	// With escalation enabled, don't reinforce the loop by echoing the same warning on every retry.
	if !repeated(ctx.ToolHistory, window) || (ref.Error == "" && limit >= 2 && repeated(ctx.ToolHistory, window+1)) {
		return sdk.Result{}, nil
	}
	return sdk.Result{
		Message: fmt.Sprintf("The last %d calls to %q repeated the same arguments and result. Check whether the state advanced before repeating the action.", window, ref.Name),
		Prefix:  "[SYSTEM FEEDBACK]: ",
	}, nil
}

// BeforeChat offers a backup the pending reply after restricting the looping tool.
func BeforeChat(_ context.Context, ctx sdk.BeforeChatContext) (sdk.Result, error) {
	if unavailable(ctx) {
		return sdk.Result{Stop: "repeated requests for unavailable tools"}, nil
	}

	if len(ctx.ToolHistory) == 0 {
		return sdk.Result{}, nil
	}
	last := ctx.ToolHistory[len(ctx.ToolHistory)-1]
	limit, _ := ctx.PluginConfig["failure_limit"].(int)
	reason := "%s failed identically %d times"
	if last.Error == "" {
		if ctx.Backup == "" {
			return sdk.Result{}, nil
		}
		limit = threshold(ctx.Context, last.Name, "success_limit")
		reason = "%s returned identical results %d times"
	}
	if !repeated(ctx.ToolHistory, limit) {
		return sdk.Result{}, nil
	}
	return sdk.Result{Request: &sdk.RequestModification{
		Exhausted: fmt.Sprintf(reason, last.Name, limit),
	}}, nil
}

func threshold(ctx sdk.Context, name, key string) int {
	overrides, _ := ctx.PluginConfig[key+"s"].(map[string]any)
	if limit, ok := overrides[name].(int); ok {
		return limit
	}
	limit, _ := ctx.PluginConfig[key].(int)
	return limit
}

func repeated(history []sdk.ToolCall, limit int) bool {
	if limit < 2 || len(history) < limit {
		return false
	}
	last := history[len(history)-1]
	for _, call := range history[len(history)-limit : len(history)-1] {
		if call.Name != last.Name || call.ArgsJSON != last.ArgsJSON || call.Error != last.Error || call.Result != last.Result {
			return false
		}
	}
	return true
}

func unavailable(ctx sdk.BeforeChatContext) bool {
	limit, ok := ctx.PluginConfig["unavailable_limit"].(int)
	if !ok || limit <= 0 || len(ctx.ToolHistory) < limit {
		return false
	}
	for _, call := range ctx.ToolHistory[len(ctx.ToolHistory)-limit:] {
		if call.Error == "" {
			return false
		}
		for _, name := range ctx.AvailableTools {
			if name == call.Name {
				return false
			}
		}
	}
	return true
}
