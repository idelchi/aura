package plugins

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/internal/task"
	"github.com/idelchi/aura/sdk"
	"github.com/idelchi/aura/sdk/version"
	"github.com/idelchi/godyl/pkg/env"
)

func pluginModule(t *testing.T, source string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.27\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(dir, "vendor/github.com/idelchi/aura/sdk"), os.DirFS("../../sdk")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestVMContracts(t *testing.T) {
	t.Setenv("AURA_PLUGIN_START", "startup")
	t.Setenv("AURA_PLUGIN_HIDDEN", "secret")
	dir := pluginModule(t, `package probe
import("context";"fmt";"os";"slices";"errors";"encoding/json";"github.com/idelchi/aura/sdk")
var count int
type failure struct {Code int}
func (f *failure) Error()string{return "failure"}
type custom struct{}
func (custom) MarshalJSON()([]byte,error){return []byte("true"),nil}
func Schema()sdk.ToolSchema{return sdk.ToolSchema{Name:"Probe",Parameters:sdk.ToolParameters{Type:"object"}}}
func Execute(_ context.Context, sc sdk.Context,_ map[string]any)(string,error){
 count++
 values:=[]int{3,1,2};slices.SortFunc(values,func(a,b int)int{return a-b})
 sum:=0;for value:=range slices.Values(values){sum+=max(value,2)}
 var target *failure;matched:=errors.As(fmt.Errorf("wrapped: %w",&failure{7}),&target)
 data,_:=json.Marshal(custom{})
 return fmt.Sprintf("%d/%d/%v/%d/%s/%s/%s/%s",count,sum,matched,target.Code,data,os.Getenv("AURA_PLUGIN_START"),os.Getenv("AURA_PLUGIN_HIDDEN"),sc.Env["TASK_VALUE"]),nil
}
func BeforeChat(_ context.Context,sc sdk.BeforeChatContext)(sdk.Result,error){
 if sc.Iteration==1{panic("probe panic")};if sc.Iteration==2{for{}}
 return sdk.Result{Message:"alive",DisableTools:[]string{"Write"},Request:&sdk.RequestModification{AppendSystem:new("test")}},nil
}
`)
	p, err := Load("probe", config.Plugin{Source: filepath.Join(dir, "plugin.yaml"), Env: []string{"AURA_PLUGIN_START", "TASK_VALUE"}}, false, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, value := range []string{"first", "second", ""} {
		ctx := task.WithEnv(t.Context(), env.Env{"TASK_VALUE": value, "AURA_PLUGIN_HIDDEN": "still hidden"})
		got, err := p.Tool().Execute(ctx, map[string]any{})
		want := fmt.Sprintf("%d/7/true/7/true/startup//%s", i+1, value)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	}
	if got := os.Getenv("TASK_VALUE"); got != "" {
		t.Errorf("host environment changed: %q", got)
	}
	hook := p.Hooks()[0]
	if _, err := hook.beforeChat(t.Context(), sdk.BeforeChatContext{Context: sdk.Context{Iteration: 1}}); err == nil {
		t.Fatal("plugin panic was lost")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := hook.beforeChat(ctx, sdk.BeforeChatContext{Context: sdk.Context{Iteration: 2}}); err == nil {
		t.Fatal("loop ignored cancellation")
	}
	result, err := hook.beforeChat(t.Context(), sdk.BeforeChatContext{})
	if err != nil || result.Message != "alive" || result.Request == nil || *result.Request.AppendSystem != "test" {
		t.Fatalf("recovery/SDK round trip: %#v, %v", result, err)
	}
	p.Close()
	if _, err := p.Tool().Execute(t.Context(), map[string]any{}); err == nil {
		t.Fatal("closed plugin remained callable")
	}
}

func TestVMRejectsWrongHookSignature(t *testing.T) {
	t.Parallel()
	dir := pluginModule(t, `package probe
func BeforeChat(value string) string {return value}
`)
	if _, err := Load("probe", config.Plugin{Source: filepath.Join(dir, "plugin.yaml")}, false, "", nil); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("wrong signature accepted: %v", err)
	}
}

func TestGotifyTaskThreshold(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("token") != "test-token" {
			t.Error("startup credential lost")
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	t.Setenv("GOTIFY_LOG_LEVEL", "INFO")
	t.Setenv("GARFIELD_LABS_GOTIFY_URL", server.URL)
	t.Setenv("GARFIELD_LABS_GOTIFY_TOKEN", "test-token")
	dir := t.TempDir()
	for destination, source := range map[string]string{".": "../../plugins/tools/gotify", "vendor/github.com/idelchi/aura/sdk": "../../sdk", "vendor/github.com/MakeNowJust/heredoc/v2": "../../vendor/github.com/MakeNowJust/heredoc/v2"} {
		if err := os.CopyFS(filepath.Join(dir, destination), os.DirFS(source)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "vendor/modules.txt"), []byte("# github.com/MakeNowJust/heredoc/v2 v2.0.1\n## explicit; go 1.12\ngithub.com/MakeNowJust/heredoc/v2\n# github.com/idelchi/aura/sdk v0.0.1-beta\n## explicit; go 1.25\ngithub.com/idelchi/aura/sdk\ngithub.com/idelchi/aura/sdk/version\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := Load("gotify", config.Plugin{Source: filepath.Join(dir, "plugin.yaml"), Env: []string{"GARFIELD_LABS_GOTIFY_URL", "GARFIELD_LABS_GOTIFY_TOKEN", "GOTIFY_LOG_LEVEL"}}, false, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	args := map[string]any{"title": "test", "message": "test", "level": "WARNING"}
	ctx := task.WithEnv(t.Context(), env.Env{"GOTIFY_LOG_LEVEL": "ERROR"})
	if result, err := p.Tool().Execute(ctx, args); err != nil || !strings.Contains(result, "suppressed") {
		t.Fatalf("threshold ignored: %q %v", result, err)
	}
	if calls.Load() != 0 {
		t.Fatal("suppressed message reached HTTP")
	}
	if _, err := p.Tool().Execute(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("task threshold leaked into next invocation")
	}
}

func TestBundledPluginMetadata(t *testing.T) {
	modules, err := filepath.Glob("../../plugins/*/*/go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if len(modules) == 0 {
		t.Fatal("no bundled plugins found")
	}
	sdkDir, err := filepath.Abs("../../sdk")
	if err != nil {
		t.Fatal(err)
	}
	for _, module := range modules {
		t.Run(filepath.Base(filepath.Dir(module)), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(filepath.Dir(module))); err != nil {
				t.Fatal(err)
			}
			// Use Go's own module tooling so the fixtures match installation-time vendoring.
			for _, args := range [][]string{{"mod", "edit", "-replace=github.com/idelchi/aura/sdk=" + sdkDir}, {"mod", "tidy"}, {"mod", "vendor"}} {
				cmd := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", "go"), args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local")
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s: %v", args, output, err)
				}
			}
			caps, err := ProbeCapabilities(dir)
			if err != nil {
				t.Fatal(err)
			}
			if caps.SDKVersion != version.Version {
				t.Errorf("SDK version=%q, want %q", caps.SDKVersion, version.Version)
			}
			if len(caps.Hooks) == 0 && caps.ToolName == "" && caps.CommandName == "" {
				t.Fatal("no plugin exports discovered")
			}
		})
	}
}

func TestVMRejectsIncompatibleSDK(t *testing.T) {
	t.Parallel()
	dir := pluginModule(t, `package probe
import "github.com/idelchi/aura/sdk"
func Schema()sdk.ToolSchema{return sdk.ToolSchema{Name:"Probe"}}
`)
	path := filepath.Join(dir, "vendor/github.com/idelchi/aura/sdk/version/version.go")
	if err := os.WriteFile(path, []byte("package version\nconst Version=\"0.0.2\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load("probe", config.Plugin{Source: filepath.Join(dir, "plugin.yaml")}, false, "", nil); err == nil || !strings.Contains(err.Error(), "requires SDK") {
		t.Fatalf("incompatible SDK accepted: %v", err)
	}
}
