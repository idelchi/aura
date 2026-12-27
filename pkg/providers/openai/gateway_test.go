package openai

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/providers"
)

// TestGatewayThinkingRequest checks the wire request, not just provider options.
func TestGatewayThinkingRequest(t *testing.T) {
	t.Parallel()

	for _, effort := range []string{"none", "low", "medium", "high", "max"} {
		t.Run(effort, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/models":
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprint(w, `{"data":[]}`)
				case "/v1/chat/completions":
					var body struct {
						Model           string `json:"model"`
						ReasoningEffort string `json:"reasoning_effort"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if body.Model != "auto/qwen4:35b-a3b" || body.ReasoningEffort != effort {
						t.Errorf("gateway request lost model or effort: %+v", body)
					}
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprint(w, "data: "+`{"id":"completion-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Working it out.","content":"OK"}}]}`+"\n\n")
					_, _ = fmt.Fprint(w, "data: "+`{"id":"completion-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			client := New(server.URL+"/v1", "test-key", time.Second, nil, "")
			m, err := client.Model(t.Context(), "auto/qwen4:35b-a3b")
			if err != nil {
				t.Fatal(err)
			}
			think, err := m.NormalizeThinking(thinking.NewValue(effort), false)
			if err != nil {
				t.Fatal(err)
			}
			msg, _, err := client.Chat(t.Context(), request.Request{
				Model:    m,
				Think:    think.Ptr(),
				Messages: message.Messages{{Role: roles.User, Content: "Reply OK."}},
			}, nil)
			if err != nil || msg.Content != "OK" || msg.Thinking != "Working it out." {
				t.Fatalf("gateway response = %q, error = %v", msg.Content, err)
			}
		})
	}
}

