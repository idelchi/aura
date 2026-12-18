package message

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/jpeg"
	"strings"

	"github.com/idelchi/aura/pkg/llm/roles"
)

// Image represents an image attached to a message as raw bytes.
// Providers handle encoding (base64 data URL, raw bytes, etc.) in their own convert layer.
type Image struct {
	Data []byte
}

// DataURL returns the image as a base64-encoded JPEG data URL.
// Used by OpenAI-compatible providers (OpenRouter, LlamaCPP) in their message conversion.
func (i Image) DataURL() string {
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(i.Data)
}

// Images is a collection of images.
type Images []Image

// EstimateTokens reserves roughly one token per 32x32 patch for admission.
// Actual image costs are model-specific and are backfilled from provider usage.
func (imgs Images) EstimateTokens() int {
	var total int
	for _, img := range imgs {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(img.Data))
		if err != nil {
			total += 1024
			continue
		}
		total += ((cfg.Width + 31) / 32) * ((cfg.Height + 31) / 32)
	}
	return total
}

// WithToolImages projects tool attachments onto the image input supported by
// every vision adapter. Finish the entire call/result batch first. The extra
// input exists only on the wire, never as a user turn in the saved session.
func (ms Messages) WithToolImages(native bool) Messages {
	var result Messages
	var images Images
	var labels strings.Builder
	for i, msg := range ms {
		if msg.Role == roles.Tool && len(msg.Images) != 0 {
			if result == nil {
				result = make(Messages, 0, len(ms)+1)
				result = append(result, ms[:i]...)
			}
			if native {
				fmt.Fprintf(&labels, "\n%s (%s): %d", msg.ToolName, msg.ToolCallID, len(msg.Images))
				images = append(images, msg.Images...)
			} else {
				msg.Content += "\n[Images unavailable to the current model]"
			}
			msg.Images = nil
		}
		if result != nil {
			result = append(result, msg)
		}
		if len(images) > 0 && (i+1 == len(ms) || ms[i+1].Role != roles.Tool) {
			result = append(result, Message{
				Role: roles.User, Content: "Tool images in result order (count per call):" + labels.String(), Images: images,
			})
			images = nil
			labels.Reset()
		}
	}
	if result == nil {
		return ms
	}
	return result
}
