package assistant

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/idelchi/aura/internal/calllimit"
	"github.com/idelchi/aura/internal/condition"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/internal/hooks"
	"github.com/idelchi/aura/internal/providers"
	"github.com/idelchi/aura/internal/session"
	"github.com/idelchi/aura/internal/subagent"
	"github.com/idelchi/aura/internal/tools"
	"github.com/idelchi/aura/internal/tools/vision"
	"github.com/idelchi/aura/internal/ui"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/aura/pkg/sandbox"
	"github.com/idelchi/aura/pkg/tokens"
)

// RunSubagent starts a fresh delegation unless the caller names a private conversation.
func (a *Assistant) RunSubagent(ctx context.Context, agentName, prompt, name string) (subagent.Result, error) {
	var child session.Delegation
	if name != "" {
		saved, err := a.session.delegations.checkout(name)
		if err != nil {
			return subagent.Result{}, err
		}
		defer func() { a.session.delegations.release(name, child) }()
		if saved.Agent != "" {
			if agentName != "" && !strings.EqualFold(agentName, saved.Agent) {
				return subagent.Result{}, fmt.Errorf("subagent session %q belongs to %q", name, saved.Agent)
			}
			agentName = saved.Agent
		}
		child = saved
	}

	runner, err := a.subagentRunner(ctx, agentName, &child)
	if err != nil {
		return subagent.Result{}, fmt.Errorf("resolve subagent: %w", err)
	}
	child.Agent = runner.Agent

	result, err := runner.Run(ctx, prompt)
	a.session.stats.RecordTokens(result.Usage)
	a.session.stats.MergeToolCalls(result.Tools)
	debug.Log("[subagent] done calls=%d tokens=%d", result.ToolCalls, result.Usage.Total())
	return result, err
}

// subagentRunner selects the model before constructing the provider or rendering the role.
// A parallel Task must never mutate the caller's config, runtime or loaded tools.
func (a *Assistant) subagentRunner(ctx context.Context, requested string, child *session.Delegation) (*subagent.Runner, error) {
	cfg := a.cfg
	role, err := cfg.Delegate(requested, a.agent.Name, a.agent.Model)
	if err != nil {
		return nil, err
	}
	name, mode, active := role.Name, role.Mode, role.Model
	debug.Log("[subagent] spawning agent=%q provider=%s model=%s mode=%s", name, active.Provider, active.Name, mode)

	// The caller sets this run's budget. The role supplies its own tool settings.
	maxSteps := cfg.Features.Subagent.MaxSteps
	features, err := cfg.ResolveFeatures(a.globalFeatures, name, mode)
	if err != nil {
		return nil, fmt.Errorf("features: %w", err)
	}
	if err := features.ValidateResolved(); err != nil {
		return nil, err
	}
	if a.toggles.sandboxOverride != nil {
		features.Sandbox.Enabled = a.toggles.sandboxOverride
	}
	if features.Sandbox.IsEnabled() {
		if err := features.Sandbox.EffectiveRestrictions().Check(sandbox.ABI()); err != nil {
			return nil, err
		}
	}
	cfg.Features = features

	backend := cfg.Providers.Get(active.Provider)
	if backend == nil {
		return nil, fmt.Errorf("provider %q not found", active.Provider)
	}
	provider, err := providers.New(*backend)
	if err != nil {
		return nil, err
	}
	resolved, err := provider.Model(ctx, active.Name)
	if err != nil {
		return nil, fmt.Errorf("model %q: %w", active.Name, err)
	}

	active.Think, err = resolved.NormalizeThinking(active.Think, false)
	if err != nil {
		return nil, err
	}

	rt, err := a.subagentRuntime(cfg, child)
	if err != nil {
		return nil, err
	}
	pending := len(child.Todos.FindPending()) > 0 || len(child.Todos.FindInProgress()) > 0
	rt.ConditionState = &condition.State{
		Auto:         a.toggles.auto,
		Todo:         condition.TodoState{Empty: child.Todos.IsEmpty(), Done: !child.Todos.IsEmpty() && !pending, Pending: pending},
		MessageCount: len(child.Messages),
		Model: condition.ModelState{
			Name:          resolved.Name,
			ParamCount:    int64(resolved.ParameterCount),
			ContextLength: int(resolved.ContextLength),
			Capabilities:  resolved.Capabilities.Map(),
		},
	}
	prompt, _, eager, deferred, err := cfg.BuildAgent(name, mode, "", config.TemplateData{
		Provider: config.ProviderData{Name: active.Provider, URL: backend.URL},
		Model:    config.NewModelData(resolved),
	}, a.paths, rt)
	if err != nil {
		return nil, fmt.Errorf("rendering %q: %w", name, err)
	}

	hooksRunner, err := hooks.New(cfg.FilteredHooks(name, mode))
	if err != nil {
		return nil, fmt.Errorf("hooks: %w", err)
	}
	hooksRunner.OnStart = func(name string) {
		a.send(ui.SpinnerMessage{Text: name + " running…"})
	}

	childPolicy := features.ToolExecution.ReadBefore.ToPolicy()
	if override := a.tracker.RuntimeOverride(); override != nil {
		childPolicy = *override
	}

	req := active.Request(resolved)
	req.SessionID = a.session.manager.RoutingID()
	req.ResponseFormat = role.ResponseFormat
	return &subagent.Runner{
		Conversation:     child,
		Provider:         provider,
		Tools:            eager,
		Deferred:         deferred,
		Prompt:           prompt.String(),
		Request:          req,
		Vision:           vision.Resolve(features.Vision, cfg.Agents, active, resolved),
		MaxSteps:         maxSteps,
		Policies:         []config.ToolPolicy{*a.resolved.toolPolicy, cfg.EffectiveToolPolicy(name, mode)},
		ExecuteOverride:  a.subagentExecuteOverride(features, child),
		PathChecker:      a.subagentPathChecker(features.Sandbox),
		ResultGuard:      buildResultGuard(features, a.estimator),
		HooksRunner:      hooksRunner,
		LSPManager:       a.tools.lsp,
		CWD:              a.effectiveWorkDir(),
		Estimate:         a.estimator.EstimateLocal,
		Agent:            name,
		ReadBeforePolicy: childPolicy,
	}, nil
}

