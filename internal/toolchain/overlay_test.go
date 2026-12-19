package toolchain

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestApplyDiffByContext(t *testing.T) {
	src := "package p\n\nfunc f() {\n\tx()\n}\n\nfunc g() {\n\tx()\n}\n"
	diff := `--- a/p.go
+++ b/p.go
@@ -7,3 +7,4 @@
 func g() {
+	y()
 	x()
 }
`
	got, err := applyDiff(src, diff)
	if err != nil {
		t.Fatal(err)
	}
	if want := "func g() {\n\ty()\n\tx()\n}"; !strings.Contains(got, want) || strings.Count(got, "y()") != 1 {
		t.Fatalf("hunk landed in the wrong place:\n%s", got)
	}
}

// Line numbers are ignored: only the context decides where a hunk applies,
// and it must match exactly once.
func TestApplyDiffRejectsAmbiguousOrMissingContext(t *testing.T) {
	src := "a\nx\nb\nx\n"
	if _, err := applyDiff(src, "@@ -1 +1,2 @@\n x\n+y\n"); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Fatalf("ambiguous context: %v", err)
	}
	if _, err := applyDiff(src, "@@ -1 +1,2 @@\n z\n+y\n"); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("missing context: %v", err)
	}
	// The match must start at a line boundary: "x" inside "ax" is not "x".
	if got, err := applyDiff("ax\nx\n", "@@ -2 +2 @@\n-x\n+z\n"); err != nil || got != "ax\nz\n" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestStdChangesSelectsByTag(t *testing.T) {
	h := stdChanges(true, true)
	for _, want := range []string{"runtime/laplace_wasip1.go", "runtime/laplace_race_wasip1.go", "syscall/laplace_wasip1.go"} {
		if h.files[want] == nil {
			t.Errorf("missing file %s", want)
		}
	}
	for _, want := range []string{"runtime/proc.go", "runtime/malloc.go", "runtime/race0.go", "syscall/fs_wasip1.go"} {
		if h.diffs[want] == nil {
			t.Errorf("missing diff %s", want)
		}
	}
	if h.files["runtime/laplace_norace_wasip1.go"] != nil {
		t.Error("norace file used with Race")
	}

	h = stdChanges(false, false)
	if h.files["runtime/laplace_norace_wasip1.go"] == nil || h.files["runtime/laplace_race_wasip1.go"] != nil || h.diffs["syscall/fs_wasip1.go"] != nil {
		t.Errorf("without options: files %v, diffs %v", keys(h.files), keys(h.diffs))
	}
	for name := range h.files {
		if strings.Contains(name, ".txt") || strings.Contains(name, ".race") {
			t.Errorf("name %q keeps a suffix", name)
		}
	}
}

// Both the always-used and the race diff change malloc.go: a race build
// applies both.
func TestTaggedDiffsAddToUntagged(t *testing.T) {
	if n := len(stdChanges(false, false).diffs["runtime/malloc.go"]); n != 1 {
		t.Fatalf("%d malloc.go diffs without -race, want 1", n)
	}
	if n := len(stdChanges(true, false).diffs["runtime/malloc.go"]); n != 2 {
		t.Fatalf("%d malloc.go diffs with -race, want 2", n)
	}
}

func keys[V any](m map[string]V) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// The compiler changes are separate from those for test binaries.
func TestCompilerChangesAreSeparate(t *testing.T) {
	for name := range stdChanges(true, true).diffs {
		if strings.HasPrefix(name, "cmd/") {
			t.Errorf("test binary changes include %s", name)
		}
	}
	c := compilerChanges()
	if c.files["cmd/compile/internal/wasm/laplace.go"] == nil || c.diffs["cmd/compile/internal/base/flag.go"] == nil || c.diffs["cmd/internal/obj/wasm/wasmobj.go"] == nil || c.diffs["cmd/compile/internal/wasm/ssa.go"] == nil {
		t.Errorf("compiler changes: files %v, diffs %v", keys(c.files), keys(c.diffs))
	}
}

// testToolchains are the releases the changes are checked against, one per
// supported minor version. Toolchains that are not already downloaded are
// skipped. That the changed sources build and work is checked by the
// end-to-end tests.
var testToolchains = []string{"go1.25.14", "go1.26.12", "go1.27.1"}

func TestChangesApplyToSupportedVersions(t *testing.T) {
	for _, v := range testToolchains {
		t.Run(v, func(t *testing.T) {
			cmd := exec.Command("go", "env", "GOROOT")
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+v, "GOPROXY=off")
			out, err := cmd.Output()
			if err != nil {
				t.Skipf("toolchain %s not available locally", v)
			}
			tc := &Toolchain{goroot: strings.TrimSpace(string(out)), cache: t.TempDir()}
			for _, c := range []changes{stdChanges(false, true), stdChanges(true, false), compilerChanges()} {
				if _, err := tc.writeOverlay(c); err != nil {
					t.Error(err)
				}
			}
		})
	}
}
