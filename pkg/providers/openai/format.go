package openai

import (
	"fmt"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/idelchi/aura/pkg/llm/responseformat"
)

// ChatResponseFormat converts an Aura format to the OpenAI-compatible chat contract.
func ChatResponseFormat(format *responseformat.ResponseFormat) (openai.ChatCompletionNewParamsResponseFormatUnion, error) {
	var result openai.ChatCompletionNewParamsResponseFormatUnion
	if format == nil || format.Type == "" {
		return result, nil
	}
	switch format.Type {
	case responseformat.Text:
		result.OfText = &shared.ResponseFormatTextParam{}
	case responseformat.JSONObject:
		result.OfJSONObject = &shared.ResponseFormatJSONObjectParam{}
	case responseformat.JSONSchema:
		if format.Schema == nil {
			return result, fmt.Errorf("json_schema response format requires a schema")
		}
		result.OfJSONSchema = &shared.ResponseFormatJSONSchemaParam{
			JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{
				Name: format.EffectiveName(), Schema: format.Schema, Strict: param.NewOpt(format.Strict),
			},
		}
	default:
		return result, fmt.Errorf("unsupported response format %q", format.Type)
	}
	return result, nil
}

// ResponseFormatOptions preserves streaming while constraining the provider's output.
func ResponseFormatOptions(format *responseformat.ResponseFormat, responsesAPI bool) ([]option.RequestOption, error) {
	chat, err := ChatResponseFormat(format)
	if err != nil || format == nil || format.Type == "" {
		return nil, err
	}
	if !responsesAPI {
		return []option.RequestOption{option.WithJSONSet("response_format", chat)}, nil
	}
	result := responses.ResponseFormatTextConfigUnionParam{OfText: chat.OfText, OfJSONObject: chat.OfJSONObject}
	if chat.OfJSONSchema != nil {
		result.OfJSONSchema = &responses.ResponseFormatTextJSONSchemaConfigParam{
			Name: format.EffectiveName(), Schema: format.Schema, Strict: param.NewOpt(format.Strict),
		}
	}
	return []option.RequestOption{option.WithJSONSet("text.format", result)}, nil
}
