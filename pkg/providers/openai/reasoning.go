package openai

import (
	"encoding/json"
	"strings"

	"charm.land/fantasy"
	fantasyopenai "charm.land/fantasy/providers/openai"
	"github.com/openai/openai-go/v3"

	"github.com/idelchi/aura/pkg/wildcard"
)

// reasoningPrompt keeps Fantasy's conversion and attaches reasoning only to
// the assistant message that produced it. One input can yield zero or several
// wire messages, so matching the two slices by index would misplace traces.
func reasoningPrompt(models []string) fantasyopenai.LanguageModelToPromptFunc {
	return func(prompt fantasy.Prompt, provider, model string) ([]openai.ChatCompletionMessageParamUnion, []fantasy.CallWarning) {
		if !wildcard.MatchAny(model, models...) {
			return fantasyopenai.DefaultToPrompt(prompt, provider, model)
		}

		messages := make([]openai.ChatCompletionMessageParamUnion, 0, len(prompt))
		var warnings []fantasy.CallWarning
		for i, msg := range prompt {
			parts, notes := fantasyopenai.DefaultToPrompt(prompt[i:i+1], provider, model)
			if len(parts) == 1 && parts[0].OfAssistant != nil {
				var text strings.Builder
				for _, part := range msg.Content {
					if reasoning, ok := fantasy.AsMessagePart[fantasy.ReasoningPart](part); ok {
						text.WriteString(reasoning.Text)
					}
				}
				if text.Len() != 0 {
					parts[0].OfAssistant.SetExtraFields(map[string]any{"reasoning_content": text.String()})
				}
			}
			messages = append(messages, parts...)
			warnings = append(warnings, notes...)
		}
		return messages, warnings
	}
}

// streamReasoning preserves the reasoning_content extension emitted by local
// OpenAI-compatible Chat Completions servers and gateways.
func streamReasoning(chunk openai.ChatCompletionChunk, yield func(fantasy.StreamPart) bool, state map[string]any) (map[string]any, bool) {
	if len(chunk.Choices) == 0 {
		return state, true
	}
	var delta struct {
		Content string `json:"reasoning_content"`
	}
	if err := json.Unmarshal([]byte(chunk.Choices[0].Delta.RawJSON()), &delta); err != nil || delta.Content == "" {
		return state, true
	}
	return state, yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeReasoningDelta, ID: chunk.ID, Delta: delta.Content})
}
