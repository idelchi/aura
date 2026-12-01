package adapter_test

import (
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"charm.land/fantasy"
	"github.com/idelchi/aura/pkg/providers"
	"github.com/idelchi/aura/pkg/providers/adapter"
)

func TestMappedErrorsRetainClassificationAndCause(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		class error
	}{
		{"DNS", &fantasy.ProviderError{Cause: &net.DNSError{Err: "temporary failure", Name: "gateway.test", IsTemporary: true}}, providers.ErrNetwork},
		{"truncated stream", fantasy.WrapTransportError(io.ErrUnexpectedEOF), providers.ErrNetwork},
		{"transient SSE", &fantasy.ProviderError{TransientError: true, Message: "overloaded"}, providers.ErrServerError},
		{"auth", &fantasy.ProviderError{StatusCode: 401}, providers.ErrAuth},
		{"credit", &fantasy.ProviderError{StatusCode: 402}, providers.ErrCreditExhausted},
		{"server", &fantasy.ProviderError{StatusCode: 503}, providers.ErrServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := adapter.MapError(tc.err)
			if !errors.Is(err, tc.class) || !errors.Is(err, tc.err) {
				t.Fatalf("lost class or cause: %v", err)
			}
			if again := adapter.MapError(err); again != err {
				t.Fatalf("mapping twice changed classified error: %v", again)
			}
		})
	}
}

func TestMappedRetryAfterHeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			headers map[string]string
			want    time.Duration
		}{
			{map[string]string{"Retry-After": "7"}, 7 * time.Second},
			{map[string]string{"retry-after": "7"}, 7 * time.Second},
			{map[string]string{"Retry-After-Ms": "25", "Retry-After": "7"}, 25 * time.Millisecond},
			{map[string]string{"Retry-After": time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)}, time.Minute},
			{map[string]string{"Retry-After": "-4"}, 0},
			{map[string]string{"Retry-After": "9223372036854775807"}, 0},
		} {
			err := adapter.MapError(&fantasy.ProviderError{StatusCode: 429, ResponseHeaders: tc.headers})
			rle, ok := errors.AsType[*providers.RateLimitError](err)
			if !ok || rle.RetryAfter != tc.want {
				t.Fatalf("%v: %+v, want %s", tc.headers, err, tc.want)
			}
		}
	})
}
