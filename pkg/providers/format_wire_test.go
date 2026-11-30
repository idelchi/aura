package providers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/idelchi/aura/pkg/llm/generation"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/responseformat"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/providers"
	"github.com/idelchi/aura/pkg/providers/anthropic"
	"github.com/idelchi/aura/pkg/providers/google"
	"github.com/idelchi/aura/pkg/providers/openai"
)

func TestResponseFormatWire(t *testing.T) {
	t.Parallel()
	schema := map[string]any{"type": "object", "properties": map[string]any{"allowed": map[string]any{"type": "boolean"}}, "required": []any{"allowed"}, "additionalProperties": false}
	for _, api := range []string{"chat_completions", "responses", "anthropic"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			bodies := make(chan map[string]any, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				bodies <- body
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"wire inspected","type":"invalid_request_error"}}`))
			}))
			defer server.Close()
			var client providers.Provider = openai.New(server.URL, "test", time.Second, nil, api)
			if api == "anthropic" {
				client = anthropic.New(server.URL, "test", time.Second)
			}
			for _, format := range []*responseformat.ResponseFormat{
				nil, {Type: responseformat.Text}, {Type: responseformat.JSONObject},
				{Type: responseformat.JSONSchema, Name: "verdict", Schema: schema, Strict: true},
				{Type: responseformat.JSONSchema, Schema: schema}, nil,
			} {
				if api == "anthropic" && format != nil && format.Type == responseformat.JSONObject {
					continue
				}
				_, _, err := client.Chat(t.Context(), request.Request{
					Model:      model.Model{Name: "gpt-5-mini"},
					Messages:   message.Messages{{Role: roles.User, Content: "Return JSON."}},
					Tools:      []tool.Schema{tool.GenerateSchema[schemaInput](schemaProbe{})},
					Generation: &generation.Generation{MaxOutputTokens: new(1024)},
					Think:      thinking.NewValue("high").Ptr(), ResponseFormat: format,
				}, nil)
				if err == nil {
					t.Fatal("expected wire probe rejection")
				}
				var body map[string]any
				select {
				case body = <-bodies:
				default:
					t.Fatalf("no HTTP request: %v", err)
				}
				if tools, ok := body["tools"].([]any); !ok || len(tools) != 1 {
					t.Errorf("tools lost: %v", body["tools"])
				}
				var raw any
				switch api {
				case "chat_completions":
					raw = body["response_format"]
					if body["reasoning_effort"] != "high" {
						t.Error("reasoning effort lost")
					}
				case "responses":
					if text, ok := body["text"].(map[string]any); ok {
						raw = text["format"]
					}
					if reasoning, ok := body["reasoning"].(map[string]any); !ok || reasoning["effort"] != "high" {
						t.Error("reasoning effort lost")
					}
				case "anthropic":
					if config, ok := body["output_config"].(map[string]any); ok {
						raw = config["format"]
						if config["effort"] != "high" {
							t.Error("thinking effort lost")
						}
					} else {
						t.Fatal("output config missing")
					}
				}
				if format == nil || (api == "anthropic" && format.Type == responseformat.Text) {
					if raw != nil {
						t.Errorf("format leaked into unconstrained request: %v", raw)
					}
					continue
				}
				got, ok := raw.(map[string]any)
				if !ok || got["type"] != string(format.Type) {
					t.Fatalf("format = %#v", raw)
				}
				if format.Type == responseformat.JSONSchema {
					if api == "chat_completions" {
						got = got["json_schema"].(map[string]any)
					}
					if !reflect.DeepEqual(got["schema"], schema) {
						t.Errorf("schema changed: %#v", got["schema"])
					}
					if api != "anthropic" && (got["name"] != format.EffectiveName() || got["strict"] != format.Strict) {
						t.Errorf("schema options changed: %#v", got)
					}
				}
			}
		})
	}
}

func TestUnsupportedResponseFormats(t *testing.T) {
	t.Parallel()
	googleClient, err := google.New("http://127.0.0.1:1", "test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for name, client := range map[string]providers.Provider{
		"google":    googleClient,
		"anthropic": anthropic.New("http://127.0.0.1:1", "test", time.Second),
		"openai":    openai.New("http://127.0.0.1:1", "test", time.Second, nil, "responses"),
	} {
		format := responseformat.JSONObject
		if name == "openai" {
			format = "invalid"
		}
		_, _, err := client.Chat(t.Context(), request.Request{Model: model.Model{Name: "test"}, ResponseFormat: &responseformat.ResponseFormat{Type: format}}, nil)
		if err == nil || !strings.Contains(err.Error(), "not supported") && !strings.Contains(err.Error(), "unsupported response format") {
			t.Errorf("%s: expected explicit unsupported format error, got %v", name, err)
		}
	}
}
