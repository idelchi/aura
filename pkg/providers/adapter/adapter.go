// Package adapter bridges Aura's LLM types with Fantasy's unified provider abstraction.
// It converts requests, messages, tools, and streaming responses between the two systems.
package adapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/idelchi/aura/pkg/llm/generation"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/llm/usage"
	"github.com/idelchi/aura/pkg/providers"

	"charm.land/fantasy"
)

// ToCall converts Aura messages and tool schemas to a Fantasy Call.
// System messages are converted to Fantasy system messages within the Prompt.
// Provider-specific options (thinking, reasoning, store) are NOT set here — each
// provider adds them via Call.ProviderOptions after calling ToCall.
func ToCall(req request.Request, preserveToolOrder bool) fantasy.Call {
	prompt := make(fantasy.Prompt, 0, len(req.Messages))

	for _, msg := range req.Messages {
		prompt = append(prompt, ToMessage(msg))
	}

	call := fantasy.Call{
		Prompt: prompt,
		Tools:  ToTools(req.Tools, preserveToolOrder),
	}
	if req.DisableToolCalls && len(call.Tools) > 0 {
		call.ToolChoice = new(fantasy.ToolChoiceNone)
	}

	return call
}

// SetGeneration maps Aura's generation parameters onto a Fantasy Call.
func SetGeneration(c *fantasy.Call, gen *generation.Generation) {
	if gen == nil {
		return
	}

	if gen.Temperature != nil {
		c.Temperature = fantasy.Opt(*gen.Temperature)
	}

	if gen.TopP != nil {
		c.TopP = fantasy.Opt(*gen.TopP)
	}

	if gen.TopK != nil {
		c.TopK = fantasy.Opt(int64(*gen.TopK))
	}

	if gen.MaxOutputTokens != nil {
		c.MaxOutputTokens = fantasy.Opt(int64(*gen.MaxOutputTokens))
	}

	if gen.FrequencyPenalty != nil {
		c.FrequencyPenalty = fantasy.Opt(*gen.FrequencyPenalty)
	}

	if gen.PresencePenalty != nil {
		c.PresencePenalty = fantasy.Opt(*gen.PresencePenalty)
	}
}

// ToMessage converts a single Aura message to a Fantasy Message.
// For assistant messages, parts are ordered: ReasoningPart → TextPart → ToolCallPart(s).
func ToMessage(msg message.Message) fantasy.Message {
	var parts []fantasy.MessagePart

	switch msg.Role {
	case roles.System:
		parts = append(parts, fantasy.TextPart{Text: msg.Content})

	case roles.User:
		if msg.Content != "" {
			parts = append(parts, fantasy.TextPart{Text: msg.Content})
		}

		for _, img := range msg.Images {
			parts = append(parts, fantasy.FilePart{
				Data:      img.Data,
				MediaType: "image/jpeg",
			})
		}

	case roles.Assistant:
		if msg.Thinking != "" {
			parts = append(parts, fantasy.ReasoningPart{Text: msg.Thinking})
		}

		if msg.Content != "" {
			parts = append(parts, fantasy.TextPart{Text: msg.Content})
		}

		for _, c := range msg.Calls {
			argsJSON, _ := json.Marshal(c.Arguments)

			parts = append(parts, fantasy.ToolCallPart{
				ToolCallID: c.ID,
				ToolName:   c.Name,
				Input:      string(argsJSON),
			})
		}

	case roles.Tool:
		parts = append(parts, fantasy.ToolResultPart{
			ToolCallID: msg.ToolCallID,
			Output:     fantasy.ToolResultOutputContentText{Text: msg.Content},
		})

	default:
		if msg.Content != "" {
			parts = append(parts, fantasy.TextPart{Text: msg.Content})
		}
	}

	return fantasy.Message{
		Role:    fantasy.MessageRole(msg.Role),
		Content: parts,
	}
}

