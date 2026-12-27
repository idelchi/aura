package config

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"

	"github.com/idelchi/aura/pkg/cache"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/yamlutil"
	"github.com/idelchi/godyl/pkg/path/files"
)

// ModelFilter controls which models appear in visual listings (aura models, /model).
type ModelFilter struct {
	Include []string `yaml:"include"`
	Exclude []string `yaml:"exclude"`
}

// Apply filters models using Include then Exclude with wildcard glob matching.
func (f ModelFilter) Apply(models model.Models) model.Models {
	return models.Include(f.Include...).Exclude(f.Exclude...)
}

// Capability represents a provider-level capability.
type Capability string

const (
	CapChat       Capability = "chat"
	CapEmbed      Capability = "embed"
	CapRerank     Capability = "rerank"
	CapTranscribe Capability = "transcribe"
	CapSynthesize Capability = "synthesize"
)

// Retry configures exponential-backoff retry for transient Chat() failures.
type Retry struct {
	// MaxAttempts counts retries after the initial request. 0 = one request, no retries.
	MaxAttempts *int `yaml:"max_attempts"`
	// BaseDelay is the initial delay between retries (Go duration). Default "2s".
	BaseDelay string `yaml:"base_delay"`
	// MaxDelay is the maximum delay between retries (Go duration). Default "1m".
	MaxDelay string `yaml:"max_delay"`
}

// Attempts counts retries after the initial request. An explicit zero opts out.
func (r Retry) Attempts() int {
	if r.MaxAttempts == nil {
		return 10
	}

	return *r.MaxAttempts
}

// Delays resolves and validates the retry policy independently of provider type.
func (r Retry) Delays() (base, maximum time.Duration, err error) {
	if r.Attempts() < 0 {
		return 0, 0, fmt.Errorf("retry.max_attempts must not be negative")
	}
	base, maximum = 2*time.Second, time.Minute
	if r.BaseDelay != "" {
		base, err = time.ParseDuration(r.BaseDelay)
		if err != nil {
			return 0, 0, fmt.Errorf("retry.base_delay: %w", err)
		}
	}
	if r.MaxDelay != "" {
		maximum, err = time.ParseDuration(r.MaxDelay)
		if err != nil {
			return 0, 0, fmt.Errorf("retry.max_delay: %w", err)
		}
	}
	if base <= 0 || maximum < base {
		return 0, 0, fmt.Errorf("retry delays must satisfy 0 < base_delay <= max_delay")
	}
	return base, maximum, nil
}

// SessionHeader sends an opaque conversation identifier on selected chat routes.
type SessionHeader struct {
	Header string   `yaml:"header"`
	Models []string `yaml:"models" validate:"dive,required"`
}

// Provider represents the configuration for an AI model provider.
type Provider struct {
	// URL is the API endpoint for the provider. Optional for providers with default endpoints (e.g., Anthropic).
	URL string
	// Type is the provider type (e.g., ollama, llamacpp, openrouter, openai, anthropic).
	Type string `validate:"required,oneof=ollama llamacpp llamaswap openrouter openai anthropic google copilot codex script"`
	// Token is the authentication token for API access.
	Token string
	// Script is the replay file of the deterministic script provider (type script).
	Script string `yaml:"script"`
	// Headers adds HTTP headers for OpenAI-compatible providers. Values support environment expansion.
	Headers map[string]string `yaml:"headers"`
	// Session configures opt-in conversation affinity for OpenAI-compatible gateways.
	Session *SessionHeader `yaml:"session"`
	// API selects the wire API for type openai. Empty retains SDK model detection.
	API string `yaml:"api" validate:"omitempty,oneof=responses chat_completions"`
	// ReasoningContentModels selects Chat Completions with reasoning_content replay by model glob.
	ReasoningContentModels []string `yaml:"reasoning_content_models" validate:"dive,required"`
	// Models controls which models appear in visual listings.
	Models ModelFilter `yaml:"models"`
	// KeepAlive controls how long models stay loaded in VRAM after a request (Ollama only).
	// Uses Go duration syntax: "5m", "1h", "30s". Empty means provider default.
	KeepAlive string `yaml:"keep_alive"`
	// Timeout is the HTTP response header timeout for provider calls.
	// Uses Go duration syntax: "5m", "30s". Limits time waiting for response headers
	// without affecting long-running streaming responses.
	Timeout string `yaml:"timeout"`
	// Retry configures exponential-backoff retry for transient Chat() failures.
	// Applies to every provider type. Set max_attempts to zero to disable.
	Retry Retry `yaml:"retry"`
	// Capabilities declares what this provider supports (chat, embed, rerank, transcribe, synthesize).
	// Empty means all capabilities. Chat implies model listing.
	Capabilities []Capability `yaml:"capabilities"`
	// Source is the file path this provider was loaded from. Set by Load(), not from YAML.
	Source string `yaml:"-"`
	// AuthDirs is the ordered list of directories to search for stored auth tokens.
	// Populated by config.New(), not from YAML. Order: project auth dir, then global auth dir.
	AuthDirs []string `yaml:"-"`
	// Cache stores provider catalogs and verified model metadata. Runtime only.
	Cache *cache.Cache `yaml:"-" json:"-"`
}

// ApplyDefaults sets sane defaults for zero-valued fields.
func (p *Provider) ApplyDefaults() error {
	if _, _, err := p.Retry.Delays(); err != nil {
		return err
	}
	if s := p.Session; s != nil {
		if p.Type != "openai" || !httpguts.ValidHeaderFieldName(s.Header) {
			return fmt.Errorf("session requires an HTTP header name and provider type openai")
		}
		for k := range p.Headers {
			if strings.EqualFold(k, s.Header) {
				return fmt.Errorf("session header %q is also set in headers", k)
			}
		}
	}
	if p.API != "" && p.Type != "openai" {
		return fmt.Errorf("api is only supported for provider type openai, got %q", p.Type)
	}
	if len(p.ReasoningContentModels) > 0 && p.Type != "openai" {
		return fmt.Errorf("reasoning_content_models is only supported for provider type openai, got %q", p.Type)
	}
	if p.Timeout == "" {
		p.Timeout = "5m"
	}

	return nil
}

// Can returns true if the provider supports the given capability.
// When Capabilities is empty, all capabilities are assumed.
func (p Provider) Can(cap Capability) bool {
	if len(p.Capabilities) == 0 {
		return true
	}

	return slices.Contains(p.Capabilities, cap)
}

// loadProviders populates a StringCollection of providers from the given files.
func loadProviders(ff files.Files) (StringCollection[Provider], error) {
	result := make(StringCollection[Provider])

	for _, f := range ff {
		content, err := f.Read()
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", f, err)
		}

		var temp map[string]Provider

		if err := yamlutil.StrictUnmarshal(content, &temp); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", f, err)
		}

		for key, val := range temp {
			if err := val.ApplyDefaults(); err != nil {
				return nil, fmt.Errorf("provider %q defaults: %w", key, err)
			}

			val.Token = os.ExpandEnv(val.Token)
			for name, value := range val.Headers {
				val.Headers[name] = os.ExpandEnv(value)
			}
			val.Source = f.Path()
			result[strings.ToLower(key)] = val
		}
	}

	// Load missing tokens from environment.
	for name, provider := range result {
		if provider.Token == "" {
			normalized := strings.ToUpper(name)

			normalized = strings.ReplaceAll(normalized, "-", "_")

			envVar := fmt.Sprintf("AURA_PROVIDERS_%s_TOKEN", normalized)
			if token := os.Getenv(envVar); token != "" {
				provider.Token = token
				result[name] = provider
			}
		}
	}

	return result, nil
}
