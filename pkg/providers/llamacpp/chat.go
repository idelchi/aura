package llamacpp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/responseformat"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers"
)

// deltaWithReasoning extends the streaming delta with reasoning_content (Qwen3, DeepSeek).
type deltaWithReasoning struct {
	ReasoningContent string `json:"reasoning_content"`
}

// Chat sends a Chat Completions request with streaming support.
// Overrides the inherited openai.Client.Chat() which uses Fantasy + Responses API.
// LlamaCPP uses the Chat Completions API directly via the OpenAI SDK, with
// support for reasoning_content (used by Qwen3, DeepSeek models).
func (c *Client) Chat(
	ctx context.Context,
	req request.Request,
	streamFunc stream.Func,
) (message.Message, usage.Usage, error) {
	params := toChatParams(req)

	// The factory's RetryProvider owns Chat retry timing and limits.
	s := c.Client.Client.Chat.Completions.NewStreaming(ctx, params, option.WithMaxRetries(0))
	defer s.Close()

	acc := openai.ChatCompletionAccumulator{}

	var (
		toolCalls []call.Call
		reasoning strings.Builder
	)

	for s.Next() {
		chunk := s.Current()
		acc.AddChunk(chunk)

		if tool, ok := acc.JustFinishedToolCall(); ok {
			tc, err := toolCallToCommon(tool)
			if err != nil {
				return message.Message{}, usage.Usage{}, err
			}

			toolCalls = append(toolCalls, tc)
		}

		if len(chunk.Choices) > 0 {
			delta := chunk.Choices[0].Delta

			// Extract reasoning_content from raw JSON (Qwen3, DeepSeek).
			if raw := delta.RawJSON(); raw != "" {
				var dr deltaWithReasoning

				if json.Unmarshal([]byte(raw), &dr) == nil && dr.ReasoningContent != "" {
					reasoning.WriteString(dr.ReasoningContent)

					if streamFunc != nil {
						if err := streamFunc(dr.ReasoningContent, "", false); err != nil {
							return message.Message{}, usage.Usage{}, err
						}
					}
				}
			}

			if delta.Content != "" && streamFunc != nil {
				if err := streamFunc("", delta.Content, false); err != nil {
					return message.Message{}, usage.Usage{}, err
				}
			}
		}
	}

	if err := s.Err(); err != nil {
		if isToolParseError(err) {
			return message.Message{}, usage.Usage{}, fmt.Errorf("%w: %w", tool.ErrToolCallParse, err)
		}

		return message.Message{}, usage.Usage{}, c.inferenceError(err)
	}

	// A stream that ends without a finish reason was cut off (cancellation or a dropped
	// connection): its content may be partial and an unfinished tool call is lost.
	if len(acc.Choices) == 0 || acc.Choices[0].FinishReason == "" {
		if err := ctx.Err(); err != nil {
			return message.Message{}, usage.Usage{}, err
		}

		return message.Message{}, usage.Usage{}, providers.WrapNetworkError(errors.New("llama.cpp response stream ended before completion"))
	}

	if streamFunc != nil {
		if err := streamFunc("", "", true); err != nil {
			return message.Message{}, usage.Usage{}, err
		}
	}

	var content string

	if len(acc.Choices) > 0 {
		content = acc.Choices[0].Message.Content
	}

	msg := message.Message{
		Role:     roles.Assistant,
		Content:  content,
		Thinking: reasoning.String(),
		Calls:    toolCalls,
		Finish:   toFinish(acc.Choices[0].FinishReason),
	}

	u := usage.Usage{
		Input:     int(acc.Usage.PromptTokens),
		Output:    int(acc.Usage.CompletionTokens),
		Reasoning: int(acc.Usage.CompletionTokensDetails.ReasoningTokens),
		Cache:     usage.Cache{Read: int(acc.Usage.PromptTokensDetails.CachedTokens)},
	}

	return msg, u, nil
}

// toFinish normalizes a Chat Completions finish_reason; "length" means generation stopped
// at a token limit.
func toFinish(reason string) message.Finish {
	switch reason {
	case "stop":
		return message.FinishStop
	case "length":
		return message.FinishLength
	case "tool_calls", "function_call":
		return message.FinishToolCalls
	case "content_filter":
		return message.FinishContentFilter
	case "":
		return message.FinishUnreported
	default:
		return message.FinishOther
	}
}

// isToolParseError recognizes llama.cpp's generated-response parser failure.
// It can arrive as either an HTTP error or an error event in a successful stream.
// Other server and transport failures must not trigger tool-format correction.
func isToolParseError(err error) bool {
	return strings.Contains(err.Error(), "The model produced output that does not match the expected peg-native format")
}

