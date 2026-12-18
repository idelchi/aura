package mcp

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"

	mcplib "github.com/mark3labs/mcp-go/mcp"

	media "github.com/idelchi/aura/pkg/image"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/tool"
)

// Keep mixed results useful even when the caller cannot see a particular image.
// Never put the encoded payload into the text or the error message.
func attachImage(part mcplib.ImageContent, sink tool.ImageSink) string {
	if sink.Images == nil {
		return "[MCP image omitted]"
	}

	// Bound both the wire payload and the decoded bitmap before allocating it.
	const maxBytes, maxPixels = 16 << 20, 32 << 20
	if len(part.Data) > base64.StdEncoding.EncodedLen(maxBytes) {
		return "[MCP image omitted: exceeds 16 MiB]"
	}
	data, err := base64.StdEncoding.DecodeString(part.Data)
	if err != nil {
		return "[MCP image omitted: invalid base64]"
	}
	if len(data) > maxBytes {
		return "[MCP image omitted: exceeds 16 MiB]"
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		return "[MCP image omitted: invalid or unsupported image]"
	}
	if cfg.Width > maxPixels/cfg.Height {
		return fmt.Sprintf("[MCP image omitted: %dx%d exceeds pixel limit]", cfg.Width, cfg.Height)
	}

	img, err := media.Image(data).Compress(sink.Dimension, sink.Quality)
	if err != nil {
		return "[MCP image omitted: decode failed]"
	}
	*sink.Images = append(*sink.Images, message.Image{Data: img})
	return fmt.Sprintf("[MCP image %d, original %dx%d]", len(*sink.Images), cfg.Width, cfg.Height)
}
