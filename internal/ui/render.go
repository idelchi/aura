package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/idelchi/aura/pkg/llm/part"
	"github.com/idelchi/aura/pkg/llm/tool/call"
)

// Line reports where the output cursor is after rendering a part.
type Line int

const (
	LineUnchanged Line = iota
	LineStart
	LineOpen
)

// Stream renders assistant parts for the two scrolling UIs. Only a real
// terminal gets layout. A mirror always receives the original text deltas.
type Stream struct {
	screen        io.Writer
	log           io.Writer
	size          func() (int, int, error)
	markdown      Markdown
	width, height int
	thinking      bool
	plain         bool
	source        strings.Builder
	pending       string
	visible       string
	last          time.Time
}

// Output writes ordinary output synchronously, keeping it ordered with terminal
// redraws. The stream sends the file its own copy of assistant text.
func Output(terminal *os.File, log io.Writer) (io.Writer, *Stream) {
	var out io.Writer = terminal
	if log != nil {
		out = io.MultiWriter(terminal, log)
	}
	return out, newStream(terminal, log)
}

// newStream uses the original stdout, even when --output replaced it with a pipe.
func newStream(terminal *os.File, log io.Writer) *Stream {
	if !term.IsTerminal(terminal.Fd()) || os.Getenv("TERM") == "dumb" {
		return nil
	}
	return &Stream{screen: terminal, log: log, size: func() (int, int, error) { return term.GetSize(terminal.Fd()) }}
}

// Before gives up the live reply before a different event writes to the
// terminal. Status updates that only refresh metadata can arrive mid-word.
func (s *Stream) Before(event Event) {
	switch event.(type) {
	case MessageStarted, MessageFinalized, MessageAdded, AssistantDone, CommandResult,
		SyntheticInjected, ToolConfirmRequired, AskRequired, PickerOpen, TodoEditRequested, ToolOutputDelta:
		s.Finish()
	}
}

// Render prints a single delta, including transitions into pending tools.
func (s *Stream) Render(out io.Writer, d Delta, p part.Part, hints DisplayHints, prompt string) Line {
	if s == nil {
		return rawPart(out, d, p, hints.Verbose, prompt)
	}
	if s.log != nil {
		rawPart(s.log, d, p, hints.Verbose, prompt)
	}

	if d.First || d.SectionBreak || p.IsTool() {
		s.Finish()
	}
	if !p.IsTool() && (d.Text == "" || p.IsThinking() && !hints.Verbose) {
		return LineUnchanged
	}

	width, height, err := s.size()
	if err != nil || width <= 0 {
		width = 80
	}
	width = hints.Columns(width)
	if s.width != width || s.height != height {
		// The terminal may already have reflowed previous rows. Never move
		// the cursor up using stale geometry. Carry any unfinished word over.
		pending := s.pending
		s.pending = ""
		s.Finish()
		s.pending = strings.TrimLeft(pending, " ")
		s.width, s.height = width, height
	}
	if p.IsTool() {
		s.thinking = false
		return s.tool(p.Call)
	}

	if d.First {
		heading := strings.TrimSuffix(prompt, ": ")
		if p.IsThinking() {
			heading += " · Thinking"
		} else if d.SectionBreak && s.thinking && hints.Verbose {
			heading = "Aura"
		}
		AssistantStyle.Fprintf(s.screen, "\n%s\n", ansi.Wrap(heading, width, ""))
	}
	s.thinking = p.IsThinking()
	s.plain = hints.Plain || s.thinking
	// The next provider token may complete the last word. Keep the spaces
	// before it too, until the wrapper knows if they fit on this row.
	s.pending += d.Text
	end := strings.LastIndexAny(s.pending, " \t\n") + 1
	// A reasoning stream can end with many blank lines. Keep them pending
	// until another word confirms they separate paragraphs.
	space, word := " \t", s.pending
	if s.thinking {
		space += "\r\n"
		word = strings.TrimLeft(word, space)
	}
	end = len(strings.TrimRight(s.pending[:end], space))
	if end == 0 && ansi.StringWidth(word) > width {
		// An unbroken identifier or script without spaces must still progress.
		end = len(s.pending)
	}
	if end > 0 {
		s.write(s.pending[:end], false)
		s.pending = s.pending[end:]
	}
	return LineOpen
}

