// Package providers bridges internal config with the public provider implementations.
package providers

import (
	"errors"
	"fmt"
	"time"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/pkg/auth"
	providers "github.com/idelchi/aura/pkg/providers"
	"github.com/idelchi/aura/pkg/providers/anthropic"
	"github.com/idelchi/aura/pkg/providers/codex"
	"github.com/idelchi/aura/pkg/providers/copilot"
	"github.com/idelchi/aura/pkg/providers/google"
	"github.com/idelchi/aura/pkg/providers/llamacpp"
	"github.com/idelchi/aura/pkg/providers/llamaswap"
	"github.com/idelchi/aura/pkg/providers/ollama"
	"github.com/idelchi/aura/pkg/providers/openai"
	"github.com/idelchi/aura/pkg/providers/openrouter"
	"github.com/idelchi/aura/pkg/providers/script"
)

// Provider is an alias for the public Provider interface.
type Provider = providers.Provider

// ModelLoader is an alias for the public ModelLoader interface.
type ModelLoader = providers.ModelLoader

// Opt-in capability interfaces — aliases for the public types.
type (
	Embedder    = providers.Embedder
	Reranker    = providers.Reranker
	Transcriber = providers.Transcriber
	Synthesizer = providers.Synthesizer
)

// As unwraps provider wrapper layers (RetryProvider, etc.) to find the first
// provider satisfying interface T. Re-exported from pkg/providers.
func As[T any](p Provider) (T, bool) {
	return providers.As[T](p)
}

// New creates a provider instance by name with the given URL and token.
func New(provider config.Provider) (Provider, error) {
	baseDelay, maxDelay, err := provider.Retry.Delays()
	if err != nil {
		return nil, err
	}
	timeout, err := time.ParseDuration(provider.Timeout)
	if err != nil {
		return nil, fmt.Errorf("parsing timeout %q: %w", provider.Timeout, err)
	}

	debug.Log("[provider] creating %s (url=%s timeout=%s)", provider.Type, provider.URL, timeout)

	var p Provider
	if len(provider.Headers) > 0 && provider.Type != "openai" {
		return nil, fmt.Errorf("provider %q does not support configured headers", provider.Type)
	}

	switch provider.Type {
	case "openrouter":
		p, err = openrouter.New(provider.URL, provider.Token, timeout)
		if err != nil {
			return nil, err
		}
	case "ollama":
		var keepAlive time.Duration

		if provider.KeepAlive != "" {
			d, err := time.ParseDuration(provider.KeepAlive)
			if err != nil {
				return nil, fmt.Errorf("parsing keep_alive %q: %w", provider.KeepAlive, err)
			}

			keepAlive = d
		}

		p, err = ollama.New(provider.URL, provider.Token, keepAlive, timeout)
		if err != nil {
			return nil, err
		}
	case "llamacpp":
		p = llamacpp.New(provider.URL, provider.Token, timeout)
	case "llamaswap":
		p = llamaswap.New(provider.URL, provider.Token, timeout)
	case "openai":
		client := openai.New(provider.URL, provider.Token, timeout, provider.Headers, provider.API, provider.ReasoningContentModels...)
		if s := provider.Session; s != nil {
			client.SessionHeader, client.SessionModels = s.Header, s.Models
		}
		p = client
	case "anthropic":
		p = anthropic.New(provider.URL, provider.Token, timeout)
	case "google":
		p, err = google.New(provider.URL, provider.Token, timeout)
		if err != nil {
			return nil, err
		}
	case "copilot":
		token := provider.Token
		if token == "" {
			t, _, err := auth.Load("copilot", provider.AuthDirs...)
			if err != nil {
				return nil, errors.New(
					"provider copilot requires authentication — run 'aura login copilot' or set AURA_PROVIDERS_COPILOT_TOKEN",
				)
			}

			token = t
		}

		p = copilot.New(token, timeout)
	case "codex":
		token := provider.Token
		authFile := ""

		if token == "" {
			t, path, err := auth.Load("codex", provider.AuthDirs...)
			if err != nil {
				return nil, errors.New(
					"provider codex requires authentication — run 'aura login codex' or set AURA_PROVIDERS_CODEX_TOKEN",
				)
			}

			token = t
			authFile = path
		}

		p = codex.New(provider.URL, token, authFile, timeout)
	case "script":
		p, err = script.New(provider.Script)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown provider: %q", provider.Type)
	}

	// Aura calls Fantasy LanguageModel directly, bypassing Fantasy's agent retry
	// loop. Own Chat retries here for both native and Fantasy-backed providers.
	if retries := provider.Retry.Attempts(); retries > 0 {
		p = &providers.RetryProvider{
			Provider:   p,
			MaxRetries: uint64(retries),
			BaseDelay:  baseDelay,
			MaxDelay:   maxDelay,
		}
	}

	if provider.Cache != nil {
		p = newCachedProvider(p, provider)
	}
	return p, nil
}
