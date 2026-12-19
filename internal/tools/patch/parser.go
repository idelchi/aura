package patch

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Hunk represents a single patch operation with behavioral methods.
type Hunk interface {
	isHunk()
	Prepare(*preparation) (change, error)
	Track(ctx context.Context)
	WritePaths() []string
}

// AddFile represents a file creation operation.
type AddFile struct {
	Path    string
	Content string
}

func (*AddFile) isHunk() {}

// DeleteFile represents a file deletion operation.
type DeleteFile struct {
	Path string
}

func (*DeleteFile) isHunk() {}

// UpdateFile represents a file modification operation.
type UpdateFile struct {
	Path   string
	MoveTo string // Optional: rename/move destination
	Chunks []Chunk
}

func (*UpdateFile) isHunk() {}

// Chunk represents a single change within an UpdateFile.
type Chunk struct {
	Context  string   // @@ marker content for locating the change
	OldLines []string // Lines to find and remove (from - and space lines)
	NewLines []string // Lines to insert (from + and space lines)
}

// Parse parses a patch string into a slice of Hunks.
// Supports multiple *** Begin Patch / *** End Patch blocks in a single input.
func Parse(input string) ([]Hunk, error) {
	lines := strings.Split(input, "\n")

	var hunks []Hunk

	var found, inPatch bool

	for i := 0; i < len(lines); {
		line := strings.TrimSpace(lines[i])
		if !inPatch {
			if line == "*** Begin Patch" {
				found, inPatch = true, true
			}
			i++

			continue
		}

		var (
			hunk Hunk
			err  error
		)

		switch {
		case line == "*** End Patch":
			inPatch = false
			i++

			continue
		case line == "":
			i++

			continue
		case strings.HasPrefix(line, "*** Add File:"):
			hunk, i, err = parseAddFile(lines, i)
		case strings.HasPrefix(line, "*** Update File:"):
			hunk, i, err = parseUpdateFile(lines, i)
		case strings.HasPrefix(line, "*** Delete File:"):
			hunk = &DeleteFile{Path: strings.TrimSpace(strings.TrimPrefix(line, "*** Delete File:"))}
			i++
		default:
			return nil, fmt.Errorf("patch line %d: expected a file operation or '*** End Patch'", i+1)
		}

		if err != nil {
			return nil, err
		}

		hunks = append(hunks, hunk)
	}

	if !found {
		return nil, errors.New("no '*** Begin Patch' marker found")
	}

	if inPatch {
		return nil, errors.New("missing '*** End Patch' marker")
	}

	return hunks, nil
}

func parseAddFile(lines []string, start int) (*AddFile, int, error) {
	line := strings.TrimSpace(lines[start])
	path := strings.TrimPrefix(line, "*** Add File:")

	path = strings.TrimSpace(path)

	i := start + 1

	var content []string

	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		// Stop at next operation or end
		if strings.HasPrefix(trimmed, "*** ") {
			break
		}

		// Add lines must start with +
		if after, ok := strings.CutPrefix(line, "+"); ok {
			content = append(content, after)
		} else if line == "" {
			// Allow empty lines in content
			content = append(content, "")
		} else {
			return nil, i, fmt.Errorf("patch line %d in %s: expected '+' before added text", i+1, path)
		}

		i++
	}

	return &AddFile{
		Path:    path,
		Content: strings.Join(content, "\n"),
	}, i, nil
}

func parseUpdateFile(lines []string, start int) (*UpdateFile, int, error) {
	line := strings.TrimSpace(lines[start])
	path := strings.TrimPrefix(line, "*** Update File:")

	path = strings.TrimSpace(path)

	update := &UpdateFile{Path: path}
	i := start + 1

	// Check for *** Move to:
	if i < len(lines) {
		if after, ok := strings.CutPrefix(lines[i], "*** Move to:"); ok {
			update.MoveTo = strings.TrimSpace(after)
			i++
		}
	}

	// A leading space marks context, even when the text looks like a patch marker.
	for i < len(lines) && !strings.HasPrefix(lines[i], "*** ") {
		chunk, next, err := parseChunk(lines, i)
		if err != nil {
			return nil, i, fmt.Errorf("%s: %w", path, err)
		}

		update.Chunks = append(update.Chunks, chunk)
		i = next
	}

	return update, i, nil
}

func parseChunk(lines []string, start int) (Chunk, int, error) {
	var chunk Chunk
	i := start

	if after, ok := strings.CutPrefix(lines[i], "@@"); ok {
		chunk.Context = strings.TrimSpace(after)
		i++
	}

	for i < len(lines) {
		line := lines[i]
		if strings.HasPrefix(line, "@@") || strings.HasPrefix(line, "*** ") {
			break
		}

		switch {
		case strings.HasPrefix(line, "+"):
			chunk.NewLines = append(chunk.NewLines, line[1:])
		case strings.HasPrefix(line, "-"):
			chunk.OldLines = append(chunk.OldLines, line[1:])
		case line == "" || strings.HasPrefix(line, " "):
			content := strings.TrimPrefix(line, " ")
			chunk.OldLines = append(chunk.OldLines, content)
			chunk.NewLines = append(chunk.NewLines, content)
		default:
			return Chunk{}, i, fmt.Errorf("patch line %d: expected '+' for additions, '-' for removals or a leading space for context", i+1)
		}
		i++
	}

	if len(chunk.OldLines) == 0 && len(chunk.NewLines) == 0 {
		return Chunk{}, i, fmt.Errorf("patch line %d: expected diff lines after '@@'", start+1)
	}

	return chunk, i, nil
}