// subagentRuntime uses the normal built-ins with private state, including a
// private todo list. Only tools already registered for this session can be used.
// Parent-only callbacks (Task, Batch, Ask and Done) are never attached.
func (a *Assistant) subagentRuntime(cfg config.Config, child *session.Delegation) (*config.Runtime, error) {
	rt := *a.rt
	rt.OptInTools = slices.Clone(cfg.Features.ToolExecution.OptIn)
	for _, plugin := range a.tools.plugins.Tools() {
		if plugin.IsOptIn() {
			rt.OptInTools = append(rt.OptInTools, plugin.Name())
		}
	}
	all, err := tools.All(cfg, a.paths, &rt, &child.Todos, a.events, a.tools.plugins, a.tools.lsp, a.estimator.EstimateLocal)
	if err != nil {
		return nil, err
	}
	include, exclude := cfg.MCPFilter(&rt)
	servers := config.FilterMCPs(cfg.MCPs, include, exclude)
	for _, session := range a.tools.mcp {
		if servers.Get(session.Name) != nil {
			for _, t := range session.Tools() {
				all.Add(t)
			}
		}
	}
	all = slices.DeleteFunc(all, func(t tool.Tool) bool { return !a.rt.AllTools.Has(t.Name()) })
	rt.AllTools = a.loop.filterTools(all.Filtered(cfg.GlobalFilter(&rt)))
	return &rt, nil
}

// subagentExecuteOverride enforces child allowances and the enclosing conversation's
// allowances before either direct or sandboxed execution.
func (a *Assistant) subagentExecuteOverride(features config.Features, child *session.Delegation) func(context.Context, tool.Tool, map[string]any) (string, error) {
	limits := new(calllimit.Limiter)
	limits.Restore(child.ToolCallUsage)
	return func(ctx context.Context, t tool.Tool, args map[string]any) (string, error) {
		defer func() { child.ToolCallUsage = limits.Snapshot() }()
		return limits.Run(ctx, t.Name(), features.ToolExecution.CallLimits, func(ctx context.Context) (string, error) {
			return a.runTool(ctx, t, args, &features)
		})
	}
}

// Check both scopes before running any hooks or starting the tool process.
func (a *Assistant) subagentPathChecker(child config.SandboxFeature) subagent.PathChecker {
	sb := buildSandbox(child.IsEnabled() && sandbox.IsAvailable(), child.EffectiveRestrictions(), a.effectiveWorkDir())
	return func(read, write []string) error {
		if err := a.CheckPaths(read, write); err != nil {
			return err
		}
		return checkPaths(sb, read, write)
	}
}

// buildResultGuard returns a guard that rejects tool results exceeding the absolute token limit.
// Uses tokens mode (not percentage) because the subagent has its own context window — percentage
// checks against the main assistant's context state would produce wrong results.
func buildResultGuard(features config.Features, est *tokens.Estimator) subagent.ResultGuardFunc {
	maxTokens := features.ToolExecution.Result.MaxTokens

	return func(ctx context.Context, _, result string, imageTokens int) error {
		t := est.Estimate(ctx, result) + imageTokens
		if maxTokens > 0 && t > maxTokens {
			return fmt.Errorf("tool result too large (%d estimated tokens, limit %d)", t, maxTokens)
		}

		return nil
	}
}
