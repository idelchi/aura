package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
				if strings.Contains(string(data), "reply repeated itself") != (n > 1) {
					t.Errorf("unexpected retry instruction on request %d", n)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if n < 4 || repeat {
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
			if repeat && !errors.Is(err, errRecoveryExhausted) || !repeat && err != nil || requests.Load() != 4 {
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

func TestStreamHandoff(t *testing.T) {
	for _, exhaust := range []bool{false, true} {
		t.Run(fmt.Sprintf("exhaust=%t", exhaust), func(t *testing.T) {
			files := make(map[string]string)
			for _, name := range []string{"Test", "Backup"} {
				script := filepath.Join(t.TempDir(), "steps.json")
				steps := []map[string]string{{"content": "recovered"}}
				if name == "Test" || exhaust {
					steps = nil
					for range 4 {
						steps = append(steps, map[string]string{"content": strings.Repeat("(I'll use the `Write` tool).\n\n", 24)})
					}
				}
				data, err := json.Marshal(map[string]any{"steps": steps, "models": []any{map[string]any{"name": "script", "context": 32768}}})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(script, data, 0o600); err != nil {
					t.Fatal(err)
				}
				key := strings.ToLower(name)
				mode := "Ask"
				if name == "Backup" {
					mode = "Edit"
				}
				files["config/providers/"+key+".yaml"] = fmt.Sprintf("%s:\n  type: script\n  script: %q\n", key, script)
				files["config/agents/"+key+".md"] = fmt.Sprintf("---\nname: %s\nmodel: {provider: %s, name: script, context: 32768}\nmode: %s\nsystem: Test\n---\n", name, key, mode)
			}
			a := pluginAssistant(t, "../../plugins/injectors/repetition", files)
			if err := a.ProcessOptional(t.Context(), "Pitch an idea", "Backup"); err != nil {
				t.Fatal(err)
			}
			got := a.LastResponse()
			if got.Exhausted != exhaust || got.Agent != "Backup" || a.agent.Mode != "Ask" || (got.Content == "recovered") == exhaust {
				t.Fatalf("mode=%q response=%+v", a.agent.Mode, got)
			}
			history, _ := json.Marshal(a.builder.History())
			if strings.Count(string(history), "Pitch an idea") != 1 || strings.Contains(string(history), "I'll use the") {
				t.Fatal("replayed input or retained rejected output")
			}
		})
	}
}

func TestStreamStopIsFinal(t *testing.T) {
	review := streamReview{check: func(sdk.StreamContext) (sdk.StreamResult, error) {
		return sdk.StreamResult{Stop: "stop now", Exhausted: "no attempts left"}, nil
	}}
	err := review.observe("pending", "", true)
	if !errors.Is(err, ErrPolicyStopped) || errors.Is(err, errRecoveryExhausted) {
		t.Fatalf("unexpected recovery on explicit stop: %v", err)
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
