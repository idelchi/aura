package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/providers"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/sdk"
)

// Exercise the installed Yaegi hook through the real Chat Completions streaming
// path. The first request never finishes unless Aura closes it.
func TestStreamRecovery(t *testing.T) {
	for _, repeat := range []bool{false, true} {
		t.Run(fmt.Sprintf("repeat=%t", repeat), func(t *testing.T) {
			a := pluginAssistant(t, "../../plugins/injectors/repetition")
			var requests atomic.Int32
			closed := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				n := requests.Add(1)
				if strings.Contains(string(data), "try again and again") {
					t.Error("rejected text in request")
				}
				if strings.Contains(string(data), "reply repeated itself") != (n == 2) {
					t.Errorf("unexpected retry instruction on request %d", n)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if n == 1 || repeat && n == 2 {
					for i := 0; i < 30; i++ {
						fmt.Fprint(w, "data: {\"id\":\"a\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"Time to try again and again. \"}}]}\n\n")
					}
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
						if n == 1 {
							close(closed)
						}
					case <-time.After(3 * time.Second):
						t.Error("stream was not cancelled")
					}
					return
				}
				fmt.Fprint(w, "data: {\"id\":\"b\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"recovered\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			p, err := providers.New(config.Provider{Type: "openai", API: "chat_completions", URL: server.URL, Token: "test", Timeout: "5s", ReasoningContentModels: []string{"test"}})
			if err != nil {
				t.Fatal(err)
			}
			a.agent.Provider = p
			a.resolved.model = &model.Model{Name: "test", ContextLength: 32768}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			err = a.ProcessInput(ctx, "run")
			if repeat && !errors.Is(err, ErrPolicyStopped) || !repeat && err != nil || requests.Load() != 2 {
				t.Fatalf("requests=%d err=%v", requests.Load(), err)
			}
			select {
			case <-closed:
			case <-ctx.Done():
				t.Fatal("original request stayed open")
			}
			history, _ := json.Marshal(a.builder.History())
			if strings.Contains(string(history), "try again and again") || strings.Contains(string(history), "reply repeated itself") || strings.Contains(string(history), "recovered") == repeat {
				t.Fatal("incorrect conversation after intervention")
			}
		})
	}
}

func TestStreamBlocks(t *testing.T) {
	var last sdk.StreamContext
	review := streamReview{check: func(block sdk.StreamContext) (sdk.StreamResult, error) {
		if !utf8.ValidString(block.Text) {
			t.Fatal("invalid UTF-8 sample")
		}
		last = block
		return sdk.StreamResult{}, nil
	}}
	text := strings.Repeat("好", 100)
	if err := review.observe(text, "result", false); err != nil || !last.Thinking || last.Text != text {
		t.Fatalf("thinking: %+v %v", last, err)
	}
	if err := review.observe("", "", true); err != nil || last.Thinking || last.Text != "result" {
		t.Fatalf("answer: %+v %v", last, err)
	}
	review.reset()
	if err := review.observe("", "another", true); err != nil || last.Text != "another" {
		t.Fatalf("reset: %+v %v", last, err)
	}
}
