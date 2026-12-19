package assistant

import (
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/internal/mcp"
	"github.com/idelchi/aura/internal/ui"
)

// closeMCPSessions removes MCP tools from AllTools, closes all sessions, and clears the slice.
// Must be called before reconnecting to avoid stale tools blocking fresh ones
// (Tools.Add skips tools that already exist by name).
func (a *Assistant) closeMCPSessions() {
	for _, s := range a.tools.mcp {
		for _, t := range s.Tools() {
			a.rt.AllTools.Remove(t.Name())
		}

		if err := s.Close(); err != nil {
			debug.Log("[mcp] close %s: %v", s.Name, err)
		}
	}

	a.tools.mcp = nil
}

// addMCPTools adds tools from sessions and re-applies global filters.
func (a *Assistant) addMCPTools(sessions []*mcp.Session) {
	for _, s := range sessions {
		for _, t := range s.Tools() {
			a.rt.AllTools.Add(t)
		}
	}

	if include, exclude := a.cfg.GlobalFilter(a.rt); len(include) > 0 || len(exclude) > 0 {
		a.rt.AllTools = a.rt.AllTools.Filtered(include, exclude)
	}
}

// RegisterMCPTools integrates the connected sessions of results into the running
// assistant and records the failed connections. It adds discovered tools to AllTools
// and re-applies CLI tool filters. It does NOT call rebuildState — the caller
// (RunSession) is responsible for triggering a rebuild after all MCP servers are connected.
func (a *Assistant) RegisterMCPTools(results []mcp.Result) {
	var sessions []*mcp.Session

	a.tools.mcpFailures = nil

	for _, r := range results {
		if r.Session != nil {
			sessions = append(sessions, r.Session)
		} else {
			a.tools.mcpFailures = append(a.tools.mcpFailures, r)
		}
	}

	a.tools.mcp = sessions
	a.addMCPTools(sessions)
}

// MCPFailures returns the MCP servers whose last connection attempt failed.
func (a *Assistant) MCPFailures() []mcp.Result { return a.tools.mcpFailures }

// MCPConfinement returns the confinement for sandboxed stdio MCP servers of this session.
func (a *Assistant) MCPConfinement() mcp.Confinement {
	return a.cfg.MCPConfinement(a.effectiveWorkDir())
}

// RegisterMCPSession appends a single MCP session mid-conversation.
// Unlike RegisterMCPTools (used at startup), this calls rebuildState so
// the new tools appear immediately in the agent's tool list and status bar.
func (a *Assistant) RegisterMCPSession(s *mcp.Session) error {
	a.tools.mcp = append(a.tools.mcp, s)
	a.addMCPTools([]*mcp.Session{s})

	return a.rebuildState()
}

// A turn must not proceed with a required server's old permissions.
type confinementError struct{ error }

// refreshConfinement replaces only stdio servers whose launch policy changed.
// Keep the old set intact if a required replacement cannot be started.
func (a *Assistant) refreshConfinement(cfg config.Config) error {
	if len(a.tools.mcp) == 0 {
		return nil
	}
	next := cfg.MCPConfinement(a.effectiveWorkDir())
	servers := make(map[string]mcp.Server)
	for _, s := range a.tools.mcp {
		if server := cfg.MCPs.Get(s.Name); server != nil && s.NeedsConfinement(*server, next) {
			servers[s.Name] = *server
		}
	}
	if len(servers) == 0 {
		return nil
	}
	results := mcp.ConnectAll(a.ctx, servers, next, nil)
	if err := mcp.RequiredFailures(results); err != nil {
		for _, r := range results {
			if r.Session != nil {
				_ = r.Session.Close()
			}
		}
		return &confinementError{err}
	}
	kept := a.tools.mcp[:0]
	for _, s := range a.tools.mcp {
		if _, replace := servers[s.Name]; !replace {
			kept = append(kept, s)
			continue
		}
		for _, t := range s.Tools() {
			a.rt.AllTools.Remove(t.Name())
		}
		_ = s.Close()
	}
	a.tools.mcp = kept
	for _, r := range results {
		if r.Session != nil {
			a.tools.mcp = append(a.tools.mcp, r.Session)
			a.addMCPTools([]*mcp.Session{r.Session})
		} else {
			a.tools.mcpFailures = append(a.tools.mcpFailures, r)
			a.send(ui.CommandResult{Message: r.StatusDisplay(), Level: ui.LevelWarn})
		}
	}
	return nil
}
