package toolchain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// TestBuild describes how to build the tests of a package for wasip1.
type TestBuild struct {
	ImportPath string
	OutDir     string
	Tags       string // extra build tags, comma-separated
	Preempt    Preempt
	// Race adds a happens-before race detector to the runtime.
	Race bool
	// Disk lets the simulator report disk errors that WASI cannot carry.
	Disk bool
}

// Preempt is where goroutines may be switched.
type Preempt int

const (
	PreemptSync   Preempt = iota // at synchronization points only
	PreemptCall                  // also at function calls
	PreemptAccess                // also before memory accesses
)

// Package is a package that go list reports.
type Package struct {
	ImportPath   string
	Dir          string
	TestGoFiles  []string
	XTestGoFiles []string
	Error        *struct{ Err string }
}

// BuildTestBinary builds the tests of the package for wasip1, with the
// standard library changed for the simulation, and returns the path of the
// wasm module. It returns "" if the package has no test files.
func (t *Toolchain) BuildTestBinary(req TestBuild) (string, error) {
	gcflags := compileFlags(req.Preempt, req.Race)
	if len(gcflags) > 0 {
		var err error
		if t, err = t.withPatchedCompiler(); err != nil {
			return "", err
		}
	}
	overlay, err := t.writeOverlay(stdChanges(req.Race, req.Disk))
	if err != nil {
		return "", err
	}
	out := filepath.Join(req.OutDir, strings.ReplaceAll(req.ImportPath, "/", "_")+".test.wasm")
	tags := "laplace"
	if req.Tags != "" {
		tags += "," + req.Tags
	}
	args := []string{"test", "-c", "-o", out, "-tags=" + tags, "-overlay=" + overlay}
	if len(gcflags) > 0 {
		pkgs, err := t.nonStd(req.ImportPath, tags, gcflags)
		if err != nil {
			return "", err
		}
		// -gcflags applies to the packages that match its pattern, so the
		// standard library keeps its flags.
		for _, p := range pkgs {
			args = append(args, "-gcflags="+p+"="+strings.Join(gcflags, " "))
		}
	}
	cmd := t.goCmd(append(args, req.ImportPath)...)
	cmd.Env = append(cmd.Env, t.wasip1Env(gcflags)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := stderr.String()
		if reason := unsupported(msg); reason != "" {
			return "", fmt.Errorf("%w: %s", ErrUnsupported, reason)
		}
		return "", fmt.Errorf("go test -c %s: %v\n%s", req.ImportPath, err, msg)
	}
	if _, err := os.Stat(out); err != nil {
		return "", nil // no test files
	}
	return out, nil
}

// ErrUnsupported is returned when the package cannot be built for wasip1,
// typically because of cgo or OS-specific dependencies.
var ErrUnsupported = errors.New("cannot build for wasip1")

var pkgLine = regexp.MustCompile(`(?m)^# (\S+)`)

// unsupported recognizes compile errors caused by code that does not exist
// for wasip1 (cgo, OS-specific APIs) and describes the first one.
func unsupported(msg string) string {
	if strings.Contains(msg, "build constraints exclude all Go files") {
		return firstLine(msg)
	}
	if !strings.Contains(msg, "undefined:") && !strings.Contains(msg, "cgo") {
		return ""
	}
	pkg := "the package"
	if m := pkgLine.FindStringSubmatch(msg); m != nil {
		pkg = m[1]
	}
	detail := ""
	for _, line := range strings.Split(msg, "\n") {
		if strings.Contains(line, "undefined:") {
			detail = " (" + strings.TrimSpace(line) + ")"
			break
		}
	}
	return pkg + " does not build for wasip1, likely because of cgo or OS-specific APIs" + detail
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// wasip1Env is the environment of go commands that build for wasip1 with
// gcflags. Builds with different compilers or flags use different caches,
// since a patched compiler reports the same version as the original one.
func (t *Toolchain) wasip1Env(gcflags []string) []string {
	h := sha256.Sum256([]byte(strings.Join(gcflags, " ")))
	gocache := filepath.Join(t.cache, "gocache-"+hex.EncodeToString(h[:8]))
	return []string{"GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOCACHE=" + gocache}
}

// nonStd lists the packages of the test binary outside the standard library,
// including the generated main package of the test.
func (t *Toolchain) nonStd(importPath, tags string, gcflags []string) ([]string, error) {
	cmd := t.goCmd("list", "-deps", "-test", "-tags="+tags, "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", importPath)
	cmd.Env = append(cmd.Env, t.wasip1Env(gcflags)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if reason := unsupported(stderr.String()); reason != "" {
			return nil, fmt.Errorf("%w: %s", ErrUnsupported, reason)
		}
		return nil, fmt.Errorf("go list %s: %v\n%s", importPath, err, stderr.String())
	}
	seen := map[string]bool{}
	var pkgs []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		// Test variants are listed as "p [p.test]"; the pattern is p.
		p, _, _ := strings.Cut(line, " ")
		if p != "" && !seen[p] {
			seen[p] = true
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, nil
}

// ListPackages lists the packages that match patterns, as built for wasip1
// with tags.
func (t *Toolchain) ListPackages(patterns []string, tags string) ([]Package, error) {
	args := []string{"list", "-e", "-json=ImportPath,Dir,TestGoFiles,XTestGoFiles,Error"}
	if tags != "" {
		args = append(args, "-tags="+tags)
	}
	cmd := t.goCmd(append(args, patterns...)...)
	cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var pkgs []Package
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p Package
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}
