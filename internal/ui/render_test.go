package ui

import (
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/idelchi/aura/pkg/llm/part"
	"github.com/idelchi/aura/pkg/llm/tool/call"
)

func checkColumns(t *testing.T, text string, width int) {
	t.Helper()
	for line := range strings.SplitSeq(text, "\n") {
		if n := ansi.StringWidth(line); n > width {
			t.Errorf("line has %d cells, limit %d: %q", n, width, ansi.Strip(line))
		}
	}
}

func TestStreamWordBoundaries(t *testing.T) {
	t.Parallel()
	const text = "Look near the old lighthouse at sunrise. 船長 ⚓ arrives today.\nCheck the place again."
	for _, kind := range []part.Type{part.Content, part.Thinking} {
		for _, width := range []int{14, 20, 28, 44} {
			var screen, log strings.Builder
			s := Stream{screen: &screen, log: &log, size: func() (int, int, error) { return width, 24, nil }}
			var tracker PartTracker
			var p part.Part
			p.Type = kind
			for _, char := range text {
				p.Text += string(char)
				s.Render(io.Discard, tracker.Updated(p), p, DisplayHints{Verbose: true, Plain: true}, "Aura: ")
			}
			s.Finish()
			s.Finish()
			plain := ansi.Strip(screen.String())
			checkColumns(t, plain, width)
			heading := "Aura"
			if kind == part.Thinking {
				heading += " · Thinking"
			}
			body := strings.TrimPrefix(plain, "\n"+ansi.Wrap(heading, width, "")+"\n")
			if got, want := strings.Join(strings.Fields(body), " "), strings.Join(strings.Fields(text), " "); got != want {
				t.Errorf("stream at width %d: got %q, want %q", width, got, want)
			}
			if !strings.HasSuffix(log.String(), text) || strings.Contains(log.String(), "\x1b") {
				t.Errorf("transcript = %q", log.String())
			}
		}
	}
}

func TestStreamThinkingPadding(t *testing.T) {
	t.Parallel()
	for _, split := range []bool{false, true} {
		var screen, log strings.Builder
		s := Stream{screen: &screen, log: &log, size: func() (int, int, error) { return 40, 24, nil }}
		var tracker PartTracker
		hints := DisplayHints{Verbose: true}
		body := "Check the route.\n\n  Try again."
		raw := body + strings.Repeat("\r\n", 17) + " \t"
		chunks := []string{raw}
		if split {
			chunks = strings.Split(raw, "")
		}
		p := part.Part{Type: part.Thinking}
		for _, chunk := range chunks {
			p.Text += chunk
			s.Render(io.Discard, tracker.Updated(p), p, hints, "Aura: ")
		}
		tool := part.Part{Type: part.Tool, Call: &call.Call{State: call.Running, Name: "Read"}}
		s.Render(io.Discard, tracker.Added(tool), tool, hints, "Aura: ")
		if got := ansi.Strip(screen.String()); !strings.Contains(got, body+"\n  [Tool: Read]") {
			t.Errorf("split=%t: terminal = %q", split, got)
		}
		if !strings.Contains(log.String(), raw) {
			t.Errorf("split=%t: changed transcript = %q", split, log.String())
		}
	}
}

func TestStreamResizeAndTool(t *testing.T) {
	t.Parallel()
	var screen, log strings.Builder
	width := 48
	s := Stream{screen: &screen, log: &log, size: func() (int, int, error) { return width, 24, nil }}
	h := DisplayHints{Verbose: true}
	var tracker PartTracker
	p := part.Part{Type: part.Thinking, Text: "Review the light"}
	s.Render(io.Discard, tracker.Added(p), p, h, "Aura: ")
	if plain := ansi.Strip(screen.String()); !strings.HasSuffix(plain, "Review the") {
		t.Fatalf("between tokens: %q", plain)
	}
	width = 23
	p.Text += "house and harbour"
	s.Render(io.Discard, tracker.Updated(p), p, h, "Aura: ")
	c := &call.Call{State: call.Pending, Name: "Read"}
	p = part.Part{Type: part.Tool, Call: c}
	s.Render(io.Discard, tracker.Added(p), p, h, "Aura: ")
	c.State = call.Running
	s.Render(io.Discard, tracker.Updated(p), p, h, "Aura: ")
	c.Complete("A short note about the harbour.", 7)
	s.Render(io.Discard, tracker.Updated(p), p, h, "Aura: ")
	s.Finish()
	plain := ansi.Strip(screen.String())
	checkColumns(t, plain, width)
	if !strings.Contains(plain, "lighthouse and harbour\n  [Tool: Read]") || strings.Count(plain, "[Tool: Read]") != 1 {
		t.Fatalf("tool transition: %q", plain)
	}
	if !strings.Contains(log.String(), "Review the lighthouse and harbour\n[Tool: Read]") {
		t.Errorf("raw = %q", log.String())
	}
}

