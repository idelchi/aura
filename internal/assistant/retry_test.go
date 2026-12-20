package assistant

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/providers"
	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/pkg/llm/model"
)

// A gateway outage followed by an interrupted stream must leave one complete
// answer in the conversation. The UI can still show both attempts separately.
func TestChatReconnect(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			http.Error(w, "gateway unavailable", http.StatusServiceUnavailable)
		case 2:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"a\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"discard me\"}}]}\n\n")
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"b\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"complete answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}
	}))
	defer server.Close()

	p, err := providers.New(config.Provider{
		Type: "openai", API: "chat_completions", URL: server.URL, Token: "test", Timeout: "5s",
		Retry: config.Retry{BaseDelay: "1ms", MaxDelay: "1ms"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := selectionAssistant(t)
	a.agent.Provider = p
	a.resolved.model = &model.Model{Name: "test", ContextLength: 32768}
	events := make(chan ui.Event, 1000)
	a.events = events
	if err := a.ProcessInput(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}
	var output []string
	for len(events) > 0 {
		if result, ok := (<-events).(ui.CommandResult); ok {
			output = append(output, result.Message)
		}
	}
	status := strings.Join(output, "\n")
	for _, want := range []string{"Reconnecting 1/10", "Stream interrupted", "Reconnecting 2/10", "Reconnected."} {
		if !strings.Contains(status, want) {
			t.Errorf("missing %q in %q", want, status)
		}
	}
	answers := 0
	for _, m := range a.builder.History() {
		if strings.Contains(m.Content, "discard me") {
			t.Fatal("partial reply entered model history")
		}
		if m.Content == "complete answer" {
			answers++
		}
	}
	if answers != 1 || requests.Load() != 3 {
		t.Fatalf("got %d answers after %d requests", answers, requests.Load())
	}
}
