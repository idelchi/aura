package assistant

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/idelchi/aura/internal/tools/batch"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/model"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/tool/call"
	"github.com/idelchi/aura/pkg/providers/capabilities"
)

type visionProbe struct{ toolFilterProvider }

func (visionProbe) Model(_ context.Context, name string) (model.Model, error) {
	return model.Model{Name: name, Capabilities: capabilities.Capabilities{capabilities.Vision}}, nil
}

func screenshot(t *testing.T) string {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 2048, 64))
	for y := range 64 {
		for x := range 2048 {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x / 8), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "screen.png")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVisionAvailabilityFollowsModel(t *testing.T) {
	a := selectionAssistant(t)
	for _, native := range []bool{false, true, false} {
		a.resolved.model = &model.Model{}
		a.resolved.model.SetCapability(capabilities.Vision, native)
		if err := a.RebuildState(); err != nil {
			t.Fatal(err)
		}
		if a.agent.Tools.Has("Vision") != native || slices.Contains(a.resolved.template.Tools.Eager, "Vision") != native {
			t.Fatalf("tool registry and prompt must agree on vision=%v", native)
		}
	}
}

func TestVisionConversation(t *testing.T) {
	dir := t.TempDir()
	path := screenshot(t)
	a := sessionAssistant(t, dir)
	calls := 0
	check := func(req request.Request) message.Message {
		calls++
		if calls == 1 {
			return message.Message{Calls: []call.Call{
				{ID: "overview", Name: "Vision", Arguments: map[string]any{"path": path}},
				{ID: "detail", Name: "Vision", Arguments: map[string]any{"path": path, "crop": map[string]any{"x": 1984, "y": 0, "width": 64, "height": 64}}},
			}}
		}
		for i, m := range req.Messages {
			if len(m.Images) == 0 {
				continue
			}
			if !m.IsUser() || len(m.Images) != 2 || i < 2 || req.Messages[i-2].ToolCallID != "overview" || req.Messages[i-1].ToolCallID != "detail" {
				t.Fatalf("images misplaced on chat %d", calls)
			}
			detail, err := jpeg.Decode(bytes.NewReader(m.Images[1].Data))
			if err != nil {
				t.Fatal(err)
			}
			r, _, _, _ := detail.At(32, 32).RGBA()
			if detail.Bounds().Dx() != 64 || r < 60000 {
				t.Fatal("crop must use original source pixels")
			}
			return message.Message{Content: "Seen."}
		}
		t.Fatalf("missing tool images on chat %d", calls)
		return message.Message{}
	}
	a.agent.Provider = visionProbe{toolFilterProvider{Provider: a.agent.Provider, respond: check}}
	if err := a.ProcessInput(t.Context(), "Inspect both views"); err != nil {
		t.Fatal(err)
	}
	if err := a.AutoSave(); err != nil {
		t.Fatal(err)
	}
	a.session.manager.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	saved := savedSessions(t, dir)
	if len(saved) != 1 {
		t.Fatal("missing session")
	}
	count := 0
	for _, m := range saved[0].Messages {
		if len(m.Images) > 0 {
			if m.Role != roles.Tool {
				t.Fatal("wire-only user input was persisted")
			}
			count += len(m.Images)
		}
	}
	if count != 2 {
		t.Fatalf("saved %d tool images", count)
	}
	b := sessionAssistant(t, dir)
	resumed, err := b.session.manager.Resume(saved[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ResumeSession(t.Context(), resumed); err != nil {
		t.Fatal(err)
	}
	b.agent.Provider = visionProbe{toolFilterProvider{Provider: b.agent.Provider, respond: check}}
	if err := b.ProcessInput(t.Context(), "Compare again"); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("got %d chats", calls)
	}
}

func TestVisionBatchAndAdmission(t *testing.T) {
	a := selectionAssistant(t)
	a.toggles.auto = true
	a.resolved.model = &model.Model{Capabilities: capabilities.Capabilities{capabilities.Vision}}
	if err := a.RebuildState(); err != nil {
		t.Fatal(err)
	}
	path := screenshot(t)
	a.cfg.Features.Vision.Dimension = 1024
	a.cfg.Features.ToolExecution.Mode = "tokens"
	a.cfg.Features.ToolExecution.Result.MaxTokens = 20000
	bat := batch.New()
	bat.Run, bat.IsParallel = a.ExecuteSubTool, a.IsToolParallel
	a.agent.Tools.Remove("Batch")
	a.agent.Tools.Add(bat)
	calls := []any{
		map[string]any{"name": "Vision", "arguments": map[string]any{"path": path}},
		map[string]any{"name": "Vision", "arguments": map[string]any{"path": path, "crop": map[string]any{"x": 0, "y": 0, "width": 32, "height": 32}}},
		map[string]any{"name": "Vision", "arguments": map[string]any{"path": path, "crop": map[string]any{"x": 0, "y": 0, "width": 4, "height": 65}}},
	}
	a.executeTools(t.Context(), []call.Call{{ID: "views", Name: "Batch", Arguments: map[string]any{"calls": calls}}})
	history := a.builder.History()
	msg := history[len(history)-1]
	if len(msg.Images) != 2 || msg.Images[:1].EstimateTokens() != 32 || msg.Images[1:].EstimateTokens() != 1 ||
		!strings.Contains(msg.Content, "crop outside") {
		t.Fatalf("unexpected batch result: %s", msg.Content)
	}
	a.cfg.Features.ToolExecution.Result.MaxTokens = 32
	a.executeTools(t.Context(), []call.Call{{ID: "rejected", Name: "Vision", Arguments: map[string]any{"path": path}}})
	history = a.builder.History()
	msg = history[len(history)-1]
	if len(msg.Images) != 0 || !strings.Contains(msg.Content, "omitted") {
		t.Fatalf("oversized image admitted: %s", msg.Content)
	}
}
