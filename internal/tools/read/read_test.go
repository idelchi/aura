package read_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/tools/read"
)

func TestReadFullFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")

	if err := os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	tool := read.New(0, nil, nil)

	got, err := tool.Execute(context.Background(), map[string]any{"path": path})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(got, "1: line1") {
		t.Errorf("output does not contain %q; got:\n%s", "1: line1", got)
	}

	if !strings.Contains(got, "3: line3") {
		t.Errorf("output does not contain %q; got:\n%s", "3: line3", got)
	}
}

func TestReadLineRange(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "large.txt")

	// Build a 100-line file.
	var sb strings.Builder

	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&sb, "line%d\n", i)
	}

	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	// SmallFileTokens=1 forces line range logic even on small files.
	tool := read.New(1, nil, func(s string) int { return len(s) / 4 })

	got, err := tool.Execute(context.Background(), map[string]any{
		"path":       path,
		"line_start": 5,
		"line_end":   7,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if !strings.Contains(got, "5: line5") {
		t.Errorf("output does not contain %q; got:\n%s", "5: line5", got)
	}

	if !strings.Contains(got, "7: line7") {
		t.Errorf("output does not contain %q; got:\n%s", "7: line7", got)
	}

	if strings.Contains(got, "4: line4") {
		t.Errorf("output unexpectedly contains line 4 outside requested range; got:\n%s", got)
	}

	if strings.Contains(got, "8: line8") {
		t.Errorf("output unexpectedly contains line 8 outside requested range; got:\n%s", got)
	}
}

func TestReadCount(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "counted.txt")

	if err := os.WriteFile(path, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	tool := read.New(0, nil, nil)

	got, err := tool.Execute(context.Background(), map[string]any{
		"path":  path,
		"count": true,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	if got != "3" {
		t.Errorf("Execute() count = %q, want %q", got, "3")
	}
}

func TestReadMissingFile(t *testing.T) {
	t.Parallel()

	tool := read.New(0, nil, nil)

	_, err := tool.Execute(context.Background(), map[string]any{
		"path": "/nonexistent/path/that/does/not/exist.txt",
	})
	if err == nil {
		t.Errorf("Execute() error = nil, want non-nil for missing file")
	}
}

func TestReadRanges(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "test.txt")
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\nfour\nfive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader := read.New(2000, nil, func(string) int { return 1 })
	ranges := []any{
		map[string]any{"line_start": 5, "line_end": 20},
		map[string]any{"line_start": 2, "line_end": 3},
		map[string]any{"line_start": 1, "line_end": 2},
	}
	got, err := reader.Execute(t.Context(), map[string]any{"path": path, "ranges": ranges})
	if err != nil || got != "1: one\n2: two\n3: three\n5: five\n" {
		t.Fatalf("excerpts = %q, err = %v", got, err)
	}
	for _, args := range []map[string]any{
		{"count": true, "ranges": ranges},
		{"line_start": 1, "ranges": ranges},
		{"count": true, "line_end": 1},
		{"ranges": []any{}},
		{"ranges": []any{map[string]any{"line_start": 4, "line_end": 2}}},
		{"ranges": []any{map[string]any{"line_end": 4}}},
	} {
		args["path"] = path
		if _, err := reader.Execute(t.Context(), args); err == nil {
			t.Errorf("accepted incompatible or invalid arguments: %v", args)
		}
	}
}
