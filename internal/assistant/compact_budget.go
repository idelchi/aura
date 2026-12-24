package assistant

import (
	"fmt"

	"github.com/idelchi/aura/pkg/llm/message"
)

// compactionBudget is the estimated input admitted for one summarization request
// (config.Compaction.InputBudget). It limits what is sent, never the summary.
type compactionBudget struct {
	// Tokens is the admitted estimated input; zero means no limit is known.
	Tokens int
	// Basis explains how Tokens was derived.
	Basis string
}

// IsKnown reports whether a limit could be derived.
func (b compactionBudget) IsKnown() bool {
	return b.Tokens > 0
}

// Admits reports whether a request with the given estimated input may be sent.
// Without a known limit every request is sent and provider overflow handling applies.
func (b compactionBudget) Admits(estimate int) bool {
	return !b.IsKnown() || estimate <= b.Tokens
}

// String describes the budget for debug logs.
func (b compactionBudget) String() string {
	if !b.IsKnown() {
		return "none (" + b.Basis + ")"
	}

	return fmt.Sprintf("%d (%s)", b.Tokens, b.Basis)
}

// chunkEnd finds the longest prefix that fits alongside the actual previous
// summary. Never split a tool batch. Even a single oversized batch gets the
// regular admission checks and tool excerpt retries in summarize.
func (a *Assistant) chunkEnd(msgs message.Messages, limit, room int) int {
	for i := 0; i < len(msgs); {
		end := i + 1
		for end < len(msgs) && msgs[end].IsTool() {
			end++
		}
		group := msgs[i:end].ExcerptResults(limit)
		room -= a.estimator.EstimateLocal(group.Render())
		for _, msg := range group {
			room -= msg.Images.EstimateTokens()
		}
		if room < 0 {
			if i == 0 {
				return end
			}
			return i
		}
		i = end
	}
	return len(msgs)
}