func TestMarkdownReply(t *testing.T) {
	t.Parallel()
	const source = "## Harbour\n\nTake the **north** passage to the `ferry`.\n\n- Check the tide\n- Pack a bag\n\n| Port | Time |\n|---|---|\n|Bergen|11:00|\n\n~~~go\nfmt.Println(42)\n~~~"
	var md Markdown
	for _, width := range []int{72, 24, 32, 80} {
		rendered := md.Render(source, width)
		checkColumns(t, rendered, width)
		plain := ansi.Strip(rendered)
		for _, want := range []string{"Harbour", "north", "ferry", "• Check", "Bergen", "│", "11:00", "fmt.Println(42)"} {
			if !strings.Contains(plain, want) {
				t.Errorf("missing %q in %q", want, plain)
			}
		}
		if strings.Contains(plain, "**") || strings.Contains(plain, "~~~") {
			t.Errorf("literal Markdown: %q", plain)
		}
	}
}

func TestStreamTranscript(t *testing.T) {
	t.Parallel()
	var screen, log, pipe strings.Builder
	s := &Stream{screen: &screen, log: &log, size: func() (int, int, error) { return 40, 24, nil }}
	var redirected *Stream
	var tracker PartTracker
	p := part.Part{Type: part.Thinking, Text: "invisible"}
	render := func(d Delta) {
		s.Render(io.Discard, d, p, DisplayHints{}, "Aura: ")
		redirected.Render(&pipe, d, p, DisplayHints{}, "Aura: ")
	}
	render(tracker.Added(p))
	p = part.Part{Type: part.Content, Text: "The **north "}
	render(tracker.Added(p))
	p.Text += "passage** is ready."
	render(tracker.Updated(p))
	s.Finish()
	if log.String() != pipe.String() || !strings.Contains(log.String(), p.Text) || strings.ContainsAny(log.String(), "\r\x1b") || strings.Contains(log.String(), "invisible") {
		t.Errorf("log: %q, pipe: %q", log.String(), pipe.String())
	}
	if !strings.HasSuffix(ansi.Strip(screen.String()), "The north passage is ready.\n") {
		t.Errorf("screen: %q", screen.String())
	}
}

func TestStreamInterleavedPartsAndCancellation(t *testing.T) {
	t.Parallel()
	var screen, log strings.Builder
	h := DisplayHints{Verbose: true}
	s := &Stream{screen: &screen, log: &log, size: func() (int, int, error) { return 38, 24, nil }}
	var tracker PartTracker
	for _, p := range []part.Part{
		{Type: part.Thinking, Text: "first thought"},
		{Type: part.Content, Text: "first answer"},
		{Type: part.Thinking, Text: "next thought"},
		{Type: part.Content, Text: "    sample"},
	} {
		s.Render(io.Discard, tracker.Added(p), p, h, "Aura: ")
	}
	s.Before(AssistantDone{Cancelled: true})
	s.Finish()
	for _, want := range []string{"first thought", "first answer", "next thought", "sample"} {
		if strings.Count(ansi.Strip(screen.String()), want) != 1 || strings.Count(log.String(), want) != 1 {
			t.Errorf("missing or duplicated %q in %q or %q", want, screen.String(), log.String())
		}
	}
	if !strings.HasSuffix(log.String(), "    sample") {
		t.Errorf("lost indentation: %q", log.String())
	}
}

func TestStreamLongWord(t *testing.T) {
	t.Parallel()
	var screen strings.Builder
	s := &Stream{screen: &screen, size: func() (int, int, error) { return 24, 20, nil }}
	var tracker PartTracker
	p := part.Part{Type: part.Thinking}
	for range 80 {
		p.Text += "z"
		s.Render(io.Discard, tracker.Updated(p), p, DisplayHints{Verbose: true}, "Aura: ")
	}
	if !strings.Contains(screen.String(), "zzzzzzzz") {
		t.Error("unbroken word stalled until message end")
	}
	s.Finish()
	checkColumns(t, screen.String(), 24)
	if got := strings.Count(ansi.Strip(screen.String()), "z"); got != 80 {
		t.Errorf("got %d characters", got)
	}
}
