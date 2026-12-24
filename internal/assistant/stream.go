package assistant

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/idelchi/aura/internal/injector"
	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers"
	"github.com/idelchi/aura/sdk"
)

// streamChat restarts only the pending reply. The original request, including
// tool results and one-turn transformations, stays intact across attempts.
func (a *Assistant) streamChat(ctx context.Context, req request.Request) (message.Message, usage.Usage, error) {
	check := a.tools.injectors.WatchStream(ctx, a.InjectorState)
	history := slices.Clip(req.Messages)
	for retries := 0; ; retries++ {
		review := streamReview{check: check, retries: retries}
		msg, u, err := a.streamAttempt(ctx, req, &review)
		if review.err == nil {
			return msg, u, err
		}
		if ctx.Err() != nil {
			return message.Message{}, usage.Usage{}, ctx.Err()
		}
		if review.retry == "" {
			return message.Message{}, usage.Usage{}, review.err
		}
		if retries >= maxErrorRetries {
			return message.Message{}, usage.Usage{}, errRecoveryExhausted
		}
		a.builder.FinalizeAssistant()
		a.send(ui.CommandResult{Level: ui.LevelWarn, Message: fmt.Sprintf("Discarded partial reply. Retrying (%d): %s", retries+1, review.retry)})
		a.builder.StartAssistant()
		a.loop.streamStarted = false
		req.Messages = append(history, message.Message{Role: roles.User, Content: review.retry})
	}
}

func (a *Assistant) streamAttempt(ctx context.Context, req request.Request, review *streamReview) (message.Message, usage.Usage, error) {
	// Interrupt this request even if a provider wraps or ignores the callback error.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var firstText time.Duration
	reconnecting := false
	ctx = providers.WithRetryHandler(ctx, func(retry providers.RetryNotice) {
		reconnecting = true
		reason := "Provider unavailable"
		switch {
		case retry.Partial:
			review.reset()
			firstText = 0
			// Only the display has seen this attempt. History and tool execution
			// wait for a complete reply, so restart just the pending message.
			a.builder.FinalizeAssistant()
			a.builder.StartAssistant()
			a.loop.streamStarted = false
			reason = "Stream interrupted, restarting reply"
		case errors.Is(retry.Err, providers.ErrRateLimit):
			reason = "Rate limited"
		}
		a.send(ui.CommandResult{
			Level: ui.LevelWarn,
			Message: fmt.Sprintf("%s. Reconnecting %d/%d in %s…",
				reason, retry.Attempt, retry.MaxRetries, retry.Delay.Round(time.Millisecond)),
		})
	})

	started := time.Now()
	streamFunc := func(thinking, content string, done bool) error {
		if firstText == 0 && (thinking != "" || content != "") {
			firstText = time.Since(started)
		}
		if reconnecting {
			a.send(ui.CommandResult{Message: "Reconnected."})
			reconnecting = false
		}
		if err := review.observe(thinking, content, done); err != nil {
			cancel()
			return err
		}
		a.loop.streamStarted = true

		if thinking != "" {
			a.builder.AppendThinking(thinking)
		}

		if content != "" {
			a.builder.AppendContent(content)
		}

		return nil
	}

	msg, used, err := a.agent.Provider.Chat(ctx, req, streamFunc)
	if a.session.afterCompaction && err == nil && review.err == nil {
		a.session.afterCompaction = false
		first := "no text streamed"
		if firstText > 0 {
			first = fmt.Sprintf("first text in %s", firstText.Round(time.Millisecond))
		}
		a.reportCompaction(fmt.Sprintf("After compaction (%s) %s · %s", req.Model.Name, first, inputUsage(used)))
	}
	return msg, used, err
}

// streamReview samples contiguous blocks rather than invoking the interpreter
// per token. Check the same prefixes even when a provider batches many deltas.
type streamReview struct {
	check    injector.StreamCheck
	retries  int
	text     strings.Builder
	thinking bool
	checked  int
	retry    string
	err      error
}

func (r *streamReview) reset() {
	r.text.Reset()
	r.checked = 0
}

func (r *streamReview) observe(thinking, content string, done bool) error {
	if r.check == nil || r.err != nil {
		return r.err
	}
	if thinking != "" {
		r.append(thinking, true)
	}
	if content != "" && r.err == nil {
		r.append(content, false)
	}
	if done && r.err == nil {
		r.inspect(true)
	}
	return r.err
}

func (r *streamReview) append(text string, thinking bool) {
	if thinking != r.thinking {
		r.inspect(true)
		if r.err != nil {
			return
		}
		r.reset()
		r.thinking = thinking
	}
	r.text.WriteString(text)
	r.inspect(false)
}

func (r *streamReview) inspect(final bool) {
	const interval = 128
	text := r.text.String()
	for r.checked < len(text) {
		end := r.checked + interval
		if !final && end > len(text) {
			return
		}
		end = min(end, len(text))
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end++
		}
		r.checked = end
		result, err := r.check(sdk.StreamContext{Text: text[:end], Thinking: r.thinking, Retries: r.retries})
		switch {
		case err != nil:
			r.err = err
		case result.Stop != "":
			r.err = fmt.Errorf("%w: %s", ErrPolicyStopped, result.Stop)
		case result.Exhausted != "":
			r.err = fmt.Errorf("%w: %s", errRecoveryExhausted, result.Exhausted)
		case result.Retry != "":
			r.retry = result.Retry
			r.err = errors.New("stream restart requested")
		default:
			continue
		}
		return
	}
}
