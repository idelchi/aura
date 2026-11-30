package openrouter

import (
	"context"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers/adapter"
	openaiProvider "github.com/idelchi/aura/pkg/providers/openai"

	"charm.land/fantasy"
	fantasyopenrouter "charm.land/fantasy/providers/openrouter"
)

// Chat sends a chat completion request via Fantasy with streaming support.
func (c *Client) Chat(
	ctx context.Context,
	req request.Request,
	streamFunc stream.Func,
) (message.Message, usage.Usage, error) {
	lm, err := c.fantasy.LanguageModel(ctx, req.Model.Name)
	if err != nil {
		return message.Message{}, usage.Usage{}, adapter.MapError(err)
	}

	call := adapter.ToCall(req.Messages, req.Tools, true)
	adapter.SetGeneration(&call, req.Generation)

	call.ProviderOptions, err = buildProviderOptions(req)
	if err != nil {
		return message.Message{}, usage.Usage{}, err
	}

	iter, err := lm.Stream(ctx, call)
	if err != nil {
		return message.Message{}, usage.Usage{}, adapter.MapError(err)
	}

	msg, u, err := adapter.StreamToMessage(iter, streamFunc, fantasyopenrouter.Name)
	if err != nil {
		return msg, u, adapter.MapError(err)
	}

	return msg, u, nil
}

// buildProviderOptions sets OpenRouter-specific options (reasoning).
func buildProviderOptions(req request.Request) (fantasy.ProviderOptions, error) {
	format, err := openaiProvider.ChatResponseFormat(req.ResponseFormat)
	if err != nil {
		return nil, err
	}
	opts := &fantasyopenrouter.ProviderOptions{}
	result := fantasy.ProviderOptions{fantasyopenrouter.Name: opts}
	if req.ResponseFormat != nil && req.ResponseFormat.Type != "" {
		opts.ExtraBody = map[string]any{"response_format": format}
	}
	if req.Think == nil || req.Think.IsUnset() || req.Think.IsOff() {
		if len(opts.ExtraBody) == 0 {
			return nil, nil
		}
		return result, nil
	}

	reasoning := &fantasyopenrouter.ReasoningOptions{
		Enabled: fantasy.Opt(true),
	}

	if req.Generation != nil && req.Generation.ThinkBudget != nil {
		reasoning.MaxTokens = fantasy.Opt(int64(*req.Generation.ThinkBudget))
	} else if effort, ok := req.Think.Effort(); ok {
		reasoningEffort := openRouterReasoningEffort(effort)

		reasoning.Effort = &reasoningEffort
	}

	opts.Reasoning = reasoning

	return result, nil
}

func openRouterReasoningEffort(effort thinking.Effort) fantasyopenrouter.ReasoningEffort {
	return fantasyopenrouter.ReasoningEffort(effort)
}
