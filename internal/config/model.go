package config

import (
	"github.com/idelchi/aura/pkg/llm/generation"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/thinking"
)

// Model represents the configuration for an AI model.
type Model struct {
	// Name is the model identifier.
	Name string `validate:"required"`
	// Provider is the name of the provider hosting the model.
	Provider string `validate:"required"`
	// Think configures extended thinking (unset, bool off/on, auto, or explicit effort).
	Think thinking.Value
	// Context is the maximum context window size.
	Context int
	// Generation holds optional sampling, output, and thinking budget parameters.
	Generation *generation.Generation
}

// Request applies the active model settings to a main or delegated chat.
func (m Model) Request(resolved model.Model) request.Request {
	return request.Request{
		Model:         resolved,
		Think:         m.Think.Ptr(),
		ContextLength: m.Context,
		Generation:    m.Generation,
	}
}
