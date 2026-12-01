package required_tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/idelchi/aura/sdk"
)

// BeforeChat rejects an unbounded contract and stops when no tool iterations remain.
func BeforeChat(_ context.Context, ctx sdk.BeforeChatContext) (sdk.Result, error) {
	missing, err := missingTools(ctx.Context)
	if err != nil {
		return sdk.Result{Stop: err.Error()}, nil
	}
	if len(missing) == 0 {
		return sdk.Result{}, nil
	}
	if ctx.MaxSteps <= 0 {
		return sdk.Result{Stop: "required-tools needs a finite tools.max_steps budget"}, nil
	}
	if ctx.Iteration > ctx.MaxSteps {
		return sdk.Result{Stop: "required tool calls did not succeed: " + strings.Join(missing, ", ")}, nil
	}
	return sdk.Result{}, nil
}

// AfterResponse nudges a premature final answer; pending calls are not receipts.
func AfterResponse(_ context.Context, ctx sdk.AfterResponseContext) (sdk.Result, error) {
	if ctx.HasToolCalls {
		return sdk.Result{}, nil
	}
	missing, err := missingTools(ctx.Context)
	if err != nil {
		return sdk.Result{Stop: err.Error()}, nil
	}
	if len(missing) == 0 {
		return sdk.Result{}, nil
	}
	if ctx.MaxSteps <= 0 || ctx.Iteration >= ctx.MaxSteps {
		return sdk.Result{Stop: "required tool calls did not succeed: " + strings.Join(missing, ", ")}, nil
	}
	return sdk.Result{Message: reminder(missing)}, nil
}

// Done can end a turn immediately, without another AfterResponse hook.
func BeforeToolExecution(_ context.Context, ctx sdk.BeforeToolContext) (sdk.BeforeToolResult, error) {
	if ctx.ToolName != "Done" {
		return sdk.BeforeToolResult{}, nil
	}
	missing, err := missingTools(ctx.Context)
	if err != nil {
		return sdk.BeforeToolResult{Block: true, Result: sdk.Result{Message: err.Error()}}, nil
	}
	others := []string{}
	for _, name := range missing {
		if name != "Done" {
			others = append(others, name)
		}
	}
	if len(others) == 0 {
		return sdk.BeforeToolResult{}, nil
	}
	return sdk.BeforeToolResult{Block: true, Result: sdk.Result{Message: reminder(others)}}, nil
}

func reminder(names []string) string {
	return "Before finishing this turn, complete these required tool calls successfully: " +
		strings.Join(names, ", ") + ". Use the task's instructions and evidence for their arguments. " +
		"A statement that you called them is not a tool result. Do not repeat calls that already succeeded."
}

func missingTools(ctx sdk.Context) ([]string, error) {
	names := []string{}
	switch value := ctx.PluginConfig["tools"].(type) {
	case nil:
	case []string:
		names = value
	case []any:
		for _, item := range value {
			name, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("required-tools.tools must be a list of tool names")
			}
			names = append(names, name)
		}
	default:
		return nil, fmt.Errorf("required-tools.tools must be a list of tool names")
	}
	missing := []string{}
	seen := map[string]bool{}
	for _, call := range ctx.ToolHistory {
		if call.Error == "" {
			seen[call.Name] = true
		}
	}
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("required-tools.tools contains an empty tool name")
		}
		if !seen[name] {
			missing = append(missing, name)
			seen[name] = true
		}
	}
	return missing, nil
}
