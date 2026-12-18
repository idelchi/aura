// Package usage defines token usage tracking.
package usage

import (
	"fmt"

	"github.com/MakeNowJust/heredoc/v2"
)

// Cache describes the cached portion of input tokens, not additional tokens.
type Cache struct {
	Read  int `json:"read"`
	Write int `json:"write"`
}

// Usage represents token counts for a completion.
type Usage struct {
	// Input is the full prompt size, including cached reads and writes.
	Input int `json:"input"`
	// Output is the number of completion tokens.
	Output int `json:"output"`
	// Reasoning is the provider-reported portion of Output spent thinking.
	Reasoning int `json:"reasoning,omitempty"`
	// Cache breaks down provider-reported input cache usage. Zero can also mean unreported.
	Cache Cache `json:"cache,omitzero"`
}

// Total returns the sum of input and output tokens.
func (u Usage) Total() int {
	return u.Input + u.Output
}

// Add accumulates another Usage into this one.
func (u *Usage) Add(other Usage) {
	u.Input += other.Input
	u.Output += other.Output
	u.Reasoning += other.Reasoning
	u.Cache.Read += other.Cache.Read
	u.Cache.Write += other.Cache.Write
}

// String returns a formatted token usage summary.
func (u Usage) String() string {
	text := heredoc.Docf(`
		Input tokens: %d
		Output tokens: %d
		Total tokens: %d`,
		u.Input,
		u.Output,
		u.Total(),
	)
	if u.Cache != (Cache{}) {
		text += fmt.Sprintf("\nCached input (read): %d\nCached input (write): %d", u.Cache.Read, u.Cache.Write)
	}
	return text
}

// PercentOf calculates token usage as a percentage of the given limit.
func (u Usage) PercentOf(limit int) float64 {
	if limit == 0 {
		return 100
	}

	return (float64(u.Total()) / float64(limit)) * 100
}
