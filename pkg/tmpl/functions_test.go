package tmpl_test

import (
	"bytes"
	"strings"
	"testing"
	"text/template"

	"github.com/idelchi/aura/pkg/tmpl"
)

func TestFileData(t *testing.T) {
	t.Parallel()

	path := writeFile(t, t.TempDir(), "rules with spaces.yaml", "host:\n  app: |\n    Only this app.\n    {{ literal }}\n")
	source := `{{ $rules := readFile .Path | fromYaml }}{{ dig .Host .App "" $rules }}`
	for _, tc := range []struct{ host, app, want string }{
		{"host", "app", "Only this app.\n{{ literal }}\n"},
		{"host", "other", ""},
		{"other", "app", ""},
	} {
		t.Run(tc.host+"/"+tc.app, func(t *testing.T) {
			got, err := tmpl.Expand([]byte(source), map[string]string{"Path": path, "Host": tc.host, "App": tc.app})
			if err != nil || string(got) != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestFileDataErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, source, want string }{
		{"missing file", `{{ readFile .Path }}`, "missing.yaml"},
		{"invalid YAML", `{{ fromYaml "host: [" }}`, "decoding YAML"},
		{"multiple documents", `{{ fromYaml "host: one\n---\nhost: two" }}`, "decoding YAML"},
		{"duplicate keys", `{{ fromYaml "host: one\nhost: two" }}`, "decoding YAML"},
		{"invalid nesting", `{{ dig "host" "app" "" (fromYaml "host: wrong") }}`, "dig"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tmpl.Expand([]byte(tc.source), map[string]string{"Path": t.TempDir() + "/missing.yaml"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v; want error containing %q", err, tc.want)
			}
		})
	}
}

func TestFuncMap(t *testing.T) {
	t.Parallel()

	// Other packages can use the functions without adopting Aura's renderer.
	parsed, err := template.New("public").Funcs(tmpl.FuncMap()).Parse(`{{ (fromYaml "- first\n- second") | join ", " }}`)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := parsed.Execute(&out, nil); err != nil || out.String() != "first, second" {
		t.Fatalf("got %q, %v", out.String(), err)
	}

	// Function maps can be customized without affecting another caller.
	funcs := tmpl.FuncMap()
	delete(funcs, "fromYaml")
	if tmpl.FuncMap()["fromYaml"] == nil {
		t.Fatal("function maps share mutable state")
	}
}
