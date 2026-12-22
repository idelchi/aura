package ui

import "github.com/idelchi/aura/pkg/llm/part"

// PartTracker computes streaming deltas for content and thinking parts.
// It tracks the last-seen text length and part type, returning incremental
// text for display. All three non-TUI UIs (Simple, Headless, Web) embed
// this instead of maintaining their own tracking fields.
type PartTracker struct {
	length       int
	lastPartType part.Type
}

// Delta holds the result of a single tracking computation.
type Delta struct {
	// Text is the incremental text to display (empty for tool parts).
	Text string
	// SectionBreak is true when transitioning between different part types.
	SectionBreak bool
	// First marks the start of a new text part.
	First bool
}

// Added processes a newly added part. Call on MessagePartAdded events.
func (t *PartTracker) Added(p part.Part) Delta {
	t.length = 0
	return t.Updated(p)
}

// Updated processes an update to an existing part. Call on MessagePartUpdated events.
func (t *PartTracker) Updated(p part.Part) Delta {
	d := Delta{
		SectionBreak: t.lastPartType != "" && t.lastPartType != p.Type,
	}

	t.lastPartType = p.Type

	if d.SectionBreak {
		t.length = 0
	}
	if p.IsTool() {
		return d
	}
	d.First = t.length == 0
	if len(p.Text) > t.length {
		d.Text = p.Text[t.length:]
	}
	t.length = len(p.Text)
	return d
}

// Reset zeroes all counters. Call on MessageStarted and MessageFinalized.
func (t *PartTracker) Reset() {
	*t = PartTracker{}
}
