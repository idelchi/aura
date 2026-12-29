package assistant

import (
	"fmt"
	"slices"
	"strings"

	"github.com/idelchi/aura/internal/agent"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/conversation"
	"github.com/idelchi/aura/internal/injector"
	"github.com/idelchi/aura/internal/mcp"
	"github.com/idelchi/aura/internal/session"
	"github.com/idelchi/aura/internal/slash"
	"github.com/idelchi/aura/internal/snapshot"
	"github.com/idelchi/aura/internal/stats"
	"github.com/idelchi/aura/internal/todo"
	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/providers"
)

// Compile-time check that *Assistant implements slash.Context.
var _ slash.Context = (*Assistant)(nil)

// Resolved returns the effective runtime configuration snapshot.
func (a *Assistant) Resolved() config.Resolved { return a.resolved.config }

// SystemPrompt returns the current rendered system prompt.
func (a *Assistant) SystemPrompt() string { return a.agent.Prompt }

// ToolNames returns the names of the currently active tools.
func (a *Assistant) ToolNames() []string {
	visible := a.loop.filterTools(a.agent.Tools)
	names := visible.Names()
	if visible.Has("CallTool") {
		names = append(names, a.loop.filterTools(a.tools.deferred).Names()...)
	}
	return names
}

// LoadedTools returns the names of deferred tools loaded this session.
func (a *Assistant) LoadedTools() []string { return loadedToolNames(a.tools.loaded) }

// loadedToolNames converts a loaded-tools map to a sorted slice.
func loadedToolNames(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}

	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}

	slices.Sort(names)

	return names
}

// mcpServerNames extracts server names from MCP sessions.
func mcpServerNames(sessions []*mcp.Session) []string {
	if len(sessions) == 0 {
		return nil
	}

	names := make([]string, len(sessions))
	for i, s := range sessions {
		names[i] = s.Name
	}

	return names
}

// ResolvedModel returns the resolved model metadata.
func (a *Assistant) ResolvedModel() model.Model { return a.resolved.model.Deref() }

// ToolPolicy returns the effective tool policy (includes persisted approval rules).
func (a *Assistant) ToolPolicy() *config.ToolPolicy { return a.resolved.toolPolicy }

// Cfg returns the runtime configuration.
func (a *Assistant) Cfg() config.Config { return a.cfg }

// Builder returns the conversation builder.
func (a *Assistant) Builder() *conversation.Builder { return a.builder }

// SessionManager returns the session persistence manager.
func (a *Assistant) SessionManager() *session.Manager { return a.session.manager }

// TodoList returns the per-session todo list.
func (a *Assistant) TodoList() *todo.List { return a.tools.todo }

// SessionStats returns the session metrics tracker.
func (a *Assistant) SessionStats() *stats.Stats { return a.session.stats }

// ResetToolCalls starts a new conversation's execution allowances.
func (a *Assistant) ResetToolCalls() {
	a.session.callLimits.Restore(nil)
	a.loop.toolsFilters = nil
}

// Commands returns the slash command registry (nil when commands are not wired).
func (a *Assistant) Commands() *slash.Registry { return a.slashRegistry }

// InjectorRegistry returns the synthetic message injection registry.
func (a *Assistant) InjectorRegistry() *injector.Registry { return a.tools.injectors }

// PluginSummary returns a formatted display of all loaded plugins and their capabilities.
func (a *Assistant) PluginSummary() string {
	var b strings.Builder

	// Hooks (from injector registry — existing display).
	injDisplay := a.tools.injectors.Display()
	if injDisplay != "" {
		b.WriteString(injDisplay)
	}

	// Tools.
	tools := a.tools.plugins.Tools()
	if len(tools) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}

		b.WriteString("Plugin Tools:\n")

		for _, t := range tools {
			fmt.Fprintf(&b, "  %s\n", t.Name())
		}
	}

	// Commands.
	cmds := a.tools.plugins.Commands()
	if len(cmds) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}

		b.WriteString("Plugin Commands:\n")

		for _, cmd := range cmds {
			fmt.Fprintf(&b, "  %s  %s\n", cmd.Name, cmd.Description)
		}
	}

	if b.Len() == 0 {
		return "No plugins loaded."
	}

	return strings.TrimRight(b.String(), "\n")
}

