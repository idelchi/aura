package assistant

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/config/override"
	"github.com/idelchi/aura/internal/mcp"
	"github.com/idelchi/aura/pkg/sandbox"
)

func TestSandboxLayers(t *testing.T) {
	a := selectionAssistant(t)
	a.globalFeatures.Sandbox = config.SandboxFeature{
		Enabled: new(true),
		Restrictions: sandbox.Restrictions{Signals: new(true), Network: sandbox.Network{
			Connect: sandbox.Ports{TCP: []uint16{443}, UDP: []uint16{53}},
		}},
	}
	key, ag := a.cfg.Agents.GetWithKey(a.agent.Name)
	ag.Metadata.Features.Sandbox.Restrictions.Network.Connect.TCP = []uint16{80}
	a.cfg.Agents[key] = *ag
	mk, mode := a.cfg.Modes.GetWithKey(a.agent.Mode)
	mode.Metadata.Features.Sandbox.Restrictions.Signals = new(false)
	a.cfg.Modes[mk] = *mode
	if err := a.RebuildState(); err != nil {
		t.Fatal(err)
	}
	r := a.cfg.EffectiveRestrictions()
	if r.Signals == nil || *r.Signals || !slices.Equal(r.Network.Connect.TCP, []uint16{80}) {
		t.Fatalf("overlays: %+v", r)
	}
	task := config.Features{}
	task.Sandbox.Restrictions.Network.Connect.TCP = []uint16{}
	task.Sandbox.Restrictions.Unix = []string{}
	if err := a.MergeFeatures(task); err != nil {
		t.Fatal(err)
	}
	r = a.MCPConfinement().Spec
	if r.Network.Connect.TCP == nil || len(r.Network.Connect.TCP) != 0 || r.Unix == nil || !slices.Equal(r.Network.Connect.UDP, []uint16{53}) {
		t.Fatalf("lost deny-all or inherited port: %+v", r)
	}
	nodes, err := override.Cache(&config.OverrideTarget{}, []string{
		"features.sandbox.restrictions.network.connect.tcp=[443, 8443]",
		"features.sandbox.restrictions.signals=true",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.overrideNodes = nodes
	if err := a.RebuildState(); err != nil {
		t.Fatal(err)
	}
	if got := a.SandboxDisplay(); !strings.Contains(got, "443 8443") || !strings.Contains(got, "signals") {
		t.Fatal(got)
	}
	if err := a.SetSandbox(false); err != nil {
		t.Fatal(err)
	}
	if err := a.RebuildState(); err != nil {
		t.Fatal(err)
	}
	if a.SandboxRequested() {
		t.Fatal("lost runtime toggle")
	}
}

func TestStrictSandboxRefusal(t *testing.T) {
	if sandbox.ABI() >= 10 {
		t.Skip("all requested controls available")
	}
	a := selectionAssistant(t)
	overlay := config.Features{}
	overlay.Sandbox.Enabled = new(true)
	overlay.Sandbox.Strict = new(true)
	overlay.Sandbox.Restrictions.Network.Bind.UDP = []uint16{}
	if err := a.MergeFeatures(overlay); err == nil || !strings.Contains(err.Error(), "UDP bind") {
		t.Fatalf("strict sandbox: %v", err)
	}
	if err := a.RebuildState(); err != nil {
		t.Fatalf("failed overlay was retained: %v", err)
	}
}

func TestSandboxRequiredServerRejectsUnsupportedChange(t *testing.T) {
	if sandbox.ABI() >= 10 {
		t.Skip("all requested controls available")
	}
	a := selectionAssistant(t)
	current := &mcp.Session{Name: "test", Sandboxed: true, Required: true}
	a.tools.mcp = []*mcp.Session{current}
	defer func() { a.tools.mcp = nil }()
	a.cfg.MCPs = config.StringCollection[mcp.Server]{
		"test": {Command: "test", Sandbox: true, Required: true},
	}
	// An explicitly confined server still requires the policy when tools are off.
	overlay := config.Features{}
	overlay.Sandbox.Enabled = new(false)
	overlay.Sandbox.Strict = new(true)
	overlay.Sandbox.Restrictions.Network.Bind.UDP = []uint16{}
	err := a.MergeFeatures(overlay)
	if _, ok := errors.AsType[*confinementError](err); !ok || !strings.Contains(err.Error(), "UDP bind") {
		t.Fatalf("changed server policy: %v", err)
	}
	if len(a.tools.mcp) != 1 || a.tools.mcp[0] != current {
		t.Fatal("lost the original server during a failed transition")
	}
}

func TestBashShellOverlays(t *testing.T) {
	a := selectionAssistant(t)
	key, mode := a.cfg.Modes.GetWithKey(a.agent.Mode)
	mode.Metadata.Features.ToolExecution.Bash.Shell = "embedded"
	a.cfg.Modes[key] = *mode
	for _, shell := range []string{"embedded", "bash", "invalid"} {
		if shell != "embedded" {
			nodes, err := override.Cache(&config.OverrideTarget{}, []string{"features.tools.bash.shell=" + shell})
			if err != nil {
				t.Fatal(err)
			}
			a.overrideNodes = nodes
		}
		err := a.RebuildState()
		if shell == "invalid" {
			if err == nil || !strings.Contains(err.Error(), "tools.bash.shell") {
				t.Fatalf("invalid shell: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := a.agent.Tools.Get("Bash")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.Schema().Description, "embedded") != (shell == "embedded") {
			t.Fatalf("%s: %s", shell, b.Schema().Description)
		}
	}
}
