package mcp

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/tool"
)

func screen(w, h int) mcplib.ImageContent {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		panic(err)
	}
	return mcplib.NewImageContent(base64.StdEncoding.EncodeToString(buf.Bytes()), "image/png")
}

func TestToolImageResults(t *testing.T) {
	sess := connect(t, testServer(t), Confinement{})
	var imgs message.Images
	ctx := tool.WithImageOutput(t.Context(), tool.ImageSink{Images: &imgs, Dimension: 12, Quality: 80})
	out, err := call(t, ctx, sess, "screen", nil)
	if err != nil || out != "first\n[MCP image 1, original 20x10]\nsecond\n[MCP image 2, original 10x30]" || len(imgs) != 2 {
		t.Fatalf("screen: %q (%d images), %v", out, len(imgs), err)
	}
	for i, want := range []image.Point{{X: 12, Y: 6}, {X: 4, Y: 12}} {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(imgs[i].Data))
		if err != nil || image.Pt(cfg.Width, cfg.Height) != want {
			t.Fatalf("image %d: got %dx%d, %v", i, cfg.Width, cfg.Height, err)
		}
	}

	const omitted = "first\n[MCP image omitted]\nsecond\n[MCP image omitted]"
	if out, err := call(t, t.Context(), sess, "screen", nil); err != nil || out != omitted {
		t.Fatalf("text-only: %q, %v", out, err)
	}
	if out, err := call(t, ctx, sess, "screen", map[string]any{"fail": true}); err == nil || err.Error() != omitted || out != "" || len(imgs) != 2 {
		t.Fatalf("error result: %q (%d images), %v", out, len(imgs), err)
	}
}

func TestInvalidImageDoesNotHideOtherResults(t *testing.T) {
	var imgs message.Images
	valid := screen(16, 12)
	out := formatResult([]mcplib.Content{
		mcplib.NewImageContent("invalid!", "image/png"),
		mcplib.NewTextContent("usable text"),
		mcplib.NewImageContent("YmFk", "image/jpeg"),
		&valid,
	}, tool.ImageSink{Images: &imgs})
	if len(imgs) != 1 || strings.Count(out, "omitted") != 2 || !strings.Contains(out, "usable text") || strings.Contains(out, "invalid!") || strings.Contains(out, valid.Data) {
		t.Fatalf("mixed results: %q (%d images)", out, len(imgs))
	}
}