// MCPSessions returns the connected MCP server sessions.
func (a *Assistant) MCPSessions() []*mcp.Session { return a.tools.mcp }

// SnapshotManager returns the current directory's manager, or nil when snapshots
// are disabled, have not been initialized, or the directory is not a Git repo.
func (a *Assistant) SnapshotManager() *snapshot.Manager {
	if a.cfg.Features.Snapshot.IsDisabled() || a.tools.snapshotDir != a.effectiveWorkDir() {
		return nil
	}

	return a.tools.snapshots
}

// EventChan returns the UI event channel for sending events.
func (a *Assistant) EventChan() chan<- ui.Event { return a.events }

// SetVerbose sets the UI thinking display preference.
func (a *Assistant) SetVerbose(val bool) {
	a.toggles.verbose = val
	a.resolved.config.Verbose = val
	a.EmitDisplayHints()
}

// ReadBeforePolicy returns the current read-before enforcement policy.
func (a *Assistant) ReadBeforePolicy() tool.ReadBeforePolicy { return a.tracker.Policy() }

// SetReadBeforePolicy sets the read-before enforcement policy (records as runtime override)
// and rebuilds state so the system prompt reflects the change.
func (a *Assistant) SetReadBeforePolicy(p tool.ReadBeforePolicy) error {
	a.tracker.SetPolicy(p)

	return a.rebuildState()
}

// TurnResponse records the outcome of one prompt, independent of session history and compaction.
type TurnResponse struct {
	Agent     string
	Content   string
	Finish    message.Finish // Reported by the provider for the final response.
	Tools     map[string]int // Successful calls by tool name in this turn.
	Exhausted bool           // An optional prompt ran out of recovery attempts without an answer.
}

func (a *Assistant) recordResponse(response TurnResponse) {
	response.Tools = make(map[string]int)
	for _, call := range a.loop.toolHistory {
		if call.Error == "" {
			response.Tools[call.Name]++
		}
	}
	a.loop.response = response
}

// LastResponse survives non-inference commands, including a switch to another conversation.
func (a *Assistant) LastResponse() TurnResponse { return a.loop.response }

// ClearResponse starts a new unit of work without a previous answer.
func (a *Assistant) ClearResponse() { a.loop.response = TurnResponse{} }

// ExitRequested lets headless task execution honor /exit just like the interactive loop.
func (a *Assistant) ExitRequested() bool { return a.toggles.exitRequested }

// RequestExit signals the assistant loop to exit gracefully.
func (a *Assistant) RequestExit() {
	a.toggles.exitRequested = true
	if a.stream.cancel != nil {
		a.stream.cancel()
	}
	// The exit command persists its result after returning. Finish the cancelled
	// turn's persistence first so the two saves cannot race or overwrite it.
	a.awaitTurn()
}

// ModelListCache returns the cached model list (nil on first call).
func (a *Assistant) ModelListCache() []slash.ProviderModels { return a.modelListCache }

// CacheModelList stores the model list cache.
func (a *Assistant) CacheModelList(v []slash.ProviderModels) { a.modelListCache = v }

// ClearModelListCache invalidates the cached model list.
func (a *Assistant) ClearModelListCache() { a.modelListCache = nil }

// TemplateVars returns the session-wide --set template variables.
func (a *Assistant) TemplateVars() map[string]string { return a.setVars }

// SetNoop enables noop mode — all agent providers are replaced with the noop provider.
// Future agent rebuilds (SetAgent, Reload) and on-demand feature agents (via ResolveAgent)
// also use this provider.
func (a *Assistant) SetNoop(p providers.Provider) {
	a.noopProvider = p
	a.agent.Provider = p
}

// applyNoop replaces the given agent's provider with the noop provider if noop mode is active.
func (a *Assistant) applyNoop(ag *agent.Agent) {
	if a.noopProvider != nil && ag != nil {
		ag.Provider = a.noopProvider
	}
}
