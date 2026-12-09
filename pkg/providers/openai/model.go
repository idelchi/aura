package openai

import (
	"context"
	"fmt"
	"strings"

	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/providers/registry"
)

// Model enriches an explicit model ID from the catalog when it is advertised.
// Gateway routing aliases may be callable without appearing in the catalog.
func (c *Client) Model(ctx context.Context, name string) (model.Model, error) {
	if strings.TrimSpace(name) == "" {
		return model.Model{}, fmt.Errorf("model name is empty")
	}

	models, err := c.Models(ctx)
	if err != nil {
		return model.Model{}, err
	}

	if !models.Exists(name) {
		m := model.Model{Name: name}
		registry.Enrich("openai", &m)
		return m, nil
	}

	return models.Get(name), nil
}
