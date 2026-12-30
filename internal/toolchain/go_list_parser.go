// Logic: reads the output of go list and narrows it down to the packages the test depends on.

package toolchain

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// goListParser reads the output of go list.
type goListParser struct{}

// depPackage is the part of a package reported by go list -deps that Toolchain uses.
type depPackage struct {
	ImportPath string
	Standard   bool
	GoFiles    []string
	CgoFiles   []string
}

func newGoListParser() *goListParser {
	return &goListParser{}
}

// parseDeps returns, in the order of import paths, the packages the test depends on, from
// goListOutput, the output of go list -e -deps -test -json=ImportPath,Standard,GoFiles,CgoFiles.
// The standard library and the main package go test makes (.test) are left out. A package
// rebuilt for the test ("p [p.test]") is returned as p, in place of p.
func (p *goListParser) parseDeps(goListOutput []byte) ([]depPackage, error) {
	deps := map[string]depPackage{}
	dec := json.NewDecoder(bytes.NewReader(goListOutput))
	for dec.More() {
		var pkg depPackage
		if err := dec.Decode(&pkg); err != nil {
			return nil, err
		}
		path, _, _ := strings.Cut(pkg.ImportPath, " ")
		if pkg.Standard || strings.HasSuffix(path, ".test") {
			continue
		}
		// A package recompiled for the tests has the files of p plus the test
		// files, so prefer it.
		_, seen := deps[path]
		if !seen || strings.Contains(pkg.ImportPath, " ") {
			pkg.ImportPath = path
			deps[path] = pkg
		}
	}
	// Map iteration order varies from run to run, so sort by import path.
	return slices.SortedFunc(maps.Values(deps), func(a, b depPackage) int {
		return strings.Compare(a.ImportPath, b.ImportPath)
	}), nil
}
