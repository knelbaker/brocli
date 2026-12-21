// Package actions loads action scripts: JavaScript files that brocli runs in
// a Web Play page to send key presses and clicks and read the canvas. The
// helpers scripts can call are documented in the README and defined in the
// browser package.
package actions

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// Ext is the file extension of action scripts.
	Ext = ".js"
	// maxSize is the largest script LoadDir reads. A bundled script (many
	// source files joined into one action) runs to a few MiB.
	maxSize = 16 << 20
)

// Script is an action script's name (its file name without .js) and source.
type Script struct {
	Name   string
	Source string
}

// LoadDir reads every .js file in dir, sorted by name. A missing directory is
// not an error. Unreadable files are reported in errs and skipped. Syntax
// errors are reported when a script runs, with its file and line.
func LoadDir(dir string) (list []Script, errs []error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{errors.New("cannot read actions directory")}
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != Ext {
			continue
		}
		name := strings.TrimSuffix(e.Name(), Ext)
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: cannot open", name))
			continue
		}
		src, err := io.ReadAll(io.LimitReader(f, maxSize+1))
		f.Close()
		if err != nil || len(src) > maxSize {
			errs = append(errs, fmt.Errorf("%s: cannot read or larger than %d MiB", name, maxSize>>20))
			continue
		}
		list = append(list, Script{Name: name, Source: strings.TrimPrefix(string(src), "\ufeff")})
	}
	slices.SortFunc(list, func(a, b Script) int { return strings.Compare(a.Name, b.Name) })
	return list, errs
}

// DefaultDir is ~/.config/brocli/actions, or "" without a home directory.
func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "brocli", "actions")
}
