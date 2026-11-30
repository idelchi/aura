package plugins

import (
	"fmt"
	"go/constant"
	"go/types"

	"github.com/traefik/yaegi/v2/vm"

	"github.com/idelchi/aura/sdk"
)

// probeSDKVersion reads the plugin's type-checked version constant, not the host copy.
func probeSDKVersion(p *vm.Plugin) string {
	seen := map[*types.Package]bool{}
	var visit func(*types.Package) string
	visit = func(pkg *types.Package) string {
		if seen[pkg] {
			return ""
		}
		seen[pkg] = true
		if pkg.Path() == "github.com/idelchi/aura/sdk/version" {
			if c, ok := pkg.Scope().Lookup("Version").(*types.Const); ok {
				return constant.StringVal(c.Val())
			}
		}
		for _, imp := range pkg.Imports() {
			if value := visit(imp); value != "" {
				return value
			}
		}
		return ""
	}
	return visit(p.Pkg.Pkg)
}

// Capabilities describes what a plugin exports.
type Capabilities struct {
	SDKVersion  string   // empty if no vendored SDK
	Hooks       []string // timing strings: "BeforeChat", etc.
	ToolName    string   // empty if no tool
	CommandName string   // empty if no command
}

// ProbeCapabilities discovers plugin exports without granting environment or process execution.
func ProbeCapabilities(dir string) (caps Capabilities, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("plugin metadata panic: %v", value)
		}
	}()
	path, err := readModulePath(dir)
	if err != nil {
		return Capabilities{}, err
	}
	registerSDK()
	engine, err := vm.Load(vm.Options{
		Dir:    dir,
		Root:   dir,
		Cancel: true,
		Env:    []string{},
		Exec:   vm.ExecMock,
		Modes:  map[string]vm.Mode{"github.com/idelchi/aura/sdk": vm.ModeNative},
	}, path)
	if err != nil {
		return Capabilities{}, err
	}
	defer engine.Close()
	p := &Plugin{engine: engine}
	caps = Capabilities{SDKVersion: probeSDKVersion(engine)}
	for _, def := range timingRegistry {
		if engine.Pkg.Func(def.Name) != nil {
			if _, err := p.function(def.Name, def.signature); err != nil {
				return caps, err
			}
			caps.Hooks = append(caps.Hooks, def.Timing.String())
		}
	}
	if engine.Pkg.Func("Schema") != nil {
		value, err := bind[func() sdk.ToolSchema](p, "Schema")
		if err != nil {
			return caps, err
		}
		caps.ToolName = value().Name
	}
	if engine.Pkg.Func("Command") != nil {
		value, err := bind[func() sdk.CommandSchema](p, "Command")
		if err != nil {
			return caps, err
		}
		caps.CommandName = value().Name
	}
	return caps, nil
}
