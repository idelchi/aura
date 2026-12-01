package openrouter

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/idelchi/aura/pkg/llm/embedding"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/responseformat"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/tool"
)

func TestCustomEndpoint(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var paths []string
	chatCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		if got := r.Header.Get("Authorization"); got != "Bearer endpoint-test" {
			t.Errorf("authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/gateway/router/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"test/chat","context_length":32768,"supported_parameters":["tools","reasoning"],"architecture":{"input_modalities":["text"]}}]}`)
		case "/gateway/router/v1/embeddings/models":
			fmt.Fprint(w, `{"data":[{"id":"test/embed"}]}`)
		case "/gateway/router/v1/embeddings":
			fmt.Fprint(w, `{"model":"test/embed","data":[{"embedding":[0.25,0.5],"index":0}],"usage":{"prompt_tokens":2}}`)
		case "/gateway/router/v1/chat/completions":
			chatCalls++
			var body struct {
				Model     string `json:"model"`
				Stream    bool   `json:"stream"`
				Reasoning struct {
					Enabled bool   `json:"enabled"`
					Effort  string `json:"effort"`
				} `json:"reasoning"`
				Format struct {
					Type string `json:"type"`
				} `json:"response_format"`
				Messages []struct {
					Role       string `json:"role"`
					ToolCallID string `json:"tool_call_id"`
				} `json:"messages"`
				Tools []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tools"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			if body.Model != "test/chat" || !body.Stream || !body.Reasoning.Enabled || body.Reasoning.Effort != "high" || body.Format.Type != "json_object" {
				t.Errorf("OpenRouter request options lost: %+v", body)
			}
			if len(body.Tools) != 1 || body.Tools[0].Function.Name != "Lookup" {
				t.Errorf("tool schema lost: %+v", body.Tools)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if chatCalls == 1 {
				fmt.Fprint(w, "data: "+`{"id":"test","object":"chat.completion.chunk","model":"test/chat","choices":[{"index":0,"delta":{"role":"assistant","reasoning_details":[{"type":"reasoning.summary","format":"openai-responses-v1","summary":"checking","index":0}],"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"Lookup","arguments":"{\"key\":\"value\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
			} else {
				if len(body.Messages) != 3 || body.Messages[2].Role != "tool" || body.Messages[2].ToolCallID != "call_1" {
					t.Errorf("tool result missing on follow-up: %+v", body.Messages)
				}
				fmt.Fprint(w, "data: "+`{"id":"test","object":"chat.completion.chunk","model":"test/chat","choices":[{"index":0,"delta":{"content":"{\"ok\":true}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13}}`+"\n\n")
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL+"/gateway/router/v1/", "endpoint-test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	models, err := client.Models(t.Context())
	if err != nil || len(models) != 2 {
		t.Fatalf("discovery: models=%v, error=%v", models, err)
	}
	vector, _, err := client.Embed(t.Context(), embedding.Request{Model: "test/embed", Input: []string{"hi"}})
	if err != nil || !reflect.DeepEqual(vector.Embeddings, [][]float64{{0.25, 0.5}}) {
		t.Fatalf("embedding: %+v, error=%v", vector, err)
	}
	req := request.Request{
		Model:          model.Model{Name: "test/chat"},
		Messages:       message.Messages{{Role: roles.User, Content: "Look it up and return JSON"}},
		Tools:          tool.Schemas{{Name: "Lookup", Description: "Look up a value", Parameters: tool.Parameters{Type: "object", Properties: &tool.Properties{}}}},
		Think:          thinking.NewValue("high").Ptr(),
		ResponseFormat: &responseformat.ResponseFormat{Type: responseformat.JSONObject},
	}
	first, _, err := client.Chat(t.Context(), req, nil)
	if err != nil || first.Thinking != "checking" || len(first.Calls) != 1 {
		t.Fatalf("first chat: %+v, error=%v", first, err)
	}
	if first.Calls[0].Name != "Lookup" || first.Calls[0].Arguments["key"] != "value" {
		t.Fatalf("tool call: %+v", first.Calls[0])
	}
	req.Messages = append(req.Messages, first, message.Message{Role: roles.Tool, ToolCallID: "call_1", Content: "found"})
	second, usage, err := client.Chat(t.Context(), req, nil)
	if err != nil || second.Content != `{"ok":true}` || usage.Input != 9 || usage.Output != 4 {
		t.Fatalf("second chat: %+v, usage=%+v, error=%v", second, usage, err)
	}
	want := []string{"GET /gateway/router/v1/models", "GET /gateway/router/v1/embeddings/models", "POST /gateway/router/v1/embeddings", "POST /gateway/router/v1/chat/completions", "POST /gateway/router/v1/chat/completions"}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("requests = %v, want %v", paths, want)
	}
}
