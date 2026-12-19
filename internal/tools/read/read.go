// Package read provides file reading operations with line enumeration and range support.
package read

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/MakeNowJust/heredoc/v2"

	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/aura/internal/lsp"
	"github.com/idelchi/aura/internal/tools/filetime"
	"github.com/idelchi/aura/pkg/llm/tool"
	"github.com/idelchi/godyl/pkg/path/file"
)

// LineRange selects an inclusive span of numbered lines.
type LineRange struct {
	LineStart int `json:"line_start" jsonschema:"required,description=First line (1-based)" validate:"min=1"`
	LineEnd   int `json:"line_end" jsonschema:"required,description=Last line (inclusive)" validate:"gtefield=LineStart"`
}

// Inputs defines the parameters for the Read tool.
type Inputs struct {
	// Path is the file path to read.
	Path string `json:"path" jsonschema:"required,description=Path to the file to read" validate:"required"`
	// LineStart is the starting line number (1-based index).
	LineStart int `json:"line_start,omitempty" jsonschema:"description=Starting line number (1-based index)" validate:"omitempty,min=1"`
	// LineEnd is the ending line number (inclusive).
	LineEnd int         `json:"line_end,omitempty" jsonschema:"description=Ending line number (inclusive)" validate:"omitempty,min=1,gtefield=LineStart"`
	Ranges  []LineRange `json:"ranges,omitempty" jsonschema:"description=Exact sections to read instead of a single range" validate:"omitempty,min=1,dive"`
	// Count indicates whether to return only the total line count.
	Count bool `json:"count,omitempty" jsonschema:"description=If true, returns the total number of lines in the file" validate:"omitempty"`
}

// Tool implements file reading with enumerated lines.
type Tool struct {
	tool.Base

	// SmallFileTokens is the token threshold below which a single bounded range is expanded and the full file is returned.
	// Zero uses the default (2000).
	SmallFileTokens int

	lspManager *lsp.Manager
	estimate   func(string) int
}

// New creates a new Read tool with the specified small file token threshold.
// lspManager is optional (nil disables LSP didOpen notifications).
// estimate is the token estimation function.
func New(smallFileTokens int, lspManager *lsp.Manager, estimate func(string) int) *Tool {
	return &Tool{
		lspManager: lspManager,
		estimate:   estimate,
		Text: tool.Text{
			Description: "Read numbered lines from a text file. Use Rg for pattern searches.",
			Usage: heredoc.Doc(`
					Use path alone for the whole file, or add line_start and line_end for a section.
					Small files may be returned in full. Use ranges for exact excerpts. Lines are 1-based and inclusive.
					Set count to true without any ranges to get just the line count.
				`),
			Examples: heredoc.Doc(`
					{"path": "file.txt", "line_start": 10, "line_end": 20}
					{"path": "file.txt"}
					{"path": "file.txt", "ranges": [{"line_start": 3, "line_end": 5}, {"line_start": 90, "line_end": 95}]}
					{"path": "file.txt", "count": true}
				`),
		},
		SmallFileTokens: smallFileTokens,
	}
}

// Name returns the tool's identifier.
func (t *Tool) Name() string {
	return "Read"
}

// Schema returns the provider-agnostic tool definition.
func (t *Tool) Schema() tool.Schema {
	return tool.GenerateSchema[Inputs](t)
}

// Execute reads a file and returns its contents.
func (t *Tool) Execute(ctx context.Context, args map[string]any) (string, error) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		return "", err
	}

	if params.Count && (params.LineStart != 0 || params.LineEnd != 0 || len(params.Ranges) > 0) {
		return "", errors.New("count cannot be combined with line selection")
	}
	if len(params.Ranges) > 0 && (params.LineStart != 0 || params.LineEnd != 0) {
		return "", errors.New("use either ranges or line_start/line_end")
	}

	params.Path = tool.ResolvePath(ctx, os.ExpandEnv(params.Path))

	if err := tool.ValidatePath(params.Path); err != nil {
		return "", err
	}

	data, err := file.New(params.Path).Read()
	if err != nil {
		return "", tool.FileError("reading", params.Path, err)
	}

	if t.lspManager != nil {
		t.lspManager.DidOpen(ctx, params.Path)
	}

	lines := strings.Split(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if params.Count {
		return strconv.Itoa(len(lines)), nil
	}

	ranges := params.Ranges
	if len(ranges) == 0 {
		from, to := max(params.LineStart, 1), params.LineEnd
		if from > 1 && to != 0 && t.estimate != nil {
			threshold := t.SmallFileTokens
			if threshold == 0 {
				threshold = 2000
			}
			if t.estimate(string(data)) < threshold {
				from, to = 1, 0
			}
		}
		if to == 0 {
			to = len(lines)
		}
		ranges = []LineRange{{LineStart: from, LineEnd: to}}
	}

	// Return overlapping sections once in file order, with original line numbers.
	slices.SortFunc(ranges, func(a, b LineRange) int { return cmp.Compare(a.LineStart, b.LineStart) })
	var buf strings.Builder
	last := 0
	for _, span := range ranges {
		for i := max(last+1, span.LineStart); i <= min(span.LineEnd, len(lines)); i++ {
			fmt.Fprintf(&buf, "%d: %s\n", i, lines[i-1])
			last = i
		}
	}

	return buf.String(), nil
}

// Post records that the file was read for edit-before-read enforcement.
func (t *Tool) Post(ctx context.Context, args map[string]any) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		debug.Log("[read] post-hook validate: %v", err)

		return
	}

	filetime.FromContext(ctx).RecordRead(tool.ResolvePath(ctx, os.ExpandEnv(params.Path)))
}

// Paths returns the filesystem paths this tool call will access.
func (t *Tool) Paths(ctx context.Context, args map[string]any) (read, write []string, err error) {
	params, err := tool.ValidateInput[Inputs](args, t.Schema())
	if err != nil {
		return nil, nil, err
	}

	return []string{tool.ResolvePath(ctx, os.ExpandEnv(params.Path))}, nil, nil
}
