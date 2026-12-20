package assistant

import (
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/agent"
	"github.com/idelchi/aura/internal/calllimit"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/tools/batch"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/tokens"
)

// TestCheckResultBudget applies configured ceilings to all output, including short
// receipts; the execution outcome is represented independently of admitted output.
func TestCheckResultBudget(t *testing.T) {
	t.Parallel()
	estimator, err := tokens.NewEstimator("rough", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	a := &Assistant{
		agent:     &agent.Agent{Model: config.Model{Context: 8192}},
		estimator: estimator,
	}
	a.cfg.Features.ToolExecution.Mode = "percentage"
	a.cfg.Features.ToolExecution.Result.MaxPercentage = 60
	a.tokens.lastInput = 3046
	_, rejected, msg := a.CheckResult(t.Context(), strings.Repeat("x", 2000), nil)
	if !rejected || !strings.Contains(msg, "Remaining budget: 1869 tokens") {
		t.Fatalf("incorrect cap: rejected=%v message=%s", rejected, msg)
	}
	a.tokens.lastInput = 8100
	if _, rejected, _ := a.CheckResult(t.Context(), "notification sent", nil); !rejected {
		t.Error("short output bypassed the configured percentage ceiling")
	}
	_, rejected, msg = a.CheckResult(t.Context(), strings.Repeat("x", 300), nil)
	if !rejected || !strings.Contains(msg, "Remaining budget: 0 tokens (0%)") {
		t.Errorf("overfull budget is not clamped: %s", msg)
	}
	a.cfg.Features.ToolExecution.Mode = "tokens"
	a.cfg.Features.ToolExecution.Result.MaxTokens = 10
	if _, rejected, _ := a.CheckResult(t.Context(), "notification sent", nil); !rejected {
		t.Error("fixed token limit was ignored")
	}
}

// TestRejectedOutputRetainsExecutionStatus exercises the main execution pipeline,
// not just the formatter or the budget calculation.
func TestRejectedOutputRetainsExecutionStatus(t *testing.T) {
	a := selectionAssistant(t)
	a.cfg.Features.ToolExecution.Mode = "tokens"
	a.cfg.Features.ToolExecution.Result.MaxTokens = 1
	a.executeTools(t.Context(), []call.Call{{ID: "receipt", Name: "SelectionProbe", Arguments: map[string]any{}}})
	for _, msg := range a.builder.History() {
		if msg.ToolCallID == "receipt" {
			if !strings.Contains(msg.Content, "executed successfully") || strings.HasPrefix(msg.Content, "Error:") {
				t.Fatal(msg.Content)
			}
			return
		}
	}
	t.Fatal("missing execution receipt")
}

func TestShellTimeoutAccounting(t *testing.T) {
	a := selectionAssistant(t)
	a.toggles.auto = true
	a.cfg.Features.ToolExecution.CallLimits = calllimit.Rules{"Bash": {Max: 1, Count: "success"}}
	args := map[string]any{"command": "echo before; sleep 10", "timeout_ms": 250}
	a.executeTools(t.Context(), []call.Call{{ID: "timeout", Name: "Bash", Arguments: args}})
	history := a.InjectorState().ToolHistory
	if len(history) != 1 || !strings.Contains(history[0].Error, "timed out") ||
		!strings.Contains(history[0].Result, "before") || a.session.stats.Tools.Errors != 1 {
		t.Fatalf("timeout not recorded as an error with partial output: %+v", history)
	}

	b := batch.New()
	b.Run, b.IsParallel = a.ExecuteSubTool, a.IsToolParallel
	out, err := b.Execute(t.Context(), map[string]any{"calls": []batch.SubCall{
		{Name: "Bash", Arguments: args},
		{Name: "Bash", Arguments: map[string]any{"command": "exit 124"}},
	}})
	if err != nil || !strings.Contains(out, "1/2 successful") || !strings.Contains(out, "before") ||
		!strings.Contains(out, "timed out") || !strings.Contains(out, "EXIT CODE: 124") {
		t.Fatalf("batch: %q %v", out, err)
	}
	if got := a.session.callLimits.Snapshot()["Bash"]; got != (calllimit.Usage{Attempts: 3, Successes: 1}) {
		t.Fatalf("Bash usage = %+v", got)
	}
}
