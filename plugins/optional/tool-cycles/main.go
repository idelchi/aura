// Package tool_cycles detects recurring sequences of two or more tools.
package tool_cycles

import (
	"context"
	"fmt"
	"strings"

	"github.com/idelchi/aura/sdk"
)

// AfterToolExecution sees every call, including calls in a batch. Warn once
// at each boundary, even if the model starts its next reply with a retry.
func AfterToolExecution(_ context.Context, ctx sdk.AfterToolContext) (sdk.Result, error) {
	names, count, cycles := streak(ctx.Context)
	if len(names) == 0 || count%len(names) != 0 {
		return sdk.Result{}, nil
	}

	var advice string
	switch count / len(names) {
	case cycles:
		advice = "Check what changed since the previous attempt. If nothing changed, try another method."
	case 2 * cycles:
		if varied(ctx.ToolHistory, len(names), count) {
			return sdk.Result{}, nil
		}
		advice = "Stop repeating this sequence. Use a different method to check the remaining question, or report what you could not verify."
	default:
		return sdk.Result{}, nil
	}
	return sdk.Result{
		Role:    sdk.RoleUser,
		Message: fmt.Sprintf("You repeated %s %d times. %s", strings.Join(names, " → "), count/len(names), advice),
	}, nil
}

// BeforeChat lets an available backup take over. Otherwise the agent can
// still finish the turn using other tools and the evidence already gathered.
func BeforeChat(_ context.Context, ctx sdk.BeforeChatContext) (sdk.Result, error) {
	names, count, cycles := streak(ctx.Context)
	if len(names) == 0 || count/len(names) < 3*cycles || varied(ctx.ToolHistory, len(names), count) {
		return sdk.Result{}, nil
	}
	reason := fmt.Sprintf("repeated %s %d times", strings.Join(names, " → "), count/len(names))
	if ctx.Backup != "" {
		return sdk.Result{Request: &sdk.RequestModification{Exhausted: reason}}, nil
	}
	return sdk.Result{
		Role:         sdk.RoleUser,
		DisableTools: names,
		Message: "You " + reason + ". Those tools are unavailable for the rest of this turn. " +
			"Use other evidence or report what remains unverified.",
	}, nil
}

// streak finds the shortest repeating suffix of successful tool names.
// Count individual calls so a shifted cycle does not issue a second warning.
func streak(ctx sdk.Context) ([]string, int, int) {
	cycles, _ := ctx.PluginConfig["cycles"].(int)
	limit, _ := ctx.PluginConfig["max_period"].(int)
	h := ctx.ToolHistory
	n := len(h)
	if cycles < 2 || limit < 2 || cycles > n/2 {
		return nil, 0, 0
	}
	for p := 2; p <= limit && p <= n/cycles; p++ {
		count := 0
		distinct := false
		for count < n && count/p < 3*cycles {
			i := n - 1 - count
			if h[i].Error != "" || (count >= p && h[i].Name != h[i+p].Name) {
				break
			}
			distinct = distinct || h[i].Name != h[n-1].Name
			count++
		}
		if !distinct || count/p < cycles {
			continue
		}
		names := make([]string, p)
		for i := range names {
			names[i] = h[n-p+i].Name
		}
		return names, count, cycles
	}
	return nil, 0, 0
}

// A repeated workflow can still be visiting new files or testing new inputs.
// Escalate only if at least half the calls at every position reuse arguments.
func varied(history []sdk.ToolCall, period, count int) bool {
	for offset := 0; offset < period; offset++ {
		seen := map[string]bool{}
		for i := len(history) - count + offset; i < len(history); i += period {
			seen[history[i].ArgsJSON] = true
			if len(seen) > count/period/2 {
				return true
			}
		}
	}
	return false
}
