package assistant

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/calllimit"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/session"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/tool/call"
)

func TestDeferredToolPrefix(t *testing.T) {
	a := pluginAssistant(t, "../plugins/testdata/selection", map[string]string{
		"config/modes/edit.md": "---\nname: Edit\ntools:\n  enabled: ['*']\n---\n{{ .Tools.Eager }} {{ .Tools.Deferred }}",
	})
	features := config.Features{ToolExecution: config.ToolExecution{
		Deferred:   []string{"SelectionProbe", "Bash"},
		Bindings:   map[string]map[string]any{"Bash": {"command": "printf bound"}},
		CallLimits: calllimit.Rules{"SelectionProbe": {Max: 1, Count: "success"}},
	}}
	if err := a.MergeFeatures(features); err != nil {
		t.Fatal(err)
	}
	a.resolved.model = &model.Model{Name: "test"}
	var prefix, schemas string
	var n int
	a.agent.Provider = toolFilterProvider{Provider: a.agent.Provider, respond: func(req request.Request) message.Message {
		n++
		var last message.Message
		for _, m := range slices.Backward(req.Messages) {
			if m.ToolCallID != "" {
				last = m
				break
			}
		}
		if n == 1 {
			prefix, schemas = req.Messages[0].Content, req.Tools.Render()
			if !strings.Contains(prefix, "SelectionProbe") || !strings.Contains(prefix, "CallTool") || strings.Contains(schemas, "tool: SelectionProbe\n") {
				t.Fatal("wrong discovery surface")
			}
		} else if req.Messages[0].Content != prefix || schemas != req.Tools.Render() {
			t.Fatalf("prefix changed on turn %d", n)
		}
		var c call.Call
		switch n {
		case 1:
			c = call.Call{ID: "probe-schema", Name: "LoadTools", Arguments: call.Arguments{"tools": []any{"Selection*"}}}
		case 2:
			if !strings.Contains(last.Content, "SelectionProbe") || !strings.Contains(last.Content, "properties") {
				t.Fatal(last.Content)
			}
			c = call.Call{ID: "probe", Name: "CallTool", Arguments: call.Arguments{"name": "SelectionProbe", "arguments": map[string]any{}}}
		case 3:
			if last.ToolName != "CallTool" || last.ToolCallID != "probe" || !strings.Contains(last.Content, "selection tool ran") {
				t.Fatal(last)
			}
			c = call.Call{ID: "bash-schema", Name: "LoadTools", Arguments: call.Arguments{"tools": []any{"Bash"}}}
		case 4:
			if !strings.Contains(last.Content, "Bash") || strings.Contains(last.Content, "printf bound") {
				t.Fatal(last.Content)
			}
			c = call.Call{ID: "bash", Name: "CallTool", Arguments: call.Arguments{"name": "Bash", "arguments": map[string]any{"command": "printf wrong"}}}
		case 5:
			if !strings.Contains(last.Content, "bound") || strings.Contains(last.Content, "wrong") {
				t.Fatal(last.Content)
			}
			return message.Message{Content: "done"}
		default:
			t.Fatal("unexpected request")
		}
		return message.Message{Calls: []call.Call{c}}
	}}
	if err := a.ProcessInput(t.Context(), "inspect"); err != nil {
		t.Fatal(err)
	}
	if tools := a.LastResponse().Tools; len(tools) != 3 || tools["LoadTools"] != 2 || tools["SelectionProbe"] != 1 || tools["Bash"] != 1 {
		t.Fatalf("expected counts by resolved tool name, got %v", tools)
	}
	if n != 5 || a.session.callLimits.Snapshot()["SelectionProbe"].Attempts != 1 || !slices.Equal(a.LoadedTools(), []string{"Bash", "SelectionProbe"}) {
		t.Fatalf("requests %d, usage %v, loaded %v", n, a.session.callLimits.Snapshot(), a.LoadedTools())
	}
	if _, err := a.ExecuteSubTool(t.Context(), "SelectionProbe", nil); err == nil || !strings.Contains(err.Error(), "not executed") {
		t.Fatalf("batch bypassed limit: %v", err)
	}
	saved := session.Session{Meta: a.SessionMeta(), Messages: a.builder.History().ForSave()}
	if err := a.NewSession(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(a.LoadedTools()) != 0 {
		t.Fatal("leaked discovery")
	}
	if err := a.ResumeSession(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.LoadedTools(), []string{"Bash", "SelectionProbe"}) || a.agent.Tools.Has("SelectionProbe") {
		t.Fatal("resume changed exposure")
	}
}

func TestDeferredToolRestrictions(t *testing.T) {
	a := selectionAssistant(t)
	if err := a.MergeFeatures(config.Features{ToolExecution: config.ToolExecution{Deferred: []string{"SelectionProbe"}}}); err != nil {
		t.Fatal(err)
	}
	invoke := call.Call{ID: "attempt", Name: "CallTool", Arguments: call.Arguments{"name": "SelectionProbe", "arguments": map[string]any{}}}
	try := func(want string) {
		t.Helper()
		a.executeTools(t.Context(), []call.Call{invoke})
		h := a.builder.History()
		if got := h[len(h)-1].Content; !strings.Contains(got, want) {
			t.Fatalf("wanted %s, got %s", want, got)
		}
	}
	invoke.Arguments["name"] = "Read"
	try("not a deferred tool")
	if !slices.Contains(a.InjectorState().AvailableTools, "SelectionProbe") {
		t.Fatal("plugin cannot see available target")
	}
	invoke.Arguments["name"] = "SelectionProbe"
	a.loop.toolsFilters = []config.Tools{{Disabled: []string{"SelectionProbe"}}}
	try("disabled for this turn")
	if slices.Contains(a.InjectorState().AvailableTools, "SelectionProbe") {
		t.Fatal("plugin sees disabled target")
	}
	a.loop.toolsFilters = nil
	a.resolved.toolPolicy = &config.ToolPolicy{Deny: []string{"SelectionProbe"}}
	try("denied by policy")
	if err := a.MergeFeatures(config.Features{ToolExecution: config.ToolExecution{Deferred: []string{"Bash"}}}); err != nil {
		t.Fatal(err)
	}
	a.tools.loaded["SelectionProbe"] = true
	try("not a deferred tool")
	invoke.Arguments["name"] = "Bash"
	try("Bash arguments: {")
	if err := a.MergeFeatures(config.Features{}); err != nil {
		t.Fatal(err)
	}
	if a.agent.Tools.Has("CallTool") {
		t.Fatal("proxy still present without deferred tools")
	}
	if got := a.session.callLimits.Snapshot()["SelectionProbe"].Attempts; got != 0 {
		t.Fatalf("executed %d times", got)
	}
}

// Exercise the same proxy, validation and interpreted hooks used by MCP tools.
func TestInvalidToolRecovery(t *testing.T) {
	script := filepath.Join(t.TempDir(), "backup.json")
	if err := os.WriteFile(script, []byte(`{"models":[{"name":"script","context":32768}],"steps":[{"content":"recovered"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := pluginAssistant(t, "../../plugins/injectors/loop-detection", map[string]string{
		"config/providers/backup.yaml": fmt.Sprintf("backup:\n  type: script\n  script: %q\n", script),
		"config/agents/backup.md":      "---\nname: Backup\nmodel: {provider: backup, name: script, context: 32768}\nmode: Ask\nsystem: Test\n---\n",
		"config/features/plugins.yaml": "plugins:\n  config:\n    local:\n      loop-detection:\n        failure_limit: 3\n",
	})
	if err := a.MergeFeatures(config.Features{ToolExecution: config.ToolExecution{Deferred: []string{"Bash"}}}); err != nil {
		t.Fatal(err)
	}
	a.resolved.model = &model.Model{Name: "test"}
	n := 0
	a.agent.Provider = toolFilterProvider{Provider: a.agent.Provider, respond: func(req request.Request) message.Message {
		n++
		if n > 3 {
			t.Fatal("dispatched another request after three identical failures")
		}
		if n == 3 && !slices.ContainsFunc(req.Messages, func(m message.Message) bool {
			return strings.Contains(m.Content, "repeated the same arguments")
		}) {
			t.Fatal("missing failure advisory")
		}
		return message.Message{Calls: []call.Call{{
			ID: fmt.Sprintf("broken-%d", n), Name: "CallTool",
			Arguments: call.Arguments{"name": "Bash", "arguments": map[string]any{}},
		}}}
	}}
	if err := a.ProcessOptional(t.Context(), "check", "Backup"); err != nil {
		t.Fatal(err)
	}
	got := a.LastResponse()
	if n != 3 || got.Content != "recovered" || got.Agent != "Backup" || len(got.Tools) != 0 {
		t.Fatalf("attempts=%d response=%+v", n, got)
	}
	if len(a.loop.toolHistory) != 3 || len(a.InjectorState().ToolHistory) != 0 || a.session.callLimits.Snapshot()["Bash"].Attempts != 0 {
		t.Fatal("lost attempts, inherited stale failure streak, or spent execution budget")
	}
	for _, attempt := range a.loop.toolHistory {
		if attempt.Name != "Bash" || !strings.Contains(attempt.Error, "command") || attempt.Args == nil {
			t.Fatalf("incorrect failed attempt: %+v", attempt)
		}
	}
}

func TestEagerOverride(t *testing.T) {
	a := pluginAssistant(t, "../plugins/testdata/selection", map[string]string{
		"config/modes/edit.md":           "---\nname: Edit\ntools:\n  disabled: [Bash]\n---\n",
		"config/features/discovery.yaml": "tools:\n  deferred: [SelectionProbe, Read]\n  eager: ['Selection*']\n",
		"config/agents/direct.md":        "---\nname: Direct\nmodel: {provider: ollama, name: test, context: 32768}\nmode: Edit\nsystem: Test\nfeatures:\n  tools:\n    eager: ['*']\n---\n",
	})
	check := func(direct bool) {
		t.Helper()
		if !a.agent.Tools.Has("SelectionProbe") || a.agent.Tools.Has("Bash") ||
			a.agent.Tools.Has("Read") != direct || a.agent.Tools.Has("CallTool") == direct || a.agent.Tools.Has("LoadTools") == direct {
			t.Fatalf("direct=%t tools=%v", direct, a.agent.Tools.Names())
		}
	}
	check(false)
	if err := a.SwitchAgent("Direct", "task"); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := a.SwitchAgent("Test", "task"); err != nil {
		t.Fatal(err)
	}
	check(false)
}
