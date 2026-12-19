package ripgrep_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/tools/ripgrep"
	"github.com/idelchi/aura/pkg/llm/tool"
)

func TestSearch(t *testing.T) {
	t.Parallel()
	rg := ripgrep.New()
	if !rg.Available() {
		t.Skip("rg is not installed")
	}
	dir := t.TempDir()
	ctx := tool.WithWorkDir(t.Context(), dir)
	for _, name := range []string{"match.go", "skip.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("outside\nbefore\n-flag\nafter\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := rg.Execute(ctx, map[string]any{"pattern": "-flag", "glob": "*.go", "context": 1})
	if err != nil || !strings.Contains(got, "match.go:3:-flag") || !strings.Contains(got, "before") ||
		!strings.Contains(got, "after") || strings.Contains(got, "outside") || strings.Contains(got, "skip.txt") {
		t.Fatalf("search = %q, err = %v", got, err)
	}
	got, err = rg.Execute(ctx, map[string]any{"pattern": "absent"})
	if err != nil || got != "" {
		t.Fatalf("no matches = %q, err = %v", got, err)
	}
	if _, err := rg.Execute(ctx, map[string]any{"pattern": "["}); err == nil || !strings.Contains(err.Error(), "regex") {
		t.Fatalf("invalid regex = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := rg.Execute(canceled, map[string]any{"pattern": "match"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search = %v", err)
	}
}
