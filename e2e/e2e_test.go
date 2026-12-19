package e2e

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The end-to-end tests build the laplace command and run it on the fixtures
// of the module under testdata. Each runs laplace in its own copy of the
// fixtures, so they run in parallel. They need a Go installation that laplace
// supports and take a while on the first run, when the patched toolchain is
// built.

var laplaceBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "laplace-e2e-")
	if err != nil {
		panic(err)
	}
	// go test caches results by the files a test opens. laplace is built in
	// a subprocess, so its sources are stat'ed here to invalidate the cache
	// when they change.
	if err := touchSources(".."); err != nil {
		panic(err)
	}
	laplaceBin = filepath.Join(dir, "laplace")
	if out, err := exec.Command("go", "build", "-o", laplaceBin, "../cmd/laplace").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// laplace runs "laplace test ./<fixture>" in a copy of the testdata module, so
// that saved seeds do not leak between tests, and returns its output and exit
// code.
func laplace(t *testing.T, fixture string, args ...string) (string, int) {
	t.Helper()
	return laplaceEnv(t, nil, fixture, args...)
}

// laplaceEnv is laplace with env added to the environment of laplace.
func laplaceEnv(t *testing.T, env []string, fixture string, args ...string) (string, int) {
	t.Helper()
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	return laplaceIn(t, copyFixtures(t), env, fixture, args...)
}

// laplaceIn runs laplace in dir, a copy of the fixtures, so that a test can
// run it several times on the same saved seeds.
func laplaceIn(t *testing.T, dir string, env []string, fixture string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(laplaceBin, append([]string{"test", "./" + fixture}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return out.String(), 0
	case errors.As(err, &ee):
		return out.String(), ee.ExitCode()
	}
	t.Fatalf("running laplace: %v\n%s", err, out.String())
	return "", 0
}

var failingSeed = regexp.MustCompile(`--- FAIL: \S+ \(seed=(\d+)\)`)

func firstFailingSeed(t *testing.T, out string) uint64 {
	t.Helper()
	m := failingSeed.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no failing seed in output:\n%s", out)
	}
	s, _ := strconv.ParseUint(m[1], 10, 64)
	return s
}

// copyFixtures copies the testdata module to a temporary directory. Its
// go.mod replaces github.com/kakkky/laplace with this repository through a
// relative path, which is made absolute in the copy.
func copyFixtures(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(dir, "go.mod")
	b, err := os.ReadFile(mod)
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte("=> ../.."), []byte("=> "+root), 1)
	if err := os.WriteFile(mod, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func touchSources(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.IsDir() && (strings.HasSuffix(p, ".go") || strings.HasSuffix(p, ".txt") || d.Name() == "go.mod") {
			_, err = os.Stat(p)
		}
		return err
	})
}
