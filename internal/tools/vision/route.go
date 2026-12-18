package vision

import (
	"context"
	"strings"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/providers/capabilities"
)

// Route belongs to the calling agent, even when the tool registry is shared.
type Route struct {
	Settings config.Vision
	Native   bool
}

// Resolve trusts explicit provider capabilities. For an unknown gateway alias,
// configuring that exact provider/model as the vision agent declares support.
func Resolve(
	settings config.Vision, agents config.Collection[config.Agent], active config.Model, resolved model.Model,
) Route {
	native := resolved.Capabilities.Vision()
	if !resolved.Knows(capabilities.Vision) && settings.Agent != "" {
		if reviewer := agents.Get(settings.Agent); reviewer != nil {
			target := reviewer.Metadata.Model
			native = strings.EqualFold(active.Provider, target.Provider) && active.Name == target.Name
		}
	}
	return Route{Settings: settings, Native: native}
}

type settingsKey struct{}

// Capture binds effective feature overrides and captures native image output.
func (r Route) Capture(ctx context.Context, out *message.Images) context.Context {
	ctx = context.WithValue(ctx, settingsKey{}, r.Settings)
	if !r.Native {
		out = nil
	}
	return tool.WithImageOutput(ctx, tool.ImageSink{
		Images: out, Dimension: r.Settings.Dimension, Quality: r.Settings.Quality,
	})
}