// toChatParams converts an aura request to OpenAI Chat Completions format.
func toChatParams(req request.Request) openai.ChatCompletionNewParams {
	msgs := make([]openai.ChatCompletionMessageParamUnion, 0, len(req.Messages))

	for _, msg := range req.Messages {
		msgs = append(msgs, toAPIMessage(msg))
	}

	params := openai.ChatCompletionNewParams{
		Model:    req.Model.Name,
		Messages: msgs,
		StreamOptions: openai.ChatCompletionStreamOptionsParam{
			IncludeUsage: param.NewOpt(true),
		},
	}

	if len(req.Tools) > 0 {
		tools := make([]openai.ChatCompletionToolUnionParam, len(req.Tools))
		for i, s := range req.Tools {
			tools[i] = openai.ChatCompletionToolUnionParam{
				OfFunction: &openai.ChatCompletionFunctionToolParam{
					Function: shared.FunctionDefinitionParam{
						Name:        s.Name,
						Description: param.NewOpt(s.Description),
						Parameters:  providers.BuildParametersMap(s.Parameters, true),
					},
				},
			}
		}

		params.Tools = tools
		if req.DisableToolCalls {
			params.ToolChoice.OfAuto = param.NewOpt("none")
		}
	}

	if format := req.ResponseFormat; format != nil {
		switch format.Type {
		case responseformat.Text:
			params.ResponseFormat.OfText = &shared.ResponseFormatTextParam{}
		case responseformat.JSONObject:
			params.ResponseFormat.OfJSONObject = &shared.ResponseFormatJSONObjectParam{}
		case responseformat.JSONSchema:
			params.ResponseFormat.OfJSONSchema = &shared.ResponseFormatJSONSchemaParam{
				JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:   format.EffectiveName(),
					Schema: format.Schema,
					Strict: param.NewOpt(format.Strict),
				},
			}
		}
	}

	extra := map[string]any{"reasoning_format": "auto"}
	if value := req.Think; value != nil && !value.IsUnset() && !value.IsAuto() {
		enabled := !value.IsOff()
		if effort, ok := value.Effort(); ok {
			params.ReasoningEffort = shared.ReasoningEffort(effort)
			enabled = effort != thinking.None
		}
		extra["chat_template_kwargs"] = map[string]any{"enable_thinking": enabled}
	}
	if g := req.Generation; g != nil {
		if g.ThinkBudget != nil {
			extra["thinking_budget_tokens"] = *g.ThinkBudget
		}
		if g.TopK != nil {
			extra["top_k"] = *g.TopK
		}
	}
	params.SetExtraFields(extra)

	if g := req.Generation; g != nil {
		if g.Temperature != nil {
			params.Temperature = param.NewOpt(float64(*g.Temperature))
		}

		if g.TopP != nil {
			params.TopP = param.NewOpt(float64(*g.TopP))
		}

		if g.MaxOutputTokens != nil {
			params.MaxTokens = param.NewOpt(int64(*g.MaxOutputTokens))
		}

		if g.FrequencyPenalty != nil {
			params.FrequencyPenalty = param.NewOpt(float64(*g.FrequencyPenalty))
		}

		if g.PresencePenalty != nil {
			params.PresencePenalty = param.NewOpt(float64(*g.PresencePenalty))
		}

		if g.Stop != nil {
			params.Stop = openai.ChatCompletionNewParamsStopUnion{OfStringArray: g.Stop}
		}

		if g.Seed != nil {
			params.Seed = param.NewOpt(int64(*g.Seed))
		}
	}

	return params
}

// toAPIMessage converts an aura message to OpenAI Chat Completions format.
func toAPIMessage(msg message.Message) openai.ChatCompletionMessageParamUnion {
	switch msg.Role {
	case roles.System:
		return openai.SystemMessage(msg.Content)
	case roles.User:
		if len(msg.Images) > 0 {
			parts := make([]openai.ChatCompletionContentPartUnionParam, 0, len(msg.Images)+1)
			if msg.Content != "" {
				parts = append(parts, openai.TextContentPart(msg.Content))
			}

			for _, img := range msg.Images {
				parts = append(parts, openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{
					URL: img.DataURL(),
				}))
			}

			return openai.UserMessage(parts)
		}

		return openai.UserMessage(msg.Content)
	case roles.Assistant:
		assistant := openai.AssistantMessage(msg.Content)
		if msg.Thinking != "" {
			assistant.OfAssistant.SetExtraFields(map[string]any{"reasoning_content": msg.Thinking})
		}

		if len(msg.Calls) > 0 {
			toolCalls := make([]openai.ChatCompletionMessageToolCallUnionParam, len(msg.Calls))
			for i, tc := range msg.Calls {
				argsJSON, _ := json.Marshal(tc.Arguments)

				toolCalls[i] = openai.ChatCompletionMessageToolCallUnionParam{
					OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
						ID: tc.ID,
						Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
							Name:      tc.Name,
							Arguments: string(argsJSON),
						},
					},
				}
			}

			assistant.OfAssistant.ToolCalls = toolCalls
		}

		return assistant
	case roles.Tool:
		return openai.ToolMessage(msg.Content, msg.ToolCallID)
	default:
		return openai.UserMessage(msg.Content)
	}
}

// toolCallToCommon converts an accumulated OpenAI tool call to aura's common format.
func toolCallToCommon(tc openai.FinishedChatCompletionToolCall) (call.Call, error) {
	var args map[string]any

	if tc.Arguments != "" {
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err != nil {
			return call.Call{}, fmt.Errorf("%w: decoding arguments for %s: %w", tool.ErrToolCallParse, tc.Name, err)
		}
	}

	return call.Call{
		ID:        tc.ID,
		Name:      tc.Name,
		Arguments: args,
	}, nil
}
