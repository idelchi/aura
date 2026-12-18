package vision

import (
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/providers/capabilities"
	"github.com/idelchi/godyl/pkg/path/file"
)

func TestResolve(t *testing.T) {
	active := config.Model{Provider: "gateway", Name: "auto/model"}
	agents := config.Collection[config.Agent]{
		file.New("review.md"): {Metadata: config.AgentMetadata{Name: "review", Model: active}},
	}
	yes := model.Model{Capabilities: capabilities.Capabilities{capabilities.Vision}}
	no := model.Model{KnownCapabilities: capabilities.Capabilities{capabilities.Vision}}
	unknown := model.Model{}
	v := New(config.Config{}, config.Paths{}, nil)
	for _, tc := range []struct {
		name, reviewer    string
		active            config.Model
		model             model.Model
		native, available bool
	}{
		{"native with no reviewer", "", active, yes, true, true},
		{"explicit negative", "review", active, no, false, true},
		{"no vision", "", active, no, false, false},
		{"unknown route", "", active, unknown, false, false},
		{"gateway alias", "review", active, unknown, true, true},
		{"different provider", "review", config.Model{Provider: "local", Name: active.Name}, unknown, false, true},
		{"different model", "review", config.Model{Provider: active.Provider, Name: "text"}, unknown, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Resolve(config.Vision{Agent: tc.reviewer}, agents, tc.active, tc.model)
			if route.Native != tc.native || v.AvailableFor(config.NewModelData(tc.model), config.Features{Vision: route.Settings}) != tc.available {
				t.Errorf("unexpected route %+v", route)
			}
		})
	}
}
