package config

import "fmt"

// Display controls terminal presentation without changing conversation contents.
type Display struct {
	Markdown *bool `yaml:"markdown"`
	Width    *int  `yaml:"width"`
}

// RenderMarkdown enables formatted replies unless explicitly disabled.
func (d Display) RenderMarkdown() bool { return d.Markdown == nil || *d.Markdown }

// MaxWidth returns the optional column limit. Zero follows the terminal.
func (d Display) MaxWidth() int {
	if d.Width == nil {
		return 0
	}
	return *d.Width
}

// ValidateResolved checks the effective limit, including command-line overrides.
func (d Display) ValidateResolved() error {
	if d.MaxWidth() < 0 {
		return fmt.Errorf("display.width must be non-negative")
	}
	return nil
}
