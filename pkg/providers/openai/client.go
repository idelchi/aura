package openai

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"

	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/providers/transport"
	"github.com/idelchi/aura/pkg/wildcard"

	"charm.land/fantasy"
	fantasyopenai "charm.land/fantasy/providers/openai"
)

// Client wraps the OpenAI SDK client with Fantasy for chat.
type Client struct {
	openai.Client

	HTTPClient *http.Client

	SessionHeader string
	SessionModels []string

	Fantasy        fantasy.Provider
	FantasyOptions []fantasyopenai.Option
	ResponsesAPI   func(string) bool
}

const defaultBaseURL = "https://api.openai.com/v1"

// New creates an OpenAI-compatible client for the given base URL, token, and response timeout.
// If baseURL is empty, defaults to the OpenAI API.
func New(baseURL, token string, timeout time.Duration, headers map[string]string, api string, reasoningContentModels ...string) *Client {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}

	opts := []transport.Option{transport.WithTimeout(timeout)}

	if token != "" {
		opts = append(opts, transport.WithToken(token))
	}

	tr := transport.New(opts...)

	httpClient := &http.Client{Transport: tr}

	sdkOpts := []option.RequestOption{
		option.WithBaseURL(baseURL),
		option.WithHTTPClient(httpClient),
	}

	if token != "" {
		sdkOpts = append(sdkOpts, option.WithAPIKey(token))
	}
	for name, value := range headers {
		sdkOpts = append(sdkOpts, option.WithHeader(name, value))
	}

	// Use the same route for Fantasy, provider options and structured output.
	responsesAPI := func(model string) bool {
		if wildcard.MatchAny(model, reasoningContentModels...) {
			return false
		}
		if api != "" {
			return api == "responses"
		}
		return fantasyopenai.IsResponsesModel(model)
	}
	fpOpts := []fantasyopenai.Option{
		fantasyopenai.WithHTTPClient(httpClient),
		fantasyopenai.WithBaseURL(baseURL),
		fantasyopenai.WithUseResponsesAPI(),
		fantasyopenai.WithResponsesAPIFunc(responsesAPI),
		fantasyopenai.WithHeaders(headers),
		fantasyopenai.WithLanguageModelOptions(
			fantasyopenai.WithLanguageModelStreamExtraFunc(streamReasoning),
			fantasyopenai.WithLanguageModelToPromptFunc(reasoningPrompt(reasoningContentModels)),
		),
	}

	if token != "" {
		fpOpts = append(fpOpts, fantasyopenai.WithAPIKey(token))
	}

	fp, err := fantasyopenai.New(fpOpts...)
	if err != nil {
		debug.Log("[openai] fantasy provider init: %v", err)
	}

	debug.Log("[openai] initialized (url=%s)", baseURL)

	return &Client{
		Client:         openai.NewClient(sdkOpts...),
		HTTPClient:     httpClient,
		Fantasy:        fp,
		FantasyOptions: fpOpts,
		ResponsesAPI:   responsesAPI,
	}
}

// Stream applies request-local extensions without changing the shared client.
func (c *Client) Stream(ctx context.Context, req request.Request, call fantasy.Call) (fantasy.StreamResponse, error) {
	provider := c.Fantasy
	responses := c.ResponsesAPI(req.Model.Name)
	sdkOpts, err := ResponseFormatOptions(req.ResponseFormat, responses)
	if err != nil {
		return nil, err
	}
	if c.SessionHeader != "" && req.SessionID != "" && (len(c.SessionModels) == 0 || wildcard.MatchAny(req.Model.Name, c.SessionModels...)) {
		sdkOpts = append(sdkOpts, option.WithHeader(c.SessionHeader, req.SessionID))
	}
	if responses {
		sdkOpts = append(sdkOpts, option.WithMiddleware(reasoningStream))
		// Fantasy filters reasoning options by model name, which excludes gateway aliases.
		if opts, ok := call.ProviderOptions[fantasyopenai.Name].(*fantasyopenai.ResponsesProviderOptions); ok && opts.ReasoningEffort != nil {
			sdkOpts = append(sdkOpts, option.WithJSONSet("reasoning.effort", *opts.ReasoningEffort))
		}
	}
	if g := req.Generation; g != nil {
		if g.ThinkBudget != nil {
			sdkOpts = append(sdkOpts, option.WithJSONSet("thinking_budget_tokens", *g.ThinkBudget))
		}
		// Fantasy omits these Chat Completions settings, including the
		// top_k extension supported by local inference servers.
		if !responses {
			if g.TopK != nil {
				sdkOpts = append(sdkOpts, option.WithJSONSet("top_k", *g.TopK))
			}
			if g.Seed != nil {
				sdkOpts = append(sdkOpts, option.WithJSONSet("seed", *g.Seed))
			}
			if len(g.Stop) > 0 {
				sdkOpts = append(sdkOpts, option.WithJSONSet("stop", g.Stop))
			}
		}
	}
	if len(sdkOpts) > 0 {
		opts := append(slices.Clone(c.FantasyOptions), fantasyopenai.WithSDKOptions(sdkOpts...))
		var err error
		provider, err = fantasyopenai.New(opts...)
		if err != nil {
			return nil, err
		}
	}
	lm, err := provider.LanguageModel(ctx, req.Model.Name)
	if err != nil {
		return nil, err
	}

	return lm.Stream(ctx, call)
}
