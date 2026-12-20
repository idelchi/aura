package mcp

import (
	"encoding/json"
	"reflect"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/idelchi/aura/pkg/providers"
	"github.com/idelchi/aura/pkg/providers/ollama"
)

func TestPropertyAlternatives(t *testing.T) {
	t.Parallel()

	const input = `{
		"type":"object",
		"properties":{
			"colorScheme":{"anyOf":[{"type":"string","enum":["light","dark"]},{"type":"null"}]},
			"values":{"type":"array","items":{"type":["integer","null"]}},
			"unrestricted":{}
		}
	}`
	var definition mcplib.Tool
	if err := json.Unmarshal([]byte(input), &definition.InputSchema); err != nil {
		t.Fatal(err)
	}
	schema := convertSchema("emulate", definition)
	for name, properties := range map[string]any{
		"ordered": providers.BuildPropertyMap(schema.Parameters.Properties, true),
		"plain":   providers.BuildPropertyMap(schema.Parameters.Properties, false),
		"ollama":  ollama.ToTool(schema).Function.Parameters.Properties,
	} {
		data, err := json.Marshal(properties)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, definition.InputSchema.Properties) {
			t.Errorf("%s: properties changed: %s", name, data)
		}
	}
}
