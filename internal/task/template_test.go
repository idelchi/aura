package task

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MakeNowJust/heredoc/v2"
	"github.com/idelchi/godyl/pkg/path/file"
	"github.com/idelchi/godyl/pkg/path/files"

	"github.com/idelchi/aura/pkg/tmpl"
)

func TestTaskSourcePaths(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	parent := filepath.Join("global", "config", "tasks", "nested", "tasks.yaml")
	child := filepath.Join("project", "config", "tasks", "tasks.yaml")
	for path, content := range map[string]string{
		parent: heredoc.Doc(`
			parent:
			  commands:
			    - '{{ .Task.File }}|{{ .Task.Dir }}|$[[ .Task.File ]]|$[[ .Task.Dir ]]'
			shared:
			  commands: [global]
		`),
		child: heredoc.Doc(`
			child:
			  inherit: [parent]
			  workdir: '{{ .Task.Dir }}'
			  env_file:
			    - '{{ .Task.Dir }}/settings.env'
			shared:
			  commands: ['{{ .Task.File }}']
		`),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var tasks Tasks
	// A user variable cannot replace the structured Task field.
	if err := tasks.Load(files.Files{file.New(parent), file.New(child)}, map[string]string{"Task": "custom"}); err != nil {
		t.Fatal(err)
	}

	// Runtime workdir changes must not rebase a source loaded through a relative path.
	t.Chdir(t.TempDir())
	parentPath := filepath.ToSlash(filepath.Join(root, parent))
	childPath := filepath.ToSlash(filepath.Join(root, child))
	parentDir := filepath.ToSlash(filepath.Dir(parentPath))
	childDir := filepath.ToSlash(filepath.Dir(childPath))
	for name, want := range map[string]string{"parent": parentPath, "child": childPath, "shared": childPath} {
		if got := filepath.ToSlash(tasks[name].Source); got != want {
			t.Errorf("%s source = %q, want %q", name, got, want)
		}
	}
	if got := tasks["shared"].Commands[0]; got != childPath {
		t.Errorf("overridden task file = %q, want %q", got, childPath)
	}
	if got := tasks["child"]; got.Workdir != childDir || got.EnvFile[0] != childDir+"/settings.env" {
		t.Errorf("task-relative metadata: workdir=%q, env_file=%v", got.Workdir, got.EnvFile)
	}

	for name, want := range map[string]string{
		"parent": parentPath + "|" + parentDir + "|" + parentPath + "|" + parentDir,
		"child":  parentPath + "|" + parentDir + "|" + childPath + "|" + childDir,
	} {
		definition := tasks[name]
		got, err := tmpl.Expand([]byte(definition.Commands[0]), definition.TemplateContext(nil))
		if err != nil || string(got) != want {
			t.Errorf("%s command = %q, %v; want %q", name, got, err, want)
		}
	}
}
