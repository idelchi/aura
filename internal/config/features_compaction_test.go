package config_test

import (
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/config/override"
	"github.com/idelchi/aura/pkg/llm/thinking"
)

// TestCompactionInputBudget derives a summarization request's input limit from the
// conversation's own compaction trigger and any output allowance.
func TestCompactionInputBudget(t *testing.T) {
	t.Parallel()

	output := func(n int) *int { return &n }

	for _, tc := range []struct {
		name      string
		cfg       config.Compaction
		window    int
		maxOutput *int
		want      int
		wantErr   bool
	}{
		{name: "absolute trigger wins", cfg: config.Compaction{Threshold: 80, MaxTokens: 104858}, window: 131072, want: 104858},
		{name: "absolute trigger without a known window", cfg: config.Compaction{Threshold: 80, MaxTokens: 4000}, want: 4000},
		{name: "percentage of the window", cfg: config.Compaction{Threshold: 80}, window: 32768, want: 26214},
		{name: "absolute trigger beyond a smaller window uses its threshold", cfg: config.Compaction{Threshold: 80, MaxTokens: 50000}, window: 8192, want: 6553},
		{name: "absolute trigger equal to the window uses its threshold", cfg: config.Compaction{Threshold: 80, MaxTokens: 8192}, window: 8192, want: 6553},
		{name: "output allowance after the threshold fallback", cfg: config.Compaction{Threshold: 80, MaxTokens: 50000}, window: 8192, maxOutput: output(4096), want: 4096},
		{name: "threshold beyond 100 is capped at the window", cfg: config.Compaction{Threshold: 1000}, window: 8192, want: 8192},
		{name: "non-positive threshold cannot derive a budget", cfg: config.Compaction{Threshold: 0}, window: 8192, wantErr: true},
		{name: "non-positive threshold as fallback for an oversized trigger", cfg: config.Compaction{Threshold: -5, MaxTokens: 50000}, window: 8192, wantErr: true},
		{name: "output allowance kept free", cfg: config.Compaction{Threshold: 80}, window: 32768, maxOutput: output(16384), want: 16384},
		{name: "small output allowance leaves the trigger", cfg: config.Compaction{Threshold: 80}, window: 32768, maxOutput: output(1024), want: 26214},
		{name: "unknown limit", cfg: config.Compaction{Threshold: 80}, want: 0},
		{name: "output allowance fills the window", cfg: config.Compaction{Threshold: 80}, window: 8192, maxOutput: output(8192), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, basis, err := tc.cfg.InputBudget(tc.window, tc.maxOutput)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}

			if !tc.wantErr && got != tc.want {
				t.Fatalf("InputBudget = %d (%s), want %d", got, basis, tc.want)
			}

			if !tc.wantErr && basis == "" {
				t.Fatal("budget has no explanation")
			}
		})
	}
}

func TestCompactionSettings(t *testing.T) {
	t.Parallel()

	var target config.OverrideTarget
	c := &target.Features.Compaction
	if err := c.ApplyDefaults(); err != nil {
		t.Fatal(err)
	}

	if total, excerpt := c.Receipts.Limits(); total != 4096 || excerpt != 200 || c.Strategy != config.CompactionAdaptive {
		t.Fatalf("unexpected defaults: %d, %d, %q", total, excerpt, c.Strategy)
	}

	c.Prompt = "Compact"
	if !c.UsesPrefix() {
		t.Fatal("self-compaction should reuse the prefix by default")
	}
	c.Receipts = config.CompactionReceipts{MaxLength: new(8192), ExcerptLength: new(500)}
	overlay := config.Features{Compaction: config.Compaction{
		Strategy:    config.CompactionFixed,
		ReusePrefix: new(false),
		Think:       thinking.NewValue("low"),
		Receipts:    config.CompactionReceipts{ExcerptLength: new(0)},
	}}
	if err := target.Features.MergeFrom(overlay); err != nil {
		t.Fatal(err)
	}

	if total, excerpt := c.Receipts.Limits(); total != 8192 || excerpt != 0 || c.Strategy != config.CompactionFixed || c.Think.Value != "low" || c.UsesPrefix() {
		t.Fatalf("unexpected overlay: %d, %d, %q", total, excerpt, c.Strategy)
	}

	if err := override.ApplyAll(&target, []string{
		"features.compaction.strategy=adaptive",
		"features.compaction.reuse_prefix=true",
		"features.compaction.think=off",
		"features.compaction.receipts.max_length=0",
	}); err != nil {
		t.Fatal(err)
	}

	if total, excerpt := c.Receipts.Limits(); total != 0 || excerpt != 0 || c.Strategy != config.CompactionAdaptive || c.Think.Value != false || !c.UsesPrefix() {
		t.Fatalf("unexpected overrides: %d, %d, %q", total, excerpt, c.Strategy)
	}

	if err := c.ValidateResolved(); err != nil {
		t.Fatal(err)
	}
}

func TestCompactionRejectsInvalidOverrides(t *testing.T) {
	t.Parallel()

	for _, field := range []string{"strategy=unknown", "receipts.max_length=-1", "receipts.excerpt_length=-1"} {
		var target config.OverrideTarget
		if err := override.Apply(&target, "features.compaction."+field); err != nil {
			t.Fatal(err)
		}

		if err := target.Features.Compaction.ValidateResolved(); err == nil {
			t.Errorf("accepted %s", field)
		}
	}
}
