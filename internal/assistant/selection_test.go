package assistant

import (
	"testing"

	"github.com/idelchi/aura/internal/agent"
	"github.com/idelchi/aura/internal/session"
)

// TestResumeInvocationSelection retains initial overrides without tying precedence to a reason label.
func TestResumeInvocationSelection(t *testing.T) {
	a := selectionAssistant(t)
	name, model, provider := "Test", "requested-model", "ollama"
	a.invocationOverrides = agent.Overrides{Agent: &name, Model: &model, Provider: &provider}
	if err := a.ResumeInitialSession(t.Context(), &session.Session{Meta: session.Meta{Agent: "Disabled", Model: "stored-model", Provider: provider}}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if got := a.Resolved(); got.Agent != name || got.Model != model || got.Provider != provider {
		t.Fatalf("initial selection lost during resume: %+v", got)
	}
	if err := a.ResumeSession(t.Context(), &session.Session{Meta: session.Meta{Agent: "Disabled"}}); err != nil {
		t.Fatal(err)
	}
	if got := a.Resolved(); got.Agent != "Disabled" || got.Model != "gpt-oss:20b" {
		t.Fatalf("explicit switch inherited the launch agent: %+v", got)
	}
	// Even a caller's diagnostic label "task" cannot change switch semantics.
	if err := a.SwitchAgent("Disabled", "task"); err != nil {
		t.Fatal(err)
	}
	if a.Resolved().Model != "gpt-oss:20b" {
		t.Fatal("later switch retained the invocation model")
	}
}

// TestTemplateSelectionBeforeInference exposes configured metadata without loading a model.
func TestTemplateSelectionBeforeInference(t *testing.T) {
	a := selectionAssistant(t)
	name, model, provider := "Test", "requested-model", "ollama"
	url := a.cfg.Providers.Get(provider).URL
	if err := a.switchAgent(name, "test", agent.Overrides{Model: &model, Provider: &provider}); err != nil {
		t.Fatal(err)
	}
	data := a.TemplateData()
	if a.resolved.model != nil || data.Model.Name != model || data.Provider.Name != provider || data.Provider.URL != url {
		t.Fatalf("wrong pre-inference context: model=%+v provider=%+v", data.Model, data.Provider)
	}
	a.tokens = tokenState{lastAPIInput: 4000, lastInput: 4000, overhead: 80}
	a.session.usage.Input = 4000
	if err := a.SwitchAgent("Disabled", "user"); err != nil {
		t.Fatal(err)
	}
	if a.tokens != (tokenState{}) || a.session.usage.Input != 4000 {
		t.Fatal("model switch must clear the request estimate and retain session usage")
	}
	if a.TemplateData().Model.Name != "gpt-oss:20b" {
		t.Fatal("template context did not follow agent selection")
	}
}
