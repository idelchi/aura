// Package vision provides a tool for inline image inspection and delegated analysis.
package vision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/MakeNowJust/heredoc/v2"

	"github.com/idelchi/aura/internal/agent"
	"github.com/idelchi/aura/internal/config"
	"github.com/idelchi/aura/pkg/image"
	"github.com/idelchi/aura/pkg/llm/message"
	"github.com/idelchi/aura/pkg/llm/request"
	"github.com/idelchi/aura/pkg/llm/roles"
	"github.com/idelchi/aura/pkg/llm/stream"
	"github.com/idelchi/aura/pkg/llm/tool"
)

// Inputs defines the parameters for the Vision tool.
type Inputs struct {
	// Path is the file path to the image or PDF.
	Path        string      `json:"path" jsonschema:"required,description=Path to the image or PDF file" validate:"required"`
	Crop        *image.Crop `json:"crop,omitempty" jsonschema:"description=Optional region in original pixels from top left (images only)"`
	Delegate    bool        `json:"delegate,omitempty" jsonschema:"description=Ask the configured vision agent for a separate text review instead of viewing directly"`
	Instruction string      `json:"instruction,omitempty" jsonschema:"description=Self-contained question for a separate reviewer"`
}

// Tool lets an agent view local files or request a separate analysis.
type Tool struct {
	tool.Base

	// Cfg is the full config — needed because this tool creates sub-agents
	// via agent.New(), which requires access to agents, providers, modes,
	// and the full BuildAgent pipeline.
	Cfg      config.Config
	CfgPaths config.Paths
	Rt       *config.Runtime
}

// New creates a Vision tool with the given configuration.
func New(cfg config.Config, paths config.Paths, rt *config.Runtime) *Tool {
	return &Tool{
		Text: tool.Text{
			Description: heredoc.Doc(`
					View an image or PDF directly in this conversation. Text-only models receive a separate vision agent's description.
					For comparisons, call once per image in the same turn. Use crop to inspect small details before resizing.
				`),
			Usage: heredoc.Doc(`
					Provide a PNG, JPG, GIF, WebP, BMP or PDF path. For an independent review, set delegate and give a self-contained instruction.
				`),
			Examples: heredoc.Doc(`
					{"path": "screenshot.png"}
					{"path": "diagram.jpg", "crop": {"x": 20, "y": 40, "width": 400, "height": 300}}
					{"path": "document.pdf", "delegate": true, "instruction": "Extract all text from this document"}
				`),
		},
		Cfg:      cfg,
		CfgPaths: paths,
		Rt:       rt,
	}
}

// Name returns the tool's identifier.
func (t *Tool) Name() string {
	return "Vision"
}

// Schema returns the provider-agnostic tool definition.
func (t *Tool) Schema() tool.Schema {
	return tool.GenerateSchema[Inputs](t)
}

// AvailableFor checks the active agent after feature and model resolution.
func (t *Tool) AvailableFor(model config.ModelData, features config.Features) bool {
	return model.Vision || features.Vision.Agent != ""
}

// Sandboxable returns false because the tool makes network calls to an LLM provider.
func (t *Tool) Sandboxable() bool {
	return false
}

// Paths returns the filesystem paths this tool call will access.
func (t *Tool) Paths(ctx context.Context, args map[string]any) (read, write []string, err error) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		return nil, nil, err
	}

	return []string{tool.ResolvePath(ctx, os.ExpandEnv(params.Path))}, nil, nil
}

// Execute returns image parts to the caller or requests an independent text review.
func (t *Tool) Execute(ctx context.Context, args map[string]any) (string, error) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		return "", err
	}

	params.Path = tool.ResolvePath(ctx, os.ExpandEnv(params.Path))

	if err := tool.ValidatePath(params.Path); err != nil {
		return "", err
	}

	settings, ok := ctx.Value(settingsKey{}).(config.Vision)
	if !ok {
		settings = t.Cfg.Features.Vision
	}

	out := tool.ImageOutput(ctx).Images
	direct := out != nil && !params.Delegate
	if !direct && settings.Agent == "" {
		return "", errors.New("a separate review requires vision.agent")
	}

	imgs, size, err := image.Load(params.Path, settings.Dimension, settings.Quality, params.Crop)
	if err != nil {
		return "", fmt.Errorf("loading image: %w", err)
	}
	if len(imgs) == 0 {
		return "", errors.New("document contains no images")
	}

	msgImages := make(message.Images, len(imgs))
	for i, img := range imgs {
		msgImages[i] = message.Image{Data: img}
	}

	if direct {
		*out = append(*out, msgImages...)
		if size.X == 0 {
			return fmt.Sprintf("Viewing %s (%d pages)", params.Path, len(msgImages)), nil
		}
		return fmt.Sprintf("Viewing %s (original %dx%d)", params.Path, size.X, size.Y), nil
	}

	instruction := params.Instruction
	if instruction == "" {
		instruction = "Analyze this image. If it contains text, extract and return the text content. Otherwise, describe what you see."
	}

	visionAgent, err := agent.New(t.Cfg, t.CfgPaths, t.Rt, settings.Agent)
	if err != nil {
		return "", fmt.Errorf("creating vision agent %q: %w", settings.Agent, err)
	}

	mdl, err := visionAgent.Provider.Model(ctx, visionAgent.Model.Name)
	if err != nil {
		return "", fmt.Errorf("resolving vision model: %w", err)
	}

	req := request.Request{
		Model: mdl,
		Messages: message.New(
			message.Message{
				Role:    roles.User,
				Content: instruction,
				Images:  msgImages,
			},
		),
		ContextLength: visionAgent.Model.Context,
	}

	noopStream := stream.Func(func(_, _ string, _ bool) error { return nil })

	response, _, err := visionAgent.Provider.Chat(ctx, req, noopStream)
	if err != nil {
		return "", fmt.Errorf("vision chat: %w", err)
	}

	content := strings.TrimSpace(response.Content)
	if content == "" {
		return "", errors.New("vision model returned empty response")
	}

	return content, nil
}
