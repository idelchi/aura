package tool_cycles

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/idelchi/aura/sdk"
)

func TestCycles(t *testing.T) {
	for _, period := range [][]string{{"Move", "Observe"}, {"Do", "Check", "Wait"}, {"Read", "Edit", "Read", "Test"}} {
		t.Run(strings.Join(period, "-"), func(t *testing.T) {
			ctx := sdk.Context{PluginConfig: map[string]any{"cycles": 3, "max_period": 4}}
			for i := 1; i <= 9*len(period); i++ {
				ctx.ToolHistory = append(ctx.ToolHistory, sdk.ToolCall{
					Name: period[(i-1)%len(period)], ArgsJSON: fmt.Sprint((i - 1) / len(period) % 2), Result: fmt.Sprint(i),
				})
				warning, _ := AfterToolExecution(t.Context(), sdk.AfterToolContext{Context: ctx})
				switch i {
				case 3 * len(period):
					if !strings.Contains(warning.Message, "Check what changed") {
						t.Fatal(warning.Message)
					}
				case 6 * len(period):
					if !strings.Contains(warning.Message, "different method") {
						t.Fatal(warning.Message)
					}
				default:
					if warning.Message != "" {
						t.Fatalf("unexpected warning at %d: %s", i, warning.Message)
					}
				}
				next, _ := BeforeChat(t.Context(), sdk.BeforeChatContext{Context: ctx, Backup: "Peer"})
				if (next.Request != nil && next.Request.Exhausted != "") != (i == 9*len(period)) {
					t.Fatalf("handoff at %d: %+v", i, next)
				}
			}
			last, _ := BeforeChat(t.Context(), sdk.BeforeChatContext{Context: ctx})
			if last.Request != nil || last.Stop != "" || !slices.Equal(last.DisableTools, period) {
				t.Fatalf("without backup: %+v", last)
			}
		})
	}
}

func TestUnrelatedCalls(t *testing.T) {
	for _, tc := range []string{"disabled", "one tool", "failed", "other work", "long period", "new inputs"} {
		t.Run(tc, func(t *testing.T) {
			ctx := sdk.Context{PluginConfig: map[string]any{"cycles": 3, "max_period": 4}}
			for i := 0; i < 18; i++ {
				call := sdk.ToolCall{Name: []string{"Read", "Test"}[i%2]}
				switch tc {
				case "disabled":
					ctx.PluginConfig["cycles"] = 0
				case "one tool":
					call.Name = "Read"
				case "failed":
					if i == 15 {
						call.Error = "busy"
					}
				case "other work":
					if i == 15 {
						call.Name = "Edit"
					}
				case "long period":
					call.Name = fmt.Sprint(i % 5)
				case "new inputs":
					if i%2 == 0 {
						call.ArgsJSON = fmt.Sprint(i)
					}
				}
				ctx.ToolHistory = append(ctx.ToolHistory, call)
			}
			next, _ := BeforeChat(t.Context(), sdk.BeforeChatContext{Context: ctx, Backup: "Peer"})
			if next.Request != nil || next.Message != "" || len(next.DisableTools) > 0 {
				t.Fatalf("unexpected intervention: %+v", next)
			}
		})
	}
}
