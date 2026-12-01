package openrouter

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/revrost/go-openrouter"

	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/providers/transport"

	"charm.land/fantasy"
	fantasyopenrouter "charm.land/fantasy/providers/openrouter"
)

// Client wraps the OpenRouter API client with Fantasy for chat.
type Client struct {
	*openrouter.Client

	fantasy fantasy.Provider

	mu           sync.Mutex
	cachedModels model.Models
}

// New creates an OpenRouter client with the given URL, token, and response timeout.
func New(endpoint, token string, timeout time.Duration) (*Client, error) {
	cfg := openrouter.DefaultConfig(token)

	if endpoint != "" {
		cfg.BaseURL = endpoint
	}
	baseURL, err := url.Parse(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("openrouter URL: %w", err)
	}
	if (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Hostname() == "" ||
		baseURL.User != nil || baseURL.RawQuery != "" || baseURL.ForceQuery || baseURL.Fragment != "" {
		return nil, errors.New("openrouter URL must be an absolute HTTP(S) base URL without credentials, query or fragment")
	}
	cfg.BaseURL = baseURL.String()

	opts := []transport.Option{transport.WithTimeout(timeout)}

	if token != "" {
		opts = append(opts, transport.WithToken(token))
	}

	httpClient := &http.Client{Transport: transport.New(opts...)}

	cfg.HTTPClient = httpClient

	// Fantasy exposes an HTTP client but no OpenRouter base-URL option.
	// Keep its protocol adapter and rewrite only its endpoint at the transport boundary.
	chatClient := httpClient
	if cfg.BaseURL != fantasyopenrouter.DefaultURL {
		source, err := url.Parse(fantasyopenrouter.DefaultURL)
		if err != nil {
			return nil, fmt.Errorf("fantasy openrouter URL: %w", err)
		}
		chatClient = &http.Client{Transport: &endpointTransport{
			base: httpClient.Transport, source: source, target: baseURL,
		}}
	}

	// Fantasy provider for Chat (streaming)
	fpOpts := []fantasyopenrouter.Option{
		fantasyopenrouter.WithHTTPClient(chatClient),
	}

	if token != "" {
		fpOpts = append(fpOpts, fantasyopenrouter.WithAPIKey(token))
	}

	fp, err := fantasyopenrouter.New(fpOpts...)
	if err != nil {
		return nil, err
	}

	debug.Log("[openrouter] initialized (url=%s)", cfg.BaseURL)

	return &Client{
		Client:  openrouter.NewClientWithConfig(*cfg),
		fantasy: fp,
	}, nil
}
