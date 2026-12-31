// Package loadtools exposes deferred tools without changing the model's prompt prefix.
package loadtools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/providers"
	"github.com/idelchi/aura/pkg/wildcard"
)

// Catalog is scoped to one filtered agent and conversation. Loading a schema
// changes neither the system prompt nor the functions offered to the model.
type Catalog struct {
	Deferred tool.Tools
	Loaded   map[string]bool
}

// Register adds the same two functions for the lifetime of the catalog.
func (c Catalog) Register(tools *tool.Tools) {
	if len(c.Deferred) == 0 {
		return
	}
	tools.Add(&Tool{Base: tool.Base{Text: tool.Text{
		Description: "Look up deferred tool schemas by name or glob.",
		Usage:       "Use CallTool for deferred schemas. Invoke tools marked direct by name.",
		Examples:    `{"tools":["Vision","mcp__portainer__*"]}`,
	}}, catalog: c, direct: tools.Names()})
	tools.Add(&Proxy{Base: tool.Base{Text: tool.Text{
		Description: "Invoke one deferred tool by its exact name.",
		Usage:       "Check the schema with LoadTools before guessing parameters. Pass an object in arguments, or {} for no parameters.",
		Examples:    `{"name":"mcp__example__search","arguments":{"query":"cats"}}`,
	}}, catalog: c})
}

type Inputs struct {
	Tools []string `json:"tools" jsonschema:"required,description=Tool names or glob patterns to load"`
}

// Tool returns the same parameter schemas that a direct call would advertise.
type Tool struct {
	tool.Base
	catalog Catalog
	direct  []string
}

func (*Tool) Name() string          { return "LoadTools" }
func (t *Tool) Schema() tool.Schema { return tool.GenerateSchema[Inputs](t) }
func (*Tool) Sandboxable() bool     { return false }
func (*Tool) Parallel() bool        { return false }

func (t *Tool) Execute(_ context.Context, args map[string]any) (string, error) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		return "", err
	}
	var result strings.Builder
	var direct []string
	for _, name := range t.direct {
		if wildcard.MatchAny(name, params.Tools...) {
			direct = append(direct, name)
		}
	}
	if len(direct) > 0 {
		fmt.Fprintf(&result, "Call these tools directly by name: %s.\n", strings.Join(direct, ", "))
	}
	var deferred bool
	for _, d := range t.catalog.Deferred {
		if !wildcard.MatchAny(d.Name(), params.Tools...) {
			continue
		}
		if !deferred {
			result.WriteString("Use CallTool with name and arguments for these tools:\n")
			deferred = true
		}
		s := d.Schema()
		parameters, err := parametersJSON(s)
		if err != nil {
			return "", fmt.Errorf("schema for %s: %w", d.Name(), err)
		}
		fmt.Fprintf(&result, "\n%s: %s\narguments: %s\n", d.Name(), s.Description, parameters)
		if t.catalog.Loaded != nil {
			t.catalog.Loaded[d.Name()] = true
		}
	}
	if result.Len() == 0 {
		return "No matching deferred tools. Available: " + strings.Join(t.catalog.Deferred.Names(), ", "), nil
	}
	return result.String(), nil
}

func parametersJSON(schema tool.Schema) ([]byte, error) {
	return json.Marshal(providers.BuildParametersMap(schema.Parameters, true))
}

// Prepare includes the missing parameter schema when an indirect call fails
// validation. Use the public schema so bound inputs remain private.
func Prepare(t tool.Tool, args map[string]any, indirect bool) (tool.Tool, map[string]any, error) {
	target, prepared, err := tool.Prepare(t, args)
	if err != nil && indirect {
		params, marshalErr := parametersJSON(t.Schema())
		if marshalErr != nil {
			return nil, nil, fmt.Errorf("%w (encoding schema: %w)", err, marshalErr)
		}
		return nil, nil, fmt.Errorf("%w\n\n%s arguments: %s", err, t.Name(), params)
	}
	return target, prepared, err
}

// Proxy is a wire format only. Resolve the target before permissions, hooks,
// scheduling and execution so a proxy never runs a tool on its own.
type Proxy struct {
	tool.Base
	catalog Catalog
}

type Invocation struct {
	Name      string         `json:"name" jsonschema:"required,description=Exact deferred tool name"`
	Arguments map[string]any `json:"arguments" jsonschema:"required,description=Input object matching the loaded schema"`
}

func (*Proxy) Name() string          { return "CallTool" }
func (p *Proxy) Schema() tool.Schema { return tool.GenerateSchema[Invocation](p) }
func (*Proxy) Execute(context.Context, map[string]any) (string, error) {
	return "", fmt.Errorf("CallTool requires dispatch through the tool runner")
}

// Resolve keeps the original call and ID intact in provider history. The
// execution copy contains the real tool and its arguments, including for MCP.
func Resolve(tools tool.Tools, tc call.Call) (tool.Tool, call.Call, error) {
	t, err := tools.Get(tc.Name)
	p, ok := t.(*Proxy)
	if !ok {
		return t, tc, err
	}
	_, args, err := tool.Prepare(p, tc.Arguments)
	if err != nil {
		return nil, tc, err
	}
	input, err := tool.ValidateInput[Invocation](args, p.Schema())
	if err != nil {
		return nil, tc, err
	}
	target, err := p.catalog.Deferred.Get(input.Name)
	if err != nil {
		if tools.Has(input.Name) && input.Name != p.Name() {
			return nil, tc, fmt.Errorf("call %q directly by name", input.Name)
		}
		return nil, tc, fmt.Errorf("%q is not a deferred tool for this agent", input.Name)
	}
	tc.Name, tc.Arguments = input.Name, input.Arguments
	return target, tc, nil
}
