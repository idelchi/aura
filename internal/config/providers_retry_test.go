package config_test

import (
	"testing"
	"time"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/pkg/yamlutil"
)

func TestProviderRetryValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		retry config.Retry
		valid bool
	}{
		{"defaults", config.Retry{}, true},
		{"enabled", config.Retry{MaxAttempts: new(2), BaseDelay: "2s", MaxDelay: "1m"}, true},
		{"negative attempts", config.Retry{MaxAttempts: new(-1)}, false},
		{"bad base", config.Retry{BaseDelay: "oops"}, false},
		{"bad maximum", config.Retry{MaxDelay: "oops"}, false},
		{"zero base", config.Retry{BaseDelay: "0s"}, false},
		{"negative base", config.Retry{BaseDelay: "-1s"}, false},
		{"zero maximum", config.Retry{MaxDelay: "0s"}, false},
		{"inverted", config.Retry{BaseDelay: "2m", MaxDelay: "1m"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := config.Provider{Type: "openai", Retry: tc.retry}
			if err := p.ApplyDefaults(); (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
		})
	}
	base, maximum, err := (config.Retry{}).Delays()
	if err != nil || base != 2*time.Second || maximum != time.Minute {
		t.Fatalf("defaults: %s %s %v", base, maximum, err)
	}
}

func TestRetryBudgetFromYAML(t *testing.T) {
	for input, want := range map[string]int{
		"type: openai":             10,
		"retry: {base_delay: 3s}":  10,
		"retry: {max_attempts: 0}": 0,
		"retry: {max_attempts: 2}": 2,
	} {
		var p config.Provider
		if err := yamlutil.StrictUnmarshal([]byte(input), &p); err != nil {
			t.Fatal(err)
		}
		if err := p.ApplyDefaults(); err != nil {
			t.Fatal(err)
		}
		if got := p.Retry.Attempts(); got != want {
			t.Errorf("%q: %d retries, want %d", input, got, want)
		}
	}
}
