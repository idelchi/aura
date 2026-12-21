package assistant

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MakeNowJust/heredoc/v2"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/config/override"
	"github.com/idelchi/aura/internal/session"
	"github.com/idelchi/aura/pkg/llm/generation"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/thinking"
)

// Deliberately disjoint catalogs catch resolving the fixed provider before
// switching to the parent, as well as mixing settings from the two models.
func TestDelegation(t *testing.T) {
	a := selectionAssistant(t)
	for provider, model := range map[string]string{"router": "auto/worker", "local": "small"} {
		path := filepath.Join(t.TempDir(), "script.json")
		data := `{"models":[{"name":"` + model + `"}],"steps":[{"content":"found"},{"content":"first"}]}`
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		a.cfg.Providers[provider] = config.Provider{Type: "script", Script: path, Timeout: "1s"}
	}
	home := a.configOpts.WriteHome
	for _, name := range []string{"Explore", "Specialist"} {
		path := filepath.Join(home, "config", "agents", name+".md")
		data := heredoc.Doc(`
			---
			name: ROLE
			model:
			  provider: local
			  name: small
			  context: 4096
			  think: low
			  generation:
			    top_k: 20
			    seed: 42
			features:
			  subagent:
			    max_steps: 2
			mode: Ask
			system: Test
			subagent: true
			tools:
			  enabled: [Read, Rg, Write, Ask, Task, Batch, Done]
			  policy:
			    deny: [Read:private]
			---
			Inspect as {{ .Agent }} using {{ .Provider.Name }}/{{ .Model.Name }}.
		`)
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(data, "ROLE", name)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _, err := config.New(a.configOpts, config.PartAgents)
	if err != nil {
		t.Fatal(err)
	}
	a.cfg.Agents = cfg.Agents
	a.globalFeatures.ToolExecution.Deferred = []string{"Rg"}
	a.tools.loaded = map[string]bool{"Rg": true}
	a.agent.Model = config.Model{
		Provider: "router", Name: "auto/worker", Context: 65536,
		Think: thinking.NewValue("high"), Generation: &generation.Generation{TopK: new(64)},
	}
	a.cfg.Features.Subagent = config.Subagent{DefaultAgent: "Explore", MaxSteps: -1}
	for _, tc := range []struct {
		policy, requested, role string
		parent                  bool
	}{
		{"", "", "Explore", false},
		{"parent", "explore", "Explore", true},
		{"parent", "", "Explore", true},
		{"parent", "Specialist", "Specialist", false},
		{"fixed", "Explore", "Explore", false},
	} {
		t.Run(tc.policy+"/"+tc.requested, func(t *testing.T) {
			a.cfg.Features.Subagent.Model = tc.policy
			runner, err := a.subagentRunner(t.Context(), tc.requested, &session.Delegation{})
			if err != nil {
				t.Fatal(err)
			}
			want := a.cfg.Agents.Get(tc.role).Metadata.Model
			if tc.parent {
				want = a.agent.Model
			}
			var req request.Request
			runner.Provider = toolFilterProvider{respond: func(out request.Request) message.Message {
				req = out
				return message.Message{Content: "ok"}
			}}
			result, err := runner.Run(t.Context(), "inspect")
			if err != nil || result.Agent != tc.role || result.Incomplete {
				t.Fatalf("result: %+v (%v)", result, err)
			}
			if len(req.Tools) != 3 || req.Tools[0].Name != "Read" || req.Tools[1].Name != "LoadTools" || req.Tools[2].Name != "CallTool" {
				t.Fatalf("wrong tools sent: %v", req.Tools)
			}
			if req.Model.Name != want.Name || req.ContextLength != want.Context || req.Think == nil ||
				req.Think.String() != want.Think.String() ||
				req.Generation == nil || *req.Generation.TopK != *want.Generation.TopK || (req.Generation.Seed == nil) != tc.parent {
				t.Fatalf("incorrect model settings: %+v", req)
			}
			if !strings.Contains(runner.Prompt, "Inspect as "+tc.role+" using "+want.Provider+"/"+want.Name) ||
				!strings.Contains(runner.Prompt, "Active Mode: Ask") {
				t.Fatalf("wrong prompt: %s", runner.Prompt)
			}
			if !slices.Equal(runner.Tools.Names(), []string{"Read", "LoadTools", "CallTool"}) || !slices.Equal(runner.Deferred.Names(), []string{"Rg"}) ||
				runner.MaxSteps != -1 {
				t.Fatalf("unexpected tools %v, deferred %v, steps %d", runner.Tools.Names(), runner.Deferred.Names(), runner.MaxSteps)
			}
			if runner.Policies[1].Evaluate("Read", map[string]any{"file_path": "private"}) != config.PolicyDeny {
				t.Fatal("lost child tool policy")
			}
		})
	}
	if _, err := a.subagentRunner(t.Context(), "Disabled", &session.Delegation{}); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("unlisted agent: %v", err)
	}
	if _, err := a.subagentRunner(t.Context(), "Missing", &session.Delegation{}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown agent: %v", err)
	}
	a.cfg.Features.Subagent.Model = "parent"
	result, err := a.RunSubagent(t.Context(), "", "inspect", "")
	if err != nil || result.Text != "found" {
		t.Fatalf("result: %+v (%v)", result, err)
	}
	if a.cfg.Agents.Get("Explore").Metadata.Model.Name != "small" || !a.tools.loaded["Rg"] {
		t.Fatal("delegation mutated shared state")
	}
	if len(a.SessionMeta().Delegations) != 0 {
		t.Fatal("unnamed call created a child session")
	}
	// Use the role's own provider across parent reloads.
	a.cfg.Features.Subagent.Model = "fixed"
	a.globalFeatures.Subagent = a.cfg.Features.Subagent
	if _, err := a.RunSubagent(t.Context(), "Explore", "look", "notes"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunSubagent(t.Context(), "Specialist", "read", "notes"); err == nil {
		t.Fatal("changed child role")
	}
	data, err := json.Marshal(a.SessionMeta())
	if err != nil {
		t.Fatal(err)
	}
	var meta session.Meta
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	if err := a.NewSession(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(a.SessionMeta().Delegations) != 0 {
		t.Fatal("child leaked into new parent")
	}
	if err := a.ResumeSession(t.Context(), &session.Session{Meta: meta}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunSubagent(t.Context(), "", "again", "notes"); err != nil {
		t.Fatal(err)
	}
	history := a.SessionMeta().Delegations["notes"].Messages
	if len(history) != 4 || history[1].Content != "found" || history[3].Content != "first" {
		t.Fatalf("child history not restored: %v", history)
	}
}

func TestDelegationOverrides(t *testing.T) {
	a := selectionAssistant(t)
	a.globalFeatures.Subagent.Model = "parent"
	for _, raw := range []string{"features.subagent.model=fixed", "features.subagent.model=typo", "features.subagent.max_steps=0", "features.subagent.max_steps=-2"} {
		nodes, err := override.Cache(&config.OverrideTarget{}, []string{raw})
		if err != nil {
			t.Fatal(err)
		}
		a.overrideNodes = nodes
		err = a.RebuildState()
		if strings.HasSuffix(raw, "=fixed") {
			if err != nil || a.cfg.Features.Subagent.Model != "fixed" {
				t.Fatalf("%s: %v", raw, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "subagent.") {
			t.Fatalf("%s: %v", raw, err)
		}
	}
}

func TestDelegationReload(t *testing.T) {
	a := selectionAssistant(t)
	path := filepath.Join(a.configOpts.WriteHome, "config", "agents", "delegate.md")
	for _, name := range []string{"Explorer", "Inspector"} {
		data := heredoc.Doc(`
			---
			name: ROLE
			model:
			  provider: ollama
			  name: small
			mode: Ask
			system: Test
			subagent: true
			---
		`)
		data = strings.ReplaceAll(data, "ROLE", name)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := a.Reload(t.Context()); err != nil {
			t.Fatal(err)
		}
		task, err := a.rt.AllTools.Get("Task")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(task.Description(), name) || strings.Count(task.Description(), "\n- ") != 1 {
			t.Fatalf("stale Task description: %s", task.Description())
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := a.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a.rt.AllTools.Has("Task") {
		t.Fatal("Task still available after removing the only role")
	}
}

func TestParallelDelegations(t *testing.T) {
	var children delegations
	for _, name := range []string{"first", "other"} {
		if _, err := children.checkout(name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := children.checkout("first"); err == nil {
		t.Fatal("concurrent writer admitted")
	}
	if _, err := children.checkout("../work"); err == nil {
		t.Fatal("invalid child name admitted")
	}
	children.release("first", session.Delegation{Agent: "Explore"})
	if child, err := children.checkout("first"); err != nil || child.Agent != "Explore" {
		t.Fatalf("released child: %+v %v", child, err)
	}
}
