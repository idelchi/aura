package config_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/pkg/sandbox"
)

func TestSandboxWirePolicy(t *testing.T) {
	var f config.Features
	if err := yaml.Unmarshal([]byte(`
sandbox:
  enabled: true
  strict: true
  log_subprocesses: true
  restrictions:
    ro: [/usr]
    signals: true
    abstract_unix: true
    unix: []
    network:
      connect:
        udp: [53]
      bind:
        tcp: []
        udp: [0]
  extra:
    rw: [.]
`), &f); err != nil {
		t.Fatal(err)
	}
	want := f.Sandbox.EffectiveRestrictions()
	if !want.Strict || !want.LogSubprocesses || want.Signals == nil || !*want.Signals || want.AbstractUnix == nil || !*want.AbstractUnix || want.Unix == nil || want.Network.Bind.TCP == nil || want.Network.Connect.TCP != nil {
		t.Fatalf("incorrect policy: %+v", want)
	}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got sandbox.ExecSpec
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("policy lost across re-exec: %+v vs %+v", got, want)
	}
}

func TestInvalidSandboxRules(t *testing.T) {
	for _, rule := range []string{"unix: ['  ']", "network: {bind: {tcp: [-1]}}", "network: {connect: {udp: [65536]}}"} {
		var cfg config.SandboxFeature
		if err := yaml.Unmarshal([]byte("restrictions: {"+rule+"}"), &cfg); err == nil && cfg.ValidateResolved() == nil {
			t.Fatalf("accepted %s", rule)
		}
	}
}
