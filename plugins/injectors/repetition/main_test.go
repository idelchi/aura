package repetition

import (
	"strings"
	"testing"

	"github.com/idelchi/aura/sdk"
)

func TestRepeatedSuffix(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       bool
	}{
		{"partial sentence", "Some progress. " + strings.Repeat("Let me check this again.\n\n", 16) + "Let me ch", true},
		{"block", strings.Repeat("alpha\nβeta\nlonger sentence with more text\n", 8), true},
		{"one character", strings.Repeat("好", 120), true},
		{"too short", strings.Repeat("Hello ", 10), false},
		{"blank lines", "Let me check." + strings.Repeat("\n", 7936), true},
		{"paragraph", "Let me check.\n\n", false},
		{"decoration", strings.Repeat("-=", 200), false},
		{"too few copies", strings.Repeat("This is an entire paragraph ending in an identical suffix.\n", 7), false},
		{"distinct lines", strings.Repeat("I need to check this.\n", 20) + "Here is the result.", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := repeats(tt.text, 8, 320); got != tt.want {
				t.Fatalf("repeats = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPolicy(t *testing.T) {
	block := sdk.StreamContext{Text: strings.Repeat("Hello world. ", 4)}
	block.PluginConfig = map[string]any{"content": false, "repetitions": 4, "min_bytes": 50, "retries": 1}
	if got, err := OnStream(t.Context(), block); err != nil || got != (sdk.StreamResult{}) {
		t.Fatalf("content: %+v, %v", got, err)
	}
	block.PluginConfig["content"] = true
	if got, err := OnStream(t.Context(), block); err != nil || got.Retry == "" {
		t.Fatalf("retry: %+v, %v", got, err)
	}
	block.Retries = 1
	if got, err := OnStream(t.Context(), block); err != nil || got.Exhausted == "" {
		t.Fatalf("exhausted: %+v, %v", got, err)
	}
	block.PluginConfig["repetitions"] = 1
	if _, err := OnStream(t.Context(), block); err == nil {
		t.Fatal("invalid config accepted")
	}
}