// ToTools converts Aura tool schemas to Fantasy FunctionTools.
func ToTools(schemas tool.Schemas, preserveOrder bool) []fantasy.Tool {
	if len(schemas) == 0 {
		return nil
	}

	tools := make([]fantasy.Tool, len(schemas))

	for i, s := range schemas {
		tools[i] = fantasy.FunctionTool{
			Name:        s.Name,
			Description: s.Description,
			InputSchema: providers.BuildParametersMap(s.Parameters, preserveOrder),
		}
	}

	return tools
}

// FromUsage normalizes Fantasy's provider-specific input accounting. OpenAI and
// OpenRouter subtract cache reads; Anthropic reports reads and writes separately.
// Google's prompt count already includes cached tokens.
func FromUsage(used fantasy.Usage, providerName string) usage.Usage {
	input, output := used.InputTokens, used.OutputTokens
	switch providerName {
	case "anthropic", "openai", "openrouter":
		input += used.CacheReadTokens + used.CacheCreationTokens
	case "google":
		// Gemini reports candidate and thought tokens separately.
		output += used.ReasoningTokens
	}
	return usage.Usage{
		Input:     int(input),
		Output:    int(output),
		Reasoning: int(used.ReasoningTokens),
		Cache:     usage.Cache{Read: int(used.CacheReadTokens), Write: int(used.CacheCreationTokens)},
	}
}

// StreamToMessage consumes a Fantasy stream, calls fn for incremental deltas,
// and returns the accumulated Aura message + usage.
// providerHint identifies the provider for thinking signatures and token accounting.
func StreamToMessage(
	streamIter func(func(fantasy.StreamPart) bool),
	fn stream.Func,
	providerHint string,
) (message.Message, usage.Usage, error) {
	var (
		content   strings.Builder
		thinking  strings.Builder
		calls     []call.Call
		u         usage.Usage
		signature string
		toolInput strings.Builder
		streamErr error
		finish    message.Finish
	)

	for part := range streamIter {
		switch part.Type {
		case fantasy.StreamPartTypeTextDelta:
			content.WriteString(part.Delta)

			if fn != nil {
				if err := fn("", part.Delta, false); err != nil {
					return message.Message{}, usage.Usage{}, err
				}
			}

		case fantasy.StreamPartTypeReasoningDelta:
			thinking.WriteString(part.Delta)

			if fn != nil {
				if err := fn(part.Delta, "", false); err != nil {
					return message.Message{}, usage.Usage{}, err
				}
			}

			// Extract ThinkingSignature from provider metadata
			if providerHint != "" && part.ProviderMetadata != nil {
				if sig := extractSignature(part.ProviderMetadata, providerHint); sig != "" {
					signature = sig
				}
			}

		case fantasy.StreamPartTypeToolInputStart:
			toolInput.Reset()

		case fantasy.StreamPartTypeToolInputDelta:
			toolInput.WriteString(part.ToolCallInput)

		case fantasy.StreamPartTypeToolCall:
			input := part.ToolCallInput
			if input == "" {
				input = toolInput.String()
			}

			var args map[string]any

			if input != "" {
				if err := json.Unmarshal([]byte(input), &args); err != nil {
					return message.Message{}, usage.Usage{}, fmt.Errorf("%w: %w", tool.ErrToolCallParse, err)
				}
			}

			calls = append(calls, call.Call{
				ID:        part.ID,
				Name:      part.ToolCallName,
				Arguments: args,
			})

			toolInput.Reset()

		case fantasy.StreamPartTypeFinish:
			u = FromUsage(part.Usage, providerHint)
			finish = ToFinish(part.FinishReason)

		case fantasy.StreamPartTypeError:
			streamErr = part.Error
		}
	}

	if streamErr != nil {
		return message.Message{}, usage.Usage{}, MapError(streamErr)
	}

	// Done signal
	if fn != nil {
		if err := fn("", "", true); err != nil {
			return message.Message{}, usage.Usage{}, err
		}
	}

	msg := message.Message{
		Role:              roles.Assistant,
		Content:           content.String(),
		Thinking:          thinking.String(),
		ThinkingSignature: signature,
		Calls:             calls,
		Finish:            finish,
	}

	return msg, u, nil
}

