package model

import (
	"fmt"
	"slices"
	"strings"

	"github.com/idelchi/aura/pkg/llm/thinking"
	"github.com/idelchi/aura/pkg/providers/capabilities"
)

// SetReasoningEfforts records advertised levels. A model without effort control
// can still support turning thinking on and off.
func (m *Model) SetReasoningEfforts(supported *bool, levels []string) {
	if supported == nil && len(levels) == 0 {
		return
	}

	m.ReasoningEfforts = nil
	if supported != nil && !*supported {
		m.SetCapability(capabilities.ThinkingLevels, false)
		return
	}

	m.SetCapability(capabilities.Thinking, true)
	m.SetCapability(capabilities.ThinkingLevels, true)
	for _, level := range levels {
		if effort, ok := thinking.ParseEffort(level); ok {
			m.ReasoningEfforts = append(m.ReasoningEfforts, effort)
		}
	}
}

// NormalizeThinking validates known model restrictions, leaving unknown capabilities
// to the provider. On model switches, coerce replaces incompatible settings with
// off or on; settings are preserved when capability metadata is unavailable.
func (m Model) NormalizeThinking(value thinking.Value, coerce bool) (thinking.Value, error) {
	if value.IsUnset() || value.IsOff() || value.IsAuto() {
		return value, nil
	}

	if effort, ok := value.Effort(); ok && effort == thinking.None {
		return value, nil
	}

	if m.Knows(capabilities.Thinking) && !m.Capabilities.Thinking() {
		if coerce {
			return thinking.NewValue(false), nil
		}

		return thinking.Value{}, fmt.Errorf("model %q does not support thinking", m.Name)
	}

	effort, ok := value.Effort()
	if !ok {
		return value, nil
	}

	if len(m.ReasoningEfforts) > 0 {
		if slices.Contains(m.ReasoningEfforts, effort) {
			return value, nil
		}

		if coerce {
			return thinking.NewValue(true), nil
		}

		return thinking.Value{}, fmt.Errorf(
			"model %q does not support thinking effort %q (supported: %s)",
			m.Name,
			effort,
			formatReasoningEfforts(m.ReasoningEfforts),
		)
	}

	if m.Knows(capabilities.ThinkingLevels) && !m.Capabilities.ThinkingLevels() {
		if coerce {
			return thinking.NewValue(true), nil
		}

		return thinking.Value{}, fmt.Errorf("model %q supports thinking but not explicit thinking efforts", m.Name)
	}

	return value, nil
}

func formatReasoningEfforts(efforts []thinking.Effort) string {
	values := make([]string, 0, len(efforts))
	for _, effort := range efforts {
		values = append(values, string(effort))
	}

	return strings.Join(values, ", ")
}
