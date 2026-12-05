package openai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MakeNowJust/heredoc/v2"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
)

func TestCachedTokensRemainInContextSize(t *testing.T) {
	for _, api := range []string{"chat_completions", "responses"} {
		t.Run(api, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if api == "chat_completions" {
					_, _ = fmt.Fprint(w, heredoc.Doc(`
      data: {"id":"test","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":5,"total_tokens":1005,"prompt_tokens_details":{"cached_tokens":900}}}

      data: [DONE]

     `))
				} else {
					_, _ = fmt.Fprint(w, heredoc.Doc(`
      event: response.output_text.delta
      data: {"type":"response.output_text.delta","delta":"ok","item_id":"msg","output_index":0,"content_index":0}

      event: response.completed
      data: {"type":"response.completed","response":{"id":"test","object":"response","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":5,"total_tokens":1005,"input_tokens_details":{"cached_tokens":900},"output_tokens_details":{"reasoning_tokens":0}}}}

     `))
				}
			}))
			defer server.Close()
			_, used, err := New(server.URL, "test", time.Second, nil, api).Chat(t.Context(), request.Request{
				Model: model.Model{Name: "test"}, Messages: message.Messages{{Role: roles.User, Content: "hi"}},
			}, nil)
			if err != nil || used.Input != 1000 || used.Cache.Read != 900 || used.Total() != 1005 {
				t.Fatalf("full context or cache usage lost: %+v, %v", used, err)
			}
		})
	}
}
