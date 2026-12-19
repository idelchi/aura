package tasks

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/idelchi/aura/internal/assistant"
	"github.com/idelchi/aura/internal/cli/core"
	"github.com/idelchi/aura/internal/session"
	"github.com/idelchi/aura/internal/task"
	"github.com/idelchi/aura/internal/ui"
)

// TestTaskHandoff runs two real conversations with deterministic provider responses.
func TestTaskHandoff(t *testing.T) {
	home := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("config/features/quiet.yaml", "title:\n  disabled: true\nsnapshot:\n  disabled: true\n")
	for agent, steps := range map[string]string{
		"worker":   `{"content":"ready"},{"content":"fixed"}`,
		"reviewer": `{"content":"REVISE"},{"content":"PASS"}`,
	} {
		write(agent+".json", `{"models":[{"name":"script","context":32768}],"steps":[`+steps+`]}`)
		write("config/providers/"+agent+".yaml", fmt.Sprintf("%s:\n  type: script\n  script: %s/%s.json\n", agent, filepath.ToSlash(home), agent))
		write("config/agents/"+agent+".md", fmt.Sprintf("---\nname: %s\nmodel:\n  provider: %s\n  name: script\n  context: 32768\n---\nYou are %s.\n", agent, agent, agent))
	}
	run := func(def task.Task) {
		t.Helper()
		def.ApplyDefaults()
		flags := core.Flags{Home: home, WithoutPlugins: true, Writer: io.Discard, IsSet: core.NotSet}
		err := core.RunSession(t.Context(), flags, core.Selection{Agent: def.Agent}, core.HeadlessUI,
			func(ctx context.Context, _ context.CancelCauseFunc, a *assistant.Assistant, u ui.UI) error {
				go u.Run(ctx) //nolint:errcheck
				return runTask(io.Discard, ctx, a, u, def, false, "", 0)
			})
		if err != nil {
			t.Fatal(err)
		}
	}
	run(task.Task{Name: "build", Agent: "worker", Session: "work", Commands: []string{"Build."}})
	run(task.Task{
		Name: "review", Agent: "reviewer", Session: "review",
		ForEach: &task.ForEach{Shell: "printf '1\\n2\\n3\\n4\\n'", Retries: 1},
		Commands: []string{
			`{{ if .Response.Content }}{{ fail "stale response" }}{{ end }}`,
			`{{ if eq .Item "1" }}/continue{{ end }}`,
			`{{ if ne .Item "2" }}/resume review{{ end }}`,
			"Review.",
			`{{ if eq .Response.Content "PASS" }}/break{{ end }}`,
			"/resume work",
			"Feedback from {{ .Response.Agent }}: {{ .Response.Content }}",
		},
		Finally: []string{`{{ if ne .Response.Content "PASS" }}{{ fail "lost final answer" }}{{ end }}`},
		Post:    []string{`{{ if or (ne .Result.Completed 3) (ne .Result.Unprocessed 1) (ne (index .Result.Items 1).Metrics.Iterations 2) }}{{ fail .Result.Summary }}{{ end }}`},
	})
	store := session.NewStore(filepath.Join(home, "sessions"))
	for id, agent := range map[string]string{"work": "worker", "review": "reviewer"} {
		saved, err := store.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Meta.Agent != agent || len(saved.Messages) != 5 {
			t.Fatalf("%s: %s, %d messages", id, saved.Meta.Agent, len(saved.Messages))
		}
		if id == "work" && saved.Messages[3].Content != "Feedback from reviewer: REVISE" {
			t.Fatalf("wrong handoff: %q", saved.Messages[3].Content)
		}
	}
	run(task.Task{Name: "stop", Agent: "worker", ForEach: &task.ForEach{Shell: "printf '1\\n2\\n'"},
		Commands: []string{"/exit", "!false"}, Finally: []string{"!false"},
		Post: []string{`{{ if ne .Result.Unprocessed 1 }}{{ fail .Result.Summary }}{{ end }}`},
	})
}
