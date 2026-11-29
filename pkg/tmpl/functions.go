package tmpl

import (
	"fmt"
	"text/template"

	sprig "github.com/go-task/slim-sprig/v3"
	"mvdan.cc/sh/v3/syntax"

	"github.com/idelchi/aura/pkg/yamlutil"
	"github.com/idelchi/godyl/pkg/path/file"
)

// FuncMap returns a fresh Slim-Sprig function map with file reading, YAML decoding and shell quoting.
// readFile resolves relative paths against the working directory. fromYaml returns decoded data;
// string-keyed YAML mappings work with Sprig's get and dig functions. Both propagate errors to the template.
func FuncMap() template.FuncMap {
	funcs := sprig.FuncMap()
	funcs["readFile"] = readFile
	funcs["fromYaml"] = fromYaml
	funcs["shellQuote"] = shellQuote

	return funcs
}

// readFile exposes the existing file reader as a string-valued template function.
func readFile(path string) (string, error) {
	return file.New(path).ReadString()
}

// fromYaml decodes YAML without evaluating template expressions in its contents.
func fromYaml(value string) (any, error) {
	var data any
	if err := yamlutil.StrictUnmarshal([]byte(value), &data); err != nil {
		return nil, fmt.Errorf("decoding YAML: %w", err)
	}

	return data, nil
}

// shellQuote preserves a template value as one literal word in the task shell.
func shellQuote(value string) (string, error) {
	return syntax.Quote(value, syntax.LangBash)
}
