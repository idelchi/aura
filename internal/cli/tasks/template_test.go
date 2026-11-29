package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MakeNowJust/heredoc/v2"
	"github.com/idelchi/godyl/pkg/path/file"
	"github.com/idelchi/godyl/pkg/path/files"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/task"
)

// TestRuntimeFileData exercises task loading followed by per-item command rendering.
func TestRuntimeFileData(t *testing.T) {
	home := t.TempDir()
	rules := filepath.Join(home, "rules.yaml")
	definition := filepath.Join(home, "tasks.yaml")
	if err := os.WriteFile(rules, []byte("media:\n  player: |\n    Recovered scan.\n    {{ literal }}\napps:\n  worker: Recovered poll.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definition, []byte(heredoc.Doc(`
		logs:
		  commands:
		    - |-
		      Assess $[[ .Item ]].
		      $[[- $rules := readFile (printf "%s/rules.yaml" .Config.Source) | fromYaml ]]
		      $[[- with dig (dir .Item) (base .Item) "" $rules ]]
		      Accepted condition: $[[ . ]]
		      $[[- end ]]
	`)), 0o600); err != nil {
		t.Fatal(err)
	}

	var definitions task.Tasks
	if err := definitions.Load(files.Files{file.New(definition)}, nil); err != nil {
		t.Fatal(err)
	}
	command := definitions["logs"].Commands[0]
	data := config.TemplateData{Config: config.ConfigPaths{Source: home}}.Context()
	for _, tc := range []struct{ item, want string }{
		{"media/player", "Assess media/player.\nAccepted condition: Recovered scan.\n{{ literal }}\n"},
		{"apps/worker", "Assess apps/worker.\nAccepted condition: Recovered poll."},
		{"media/other", "Assess media/other."},
		{"other/player", "Assess other/player."},
	} {
		t.Run(tc.item, func(t *testing.T) {
			data["Item"] = tc.item
			got, err := expandCommand(command, data)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}

	// The runtime reader sees edits; broken data must not silently drop exceptions.
	if err := os.WriteFile(rules, []byte("media: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := expandCommand(command, data); err == nil || !strings.Contains(err.Error(), "decoding YAML") {
		t.Fatalf("invalid runtime data: %v", err)
	}
}