func TestGatewayReasoningReplay(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, api string
		replay    bool
	}{
		{"local/coder", "responses", true},
		{"local/vision", "", true},
		{"other/model", "chat_completions", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				var body struct {
					Messages []struct {
						Role      string
						Reasoning *string               `json:"reasoning_content"`
						Calls     []struct{ ID string } `json:"tool_calls"`
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if len(body.Messages) != 6 {
					t.Errorf("got %d messages", len(body.Messages))
					return
				}
				for i, msg := range body.Messages {
					want := map[int]string{1: "earlier", 3: "lookup"}[i]
					if tc.replay && want != "" {
						if msg.Role != "assistant" || msg.Reasoning == nil || *msg.Reasoning != want {
							t.Errorf("message %d missing its reasoning", i)
						}
					} else if msg.Reasoning != nil {
						t.Errorf("unexpected reasoning on message %d", i)
					}
				}
				if calls := body.Messages[3].Calls; len(calls) != 1 || calls[0].ID != "call_a" {
					t.Errorf("lost tool call: %v", calls)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: "+`{"id":"end","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"OK"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			client := New(server.URL+"/v1", "test", time.Second, nil, tc.api, "local/*")
			if tc.api == "responses" && !client.ResponsesAPI("other/hosted") {
				t.Fatal("local override changed the hosted route")
			}
			_, _, err := client.Chat(t.Context(), request.Request{
				Model: model.Model{Name: tc.name},
				Messages: message.Messages{
					{Role: roles.User, Content: "Hello"},
					{Role: roles.Assistant, Content: "Hi", Thinking: "earlier"},
					{Role: roles.User, Content: "Check"},
					{Role: roles.Assistant, Thinking: "dropped"},
					{Role: roles.Assistant, Thinking: "lookup", Calls: []call.Call{{ID: "call_a", Name: "Clock"}}},
					{Role: roles.Tool, ToolCallID: "call_a", Content: "12:00"},
					{Role: roles.Assistant, Content: "Noon"},
				},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResponsesThinking(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, event, effort, want string }{
		{"gateway", "response.reasoning_text.delta", "high", "high"},
		{"summary", "response.reasoning_summary_text.delta", "auto", ""},
		{"disabled", "", "off", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			received := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Model     string `json:"model"`
					Reasoning struct {
						Effort string `json:"effort"`
					} `json:"reasoning"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if r.URL.Path != "/v1/responses" || body.Model != "auto/qwen4:35b-a3b" || body.Reasoning.Effort != tc.want {
					t.Errorf("request = %s %+v", r.URL.Path, body)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.event != "" {
					_, _ = fmt.Fprint(w, `data: {"type":"response.output_item.added","item":{"id":"rs","type":"reasoning"}}`+"\n\n")
					_, _ = fmt.Fprintf(w, "event: %s\ndata: "+`{"type":%q,"item_id":"rs","delta":"first "}`+"\n\n", tc.event, tc.event)
					w.(http.Flusher).Flush()
					select {
					case <-received:
					case <-time.After(2 * time.Second):
						t.Error("reasoning was not streamed before completion")
					}
					_, _ = fmt.Fprintf(w, "data: "+`{"type":%q,"item_id":"rs","delta":"second"}`+"\n\n", tc.event)
					_, _ = fmt.Fprint(w, `data: {"type":"response.output_item.done","item":{"id":"rs","type":"reasoning"}}`+"\n\n")
				}
				_, _ = fmt.Fprint(w, `data: {"type":"response.output_text.delta","item_id":"msg","delta":"response.reasoning_text.delta"}`+"\n\n")
				_, _ = fmt.Fprint(w, `data: {"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","call_id":"c1","name":"Read"}}`+"\n\n")
				_, _ = fmt.Fprint(w, `data: {"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","call_id":"c1","name":"Read","arguments":"{}"}}`+"\n\n")
				_, _ = fmt.Fprint(w, `data: {"type":"response.completed","response":{"status":"completed","usage":{"output_tokens":14,"output_tokens_details":{"reasoning_tokens":9}}}}`+"\n\n")
			}))
			defer server.Close()

			client := New(server.URL+"/v1", "test", 5*time.Second, nil, "responses")
			var trace strings.Builder
			msg, used, err := client.Chat(t.Context(), request.Request{
				Model:    model.Model{Name: "auto/qwen4:35b-a3b"},
				Think:    thinking.NewValue(tc.effort).Ptr(),
				Messages: message.Messages{{Role: roles.User, Content: "Reply OK."}},
			}, func(reasoning, content string, done bool) error {
				if reasoning != "" && trace.Len() == 0 {
					received <- struct{}{}
				}
				trace.WriteString(reasoning)
				return nil
			})
			want := ""
			if tc.event != "" {
				want = "first second"
			}
			if err != nil || msg.Thinking != want || trace.String() != want || msg.Content != "response.reasoning_text.delta" {
				t.Fatalf("response = %+v, streamed = %q, err = %v", msg, trace.String(), err)
			}
			if len(msg.Calls) != 1 || msg.Calls[0].Name != "Read" || msg.Calls[0].ID != "c1" {
				t.Fatalf("calls = %+v", msg.Calls)
			}
			if used.Reasoning != 9 || used.Total() != 14 {
				t.Fatalf("usage = %+v", used)
			}
		})
	}
}

func TestGatewayGeneratedOutputErrors(t *testing.T) {
	t.Parallel()

	const rejected = "The model produced output that does not match the expected peg-native format"

	for _, tc := range []struct {
		name    string
		status  int
		kind    string
		message string
		want    error
	}{
		{"upstream", 500, "server_error", rejected, tool.ErrToolCallParse},
		{"gateway", 422, "model_output_error", rejected, tool.ErrToolCallParse},
		{"stream", 200, "server_error", rejected, tool.ErrToolCallParse},
		{"gateway stream", 200, "model_output_error", rejected, tool.ErrToolCallParse},
		{"outage", 500, "server_error", "failed to allocate compute buffer", providers.ErrServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := fmt.Sprintf(`{"error":{"type":%q,"message":%q}}`, tc.kind, tc.message)
				if tc.status == http.StatusOK {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprint(w, "data: "+`{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"reasoning_content":"partial"}}]}`+"\n\n")
					_, _ = fmt.Fprintf(w, "data: %s\n\n", body)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, body)
			}))
			defer server.Close()

			client := New(server.URL+"/v1", "test-key", time.Second, nil, "")
			_, _, err := client.Chat(t.Context(), request.Request{
				Model:    model.Model{Name: "auto/muse-glimmer1.5:30b"},
				Messages: message.Messages{{Role: roles.User, Content: "Make a plan."}},
			}, nil)
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("error = %v, want %v with original diagnostic", err, tc.want)
			}
			if tc.want == tool.ErrToolCallParse && (errors.Is(err, providers.ErrServerError) || errors.Is(err, providers.ErrNetwork)) {
				t.Fatalf("model output classified as retryable: %v", err)
			}
		})
	}
}

func TestSessionHeader(t *testing.T) {
	t.Parallel()
	for _, api := range []string{"responses", "chat_completions"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			received := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received <- r.Header.Get("X-Test-Session")
				http.Error(w, "probe complete", http.StatusBadRequest)
			}))
			defer server.Close()
			client := New(server.URL+"/v1", "test", 3*time.Second, nil, api)
			client.SessionHeader = "X-Test-Session"
			client.SessionModels = []string{"auto/*"}
			for _, tc := range []struct{ model, id, want string }{
				{"auto/one", "alpha", "alpha"}, {"warm/one", "alpha", ""}, {"auto/one", "", ""}, {"auto/one", "beta", "beta"},
			} {
				_, _, _ = client.Chat(t.Context(), request.Request{Model: model.Model{Name: tc.model}, SessionID: tc.id, Messages: message.Messages{{Role: roles.User, Content: "probe"}}}, nil)
				select {
				case got := <-received:
					if got != tc.want {
						t.Fatalf("%s: header %q, want %q", tc.model, got, tc.want)
					}
				default:
					t.Fatal("no request")
				}
			}
		})
	}
}
