package anthropic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MakeNowJust/heredoc/v2"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/responseformat"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/usage"
)

func TestChatCacheAndStructuredOutput(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Cache *struct {
						Type string `json:"type"`
					} `json:"cache_control"`
					Output struct {
						Format struct {
							Type string `json:"type"`
						} `json:"format"`
					} `json:"output_config"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				if enabled != (body.Cache != nil) || (body.Cache != nil && body.Cache.Type != "ephemeral") {
					t.Errorf("cache = %+v, enabled = %v", body.Cache, enabled)
				}
				if body.Output.Format.Type != "json_schema" {
					t.Errorf("structured output lost: %+v", body.Output)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, heredoc.Doc(`
     event: message_start
     data: {"type":"message_start","message":{"id":"test","type":"message","role":"assistant","model":"test","content":[],"usage":{"input_tokens":100,"output_tokens":0,"cache_read_input_tokens":700,"cache_creation_input_tokens":200}}}

     event: content_block_start
     data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

     event: content_block_delta
     data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"{}"}}

     event: content_block_stop
     data: {"type":"content_block_stop","index":0}

     event: message_delta
     data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}

     event: message_stop
     data: {"type":"message_stop"}

    `))
			}))
			defer server.Close()
			req := request.Request{
				Model: model.Model{Name: "test"}, Messages: message.Messages{{Role: roles.User, Content: "hello"}},
				ResponseFormat: &responseformat.ResponseFormat{Type: responseformat.JSONSchema, Schema: map[string]any{"type": "object"}},
			}
			if !enabled {
				req.Cache = new(false)
			}
			_, got, err := New(server.URL, "test", time.Second).Chat(t.Context(), req, nil)
			want := usage.Usage{Input: 1000, Output: 2, Cache: usage.Cache{Read: 700, Write: 200}}
			if err != nil || got != want {
				t.Fatalf("usage = %+v, error = %v; want %+v", got, err, want)
			}
		})
	}
}
