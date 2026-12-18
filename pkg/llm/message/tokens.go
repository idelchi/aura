package message

import "fmt"

// Tokens holds token counts for a message.
type Tokens struct {
	// Total is the overall token count for this message.
	// Assistant: exact from usageData.Output (API-reported).
	// Tool: delta-backfilled from API usage (exact).
	// User: estimated at creation time.
	Total int `json:"total,omitempty"`
	// Content is the estimated token count for the message content.
	// Populated via provider tokenizer (estimateTokens). Assistant messages only.
	Content int `json:"content,omitempty"`
	// Thinking is the reported reasoning token count, or an estimate from the trace.
	Thinking int `json:"thinking,omitempty"`
	// Tools estimates tool call cost from the remaining output on turns with calls.
	Tools int `json:"tools,omitempty"`
}

// String returns a compact summary of token counts.
func (t Tokens) String() string {
	if t.Content > 0 || t.Thinking > 0 || t.Tools > 0 {
		return fmt.Sprintf("total=%d content=%d thinking=%d tools=%d", t.Total, t.Content, t.Thinking, t.Tools)
	}

	return fmt.Sprintf("total=%d", t.Total)
}
