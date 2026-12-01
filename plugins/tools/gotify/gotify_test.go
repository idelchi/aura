package gotify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestDeliveryRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := newClient()
		attempts := 0
		start := time.Now()
		client.HTTPClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			if r.URL.RawQuery != "" || r.Header.Get("X-Gotify-Key") != "secret" {
				t.Fatal("credential is missing or exposed in the URL")
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload["message"] != "evidence" {
				t.Fatalf("request body was not replayed: %v %v", payload, err)
			}
			switch attempts {
			case 1:
				return nil, &net.DNSError{Err: "temporary lookup failure", Name: "gotify.test", IsTemporary: true}
			case 2:
				return response(http.StatusBadGateway, "unavailable"), nil
			case 3:
				r := response(http.StatusTooManyRequests, "slow down")
				r.Header.Set("Retry-After", "9")
				return r, nil
			default:
				return response(http.StatusOK, `{"id":42}`), nil
			}
		})
		id, err := send(t.Context(), client, "http://gotify.test", "secret", LevelWarning, "test", "evidence")
		if err != nil || id != 42 || attempts != 4 || time.Since(start) != 15*time.Second {
			t.Fatalf("recovery: id=%d err=%v attempts=%d elapsed=%v", id, err, attempts, time.Since(start))
		}
	})
}

func TestPermanentFailuresAndReceipts(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"unauthorized", 401, "unauthorized"},
		{"forbidden", 403, "forbidden"},
		{"bad input", 400, "bad input"},
		{"not implemented", 501, "not implemented"},
		{"login page", 200, "<html>login</html>"},
		{"missing receipt", 200, `{}`},
		{"invalid receipt", 200, `{"id":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newClient()
			attempts := 0
			client.HTTPClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				attempts++
				return response(tc.code, tc.body), nil
			})
			id, err := send(t.Context(), client, "http://gotify.test", "secret", LevelWarning, "test", "evidence")
			if err == nil || id != 0 || attempts != 1 || strings.Contains(err.Error(), "secret") {
				t.Fatalf("permanent failure: id=%d err=%v attempts=%d", id, err, attempts)
			}
		})
	}
}

func TestDeliveryDeadlines(t *testing.T) {
	for _, limit := range []time.Duration{5 * time.Second, 4 * time.Minute} {
		t.Run(limit.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if limit < 4*time.Minute {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, limit)
					defer cancel()
				}
				client := newClient()
				attempts := 0
				client.HTTPClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
					attempts++
					res := response(503, "down")
					res.Header.Set("Retry-After", "600")
					return res, nil
				})
				start := time.Now()
				_, err := send(ctx, client, "http://gotify.test", "secret", LevelWarning, "test", "evidence")
				if !errors.Is(err, context.DeadlineExceeded) || attempts != 1 || time.Since(start) != limit {
					t.Fatalf("deadline: %v attempts=%d elapsed=%v", err, attempts, time.Since(start))
				}
			})
		})
	}
}

func TestRetryExhaustion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := newClient()
		attempts := 0
		client.RetryWaitMin = time.Millisecond
		client.RetryWaitMax = time.Millisecond
		client.HTTPClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			attempts++
			return response(503, "still unavailable"), nil
		})
		_, err := send(t.Context(), client, "http://gotify.test", "secret", LevelWarning, "test", "evidence")
		if err == nil || !strings.Contains(err.Error(), "503") || attempts != 13 {
			t.Fatalf("exhaustion: %v attempts=%d", err, attempts)
		}
	})
}
