package task

import "path/filepath"

// TemplatePaths identifies the task definition independently of its agent or working directory.
// Paths use forward slashes on every platform so they can be embedded in YAML templates.
type TemplatePaths struct {
	File string
	Dir  string
}

// TemplateContext combines task variables with the reserved .Task source paths.
func (t Task) TemplateContext(vars map[string]string) map[string]any {
	data := make(map[string]any, len(vars)+1)
	for key, value := range vars {
		data[key] = value
	}

	paths := TemplatePaths{File: filepath.ToSlash(t.Source)}
	if t.Source != "" {
		paths.Dir = filepath.ToSlash(filepath.Dir(t.Source))
	}
	data["Task"] = paths
	return data
}