// Finish commits the last word before yielding the cursor to another writer.
func (s *Stream) Finish() {
	if s == nil {
		return
	}
	if s.thinking {
		s.pending = strings.TrimRight(s.pending, " \t\r\n")
	}
	if s.pending != "" || s.source.Len() > 0 {
		s.write(s.pending, true)
	}
	if s.visible != "" {
		fmt.Fprintln(s.screen)
	}
	s.source.Reset()
	s.pending, s.visible = "", ""
	s.last = time.Time{}
}

func (s *Stream) write(text string, final bool) {
	if s.plain {
		// Only retain the current visual line, even during long reasoning.
		wrapped := ansi.Wrap(s.visible+terminalText(text), s.width, "")
		delta := strings.TrimPrefix(wrapped, s.visible)
		if s.thinking {
			ThinkingStyle.Fprint(s.screen, delta)
		} else {
			fmt.Fprint(s.screen, delta)
		}
		s.visible = wrapped[strings.LastIndexByte(wrapped, '\n')+1:]
		return
	}

	s.source.WriteString(text)
	// A closing delimiter can restyle earlier text (especially a table).
	// Coalesce fast token bursts, but always paint the final frame.
	if !final && time.Since(s.last) < time.Second/30 {
		return
	}
	s.last = time.Now()
	s.replace(s.markdown.Render(s.source.String(), s.width))
}

// replace leaves completed rows alone. Only the changed suffix of the current
// reply is redrawn, and never above the visible terminal.
func (s *Stream) replace(next string) {
	old := s.visible
	s.visible = next
	if suffix, ok := strings.CutPrefix(next, old); ok {
		fmt.Fprint(s.screen, suffix)
		return
	}
	before, after := strings.Split(old, "\n"), strings.Split(next, "\n")
	i := 0
	for i < len(before)-1 && i < len(after)-1 && before[i] == after[i] {
		i++
	}
	i = max(i, len(before)-max(1, s.height))
	var b strings.Builder
	b.WriteByte('\r')
	if n := len(before) - 1 - i; n > 0 {
		b.WriteString(ansi.CursorUp(n))
	}
	b.WriteString(ansi.EraseScreenBelow)
	b.WriteString(strings.Join(after[min(i, len(after)):], "\n"))
	fmt.Fprint(s.screen, b.String())
}

func (s *Stream) tool(c *call.Call) Line {
	if c == nil {
		return LineUnchanged
	}
	var text string
	style := ToolStyle
	switch c.State {
	case call.Running:
		text = c.DisplayHeader()
	case call.Complete:
		style, text = ToolResultStyle, c.DisplayResult()
	case call.Error:
		style, text = ErrorStyle, c.DisplayResult()
	default:
		return LineUnchanged
	}
	indent := strings.Repeat(" ", min(2, s.width-1))
	for line := range strings.SplitSeq(ansi.Wrap(terminalText(text), s.width-len(indent), ""), "\n") {
		style.Fprintf(s.screen, "%s%s\n", indent, line)
	}
	return LineStart
}

func rawPart(w io.Writer, d Delta, p part.Part, verbose bool, prompt string) Line {
	line := LineUnchanged
	if d.SectionBreak && p.IsTool() {
		fmt.Fprintln(w)
		line = LineStart
	}
	if p.IsTool() {
		if c := p.Call; c != nil {
			switch c.State {
			case call.Running:
				header, args := c.DisplayFull()
				fmt.Fprintln(w, header)
				if args != "" {
					fmt.Fprintln(w, args)
				}
				line = LineStart
			case call.Complete, call.Error:
				fmt.Fprintln(w, c.DisplayResult())
				line = LineStart
			}
		}
		return line
	}
	if p.IsThinking() && !verbose {
		return line
	}
	if d.First {
		fmt.Fprint(w, "\n", prompt)
		if p.IsThinking() {
			fmt.Fprint(w, "(thinking) ")
		}
		line = LineOpen
	}
	if d.Text != "" {
		fmt.Fprint(w, d.Text)
		if strings.HasSuffix(d.Text, "\n") {
			return LineStart
		}
		return LineOpen
	}
	return line
}