// ToFinish normalizes a Fantasy finish reason. Fantasy's "unknown" (no reason transmitted)
// stays unreported.
func ToFinish(reason fantasy.FinishReason) message.Finish {
	switch reason {
	case fantasy.FinishReasonStop:
		return message.FinishStop
	case fantasy.FinishReasonLength:
		return message.FinishLength
	case fantasy.FinishReasonToolCalls:
		return message.FinishToolCalls
	case fantasy.FinishReasonContentFilter:
		return message.FinishContentFilter
	case fantasy.FinishReasonError:
		return message.FinishError
	case fantasy.FinishReasonOther:
		return message.FinishOther
	default:
		return message.FinishUnreported
	}
}

// extractSignature pulls the ThinkingSignature from Fantasy's provider metadata.
// Each provider stores it differently — this tries the known formats.
// Since we can't import provider packages without creating a dependency,
// we use JSON round-trip to extract the Signature field generically.
func extractSignature(meta fantasy.ProviderMetadata, hint string) string {
	raw, ok := meta[hint]
	if !ok || raw == nil {
		return ""
	}

	data, err := json.Marshal(raw)
	if err != nil {
		return ""
	}

	var fields struct {
		Signature string `json:"signature"`
	}

	if err := json.Unmarshal(data, &fields); err != nil {
		return ""
	}

	return fields.Signature
}

// IsToolParseError recognizes llama.cpp's generated-response rejection in both
// HTTP errors and stream events, including those relayed by a gateway.
func IsToolParseError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "The model produced output that does not match the expected peg-native format")
}

// MapError converts Fantasy errors to Aura error sentinels.
func MapError(err error) error {
	if err == nil || errors.Is(err, tool.ErrToolCallParse) {
		return err
	}
	// Fantasy can wrap an in-stream rejection as a transport failure.
	// Give the model a correction instead of repeating the same prompt.
	if IsToolParseError(err) {
		return fmt.Errorf("%w: %w", tool.ErrToolCallParse, err)
	}
	if _, classified := errors.AsType[*providers.StatusError](err); classified || errors.Is(err, providers.ErrNetwork) {
		return err
	}

	// Fantasy may wrap transport errors in ProviderError with no HTTP status.
	// Inspect the whole cause chain before classifying response status codes.
	if providers.IsNetworkError(err) || fantasy.IsTransportError(err) {
		return providers.WrapNetworkError(err)
	}

	pe, ok := errors.AsType[*fantasy.ProviderError](err)
	if !ok {
		return err
	}

	if pe.IsContextTooLarge() {
		return providers.ErrContextExhausted
	}

	status := &providers.StatusError{Status: pe.StatusCode, Message: pe.Message, Err: err}

	switch {
	case pe.StatusCode == http.StatusTooManyRequests:
		return &providers.RateLimitError{
			RetryAfter: parseRetryAfter(pe),
			Err:        status,
		}
	case pe.StatusCode == http.StatusUnauthorized || pe.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %w", providers.ErrAuth, status)
	case pe.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: %w", providers.ErrModelUnavailable, status)
	case pe.StatusCode >= 500:
		return fmt.Errorf("%w: %w", providers.ErrServerError, status)
	case pe.StatusCode == http.StatusPaymentRequired:
		return fmt.Errorf("%w: %w", providers.ErrCreditExhausted, status)
	default:
		if strings.Contains(pe.Message, "content") && strings.Contains(pe.Message, "filter") {
			return fmt.Errorf("%w: %w", providers.ErrContentFilter, status)
		}
		if pe.IsRetryable() {
			return fmt.Errorf("%w: %w", providers.ErrServerError, status)
		}

		return fmt.Errorf("provider: %w", err)
	}
}

// parseRetryAfter extracts retry-after duration from a Fantasy ProviderError's headers.
func parseRetryAfter(pe *fantasy.ProviderError) time.Duration {
	headers := make(http.Header, len(pe.ResponseHeaders))
	for name, value := range pe.ResponseHeaders {
		headers.Set(name, value)
	}
	return providers.ParseRetryAfter(&http.Response{Header: headers})
}
