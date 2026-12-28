package assistant

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/tool/call"
)

// Use the interpreted hooks and real tool results, including a multi-call reply.
func TestToolCycles(t *testing.T) {
	for _, backup := range []string{"Backup", ""} {
		t.Run("backup="+backup, func(t *testing.T) {
			script := filepath.Join(t.TempDir(), "backup.json")
			if err := os.WriteFile(script, []byte(`{"models":[{"name":"script","context":32768}],"steps":[{"content":"took over"}]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			a := pluginAssistant(t, "../../plugins/optional/tool-cycles", map[string]string{
				"config/providers/backup.yaml": fmt.Sprintf("backup:\n  type: script\n  script: %q\n", script),
				"config/agents/backup.md":      "---\nname: Backup\nmodel: {provider: backup, name: script, context: 32768}\nmode: Ask\nsystem: Test\n---\n",
				"config/features/plugins.yaml": "plugins:\n  config:\n    local:\n      tool-cycles:\n        cycles: 2\n",
			})
			a.resolved.model = &model.Model{Name: "test"}
			requests := 0
			a.agent.Provider = toolFilterProvider{Provider: a.agent.Provider, respond: func(req request.Request) message.Message {
				requests++
				has := func(s string) bool {
					return slices.ContainsFunc(req.Messages, func(m message.Message) bool { return strings.Contains(m.Content, s) })
				}
				if requests == 3 && !has("Check what changed") || requests == 5 && !has("different method") {
					t.Fatalf("missing cycle advisory on request %d", requests)
				}
				if requests > 6 {
					tools := req.Tools.Render()
					if backup != "" || !has("unavailable for the rest") || strings.Contains(tools, "tool: Ls\n") ||
						strings.Contains(tools, "tool: Glob\n") || !strings.Contains(tools, "tool: Bash\n") {
						t.Fatal("failed to interrupt the repeated calls")
					}
					return message.Message{Content: "finished with gaps"}
				}
				return message.Message{Calls: []call.Call{
					{ID: fmt.Sprintf("ls-%d", requests), Name: "Ls", Arguments: call.Arguments{"path": "."}},
					{ID: fmt.Sprintf("glob-%d", requests), Name: "Glob", Arguments: call.Arguments{"pattern": "*.md"}},
				}}
			}}
			if err := a.ProcessOptional(t.Context(), "check", backup); err != nil {
				t.Fatal(err)
			}
			got := a.LastResponse()
			if len(a.loop.toolHistory) != 12 || got.Tools["Ls"] != 6 || got.Tools["Glob"] != 6 {
				t.Fatalf("lost or replayed calls: %+v", got.Tools)
			}
			if backup != "" {
				if got.Agent != backup || got.Content != "took over" || len(a.InjectorState().ToolHistory) != 0 {
					t.Fatalf("handoff: %+v", got)
				}
			} else if got.Content != "finished with gaps" || got.Exhausted {
				t.Fatalf("no backup: %+v", got)
			}
		})
	}
}
