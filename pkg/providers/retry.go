package providers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cenkalti/backoff/v4"

	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/usage"
)

// RetryProvider wraps a Provider with exponential-backoff retry logic for Chat().
// All other Provider methods pass through to the embedded provider unchanged.
//
// Retry is stream-safe: once the stream callback has been invoked (partial content
// emitted to the terminal), the error is marked permanent and no retry is attempted.
type RetryProvider struct {
	Provider // embedded for pass-through of Models, Model, Estimate, etc.

	// MaxRetries counts retries after the initial request. Timing is request-local,
	// so one provider can serve concurrent chats without sharing a retry budget.
	MaxRetries uint64
	BaseDelay  time.Duration
	MaxDelay   time.Duration
}

// Chat calls the underlying provider's Chat with retry logic for transient errors.
func (r *RetryProvider) Chat(
	ctx context.Context,
	req request.Request,
	fn stream.Func,
) (message.Message, usage.Usage, error) {
	var (
		msg     message.Message
		u       usage.Usage
		lastErr error
	)

	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = r.BaseDelay
	bo.MaxInterval = r.MaxDelay
	bo.MaxElapsedTime = 0 // the retry count and caller's context bound the request
	delay := &retryDelay{BackOff: bo, maximum: r.MaxDelay}

	op := func() error {
		if ctx.Err() != nil {
			return backoff.Permanent(cancelled(ctx, lastErr))
		}
		called := false

		// Only wrap when fn is non-nil — subagents pass stream.Func(nil).
		// Wrapping nil would panic when the inner provider calls the callback.
		var wrappedFn stream.Func

		if fn != nil {
			wrappedFn = func(thinking, content string, done bool) error {
				called = true

				return fn(thinking, content, done)
			}
		}

		msg, u, lastErr = r.Provider.Chat(ctx, req, wrappedFn)
		if lastErr == nil {
			return nil
		}

		// Once streaming started, can't retry — partial output already emitted to terminal.
		if called {
			return backoff.Permanent(lastErr)
		}

		// A cancelled request is never retried, even when its failure looks transient,
		// and it reports the cancellation as well as the failure that preceded it.
		if ctx.Err() != nil {
			return backoff.Permanent(cancelled(ctx, lastErr))
		}

		if !isRetryable(lastErr) {
			return backoff.Permanent(lastErr)
		}

		// Retry-After is a minimum, not an additional sleep. The retry library
		// checks the remaining budget before asking for a delay or starting a timer.
		delay.minimum = 0
		if rle, ok := errors.AsType[*RateLimitError](lastErr); ok {
			delay.minimum = rle.RetryAfter
		}

		return lastErr
	}

	notify := func(err error, d time.Duration) {
		debug.Log("[retry] retrying in %s: %v", d, err)
	}

	err := backoff.RetryNotify(op, backoff.WithContext(backoff.WithMaxRetries(delay, r.MaxRetries), ctx), notify)
	if err != nil && ctx.Err() != nil {
		err = cancelled(ctx, lastErr)
	}

	return msg, u, err
}

// Unwrap returns the inner provider, enabling providers.As[T]() to find
// opt-in interfaces through the retry wrapper.
func (r *RetryProvider) Unwrap() Provider { return r.Provider }

// cancelled reports err as the failure of a request whose context ended.
func cancelled(ctx context.Context, err error) error {
	if err == nil {
		return ctx.Err()
	}
	if errors.Is(err, ctx.Err()) {
		return err
	}

	return fmt.Errorf("%w: %w", ctx.Err(), err)
}

// retryDelay caps jittered backoff while allowing a server's retry hint to exceed
// the local cap. Sleeping and cancellation remain owned by the backoff library.
type retryDelay struct {
	backoff.BackOff
	minimum time.Duration
	maximum time.Duration
}

func (d *retryDelay) NextBackOff() time.Duration {
	next := d.BackOff.NextBackOff()
	if next == backoff.Stop {
		return next
	}
	return max(d.minimum, min(next, d.maximum))
}

// isRetryable reports whether the error is a transient failure worth retrying.
func isRetryable(err error) bool {
	return errors.Is(err, ErrRateLimit) ||
		errors.Is(err, ErrServerError) ||
		errors.Is(err, ErrNetwork)
}
