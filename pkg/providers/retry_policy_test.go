package providers_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers"
)

type chatProvider struct {
	providers.Provider
	chat func(context.Context, request.Request, stream.Func) (message.Message, usage.Usage, error)
}

func (p *chatProvider) Chat(ctx context.Context, req request.Request, fn stream.Func) (message.Message, usage.Usage, error) {
	return p.chat(ctx, req, fn)
}

func TestRetryClassificationAndBudget(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		attempts int
	}{
		{"server", providers.ClassifyHTTPError(503, "test", "unavailable", 0), 3},
		{"request timeout", providers.ClassifyHTTPError(408, "test", "timeout", 0), 3},
		{"conflict", providers.ClassifyHTTPError(409, "test", "conflict", 0), 3},
		{"network", providers.ErrNetwork, 3},
		{"rate limit", &providers.RateLimitError{Err: errors.New("busy")}, 3},
		{"auth", providers.ErrAuth, 1},
		{"credit", providers.ErrCreditExhausted, 1},
		{"model", providers.ErrModelUnavailable, 1},
		{"context window", providers.ErrContextExhausted, 1},
		{"content filter", providers.ErrContentFilter, 1},
		{"unclassified", errors.New("invalid request"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				inner := &failing{err: tc.err}
				r := &providers.RetryProvider{Provider: inner, MaxRetries: 2, BaseDelay: time.Second, MaxDelay: time.Second}
				_, _, err := r.Chat(t.Context(), request.Request{}, nil)
				if !errors.Is(err, tc.err) || inner.attempts != tc.attempts {
					t.Fatalf("%v after %d attempts; want %v after %d", err, inner.attempts, tc.err, tc.attempts)
				}
			})
		})
	}
}

func TestRetryRecoversFromBriefOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var previous time.Time
		attempts := 0
		p := &chatProvider{chat: func(context.Context, request.Request, stream.Func) (message.Message, usage.Usage, error) {
			attempts++
			if !previous.IsZero() && time.Since(previous) > time.Minute {
				t.Fatalf("backoff exceeded its cap: %s", time.Since(previous))
			}
			previous = time.Now()
			if time.Since(start) < 3*time.Minute {
				return message.Message{}, usage.Usage{}, providers.ErrNetwork
			}
			return message.Message{Content: "recovered"}, usage.Usage{}, nil
		}}
		r := &providers.RetryProvider{Provider: p, MaxRetries: 12, BaseDelay: 10 * time.Second, MaxDelay: time.Minute}
		msg, _, err := r.Chat(t.Context(), request.Request{}, nil)
		if err != nil || msg.Content != "recovered" || attempts > 13 || time.Since(start) > 4*time.Minute {
			t.Fatalf("%+v %v, attempts=%d elapsed=%s", msg, err, attempts, time.Since(start))
		}
	})
}

func TestRetryAfterIsOneMinimumWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limited := providers.ClassifyHTTPError(429, "test", "slow down", time.Minute)
		inner := &failing{err: limited}
		r := &providers.RetryProvider{Provider: inner, MaxRetries: 1, BaseDelay: time.Second, MaxDelay: time.Second}
		start := time.Now()
		_, _, err := r.Chat(t.Context(), request.Request{}, nil)
		if !errors.Is(err, providers.ErrRateLimit) || inner.attempts != 2 || time.Since(start) != time.Minute {
			t.Fatalf("err=%v attempts=%d elapsed=%s; want 2 attempts, exactly one Retry-After wait", err, inner.attempts, time.Since(start))
		}
	})
}

func TestRetryCancellation(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limited := providers.ClassifyHTTPError(429, "test", "slow down", time.Minute)
				inner := &failing{err: limited}
				r := &providers.RetryProvider{Provider: inner, MaxRetries: 3, BaseDelay: time.Second, MaxDelay: time.Second}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if before {
					cancel()
				}
				_, _, err := r.Chat(ctx, request.Request{}, nil)
				if !errors.Is(err, ctx.Err()) {
					t.Fatalf("lost cancellation: %v", err)
				}
				if before && inner.attempts != 0 {
					t.Fatalf("already cancelled: %d attempts", inner.attempts)
				}
				if !before && (inner.attempts != 1 || !errors.Is(err, providers.ErrRateLimit)) {
					t.Fatalf("lost preceding error or retried after deadline: %v, %d attempts", err, inner.attempts)
				}
			})
		})
	}
}

func TestRetryDoesNotReplayDeliveredStream(t *testing.T) {
	for _, tc := range []struct {
		name, thinking, content string
		done                    bool
	}{
		{name: "content", content: "partial"},
		{name: "thinking", thinking: "partial"},
		{name: "completion", done: true},
		{name: "callback failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts, callbacks := 0, 0
			p := &chatProvider{chat: func(_ context.Context, _ request.Request, fn stream.Func) (message.Message, usage.Usage, error) {
				attempts++
				if err := fn(tc.thinking, tc.content, tc.done); err != nil {
					return message.Message{}, usage.Usage{}, err
				}
				return message.Message{}, usage.Usage{}, providers.ErrNetwork
			}}
			r := &providers.RetryProvider{Provider: p, MaxRetries: 2, BaseDelay: time.Second, MaxDelay: time.Second}
			_, _, err := r.Chat(t.Context(), request.Request{}, func(string, string, bool) error {
				callbacks++
				if tc.name == "callback failure" {
					return providers.ErrNetwork
				}
				return nil
			})
			if !errors.Is(err, providers.ErrNetwork) || attempts != 1 || callbacks != 1 {
				t.Fatalf("replayed stream: %v, attempts=%d callbacks=%d", err, attempts, callbacks)
			}
		})
	}
}

func TestRetryConcurrentChatsHaveIndependentBudgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		attempts := make(map[string]int)
		p := &chatProvider{chat: func(_ context.Context, req request.Request, fn stream.Func) (message.Message, usage.Usage, error) {
			mu.Lock()
			defer mu.Unlock()
			attempts[req.Model.Name]++
			if attempts[req.Model.Name] <= 2 {
				return message.Message{}, usage.Usage{}, providers.ErrNetwork
			}
			if fn != nil {
				t.Error("nil callback was replaced")
			}
			return message.Message{Content: req.Model.Name}, usage.Usage{Output: 3}, nil
		}}
		r := &providers.RetryProvider{Provider: p, MaxRetries: 2, BaseDelay: time.Second, MaxDelay: time.Second}
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				name := fmt.Sprint(i)
				msg, used, err := r.Chat(t.Context(), request.Request{Model: model.Model{Name: name}}, nil)
				if err != nil || msg.Content != name || used.Output != 3 {
					t.Errorf("%s: %+v %+v %v", name, msg, used, err)
				}
			})
		}
		wg.Wait()
		for name, n := range attempts {
			if n != 3 {
				t.Errorf("%s: %d attempts, want 3", name, n)
			}
		}
	})
}
