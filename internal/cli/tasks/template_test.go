package tasks

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MakeNowJust/heredoc/v2"
	"github.com/idelchi/godyl/pkg/path/file"
	"github.com/idelchi/godyl/pkg/path/files"

	"github.com/idelchi/aura/internal/assistant"
	"github.com/idelchi/aura/internal/cli/core"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/task"
	"github.com/idelchi/aura/internal/ui"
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
		      $[[- $rules := readFile (printf "%s/rules.yaml" .Task.Dir) | fromYaml ]]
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
	data := definitions["logs"].TemplateContext(nil)
	// The selected agent can come from a different configuration home.
	data["Config"] = config.ConfigPaths{Source: t.TempDir()}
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

// TestTaskSourceRuntime keeps task paths independent of the selected agent's home
// across setup, bindings, hooks, commands and foreach execution.
func TestTaskSourceRuntime(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(t.TempDir(), ".aura")
	if err := os.CopyFS(home, os.DirFS("../../../tests/fixtures/base/.aura")); err != nil {
		t.Fatal(err)
	}
	definition := filepath.Join(dir, "tasks.yaml")
	for name, content := range map[string]string{
		"settings.env": "SETTING=from-file\n",
		"items.txt":    "one\ntwo\n",
		"tasks.yaml": heredoc.Doc(`
			check:
			  workdir: '{{ .Task.Dir }}/work'
			  env_file:
			    - '{{ .Task.Dir }}/settings.env'
			  env:
			    OUTPUT: '$[[ .Task.Dir ]]/result'
			    SOURCE: '$[[ .Task.File ]]'
			  vars:
			    Task: custom
			  features:
			    tools:
			      bindings:
			        Bash:
			          command: 'printf %s $[[ .Task.File | shellQuote ]]'
			  pre:
			    - printf 'pre:%s:%s\n' $[[ .Task.File | shellQuote ]] "${SETTING}" >> "${OUTPUT}"
			  foreach:
			    file: '$[[ .Task.Dir ]]/items.txt'
			  commands:
			    - '!printf "command:%s:%s:%s:%s\n" $[[ .Item | shellQuote ]] $[[ .Task.File | shellQuote ]] $[[ .Vars.Task | shellQuote ]] "${SOURCE}" >> "${OUTPUT}"'
			  finally:
			    - '!printf "finally:%s\n" $[[ .Task.File | shellQuote ]] >> "${OUTPUT}"'
			  post:
			    - printf 'post:%s:%s\n' $[[ .Task.File | shellQuote ]] $[[ .Result.Status | shellQuote ]] >> "${OUTPUT}"
		`),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	var definitions task.Tasks
	if err := definitions.Load(files.Files{file.New(definition)}, nil); err != nil {
		t.Fatal(err)
	}

	flags := core.Flags{Home: home, Agent: "Test", Dry: "noop", WithoutPlugins: true, Writer: io.Discard, IsSet: core.NotSet}
	err := core.RunSession(t.Context(), flags, core.Selection{}, core.HeadlessUI,
		func(ctx context.Context, _ context.CancelCauseFunc, asst *assistant.Assistant, u ui.UI) error {
			go u.Run(ctx) //nolint:errcheck
			check := definitions["check"]
			if err := runTask(io.Discard, ctx, asst, u, check, false, "", 0); err != nil {
				return err
			}
			output, err := asst.ExecuteSubTool(ctx, "Bash", map[string]any{"command": "printf wrong"})
			if err != nil || !strings.Contains(output, filepath.ToSlash(definition)) {
				return fmt.Errorf("task-relative binding: %q (%v)", output, err)
			}
			data := runtimeData(asst, check, nil)
			got, err := expandCommand("{{ .Config.Source }}|{{ .Task.File }}", data)
			if want := home + "|" + filepath.ToSlash(definition); err != nil || got != want {
				return fmt.Errorf("agent/task homes: %q (%v), want %q", got, err, want)
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.ToSlash(definition)
	want := "pre:" + path + ":from-file\n" +
		"command:one:" + path + ":custom:" + path + "\n" +
		"command:two:" + path + ":custom:" + path + "\n" +
		"finally:" + path + "\n" +
		"post:" + path + ":completed\n"
	if got, err := os.ReadFile(filepath.Join(dir, "result")); err != nil || string(got) != want {
		t.Fatalf("task phases = %q (%v), want %q", got, err, want)
	}
}
