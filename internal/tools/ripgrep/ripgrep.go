// Package ripgrep provides regex search through files using ripgrep.
package ripgrep

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/MakeNowJust/heredoc/v2"

	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/godyl/pkg/path/file"
)

const defaultTimeout = 30 * time.Second

// Inputs defines the parameters for the RipGrep tool.
type Inputs struct {
	Pattern string `json:"pattern"        jsonschema:"required,description=Regular expression pattern to search for"           validate:"required"`
	Path    string `json:"path,omitempty" jsonschema:"description=File or directory to search in (default: current directory)"`
	Glob    string `json:"glob,omitempty" jsonschema:"description=File glob such as *.go or !*.test.js"`
	Context int    `json:"context,omitempty" jsonschema:"description=Lines to include before and after each match" validate:"min=0"`
}

// Tool implements regex search using ripgrep.
type Tool struct {
	tool.Base
}

// New creates a new Rg tool.
func New() *Tool {
	return &Tool{
		Text: tool.Text{
			Description: "Fast regex search through files using ripgrep. Returns matching lines with file paths and line numbers.",
			Usage:       "Omit path to search recursively. Use glob to filter files and context to see surrounding lines.",
			Examples: heredoc.Doc(`
					{"pattern": "TODO", "path": "./src"}
					{"pattern": "func.*Error", "glob": "*.go", "context": 2}
					{"pattern": "import.*context"}
				`),
		},
	}
}

// Name returns the tool's identifier.
func (t *Tool) Name() string {
	return "Rg"
}

// Available checks if rg is installed in PATH.
func (t *Tool) Available() bool {
	return file.New("rg").InPath()
}

// Schema returns the provider-agnostic tool definition.
func (t *Tool) Schema() tool.Schema {
	return tool.GenerateSchema[Inputs](t)
}

// Execute runs ripgrep search.
func (t *Tool) Execute(ctx context.Context, args map[string]any) (string, error) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		return "", err
	}

	params.Path = tool.ResolvePath(ctx, os.ExpandEnv(params.Path))

	if err := tool.ValidatePath(params.Path); err != nil {
		return "", err
	}

	rg, err := file.New("rg").Which()
	if err != nil {
		return "", fmt.Errorf("rg not found in PATH: %w", err)
	}

	cmdArgs := []string{"--line-number", "--with-filename"}
	if params.Glob != "" {
		cmdArgs = append(cmdArgs, "--glob", params.Glob)
	}
	if params.Context > 0 {
		cmdArgs = append(cmdArgs, "--context", strconv.Itoa(params.Context))
	}
	cmdArgs = append(cmdArgs, "--", params.Pattern)
	if params.Path != "" {
		cmdArgs = append(cmdArgs, params.Path)
	}

	// Execute with timeout
	execCtx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, rg.Path(), cmdArgs...)

	// Set working directory so rg resolves relative paths correctly.
	if wd := tool.WorkDirFromContext(ctx); wd != "" {
		cmd.Dir = wd
	}

	var stdout, stderr bytes.Buffer

	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()

	output := stdout.String()

	if err == nil {
		return output, nil
	}
	if execCtx.Err() != nil {
		return output, fmt.Errorf("rg: %w", execCtx.Err())
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return "", nil // No matches.
	}
	if stderr.Len() > 0 {
		return output, fmt.Errorf("rg error: %s", stderr.String())
	}
	return output, fmt.Errorf("rg: %w", err)
}
