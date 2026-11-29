package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/idelchi/go-gitignore"
	"github.com/idelchi/godyl/pkg/path/files"
	"github.com/idelchi/godyl/pkg/path/folder"
)

// configDiscovery collects one config home's files using scoped .ignore rules.
type configDiscovery struct {
	files files.Files
}

func newConfigDiscovery(root folder.Folder) (configDiscovery, error) {
	var d configDiscovery
	ignore := gitignore.New()

	err := fs.WalkDir(os.DirFS(root.Path()), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == "." && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}

		if path != "." && ignore.Ignored(path, entry.IsDir()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		if entry.IsDir() {
			return addConfigIgnore(ignore, root, path)
		}
		if entry.Type().IsRegular() {
			d.files = append(d.files, root.WithFile(path))
		}

		return nil
	})
	if err != nil {
		return d, fmt.Errorf("discovering configuration in %s: %w", root.Path(), err)
	}

	return d, nil
}

// addConfigIgnore delegates parsing and directory precedence to go-gitignore.
func addConfigIgnore(ignore *gitignore.GitIgnore, root folder.Folder, dir string) error {
	path := root.Join(dir).WithFile(".ignore")
	data, err := path.ReadString()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading configuration exclusions: %w", err)
	}

	source := gitignore.Source{Name: filepath.ToSlash(filepath.Join(dir, ".ignore")), Dir: filepath.ToSlash(dir)}
	err = ignore.AddReader(source, strings.NewReader(data))
	if err != nil {
		return fmt.Errorf("parsing %s: %w", path.Path(), err)
	}

	return nil
}

func (d configDiscovery) glob(dir folder.Folder, pattern string) (files.Files, error) {
	var result files.Files
	for _, f := range d.files {
		rel, err := filepath.Rel(dir.Path(), f.Path())
		if err != nil {
			return nil, fmt.Errorf("resolving configuration path %s: %w", f.Path(), err)
		}
		if !filepath.IsLocal(rel) {
			continue
		}
		match, err := doublestar.Match(pattern, filepath.ToSlash(rel))
		if err != nil {
			return nil, fmt.Errorf("matching configuration pattern %q: %w", pattern, err)
		}
		if match {
			result = append(result, f)
		}
	}

	return result, nil
}
