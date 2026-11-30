package plugins

import (
	"context"
	"fmt"
	"slices"

	"github.com/traefik/yaegi/v2/vm"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/sdk"
	"github.com/idelchi/aura/sdk/version"
	"github.com/idelchi/godyl/pkg/env"
)

// Plugin holds a loaded Yaegi interpreter and its discovered hooks and/or tool.
type Plugin struct {
	name      string
	dir       string
	condition string
	enabled   bool
	once      bool
	configDir string // project .aura/ directory, passed to tool Init()
	engine    *vm.Plugin
	hooks     []*Hook
	tool      *PluginTool
	command   *PluginCommand

	mergedConfig map[string]any // merged plugin config (plugin.yaml → global → local)

	// Allowlist shared by startup environment and per-call task values.
	envWhitelist []string // from config.Plugin.Env
	unrestricted bool     // env: ["*"]
}

// Load reads a vendored Go module and binds its hook, tool and command exports.
// Startup environment is isolated; task environment is passed in sdk.Context.Env.
func Load(
	name string,
	cfg config.Plugin,
	unsafe bool,
	configDir string,
	mergedConfig map[string]any,
) (plugin *Plugin, err error) {
	defer func() {
		if value := recover(); value != nil {
			plugin = nil
			err = fmt.Errorf("plugin %q: initialization panic: %v", name, value)
		}
	}()
	dir := cfg.Dir()

	// Read module path from go.mod.
	modulePath, err := readModulePath(dir)
	if err != nil {
		return nil, fmt.Errorf("plugin %q: %w", name, err)
	}

	registerSDK()
	initialEnv := []string{}
	for key, value := range env.FromEnv() {
		if slices.Contains(cfg.Env, "*") || slices.Contains(cfg.Env, key) {
			initialEnv = append(initialEnv, key+"="+value)
		}
	}
	opts := vm.Options{
		Dir:    dir,
		Root:   dir,
		Cancel: true,
		Env:    initialEnv,
		Modes:  map[string]vm.Mode{"github.com/idelchi/aura/sdk": vm.ModeNative},
	}
	if unsafe {
		opts.Exec = vm.ExecReal
	}
	engine, err := vm.Load(opts, modulePath)
	if err != nil {
		return nil, fmt.Errorf("plugin %q: loading %s: %w", name, dir, err)
	}
	loaded := false
	defer func() {
		if !loaded {
			engine.Close()
		}
	}()
	if err := IsSDKCompatible(probeSDKVersion(engine), version.Version); err != nil {
		return nil, fmt.Errorf("plugin %q: %w; update and vendor this plugin", name, err)
	}

	p := &Plugin{
		name:         name,
		dir:          dir,
		condition:    cfg.Condition,
		enabled:      cfg.IsEnabled(),
		once:         cfg.Once,
		configDir:    configDir,
		engine:       engine,
		mergedConfig: mergedConfig,
		envWhitelist: cfg.Env,
		unrestricted: slices.Contains(cfg.Env, "*"),
	}

	if err := p.probeHooks(); err != nil {
		return nil, err
	}

	if err := p.probeTool(cfg); err != nil {
		return nil, err
	}

	if err := p.probeCommand(); err != nil {
		return nil, err
	}

	if len(p.hooks) == 0 && p.tool == nil && p.command == nil {
		return nil, fmt.Errorf(
			"plugin %q: no hook, tool, or command functions found "+
				"(expected BeforeChat/.../OnError, Schema/Execute, or Command/ExecuteCommand in package %q)",
			name, modulePath,
		)
	}

	toolInfo := ""

	if p.tool != nil {
		toolInfo = ", tool=" + p.tool.Name()
	}

	cmdInfo := ""

	if p.command != nil {
		cmdInfo = ", command=" + p.command.Name()
	}

	debug.Log("[plugin] loaded %q from %s (%d hooks%s%s, pkg=%s)", name, dir, len(p.hooks), toolInfo, cmdInfo, modulePath)

	loaded = true
	return p, nil
}

// probeHooks looks up each known hook symbol in the interpreter.
// Missing hooks are silently skipped; type mismatches are errors.
func (p *Plugin) probeHooks() error {
	for _, def := range timingRegistry {
		if p.engine.Pkg.Func(def.Name) == nil {
			continue
		}
		v, err := p.function(def.Name, def.signature)
		if err != nil {
			return fmt.Errorf("plugin %q: %w", p.name, err)
		}
		hook, err := newHook(p.name, def.Timing, p.condition, p.enabled, p.once, v)
		if err != nil {
			return fmt.Errorf("plugin %q: %w", p.name, err)
		}
		hook.environment = p.environment
		hook.pluginConfig = p.mergedConfig
		p.hooks = append(p.hooks, hook)
	}
	return nil
}

// Hooks returns the injector wrappers for all discovered hooks.
func (p *Plugin) Hooks() []*Hook {
	return p.hooks
}

// Tool returns the tool exported by this plugin, or nil if it's hook-only.
func (p *Plugin) Tool() *PluginTool {
	return p.tool
}

// Command returns the command exported by this plugin, or nil if none.
func (p *Plugin) Command() *PluginCommand {
	return p.command
}

// probeCommand looks for Command and ExecuteCommand exports in the plugin interpreter.
// If Command is found, ExecuteCommand is required.
func (p *Plugin) probeCommand() error {
	if p.engine.Pkg.Func("Command") == nil {
		return nil
	}
	schemaFn, err := bind[func() sdk.CommandSchema](p, "Command")
	if err != nil {
		return err
	}
	execFn, err := bind[func(context.Context, string, sdk.Context) (sdk.CommandResult, error)](p, "ExecuteCommand")
	if err != nil {
		return err
	}

	schema := schemaFn()

	p.command = &PluginCommand{
		schema:       schema,
		execute:      execFn,
		environment:  p.environment,
		pluginConfig: p.mergedConfig,
	}

	debug.Log("[plugin] %q: registered command /%s", p.name, schema.Name)

	return nil
}

// Close releases the VM and stops goroutines owned by the plugin.
func (p *Plugin) Close() {
	if err := p.engine.Close(); err != nil {
		debug.Log("[plugin] close %s: %v", p.name, err)
	}
}

// environment filters task values with the same allowlist as startup environment.
func (p *Plugin) environment(e env.Env) map[string]string {
	result := make(map[string]string)
	for key, value := range e {
		if p.unrestricted || slices.Contains(p.envWhitelist, key) {
			result[key] = value
		}
	}
	return result
}
