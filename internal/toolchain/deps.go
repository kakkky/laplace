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

// depPackage is what the callers of listDepPackages (Wasip1IncompatiblePackages
// and BuildPackageTest) need of a package that go list -deps reports.
type depPackage struct {
	ImportPath string
	Standard   bool
	GoFiles    []string
	CgoFiles   []string
}

// listDepPackages lists the dependencies of the tests of importPath, sorted by import
// path, with the go command that newCmd makes. It leaves out the standard
// library and the main package that go test generates (.test), and lists a
// package recompiled for the tests ("p [p.test]") as p, in place of p.
func listDepPackages(newCmd func(...string) *exec.Cmd, importPath string) ([]depPackage, error) {
	out, err := runCmd(newCmd("list", "-e", "-deps", "-test", "-json=ImportPath,Standard,GoFiles,CgoFiles", importPath))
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
