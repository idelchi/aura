// Package catalog reads metadata shared by OpenAI-compatible model catalogs.
package catalog

import (
	"encoding/json"
	"slices"

	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/providers/capabilities"
)

// Model contains optional extensions used by local servers and gateways.
// Missing fields are unknown, not negative capability reports.
type Model struct {
	ID            string `json:"id"`
	ContextLength int    `json:"context_length"`
	ContextWindow int    `json:"context_window"`
	Capabilities  struct {
		FunctionCalling *bool   `json:"function_calling"`
		Vision          *bool   `json:"vision"`
		Thinking        support `json:"thinking"`
		Effort          support `json:"effort"`
	} `json:"capabilities"`
	Reasoning struct {
		SupportedEfforts []string `json:"supported_efforts"`
	} `json:"reasoning"`
	SupportedParameters []string `json:"supported_parameters"`
	Architecture        struct {
		InputModalities []string `json:"input_modalities"`
	} `json:"architecture"`
	Meta struct {
		ContextLength int `json:"n_ctx"`
	} `json:"meta"`
}

type support struct {
	Supported *bool `json:"supported"`
}

// Decode enriches a model with catalog metadata, without inventing unsupported flags.
func Decode(data []byte) (model.Model, error) {
	var entry Model
	if err := json.Unmarshal(data, &entry); err != nil {
		return model.Model{}, err
	}
	return entry.Model(), nil
}

// Model converts reported metadata into Aura's model representation.
func (entry Model) Model() model.Model {
	m := model.Model{Name: entry.ID, ParameterCount: model.ParseParameterName(entry.ID)}
	for _, n := range []int{entry.ContextLength, entry.ContextWindow, entry.Meta.ContextLength} {
		if n > 0 {
			m.ContextLength = model.ContextLength(n)
			break
		}
	}
	caps := entry.Capabilities
	if caps.FunctionCalling != nil {
		m.SetCapability(capabilities.Tools, *caps.FunctionCalling)
	} else if slices.Contains(entry.SupportedParameters, "tools") {
		m.SetCapability(capabilities.Tools, true)
	}
	if caps.Vision != nil {
		m.SetCapability(capabilities.Vision, *caps.Vision)
	} else if entry.Architecture.InputModalities != nil {
		m.SetCapability(capabilities.Vision, slices.Contains(entry.Architecture.InputModalities, "image"))
	}
	levels := caps.Effort.Supported
	if levels == nil && slices.Contains(entry.SupportedParameters, "reasoning_effort") {
		levels = new(true)
	}
	m.SetReasoningEfforts(levels, entry.Reasoning.SupportedEfforts)
	if caps.Thinking.Supported != nil {
		m.SetCapability(capabilities.Thinking, *caps.Thinking.Supported)
	} else if slices.Contains(entry.SupportedParameters, "reasoning") {
		m.SetCapability(capabilities.Thinking, true)
	}
	return m
}
