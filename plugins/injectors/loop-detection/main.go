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
	window := 2
	if v, ok := ctx.PluginConfig["window"].(int); ok {
		window = v
	}
	if windows, ok := ctx.PluginConfig["windows"].(map[string]any); ok {
		if v, ok := windows[ref.Name].(int); ok {
			window = v
		}
	}
	if window < 2 {
		window = 2
	}

	if n < window {
		return sdk.Result{}, nil
	}

	// Strict retrieval budgets count successful calls even if the source changed.
	unchanged := true
	successful := ref.Error == ""
	for i := n - 2; i >= n-window; i-- {
		entry := ctx.ToolHistory[i]
		if entry.Name != ref.Name || entry.ArgsJSON != ref.ArgsJSON {
			return sdk.Result{}, nil
		}
		unchanged = unchanged && entry.Result == ref.Result && entry.Error == ref.Error
		successful = successful && entry.Error == ""
	}
	if disable, _ := ctx.PluginConfig["disable_tool"].(bool); disable && successful {
		return sdk.Result{
			Message:      fmt.Sprintf("The tool %q repeated the same executed call %d times and is disabled for this turn. Assess the evidence already returned. Execution with omitted output is not readable evidence. If evidence is insufficient, state that limitation; do not claim missing work was completed.", ref.Name, window),
			Prefix:       "[SYSTEM FEEDBACK]: ",
			DisableTools: []string{ref.Name},
		}, nil
	}

	if !unchanged {
		return sdk.Result{}, nil
	}
	return sdk.Result{
		Message: fmt.Sprintf("The last %d calls to %q repeated the same arguments and result. Check whether the state advanced before repeating the action.", window, ref.Name),
		Prefix:  "[SYSTEM FEEDBACK]: ",
	}, nil
}

// BeforeChat ends repeated attempts to use tools removed from this turn.
// Availability is supplied by Aura; plugin policy does not parse error prose.
func BeforeChat(_ context.Context, ctx sdk.BeforeChatContext) (sdk.Result, error) {
	limit, ok := ctx.PluginConfig["unavailable_limit"].(int)
	if !ok || limit <= 0 || len(ctx.ToolHistory) < limit {
		return sdk.Result{}, nil
	}
	for _, call := range ctx.ToolHistory[len(ctx.ToolHistory)-limit:] {
		if call.Error == "" {
			return sdk.Result{}, nil
		}
		for _, name := range ctx.AvailableTools {
			if name == call.Name {
				return sdk.Result{}, nil
			}
		}
	}
	return sdk.Result{Stop: "repeated requests for unavailable tools"}, nil
}
