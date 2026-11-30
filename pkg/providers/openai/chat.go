package openai

import (
	"context"
	"fmt"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers/adapter"

	"charm.land/fantasy"
	fantasyopenai "charm.land/fantasy/providers/openai"
)

// Chat sends a streaming request via Fantasy using the Responses API.
func (c *Client) Chat(
	ctx context.Context,
	req request.Request,
	streamFunc stream.Func,
) (message.Message, usage.Usage, error) {
	lm, err := c.LanguageModel(ctx, req)
	if err != nil {
		return message.Message{}, usage.Usage{}, adapter.MapError(err)
	}

	call := adapter.ToCall(req.Messages, req.Tools, true)
	adapter.SetGeneration(&call, req.Generation)

	opts, err := buildProviderOptions(req, c.ResponsesAPI(req.Model.Name))
	if err != nil {
		return message.Message{}, usage.Usage{}, err
	}

	call.ProviderOptions = opts

	iter, err := lm.Stream(ctx, call)
	if err != nil {
		return message.Message{}, usage.Usage{}, adapter.MapError(err)
	}

	msg, u, err := adapter.StreamToMessage(iter, streamFunc, fantasyopenai.Name)
	if err != nil {
		return msg, u, adapter.MapError(err)
	}

	return msg, u, nil
}

// buildProviderOptions sets OpenAI-specific options (reasoning effort, store).
// Fantasy requires a different option type for each API.
func buildProviderOptions(req request.Request, responsesAPI bool) (fantasy.ProviderOptions, error) {
	opts := &fantasyopenai.ProviderOptions{}

	hasOpts := false

	if req.Think != nil {
		effort, ok, err := reasoningEffort(req.Think)
		if err != nil {
			return nil, err
		}

		if ok {
			opts.ReasoningEffort = &effort
			hasOpts = true
		}
	}

	if req.Store != nil {
		opts.Store = req.Store
		hasOpts = true
	}

	if !hasOpts {
		return fantasy.ProviderOptions{}, nil
	}

	if responsesAPI {
		return fantasy.ProviderOptions{fantasyopenai.Name: &fantasyopenai.ResponsesProviderOptions{ReasoningEffort: opts.ReasoningEffort, Store: opts.Store}}, nil
	}
	return fantasy.ProviderOptions{fantasyopenai.Name: opts}, nil
}

func reasoningEffort(value *thinking.Value) (fantasyopenai.ReasoningEffort, bool, error) {
	if value == nil || value.IsUnset() || value.IsAuto() {
		return "", false, nil
	}

	if value.IsOn() {
		return fantasyopenai.ReasoningEffortMedium, true, nil
	}

	if value.IsOff() {
		return fantasyopenai.ReasoningEffortNone, true, nil
	}

	effort, ok := value.Effort()
	if !ok {
		return "", false, nil
	}

	switch effort {
	case thinking.None, thinking.Minimal, thinking.Low, thinking.Medium, thinking.High, thinking.XHigh, thinking.Max:
		return fantasyopenai.ReasoningEffort(effort), true, nil
	default:
		return "", false, fmt.Errorf("openai thinking effort %q is not supported", effort)
	}
}
