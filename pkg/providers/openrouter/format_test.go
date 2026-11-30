package openrouter

import (
	"charm.land/fantasy/providers/openrouter"
	"encoding/json"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/responseformat"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"io"
	"net/http"
	"strings"
	"testing"
)

type formatProbe func(*http.Request) (*http.Response, error)

func (f formatProbe) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestResponseFormatWire(t *testing.T) {
	t.Parallel()
	seen := false
	provider, err := openrouter.New(openrouter.WithAPIKey("test"), openrouter.WithHTTPClient(&http.Client{Transport: formatProbe(func(r *http.Request) (*http.Response, error) {
		seen = true
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		format, ok := body["response_format"].(map[string]any)
		if !ok || format["type"] != "json_object" {
			t.Errorf("response format = %#v", body["response_format"])
		}
		if body["reasoning"] == nil {
			t.Error("reasoning lost")
		}
		return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"wire inspected"}}`)), Request: r}, nil
	})}))
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{fantasy: provider}
	_, _, err = client.Chat(t.Context(), request.Request{Model: model.Model{Name: "test"}, Messages: message.Messages{{Role: roles.User, Content: "Return JSON"}}, Think: thinking.NewValue("high").Ptr(), ResponseFormat: &responseformat.ResponseFormat{Type: responseformat.JSONObject}}, nil)
	if !seen || err == nil {
		t.Fatalf("request missing or probe error lost: %v", err)
	}
}
