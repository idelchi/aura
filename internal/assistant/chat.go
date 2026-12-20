package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/providers"
	"github.com/idelchi/aura/pkg/truncate"
	"github.com/idelchi/aura/sdk"
)

// chat sends the current message history to the provider and returns the response.
func (a *Assistant) chat(ctx context.Context) (message.Message, error) {
	if _, err := a.ResolveModel(ctx, "chat", a.agent, &a.resolved.model); err != nil {
		return message.Message{}, err
	}

	// Error when context length is unknown and no absolute fallback is configured.
	// Without either, compaction cannot function and the session will eventually hit the
	// provider's hard context limit with no recovery. Skip for noop provider (returns zero
	// context by design — safe for --dry=noop).
	if a.noopProvider == nil && a.ContextLength() == 0 && a.cfg.Features.Compaction.MaxTokens == 0 {
		return message.Message{}, fmt.Errorf(
			"model %q reports no context length and no compaction.max_tokens configured — "+
				"set context: in your agent config or compaction.max_tokens in features",
			a.resolved.model.Deref().Name)
	}

	a.WireEstimation()

	if a.agent.Thinking != thinking.Keep {
		debug.Log("[chat] manageThinking mode=%q", a.agent.Thinking)

		if err := a.manageThinking(ctx); err != nil {
			debug.Log("[chat] manageThinking error: %v", err)

			return message.Message{}, fmt.Errorf("manage thinking: %w", err)
		}
	}

	history := a.builder.History().ForLLM()

	// Apply one-turn system prompt appendages from BeforeChat plugins.
	if len(a.loop.appendSystem) > 0 && len(history) > 0 && history[0].IsSystem() {
		extra := strings.Join(a.loop.appendSystem, "\n\n")

		history[0].Content = history[0].Content + "\n\n" + extra

		history[0].Tokens.Total += a.estimator.Estimate(ctx, extra)

		a.loop.appendSystem = nil
	}

	agentTools := a.loop.filterTools(a.agent.Tools)

	// TransformMessages hook pipeline: let plugins modify the message array before the LLM call.
	// Ephemeral — builder history is untouched. Plugins re-apply all transforms every turn.
	if a.tools.injectors.HasTransformers() {
		sdkMsgs := toSDKMessages(history)
		state := a.InjectorState()
		transformed := a.tools.injectors.RunTransformMessages(ctx, state, sdkMsgs)

		if err := sdk.ValidateTransformed(transformed); err != nil {
			debug.Log("[chat] transform validation failed: %v, using original", err)
		} else {
			history = applyTransform(history, transformed)

			debug.Log("[chat] TransformMessages applied: %d → %d messages", len(sdkMsgs), len(transformed))
		}
	}

	history = history.WithToolImages(a.visionRoute().Native)
	tools := agentTools.Schemas()

	req := a.agent.Model.Request(a.resolved.model.Deref())
	req.Messages = history
	req.Tools = tools
	req.ResponseFormat = a.agent.ResponseFormat

	lastRole := "none"

	if len(history) > 0 {
		lastRole = string(history[len(history)-1].Role)
	}

	debug.Log(
		"[chat] model=%s messages=%d tools=%d toolsFilter=%v lastRole=%s contextLength=%d resolvedContextLength=%d",
		a.resolved.model.Deref().Name,
		len(history),
		len(req.Tools),
		a.loop.toolsFilters,
		lastRole,
		a.agent.Model.Context,
		int(a.resolved.model.Deref().ContextLength),
	)

	reconnecting := false
	ctx = providers.WithRetryHandler(ctx, func(retry providers.RetryNotice) {
		reconnecting = true
		reason := "Provider unavailable"
		switch {
		case retry.Partial:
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

	streamFunc := func(thinking, content string, done bool) error {
		if reconnecting {
			a.send(ui.CommandResult{Message: "Reconnected."})
			reconnecting = false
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

	previousInputTokens := a.tokens.lastInput

	response, usageData, err := a.agent.Provider.Chat(ctx, req, streamFunc)
	if err != nil {
		debug.Log("[chat] error: %v", err)

		return message.Message{}, err
	}

	debug.Log(
		"[chat] response content=%q thinking_len=%d tool_calls=%d usage_in=%d usage_out=%d cache_read=%d cache_write=%d",
		truncate.Truncate(
			response.Content,
			200,
		),
		len(response.Thinking),
		len(response.Calls),
		usageData.Input,
		usageData.Output,
		usageData.Cache.Read,
		usageData.Cache.Write,
	)

	// Differences between filtered and full tool schemas aren't tool output.
	filtered := len(a.loop.toolsFilters) > 0
	if !filtered && usageData.Input > 0 {
		if !a.tokens.filtered && a.tokens.lastAPIInput > 0 {
			delta := usageData.Input - a.tokens.lastAPIInput - a.tokens.lastOutput
			if delta > 0 {
				a.builder.BackfillToolTokens(delta)
				debug.Log("[chat] backfilled tool tokens: delta=%d", delta)
			}
		}

		// Charge only the residual after correcting tool estimates. The latest
		// request captures the overhead of the history we actually have now.
		estimated := a.builder.History().TokensForEstimation() + a.resolved.schemaTokens
		a.tokens.overhead = max(0, usageData.Input-estimated)
	}

	// Providers may count reasoning even when they return only a summary.
	thinkingTokens := usageData.Reasoning
	if thinkingTokens == 0 {
		thinkingTokens = a.estimator.Estimate(ctx, response.Thinking)
	}
	contentTokens := a.estimator.Estimate(ctx, response.Content)
	toolsTokens := 0
	if len(response.Calls) > 0 {
		toolsTokens = max(usageData.Output-contentTokens-thinkingTokens, 0)
	}

	response.Tokens = message.Tokens{
		Total:    usageData.Output,
		Content:  contentTokens,
		Thinking: thinkingTokens,
		Tools:    toolsTokens,
	}

	debug.Log("[chat] response tokens: %s", response.Tokens)

	// Accumulate token usage
	a.session.usage.Add(usageData)

	a.tokens.lastInput = usageData.Input
	a.tokens.lastOutput = usageData.Output
	a.tokens.lastAPIInput = usageData.Input
	a.tokens.filtered = filtered

	// When tools are temporarily disabled by an injector, the API-reported input
	// tokens exclude tool schemas — deflating the count. Preserve the previous
	// accurate baseline and add only what the LLM just generated.
	// When previousInputTokens == 0 (after Compact() or first turn), keep the
	// API value — a deflated input is a much smaller error than 0 + Output.
	if filtered && previousInputTokens > 0 {
		a.tokens.lastInput = previousInputTokens + usageData.Output
	}

	a.session.stats.RecordTokens(usageData)

	return response, nil
}
