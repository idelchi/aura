package tasks

import (
	"maps"

	"github.com/idelchi/aura/internal/assistant"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/task"
)

// runtimeData combines the current assistant context with task-local variables.
// Shared fields are reserved; task vars and environment remain accessible by key
// and through .Vars. Recompute before execution so /model and /agent changes are visible.
func runtimeData(asst *assistant.Assistant, t task.Task, vars map[string]string) map[string]any {
	data := asst.TemplateData()
	data.Vars = config.ToAnyMap(vars)
	result := t.TemplateContext(vars)
	maps.Copy(result, data.Context())
	result["Context"] = asst.Status().Tokens
	result["Response"] = asst.LastResponse()
	return result
}
