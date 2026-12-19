package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/idelchi/aura/pkg/sandbox"
)

// ExtraPaths extends the filesystem allowlists without replacing them.
type ExtraPaths struct {
	ReadOnly  []string `yaml:"ro"`
	ReadWrite []string `yaml:"rw"`
}

// SandboxFeature holds the policy for sandboxable tools and confined stdio servers.
type SandboxFeature struct {
	Enabled         *bool                `yaml:"enabled"`
	Strict          *bool                `yaml:"strict"`
	LogSubprocesses *bool                `yaml:"log_subprocesses"`
	Restrictions    sandbox.Restrictions `yaml:"restrictions"`
	Extra           ExtraPaths           `yaml:"extra"`
}

// IsEnabled returns true if the sandbox is explicitly enabled.
func (s SandboxFeature) IsEnabled() bool {
	return s.Enabled != nil && *s.Enabled
}

// ValidateResolved checks values after merging overlays and overrides.
func (s SandboxFeature) ValidateResolved() error {
	for _, path := range s.Restrictions.Unix {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("sandbox.restrictions.unix: empty socket path")
		}
	}
	return nil
}

// ApplyDefaults validates the feature. Omitted lists must stay nil.
func (s *SandboxFeature) ApplyDefaults() error { return s.ValidateResolved() }

// EffectiveRestrictions produces a single policy for re-exec, MCP and display.
func (s SandboxFeature) EffectiveRestrictions() sandbox.ExecSpec {
	r := s.Restrictions
	r.ReadOnly = append(slices.Clone(r.ReadOnly), s.Extra.ReadOnly...)
	r.ReadWrite = append(slices.Clone(r.ReadWrite), s.Extra.ReadWrite...)
	return sandbox.ExecSpec{
		Restrictions:    r,
		Strict:          s.Strict != nil && *s.Strict,
		LogSubprocesses: s.LogSubprocesses != nil && *s.LogSubprocesses,
	}
}
