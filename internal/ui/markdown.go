package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/fatih/color"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
)

// Columns caps the output at the user's reading width, even after a resize.
func (h DisplayHints) Columns(width int) int {
	if h.MaxWidth > 0 {
		width = min(width, h.MaxWidth)
	}
	return max(1, width)
}

// Tabs move the cursor by a terminal-dependent number of columns. Give
// them predictable width before layout and keep source control codes out.
func terminalText(text string) string {
	text = strings.ReplaceAll(ansi.Strip(text), "\r", "")
	return strings.ReplaceAll(text, "\t", "    ")
}

// WrapText wraps unformatted assistant output by terminal cell width.
func WrapText(text string, width int) string {
	return ansi.Wrap(terminalText(text), width, "")
}

// Markdown owns a renderer for one terminal width. A renderer is stateful and
// belongs to the event loop using it, never to the process.
type Markdown struct {
	width    int
	renderer *glamour.TermRenderer
}

// Render formats an assistant reply, preserving the terminal's own foreground
// and background for prose. Very narrow panes get readable source instead.
func (m *Markdown) Render(source string, width int) string {
	source = terminalText(source)
	if width < 20 {
		return ansi.Wrap(source, max(width, 1), "")
	}
	if m.renderer == nil || m.width != width {
		style := styles.DarkStyleConfig
		style.Document.Margin = nil
		style.Document.Color = nil
		style.CodeBlock.Margin = new(uint(1))
		style.CodeBlock.Color = nil
		style.Code.Prefix, style.Code.Suffix = "", ""
		style.H2.Prefix, style.H3.Prefix, style.H4.Prefix, style.H5.Prefix, style.H6.Prefix = "", "", "", "", ""
		r, err := glamour.NewTermRenderer(glamour.WithStyles(style), glamour.WithWordWrap(width), glamour.WithTableWrap(true))
		if err != nil {
			return ansi.Wrap(source, width, "")
		}
		m.renderer, m.width = r, width
	}

	out, err := m.renderer.Render(source)
	plain := ansi.Strip(out)
	if err != nil || strings.TrimSpace(plain) == "" {
		return ansi.Wrap(source, width, "")
	}
	if color.NoColor {
		out = plain
	}
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}
