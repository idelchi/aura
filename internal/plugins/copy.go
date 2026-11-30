package plugins

import (
	"bufio"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/idelchi/aura/internal/debug"
	"github.com/idelchi/godyl/pkg/path/folder"
)

// Vendor runs "go mod tidy && go mod vendor" in dir.
// Requires the Go toolchain to be available in PATH.
func Vendor(dir string) error {
	if err := runGoCmd(dir, "go", "mod", "tidy"); err != nil {
		return err
	}

	if err := runGoCmd(dir, "go", "mod", "vendor"); err != nil {
		return err
	}

	return nil
}

// runGoCmd runs a Go command in dir, capturing stderr for error messages and debug logging.
func runGoCmd(dir string, args ...string) error {
	label := strings.Join(args, " ")
	debug.Log("[vendor] running '%s' in %s", label, dir)

	cmd := exec.Command(args[0], args[1:]...)

	cmd.Dir = dir

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}

	cmd.Stdout = nil // tidy/vendor write progress to stderr

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}

	// Capture stderr for both debug logging and error reporting.
	var stderrLines []string

	scanner := bufio.NewScanner(stderr)
	for scanner.Scan() {
		line := scanner.Text()

		stderrLines = append(stderrLines, line)
		debug.Log("[vendor] %s: %s", label, line)
	}

	if err := cmd.Wait(); err != nil {
		if len(stderrLines) > 0 {
			return fmt.Errorf("%s: %w\n%s", label, err, strings.Join(stderrLines, "\n"))
		}

		return fmt.Errorf("%s: %w", label, err)
	}

	debug.Log("[vendor] '%s' done in %s", label, dir)

	return nil
}

// readModulePath reads the module declaration using Go's module parser.
func readModulePath(dir string) (string, error) {
	data, err := folder.New(dir).WithFile("go.mod").Read()
	if err != nil {
		return "", fmt.Errorf("reading plugin go.mod: %w", err)
	}
	path := modfile.ModulePath([]byte(data))
	if path == "" {
		return "", fmt.Errorf("no module directive in %s/go.mod", dir)
	}
	return path, nil
}
