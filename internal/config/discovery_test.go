package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/task"
	"github.com/idelchi/godyl/pkg/path/files"
)

func TestConfigurationExclusions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first, second := filepath.Join(root, "first"), filepath.Join(root, "second")
	for path, content := range map[string]string{
		"first/config/.ignore":                         "\xef\xbb\xbf# Task data\r\n/tasks/data/\r\n/prompts/*.md\r\n!/prompts/keep.md\r\n",
		"first/config/.gitignore":                      "*\n",
		"first/config/tasks/check.yaml":                "checks: {}",
		"first/config/tasks/data/log/exceptions.yaml":  "not a task",
		"first/config/tasks/check.example.yaml":        "example: {}",
		"first/config/prompts/draft.md":                "draft",
		"first/config/prompts/keep.md":                 "keep",
		"first/config/providers/local.yaml":            "local: {}",
		"second/config/tasks/data/log/exceptions.yaml": "a task in another home",
	} {
		path = filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var found config.Files
	if err := found.Load(root, root, first, second); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		files files.Files
		want  []string
	}{
		{"tasks", found.Tasks, []string{"first/config/tasks/check.yaml", "second/config/tasks/data/log/exceptions.yaml"}},
		{"prompts", found.Prompts, []string{"first/config/prompts/keep.md"}},
		{"providers", found.Providers, []string{"first/config/providers/local.yaml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range tc.files {
				rel, err := filepath.Rel(root, f.Path())
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, filepath.ToSlash(rel))
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v; want %v", got, tc.want)
			}
		})
	}
}

func TestNestedConfigurationExclusions(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	for path, content := range map[string]string{
		"config/.ignore":                        "*.draft.yaml\n/tasks/blocked/\n",
		"config/tasks/.ignore":                  "!keep.draft.yaml\n/private.yaml\n/data/\n",
		"config/tasks/keep.draft.yaml":          "checks: {}",
		"config/tasks/omit.draft.yaml":          "checks: {}",
		"config/tasks/private.yaml":             "checks: {}",
		"config/tasks/nested/private.yaml":      "checks: {}",
		"config/tasks/data/log/exceptions.yaml": "not a task",
		"config/tasks/blocked/restore.yaml":     "checks: {}",
		"config/tasks/blocked/.ignore":          "!restore.yaml\n",
		"config/providers/keep.draft.yaml":      "local: {}",
		"config/providers/private.yaml":         "local: {}",
	} {
		path = filepath.Join(home, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// An excluded directory is never entered, including to read a broken .ignore.
	if err := os.MkdirAll(filepath.Join(home, "config/tasks/data/.ignore"), 0o755); err != nil {
		t.Fatal(err)
	}

	var found config.Files
	if err := found.Load(home, home, home); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range found.Tasks {
		rel, err := filepath.Rel(filepath.Join(home, "config/tasks"), f.Path())
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, filepath.ToSlash(rel))
	}
	if !slices.Equal(got, []string{"keep.draft.yaml", "nested/private.yaml"}) {
		t.Fatalf("nested task exclusions: %v", got)
	}
	if len(found.Providers) != 1 || found.Providers[0].Base() != "private.yaml" {
		t.Fatalf("task rules leaked into providers: %v", found.Providers)
	}
}

func TestConfigurationExclusionLayers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	var homes []string
	for _, name := range []string{"global", "project", "extra"} {
		home := filepath.Join(root, name)
		homes = append(homes, home)
		if err := os.MkdirAll(filepath.Join(home, "config/tasks"), 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(home, "config/tasks/shared.yaml")
		if err := os.WriteFile(path, []byte("shared:\n  commands: ["+name+"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if name == "project" {
			if err := os.WriteFile(filepath.Join(home, "config/.ignore"), []byte("/tasks/shared.yaml\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for count, want := range map[int]string{2: "global", 3: "extra"} {
		var found config.Files
		if err := found.Load(root, root, homes[:count]...); err != nil {
			t.Fatal(err)
		}
		var tasks task.Tasks
		if err := tasks.Load(found.Tasks, nil); err != nil {
			t.Fatal(err)
		}
		if got := tasks["shared"].Commands[0]; got != want {
			t.Fatalf("%d homes: got %q; want %q", count, got, want)
		}
		wantFile := filepath.Join(root, want, "config/tasks/shared.yaml")
		if got := tasks["shared"].Source; got != wantFile {
			t.Fatalf("%d homes: task source = %q; want %q", count, got, wantFile)
		}
	}
}

func TestConfigurationExclusionsReadError(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config", ".ignore"), 0o755); err != nil {
		t.Fatal(err)
	}
	var found config.Files
	if err := found.Load(home, home, home); err == nil || !strings.Contains(err.Error(), "configuration exclusions") {
		t.Fatalf("unreadable exclusion file: %v", err)
	}
}
