package toolchain

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Package is a package that go list reports.
type Package struct {
	ImportPath string
	Dir        string // the package directory; empty if the package was not found
}

// ListPackages lists the packages that match patterns, as built for wasip1.
// Packages that cannot be loaded are listed too (-e); the go command reports
// why when they are built.
func (t *Toolchain) ListPackages(patterns []string) ([]Package, error) {
	cmd := t.wasip1GoCmd(append([]string{"list", "-e", "-json=ImportPath,Dir"}, patterns...)...)
	out, err := cmdOutput(cmd)
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	var pkgs []Package
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p Package
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}
