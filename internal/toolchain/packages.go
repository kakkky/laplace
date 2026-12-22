package toolchain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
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

// Wasip1IncompatiblePackage is a package with files that are built for the
// host but left out when building for wasip1. Tests that depend on such a
// package cannot run on wasip1.
type Wasip1IncompatiblePackage struct {
	ImportPath string
	CgoFiles   []string // files that use cgo, which wasip1 lacks
	OtherFiles []string // files left out by build constraints (//go:build, _linux.go, ...)
}

// Wasip1IncompatiblePackages returns the Wasip1IncompatiblePackages outside
// the standard library among the dependencies of the tests of importPath,
// including the tests themselves.
func (t *Toolchain) Wasip1IncompatiblePackages(importPath string) ([]Wasip1IncompatiblePackage, error) {
	host, err := listDeps(t.goCmd, importPath)
	if err != nil {
		return nil, err
	}
	wasip1, err := listDeps(t.wasip1GoCmd, importPath)
	if err != nil {
		return nil, err
	}
	// Index the files built for wasip1 by import path.
	wasip1Files := map[string][]string{}
	for _, p := range wasip1 {
		wasip1Files[p.ImportPath] = p.GoFiles
	}
	var incompatibles []Wasip1IncompatiblePackage
	for _, h := range host {
		built := wasip1Files[h.ImportPath]
		b := Wasip1IncompatiblePackage{ImportPath: h.ImportPath}
		for _, f := range h.CgoFiles {
			if !slices.Contains(built, f) {
				b.CgoFiles = append(b.CgoFiles, f)
			}
		}
		for _, f := range h.GoFiles {
			if !slices.Contains(built, f) {
				b.OtherFiles = append(b.OtherFiles, f)
			}
		}
		if len(b.CgoFiles) > 0 || len(b.OtherFiles) > 0 {
			incompatibles = append(incompatibles, b)
		}
	}
	return incompatibles, nil
}

// depPackage is what Wasip1IncompatiblePackages needs of a package that go
// list -deps reports.
type depPackage struct {
	ImportPath string
	Standard   bool
	GoFiles    []string
	CgoFiles   []string
}

// listDeps lists the dependencies of the tests of importPath, sorted by import
// path, with the go command that newCmd makes. It leaves out the standard
// library and the main package that go test generates (.test), and lists a
// package recompiled for the tests ("p [p.test]") as p, in place of p.
func listDeps(newCmd func(...string) *exec.Cmd, importPath string) ([]depPackage, error) {
	out, err := cmdOutput(newCmd("list", "-e", "-deps", "-test", "-json=ImportPath,Standard,GoFiles,CgoFiles", importPath))
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	deps := map[string]depPackage{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p depPackage
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		path, _, _ := strings.Cut(p.ImportPath, " ")
		if p.Standard || strings.HasSuffix(path, ".test") {
			continue
		}
		// A package recompiled for the tests has the files of p plus the test
		// files, so prefer it.
		_, seen := deps[path]
		if !seen || strings.Contains(p.ImportPath, " ") {
			p.ImportPath = path
			deps[path] = p
		}
	}
	// Map iteration order varies from run to run, so sort by import path.
	return slices.SortedFunc(maps.Values(deps), func(a, b depPackage) int {
		return strings.Compare(a.ImportPath, b.ImportPath)
	}), nil
}
