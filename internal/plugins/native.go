package plugins

import (
	"reflect"

	"github.com/traefik/yaegi/v2/vm"

	"github.com/idelchi/aura/sdk"
)

// registerSDK exposes the host SDK value types to the VM's native package bridge.
func registerSDK() {
	vm.RegisterNativePackage(&vm.Package{Path: "github.com/idelchi/aura/sdk", Types: map[string]reflect.Type{
		"Role":                    reflect.TypeFor[sdk.Role](),
		"Result":                  reflect.TypeFor[sdk.Result](),
		"ToolCall":                reflect.TypeFor[sdk.ToolCall](),
		"Context":                 reflect.TypeFor[sdk.Context](),
		"StreamContext":           reflect.TypeFor[sdk.StreamContext](),
		"StreamResult":            reflect.TypeFor[sdk.StreamResult](),
		"BeforeChatContext":       reflect.TypeFor[sdk.BeforeChatContext](),
		"AfterResponseContext":    reflect.TypeFor[sdk.AfterResponseContext](),
		"BeforeToolContext":       reflect.TypeFor[sdk.BeforeToolContext](),
		"BeforeToolResult":        reflect.TypeFor[sdk.BeforeToolResult](),
		"AfterToolContext":        reflect.TypeFor[sdk.AfterToolContext](),
		"OnErrorContext":          reflect.TypeFor[sdk.OnErrorContext](),
		"AfterCompactionContext":  reflect.TypeFor[sdk.AfterCompactionContext](),
		"OnAgentSwitchContext":    reflect.TypeFor[sdk.OnAgentSwitchContext](),
		"ResponseModification":    reflect.TypeFor[sdk.ResponseModification](),
		"ErrorModification":       reflect.TypeFor[sdk.ErrorModification](),
		"RequestModification":     reflect.TypeFor[sdk.RequestModification](),
		"TokenState":              reflect.TypeFor[sdk.TokenState](),
		"Stats":                   reflect.TypeFor[sdk.Stats](),
		"ToolCount":               reflect.TypeFor[sdk.ToolCount](),
		"ModelInfo":               reflect.TypeFor[sdk.ModelInfo](),
		"FeatureState":            reflect.TypeFor[sdk.FeatureState](),
		"SandboxFeatureState":     reflect.TypeFor[sdk.SandboxFeatureState](),
		"Turn":                    reflect.TypeFor[sdk.Turn](),
		"ToolSchema":              reflect.TypeFor[sdk.ToolSchema](),
		"ToolParameters":          reflect.TypeFor[sdk.ToolParameters](),
		"ToolProperty":            reflect.TypeFor[sdk.ToolProperty](),
		"ToolPaths":               reflect.TypeFor[sdk.ToolPaths](),
		"ToolConfig":              reflect.TypeFor[sdk.ToolConfig](),
		"CommandSchema":           reflect.TypeFor[sdk.CommandSchema](),
		"CommandResult":           reflect.TypeFor[sdk.CommandResult](),
		"CompactionModification":  reflect.TypeFor[sdk.CompactionModification](),
		"BeforeCompactionContext": reflect.TypeFor[sdk.BeforeCompactionContext](),
		"MessageToolCall":         reflect.TypeFor[sdk.MessageToolCall](),
		"Message":                 reflect.TypeFor[sdk.Message](),
		"TransformContext":        reflect.TypeFor[sdk.TransformContext](),
	}})
}
