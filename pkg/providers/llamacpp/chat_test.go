package llamacpp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/idelchi/aura/pkg/llm/generation"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/responseformat"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/providers"
)

func TestChatResponseFormats(t *testing.T) {
	for _, tc := range []struct {
		name   string
		format *responseformat.ResponseFormat
	}{
		{name: "unset"},
		{name: "text", format: &responseformat.ResponseFormat{Type: responseformat.Text}},
		{name: "json_object", format: &responseformat.ResponseFormat{Type: responseformat.JSONObject}},
		{name: "json_schema", format: &responseformat.ResponseFormat{
			Type: responseformat.JSONSchema, Name: "classification", Strict: true,
			Schema: map[string]any{"type": "object", "properties": map[string]any{"safe": map[string]any{"type": "boolean"}}, "required": []string{"safe"}, "additionalProperties": false},
		}},
		{name: "default_schema_name", format: &responseformat.ResponseFormat{Type: responseformat.JSONSchema, Schema: map[string]any{"type": "object"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := toChatParams(request.Request{Model: model.Model{Name: "test"}, ResponseFormat: tc.format})
			data, err := json.Marshal(params)
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Format *struct {
					Type   string `json:"type"`
					Schema struct {
						Name   string          `json:"name"`
						Strict bool            `json:"strict"`
						Schema json.RawMessage `json:"schema"`
					} `json:"json_schema"`
				} `json:"response_format"`
			}
			if err := json.Unmarshal(data, &body); err != nil {
				t.Fatal(err)
			}
			if tc.format == nil {
				if body.Format != nil {
					t.Error("unconstrained request acquired a response format")
				}
				return
			}
			if body.Format == nil || body.Format.Type != string(tc.format.Type) {
				t.Fatalf("response format lost: %s", data)
			}
			if tc.format.Type == responseformat.JSONSchema {
				want, err := json.Marshal(tc.format.Schema)
				if err != nil {
					t.Fatal(err)
				}
				got := body.Format.Schema
				if got.Name != tc.format.EffectiveName() || got.Strict != tc.format.Strict || string(got.Schema) != string(want) {
					t.Fatalf("schema contract changed: %+v", got)
				}
			}
		})
	}
}

