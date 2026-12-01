package openrouter

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	fantasyopenrouter "charm.land/fantasy/providers/openrouter"
)

func TestEndpointTransport(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, target, request, want string
	}{
		{"default", fantasyopenrouter.DefaultURL, fantasyopenrouter.DefaultURL + "/chat/completions", fantasyopenrouter.DefaultURL + "/chat/completions"},
		{"prefix and query", "http://localhost:1234/gateway/v1", fantasyopenrouter.DefaultURL + "/chat/completions?tag=a&tag=b&literal=%2F", "http://localhost:1234/gateway/v1/chat/completions?tag=a&tag=b&literal=%2F"},
		{"trailing slash", "https://gateway.example/v1/", fantasyopenrouter.DefaultURL + "/chat/completions", "https://gateway.example/v1/chat/completions"},
		{"root", "https://gateway.example", fantasyopenrouter.DefaultURL + "/chat/completions", "https://gateway.example/chat/completions"},
		{"escaped paths", "https://gateway.example/tenant%2Fone/v1", fantasyopenrouter.DefaultURL + "/files/a%2Fb?raw=%2F", "https://gateway.example/tenant%2Fone/v1/files/a%2Fb?raw=%2F"},
		{"another host", "https://gateway.example/v1", "https://other.example/api/v1/chat/completions", "https://other.example/api/v1/chat/completions"},
		{"another scheme", "https://gateway.example/v1", "http://openrouter.ai/api/v1/chat/completions", "http://openrouter.ai/api/v1/chat/completions"},
		{"path boundary", "https://gateway.example/v1", "https://openrouter.ai/api/v10/chat/completions", "https://openrouter.ai/api/v10/chat/completions"},
		{"outside API", "https://gateway.example/v1", "https://openrouter.ai/other", "https://openrouter.ai/other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source, err := url.Parse(fantasyopenrouter.DefaultURL)
			if err != nil {
				t.Fatal(err)
			}
			target, err := url.Parse(tc.target)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, tc.request, strings.NewReader(`{"stream":true}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer test")
			req.Header.Set("Content-Type", "application/json")
			originalHost := req.Host
			body := req.Body
			response := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"2"}}, Body: io.NopCloser(strings.NewReader("stream"))}
			defer response.Body.Close()
			calls := 0
			transport := &endpointTransport{source: source, target: target, base: formatProbe(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != tc.want || r.Host != r.URL.Host {
					t.Errorf("destination = %s (Host %s), want %s", r.URL, r.Host, tc.want)
				}
				if r.Method != req.Method || r.Body != body || r.Context() != ctx || r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("request semantics changed")
				}
				if err := r.Context().Err(); err != nil {
					return nil, err
				}
				return response, nil
			})}
			got, err := transport.RoundTrip(req)
			if err != nil || got != response {
				t.Fatalf("response changed: %v, %v", got, err)
			}
			if req.URL.String() != tc.request || req.Host != originalHost || req.Body != body {
				t.Error("original request mutated")
			}
			cancel()
			if _, err := transport.RoundTrip(req); !errors.Is(err, context.Canceled) {
				t.Errorf("cancellation lost: %v", err)
			}
			if calls != 2 {
				t.Errorf("transport attempts = %d, want 2", calls)
			}
		})
	}
}

func TestNewEndpointValidation(t *testing.T) {
	t.Parallel()
	for _, endpoint := range []string{"", fantasyopenrouter.DefaultURL, fantasyopenrouter.DefaultURL + "/", "http://localhost:8080/gateway/v1/"} {
		t.Run("valid "+endpoint, func(t *testing.T) {
			t.Parallel()
			if _, err := New(endpoint, "test", time.Second); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, endpoint := range []string{"/relative", "localhost:8080", "https:///v1", "ftp://example.com/v1", "https://user:pass@example.com/v1", "https://example.com/v1?key=value", "https://example.com/v1?", "https://example.com/v1#fragment", "http://[bad"} {
		t.Run("invalid "+endpoint, func(t *testing.T) {
			t.Parallel()
			if _, err := New(endpoint, "test", time.Second); err == nil {
				t.Fatal("invalid endpoint accepted")
			}
		})
	}
}
