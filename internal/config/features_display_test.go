package config_test

import (
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/config/override"
)

func TestDisplayOverrides(t *testing.T) {
	t.Parallel()
	var target config.OverrideTarget
	d := &target.Features.Display
	if !d.RenderMarkdown() || d.MaxWidth() != 0 {
		t.Fatal("expected formatted replies at terminal width")
	}
	*d = config.Display{Markdown: new(true), Width: new(88)}
	if err := target.Features.MergeFrom(config.Features{Display: config.Display{Markdown: new(false), Width: new(0)}}); err != nil {
		t.Fatal(err)
	}
	if d.RenderMarkdown() || d.MaxWidth() != 0 {
		t.Fatal("overlay must support explicit false and zero")
	}
	if err := override.ApplyAll(&target, []string{"features.display.markdown=true", "features.display.width=60"}); err != nil {
		t.Fatal(err)
	}
	if !d.RenderMarkdown() || d.MaxWidth() != 60 {
		t.Fatal("expected CLI to win")
	}
	if err := override.Apply(&target, "features.display.width=-1"); err != nil {
		t.Fatal(err)
	}
	if err := target.Features.ValidateResolved(); err == nil || err.Error() != "display.width must be non-negative" {
		t.Fatalf("invalid width: %v", err)
	}
}
