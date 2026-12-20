package providers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
	public "github.com/idelchi/aura/pkg/providers"
)

// Exercise actual SDK requests through the factory: a wrapper type assertion
// alone would miss SDK retries multiplying the configured request budget.
func TestChatRetryBudgetAcrossHTTPProviders(t *testing.T) {
	for _, kind := range []string{"openai", "anthropic", "google", "ollama", "llamacpp", "llamaswap"} {
		for _, retries := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s/%d", kind, retries), func(t *testing.T) {
				t.Parallel()
				var attempts atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					attempts.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					if kind == "google" {
						fmt.Fprint(w, `{"error":{"code":503,"message":"temporarily unavailable","status":"UNAVAILABLE"}}`)
					} else {
						fmt.Fprint(w, `{"error":{"message":"temporarily unavailable","type":"overloaded_error"}}`)
					}
				}))
				defer server.Close()
				p, err := New(config.Provider{
					Type: kind, URL: server.URL, Token: "test", Timeout: "1s",
					Retry: config.Retry{MaxAttempts: new(retries), BaseDelay: "1ms", MaxDelay: "1ms"},
				})
				if err != nil {
					t.Fatal(err)
				}
				_, _, err = p.Chat(t.Context(), request.Request{
					Model:    model.Model{Name: "test-model"},
					Messages: message.Messages{{Role: roles.User, Content: "hello"}},
				}, nil)
				if !errors.Is(err, public.ErrServerError) || int(attempts.Load()) != retries+1 {
					t.Fatalf("error=%v HTTP requests=%d, want server error after %d", err, attempts.Load(), retries+1)
				}
			})
		}
	}
}

func TestAuthenticatedProvidersUseAuraRetryPolicy(t *testing.T) {
	for _, kind := range []string{"copilot", "codex", "openrouter"} {
		p, err := New(config.Provider{Type: kind, Token: "test", Timeout: "1s", Retry: config.Retry{MaxAttempts: new(2)}})
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := As[*public.RetryProvider](p); !ok || r.MaxRetries != 2 {
			t.Fatalf("%s retry wrapper = %+v", kind, r)
		}
	}
}

func TestOpenAIChatRecoversWithoutDuplicatingOutput(t *testing.T) {
	for _, api := range []string{"chat_completions", "responses"} {
		t.Run(api, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if attempts.Add(1) == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(503)
					fmt.Fprint(w, `{"error":{"message":"busy"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if api == "responses" {
					fmt.Fprint(w, "event: response.output_text.delta\ndata: "+`{"type":"response.output_text.delta","delta":"hello"}`+"\n\n")
					fmt.Fprint(w, "event: response.completed\ndata: "+`{"type":"response.completed","response":{"id":"r1","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`+"\n\n")
				} else {
					fmt.Fprint(w, "data: "+`{"id":"c1","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`+"\n\n")
					fmt.Fprint(w, "data: "+`{"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
				}
			}))
			defer server.Close()
			p, err := New(config.Provider{Type: "openai", API: api, URL: server.URL, Token: "test", Timeout: "1s",
				Retry: config.Retry{MaxAttempts: new(2), BaseDelay: "1ms", MaxDelay: "1ms"}})
			if err != nil {
				t.Fatal(err)
			}
			var content string
			doneCount := 0
			msg, _, err := p.Chat(t.Context(), request.Request{Model: model.Model{Name: "test"}}, func(_, text string, done bool) error {
				content += text
				if done {
					doneCount++
				}
				return nil
			})
			if err != nil || attempts.Load() != 2 || msg.Content != "hello" || content != "hello" || doneCount != 1 {
				t.Fatalf("err=%v attempts=%d message=%+v streamed=%q done=%d", err, attempts.Load(), msg, content, doneCount)
			}
		})
	}
}
