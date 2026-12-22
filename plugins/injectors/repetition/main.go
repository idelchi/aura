package repetition

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/idelchi/aura/sdk"
)

// OnStream intervenes only when a contiguous block ends in an exact cycle.
func OnStream(_ context.Context, ctx sdk.StreamContext) (sdk.StreamResult, error) {
	copies, okCopies := ctx.PluginConfig["repetitions"].(int)
	minimum, okMin := ctx.PluginConfig["min_bytes"].(int)
	retries, okRetries := ctx.PluginConfig["retries"].(int)
	content, okContent := ctx.PluginConfig["content"].(bool)
	if !okCopies || copies < 2 || !okMin || minimum < 1 || !okRetries || retries < 0 || !okContent {
		return sdk.StreamResult{}, fmt.Errorf("repetition expects repetitions >= 2, min_bytes >= 1, retries >= 0 and boolean content")
	}
	if (!ctx.Thinking && !content) || !repeats(ctx.Text, copies, minimum) {
		return sdk.StreamResult{}, nil
	}
	if ctx.Retries >= retries {
		return sdk.StreamResult{Exhausted: "repeated output"}, nil
	}

	return sdk.StreamResult{
		Retry: fmt.Sprintf("Your previous reply repeated itself and was discarded (attempt %d). Use the evidence so far and take a different next step. If blocked, explain why.", ctx.Retries+1),
	}, nil
}

// repeats finds candidate periods by looking for the final bytes earlier in
// the block. A shifted comparison verifies the whole run, including short
// periods that overlap the search key. Ignore decorative separators.
func repeats(text string, copies, minimum int) bool {
	n := len(text)
	if n < minimum || n < copies {
		return false
	}
	// Whitespace tokens can encode many blank lines in a single delta.
	if strings.TrimSpace(text[n-max(minimum, copies):]) == "" {
		return true
	}
	last := n - min(16, n/2)
	key := text[last:]
	for period := 1; period <= n/copies; period++ {
		start := strings.LastIndex(text[last-n/copies:n-period], key)
		if start < 0 {
			break
		}
		period = n/copies - start
		size := max(minimum, copies*period)
		if text[n-size:n-period] != text[n-size+period:] {
			continue
		}
		for _, c := range text[n-period:] {
			if unicode.IsLetter(c) || unicode.IsNumber(c) {
				return true
			}
		}
		return false
	}
	return false
}
