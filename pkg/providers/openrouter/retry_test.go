package openrouter

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	fantasyopenrouter "charm.land/fantasy/providers/openrouter"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/providers"
)

func TestChatRetryBudget(t *testing.T) {
	attempts := 0
	fp, err := fantasyopenrouter.New(fantasyopenrouter.WithAPIKey("test"),
		fantasyopenrouter.WithHTTPClient(&http.Client{Transport: formatProbe(func(r *http.Request) (*http.Response, error) {
			attempts++
			return &http.Response{StatusCode: 503, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"error":{"message":"busy"}}`)), Request: r}, nil
		})}))
	if err != nil {
		t.Fatal(err)
	}
	p := &providers.RetryProvider{Provider: &Client{fantasy: fp}, MaxRetries: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}
	_, _, err = p.Chat(t.Context(), request.Request{Model: model.Model{Name: "test"}}, nil)
	if !errors.Is(err, providers.ErrServerError) || attempts != 3 {
		t.Fatalf("err=%v attempts=%d", err, attempts)
	}
}
