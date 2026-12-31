package loadtools_test

import (
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/tools/loadtools"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/llm/tool/call"
)

type named struct {
	tool.Tool
	name string
}

func (n named) Name() string        { return n.name }
func (n named) Schema() tool.Schema { return tool.Schema{Name: n.name} }

func TestDiscovery(t *testing.T) {
	t.Parallel()
	const direct, deferred = "mcp__art__illustrate", "mcp__art__retouch"
	tools := tool.Tools{named{name: direct}}
	catalog := loadtools.Catalog{Deferred: tool.Tools{named{name: deferred}}, Loaded: map[string]bool{}}
	catalog.Register(&tools)
	lookup, err := tools.Get("LoadTools")
	if err != nil {
		t.Fatal(err)
	}
	find := func(pattern string) string {
		t.Helper()
		result, err := lookup.Execute(t.Context(), map[string]any{"tools": []any{pattern}})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if got := find(direct); !strings.Contains(got, "directly by name: "+direct) || strings.Contains(got, "CallTool") || len(catalog.Loaded) != 0 {
		t.Fatalf("direct lookup: %q, loaded %v", got, catalog.Loaded)
	}
	if got := find("absent"); !strings.Contains(got, "No matching deferred") || strings.Contains(got, direct) {
		t.Fatalf("unavailable: %q", got)
	}
	if got := find("mcp__art__*"); !strings.Contains(got, direct) || !strings.Contains(got, "CallTool") || !strings.Contains(got, deferred) || !catalog.Loaded[deferred] || catalog.Loaded[direct] {
		t.Fatalf("mixed lookup: %q, loaded %v", got, catalog.Loaded)
	}
	_, _, err = loadtools.Resolve(tools, call.Call{Name: "CallTool", Arguments: call.Arguments{"name": direct, "arguments": map[string]any{}}})
	if err == nil || !strings.Contains(err.Error(), "directly") {
		t.Fatalf("proxy should direct the agent to the advertised tool: %v", err)
	}
}
