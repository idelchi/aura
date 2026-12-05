package anthropic

import (
	"context"
	"fmt"
	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/idelchi/aura/pkg/llm/responseformat"

	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers/adapter"

	"charm.land/fantasy"
	fanthropic "charm.land/fantasy/providers/anthropic"
)

// Chat sends a streaming chat completion request to the Anthropic API.
func (c *Client) Chat(
	ctx context.Context,
	req request.Request,
	streamFunc stream.Func,
) (message.Message, usage.Usage, error) {
	if req.Think != nil && req.Think.Bool() && !req.Think.IsAuto() && req.Generation != nil && req.Generation.Temperature != nil {
		debug.Log("[anthropic] thinking enabled — ignoring temperature=%.2f (requires 1.0)",
			*req.Generation.Temperature)
	}

	lm, err := c.Fantasy.LanguageModel(ctx, req.Model.Name)
	if err != nil {
		return message.Message{}, usage.Usage{}, adapter.MapError(err)
	}

	call := adapter.ToCall(req.Messages, req.Tools, true)

	// Thinking disables temperature — don't set it via SetGeneration.
	if req.Think == nil || !req.Think.Bool() || req.Think.IsAuto() {
		adapter.SetGeneration(&call, req.Generation)
	} else if req.Generation != nil {
		// Apply all generation params except temperature when thinking is enabled.
		gen := *req.Generation

		gen.Temperature = nil
		adapter.SetGeneration(&call, &gen)
	}

	opts, err := buildProviderOptions(req)
	if err != nil {
		return message.Message{}, usage.Usage{}, err
	}

	call.ProviderOptions = opts

	iter, err := lm.Stream(ctx, call)
	if err != nil {
		return message.Message{}, usage.Usage{}, adapter.MapError(err)
	}

	msg, u, err := adapter.StreamToMessage(iter, streamFunc, fanthropic.Name)
	if err != nil {
		return msg, u, adapter.MapError(err)
	}

	return msg, u, nil
}

// buildProviderOptions sets Anthropic caching, thinking and structured output options.
func buildProviderOptions(req request.Request) (fantasy.ProviderOptions, error) {
	opts := &fanthropic.ProviderOptions{ExtraBody: make(map[string]any)}
	if req.Cache == nil || *req.Cache {
		opts.ExtraBody["cache_control"] = sdk.NewCacheControlEphemeralParam()
	}
	result := fantasy.ProviderOptions{fanthropic.Name: opts}
	if format := req.ResponseFormat; format != nil {
		switch format.Type {
		case "", responseformat.Text:
		case responseformat.JSONSchema:
			if format.Schema == nil {
				return nil, fmt.Errorf("json_schema response format requires a schema")
			}
			opts.ExtraBody["output_config.format"] = sdk.JSONOutputFormatParam{Schema: format.Schema}
		default:
			return nil, fmt.Errorf("anthropic response format %q is not supported; use json_schema", format.Type)
		}
	}
	if req.Think == nil || req.Think.IsUnset() || req.Think.IsAuto() || req.Think.IsOff() {
		if len(opts.ExtraBody) == 0 {
			return fantasy.ProviderOptions{}, nil
		}
		return result, nil
	}

	if req.Generation != nil && req.Generation.ThinkBudget != nil {
		opts.Thinking = &fanthropic.ThinkingProviderOption{
			BudgetTokens: int64(*req.Generation.ThinkBudget),
		}
	} else {
		effort, ok, err := anthropicEffort(req.Think)
		if err != nil {
			return nil, err
		}

		if !ok {
			if len(opts.ExtraBody) == 0 {
				return fantasy.ProviderOptions{}, nil
			}
			return result, nil
		}

		opts.Effort = &effort
	}

	return result, nil
}

func anthropicEffort(value *thinking.Value) (fanthropic.Effort, bool, error) {
	if value == nil || value.IsAuto() || value.IsOn() {
		return fanthropic.EffortHigh, true, nil
	}

	effort, ok := value.Effort()
	if !ok {
		return fanthropic.EffortHigh, true, nil
	}

	switch effort {
	case thinking.None:
		return "", false, nil
	case thinking.Low, thinking.Medium, thinking.High, thinking.XHigh, thinking.Max:
		return fanthropic.Effort(effort), true, nil
	case thinking.Minimal:
		return "", false, fmt.Errorf("anthropic thinking effort %q is not supported", effort)
	default:
		return "", false, fmt.Errorf("anthropic thinking effort %q is not supported", effort)
	}
}
