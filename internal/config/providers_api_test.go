package config_test

import (
	"testing"

	"github.com/idelchi/aura/internal/config"
)

func TestReasoningContentModels(t *testing.T) {
	t.Parallel()

	p := config.Provider{Type: "anthropic", ReasoningContentModels: []string{"local/*"}}
	if err := p.ApplyDefaults(); err == nil {
		t.Fatal("accepted Chat Completions replay on a non-OpenAI provider")
	}
}

func TestProviderWireAPI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, api string
		valid     bool
	}{
		{"openai", "", true},
		{"openai", "responses", true},
		{"openai", "chat_completions", true},
		{"openai", "typo", false},
		{"anthropic", "responses", false},
	} {
		t.Run(tc.kind+"/"+tc.api, func(t *testing.T) {
			p := config.Provider{Type: tc.kind, API: tc.api}
			err := p.ApplyDefaults()
			if err == nil {
				c := config.Config{Providers: config.StringCollection[config.Provider]{"test": p}}
				err = c.Validate(map[config.Part]struct{}{config.PartProviders: {}})
			}
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %t, error = %v", tc.valid, err)
			}
		})
	}
}

func TestSessionHeader(t *testing.T) {
	t.Parallel()
	for _, p := range []config.Provider{
		{Type: "openai", Session: &config.SessionHeader{}},
		{Type: "openai", Session: &config.SessionHeader{Header: "Bad Header"}},
		{Type: "openai", Session: &config.SessionHeader{Header: "X-Session"}, Headers: map[string]string{"x-session": "conflict"}},
		{Type: "anthropic", Session: &config.SessionHeader{Header: "X-Session"}},
	} {
		if err := p.ApplyDefaults(); err == nil {
			t.Fatalf("accepted invalid session config %+v", p)
		}
	}
}