func TestChatForwardsTopK(t *testing.T) {
	t.Parallel()
	for _, topK := range []*int{nil, new(0), new(20)} {
		name := "unset"
		if topK != nil {
			name = fmt.Sprint(*topK)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					TopK *int `json:"top_k"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if (body.TopK == nil) != (topK == nil) || (topK != nil && body.TopK != nil && *body.TopK != *topK) {
					t.Errorf("top_k = %v, want %v", body.TopK, topK)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: "+`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			_, _, err := New(server.URL, "", time.Second).Chat(t.Context(), request.Request{
				Model:      model.Model{Name: "arbitrary-model"},
				Messages:   message.Messages{{Role: roles.User, Content: "hi"}},
				Generation: &generation.Generation{TopK: topK},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestChatPreservesRetainedReasoning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		thinking string
		calls    []call.Call
	}{
		{name: "answer", thinking: "retained reasoning"},
		{name: "tool call", thinking: "retained reasoning", calls: []call.Call{{ID: "call-1", Name: "Read", Arguments: map[string]any{"path": "main.go"}}}},
		{name: "stripped reasoning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Role, Content string
						Reasoning     *string `json:"reasoning_content"`
						Calls         []struct {
							ID string
						} `json:"tool_calls"`
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if len(body.Messages) < 2 {
					t.Errorf("missing history: %+v", body)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				got := body.Messages[1]
				if got.Role != "assistant" || got.Content != "answer" || len(got.Calls) != len(tc.calls) {
					t.Errorf("assistant history changed: %+v", got)
				}
				if tc.thinking == "" {
					if got.Reasoning != nil {
						t.Errorf("stripped reasoning was sent: %q", *got.Reasoning)
					}
				} else if got.Reasoning == nil || *got.Reasoning != tc.thinking {
					t.Errorf("retained reasoning missing or changed: %+v", got)
				}
				if len(got.Calls) > 0 && got.Calls[0].ID != "call-1" {
					t.Errorf("tool call ID changed: %+v", got.Calls)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: "+`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"done"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			history := message.Messages{
				{Role: roles.User, Content: "start"},
				{Role: roles.Assistant, Content: "answer", Thinking: tc.thinking, Calls: tc.calls},
			}
			if len(tc.calls) > 0 {
				history = append(history, message.Message{Role: roles.Tool, ToolCallID: "call-1", Content: "file contents"})
			}
			history = append(history, message.Message{Role: roles.User, Content: "continue"})
			_, _, err := New(server.URL, "", time.Second).Chat(t.Context(), request.Request{Model: model.Model{Name: "arbitrary-model"}, Messages: history}, nil)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestThinkingWireContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		value   any
		enabled *bool
		effort  string
	}{
		{"unset", nil, nil, ""}, {"auto", "auto", nil, ""}, {"on", true, new(true), ""},
		{"off", false, new(false), ""}, {"none", "none", new(false), "none"}, {"high", "high", new(true), "high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				var body struct {
					Model, ReasoningEffort, ReasoningFormat string
					Kwargs                                  struct {
						Enabled *bool `json:"enable_thinking"`
					} `json:"chat_template_kwargs"`
				}
				// Explicit names retain compatibility with underscore-separated API fields.
				var raw map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
					t.Error(err)
				}
				_ = json.Unmarshal(raw["model"], &body.Model)
				_ = json.Unmarshal(raw["reasoning_effort"], &body.ReasoningEffort)
				_ = json.Unmarshal(raw["reasoning_format"], &body.ReasoningFormat)
				_ = json.Unmarshal(raw["chat_template_kwargs"], &body.Kwargs)
				if body.Model != "arbitrary-model" || body.ReasoningEffort != tc.effort || body.ReasoningFormat != "auto" {
					t.Errorf("wrong controls: %+v", body)
				}
				if (body.Kwargs.Enabled == nil) != (tc.enabled == nil) || (tc.enabled != nil && body.Kwargs.Enabled != nil && *tc.enabled != *body.Kwargs.Enabled) {
					t.Errorf("enable_thinking = %v, want %v", body.Kwargs.Enabled, tc.enabled)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: "+`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"reasoning_content":"reason","content":"answer"}}]}`+"\n\n")
				_, _ = fmt.Fprint(w, "data: "+`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			c := New(server.URL, "", time.Second)
			msg, _, err := c.Chat(t.Context(), request.Request{Model: model.Model{Name: "arbitrary-model"}, Think: thinking.NewValue(tc.value).Ptr(), Messages: message.Messages{{Role: roles.User, Content: "hi"}}}, nil)
			if err != nil || msg.Content != "answer" || msg.Thinking != "reason" {
				t.Fatalf("chat = %+v, %v", msg, err)
			}
		})
	}
}

func TestTemplateProbeDoesNotConfusePreservationWithThinking(t *testing.T) {
	t.Parallel()
	for _, response := range []string{`{"prompt":"unchanged"}`, `{"unrelated":true}`} {
		t.Run(response, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/props" {
					_, _ = fmt.Fprint(w, `{"chat_template":"template","chat_template_caps":{"supports_preserve_reasoning":false}}`)
				} else {
					_, _ = fmt.Fprint(w, response)
				}
			}))
			defer server.Close()
			m, err := New(server.URL, "", time.Second).Model(t.Context(), "unknown")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.NormalizeThinking(thinking.NewValue(true), false); err != nil {
				t.Fatalf("inconclusive metadata rejected thinking: %v", err)
			}
		})
	}
}

func TestToolResultKeepsIDSeparateFromContent(t *testing.T) {
	t.Parallel()
	params := toChatParams(request.Request{
		Model:    model.Model{Name: "arbitrary-model"},
		Messages: message.Messages{{Role: roles.Tool, ToolCallID: "call-123", Content: "the real result"}},
	})
	data, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []struct {
			Role, Content string
			ToolCallID    string `json:"tool_call_id"`
		}
	}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Messages) != 1 || body.Messages[0].Role != "tool" || body.Messages[0].Content != "the real result" || body.Messages[0].ToolCallID != "call-123" {
		t.Fatalf("tool result corrupted: %s", data)
	}
}

// TestChatRequiresAFinishReason distinguishes a complete stream from one that ends early:
// a cut-off stream must not pass as a completed response (or silently drop a tool call).
func TestChatRequiresAFinishReason(t *testing.T) {
	stream := func(chunks ...string) *Client {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, chunk := range chunks {
				_, _ = fmt.Fprint(w, "data: "+chunk+"\n\n")
			}
		}))
		t.Cleanup(server.Close)

		return New(server.URL, "", time.Minute)
	}

	req := request.Request{Model: model.Model{Name: "m"}, Messages: message.Messages{{Role: roles.User, Content: "hi"}}}

	complete := stream(
		`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"ans"}}]}`,
		`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"wer"},"finish_reason":"stop"}]}`,
		`[DONE]`,
	)
	if msg, _, err := complete.Chat(t.Context(), req, nil); err != nil || msg.Content != "answer" {
		t.Fatalf("complete stream = %q, %v", msg.Content, err)
	}

	truncated := stream(
		`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"Edit","arguments":"{\"path\":"}}]}}]}`,
	)
	if msg, _, err := truncated.Chat(t.Context(), req, nil); !errors.Is(err, providers.ErrNetwork) {
		t.Fatalf("truncated stream = %+v, %v; want a network error", msg, err)
	}
}

// TestChatReportsFinishReason normalizes finish_reason, so a caller can tell a response
// cut off at a token limit from a complete one. Content is returned either way.
func TestChatReportsFinishReason(t *testing.T) {
	req := request.Request{Model: model.Model{Name: "m"}, Messages: message.Messages{{Role: roles.User, Content: "hi"}}}

	for reason, want := range map[string]message.Finish{
		"stop":           message.FinishStop,
		"length":         message.FinishLength,
		"tool_calls":     message.FinishToolCalls,
		"content_filter": message.FinishContentFilter,
		"something_new":  message.FinishOther,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: "+`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":"`+reason+`"}]}`+"\n\ndata: [DONE]\n\n")
		}))

		msg, _, err := New(server.URL, "", time.Minute).Chat(t.Context(), req, nil)
		server.Close()

		if err != nil || msg.Content != "partial" || msg.Finish != want {
			t.Fatalf("finish_reason %q: content=%q finish=%q err=%v, want %q", reason, msg.Content, msg.Finish, err, want)
		}
	}
}

func TestChatCachedInputIsAlreadyIncluded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: "+`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":5,"completion_tokens_details":{"reasoning_tokens":3},"total_tokens":1005,"prompt_tokens_details":{"cached_tokens":900}}}`+"\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	_, got, err := New(server.URL, "", time.Second).Chat(t.Context(), request.Request{Model: model.Model{Name: "test"}}, nil)
	if err != nil || got.Input != 1000 || got.Cache.Read != 900 || got.Reasoning != 3 || got.Total() != 1005 {
		t.Fatalf("cached input double-counted or lost: %+v, %v", got, err)
	}
}
