package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ErrContextExhausted indicates the conversation exceeded the model's context window.
// Providers wrap their provider-specific context-length errors with this sentinel
// so the assistant loop can detect and trigger emergency compaction.
var ErrContextExhausted = errors.New("context length exceeded")

// Provider error sentinels — returned by handleError() in each provider
// so the assistant loop can show actionable user-facing messages.
var (
	ErrRateLimit        = errors.New("rate limited")
	ErrAuth             = errors.New("authentication failed")
	ErrServerError      = errors.New("server error")
	ErrNetwork          = errors.New("network error")
	ErrCreditExhausted  = errors.New("credits exhausted")
	ErrModelUnavailable = errors.New("model unavailable")
	ErrContentFilter    = errors.New("content filtered")

	// ErrEstimateNotSupported is returned when a provider does not support native token estimation.
	ErrEstimateNotSupported = errors.New("provider does not support native token estimation")
)

// RateLimitError carries retry metadata alongside the ErrRateLimit sentinel.
// RetryAfter is parsed from the Retry-After header where available (Anthropic, OpenAI).
// Providers without header access (Google, Ollama, OpenRouter) get DefaultRetryAfter.
type RateLimitError struct {
	RetryAfter time.Duration
	Err        error
}

func (e *RateLimitError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("rate limited (retry after %s): %v", e.RetryAfter, e.Err)
	}

	return fmt.Sprintf("rate limited: %v", e.Err)
}

func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimit }
func (e *RateLimitError) Unwrap() error        { return e.Err }

// StatusError records the HTTP status of a provider response that failed.
// It wraps beneath the classification sentinel, so errors.AsType recovers the
// status and provider for callers that report failures structurally.
type StatusError struct {
	Provider string // provider name, empty when unknown
	Status   int    // HTTP status code
	Message  string // provider message, as included in the error text
	Err      error  // underlying SDK error, if any
}

func (e *StatusError) Error() string { return e.Message }
func (e *StatusError) Unwrap() error { return e.Err }

// Classified wraps the status error in the provider-agnostic sentinel of its status class.
// When retryAfter is zero and the status is 429, DefaultRetryAfter is applied.
func (e *StatusError) Classified(retryAfter time.Duration) error {
	switch {
	case e.Status == 429:
		if retryAfter == 0 {
			retryAfter = DefaultRetryAfter
		}

		e.Message = e.Provider + ": " + e.Message

		return &RateLimitError{RetryAfter: retryAfter, Err: e}
	case e.Status == 401, e.Status == 403:
		return fmt.Errorf("%w: %w", ErrAuth, e)
	case e.Status == 404:
		return fmt.Errorf("%w: %w", ErrModelUnavailable, e)
	case e.Status == http.StatusRequestTimeout, e.Status == http.StatusConflict, e.Status >= 500:
		return fmt.Errorf("%w: %w", ErrServerError, e)
	}

	e.Message = e.Provider + ": " + e.Message

	return e
}

// IsNetworkError reports whether err is a network-level failure (connection refused,
// DNS resolution, timeout) as opposed to an API-level error from the provider SDK.
// Network errors bypass SDK error types, so this must be checked BEFORE SDK assertions.
func IsNetworkError(err error) bool {
	var (
		netErr *net.OpError
		urlErr *url.Error
		dnsErr *net.DNSError
	)

	return errors.As(err, &netErr) ||
		errors.As(err, &urlErr) ||
		errors.As(err, &dnsErr) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, context.DeadlineExceeded)
}

// WrapNetworkError wraps a network error with the ErrNetwork sentinel.
func WrapNetworkError(err error) error {
	return fmt.Errorf("%w: %w", ErrNetwork, err)
}

// ParseRetryAfter extracts a Retry-After duration from an HTTP response.
// Returns zero if the response is nil or the header is absent/unparseable.
func ParseRetryAfter(resp *http.Response) time.Duration {
	if resp == nil {
		return 0
	}

	// OpenAI-compatible APIs can supply a more precise millisecond hint.
	if ms, err := strconv.ParseInt(resp.Header.Get("Retry-After-Ms"), 10, 64); err == nil && ms > 0 && ms <= int64((1<<63-1)/time.Millisecond) {
		return time.Duration(ms) * time.Millisecond
	}

	val := resp.Header.Get("Retry-After")
	if val == "" {
		return 0
	}

	// Try as seconds first (most common for API rate limits).
	if secs, err := strconv.ParseInt(val, 10, 64); err == nil && secs > 0 && secs <= int64((1<<63-1)/time.Second) {
		return time.Duration(secs) * time.Second
	}

	// Try HTTP-date format.
	if t, err := http.ParseTime(val); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}

	return 0
}

// DefaultRetryAfter is applied when a provider returns 429 but doesn't expose
// the Retry-After header (Google, OpenRouter, Ollama).
const DefaultRetryAfter = 5 * time.Second

// ClassifyHTTPError maps an HTTP status code to a provider-agnostic sentinel.
// Providers call this AFTER their message-based pre-checks (context exhaustion,
// content filter, credit/quota patterns) which vary per SDK.
// When retryAfter is zero and status is 429, DefaultRetryAfter is applied.
func ClassifyHTTPError(statusCode int, providerName, msg string, retryAfter time.Duration) error {
	return (&StatusError{Provider: providerName, Status: statusCode, Message: msg}).Classified(retryAfter)
}
