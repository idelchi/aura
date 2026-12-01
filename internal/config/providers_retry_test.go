package config_test

import (
	"testing"
	"time"

	"github.com/idelchi/aura/internal/config"
)

func TestProviderRetryValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		retry config.Retry
		valid bool
	}{
		{"defaults", config.Retry{}, true},
		{"enabled", config.Retry{MaxAttempts: 2, BaseDelay: "2s", MaxDelay: "1m"}, true},
		{"negative attempts", config.Retry{MaxAttempts: -1}, false},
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
	if err != nil || base != time.Second || maximum != 30*time.Second {
		t.Fatalf("defaults: %s %s %v", base, maximum, err)
	}
}
