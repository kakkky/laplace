package e2e

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// olderToolchains are the releases of the older supported Go versions that the
// e2e tests also run under. The default Go installation covers the newest one.
var olderToolchains = []string{"go1.25.14", "go1.26.12"}

func TestE2EFindsLostUpdateOnOlderGo(t *testing.T) {
	t.Parallel()
	for _, v := range olderToolchains {
		t.Run(v, func(t *testing.T) {
			dir := counterModule(t, v)
			out, code := laplaceWithToolchain(t, v, dir, "-count", "300")
			if code != 1 {
				t.Fatalf("exit code %d, want 1\n%s", code, out)
			}
			seed := strconv.FormatUint(firstFailingSeed(t, out), 10)
			out2, code2 := laplaceWithToolchain(t, v, dir, "-seed", seed)
			if code2 != 1 || !strings.Contains(out2, "n = 1, want 2") {
				t.Fatalf("replaying seed %s did not reproduce the failure (exit %d):\n%s", seed, code2, out2)
			}
		})
	}
}

// The race detector and the disk hooks change more of the runtime and the
// syscall package; they must build and work on the older versions too.
func TestE2ERaceAndDiskOnOlderGo(t *testing.T) {
	t.Parallel()
	for _, v := range olderToolchains {
		t.Run(v, func(t *testing.T) {
			dir := counterModule(t, v)
			out, code := laplaceWithToolchain(t, v, dir, "-count", "50", "-race", "-faults", "disk")
			if code != 1 || !strings.Contains(out, "DATA RACE") {
				t.Fatalf("exit code %d, want the race of n++ reported\n%s", code, out)
			}
		})
	}
}

// counterModule copies the counter fixture into a module whose go line accepts
// toolchain v; the shared testdata module requires the newest Go.
func counterModule(t *testing.T, v string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	check := exec.Command("go", "version")
	check.Dir = t.TempDir()
	check.Env = append(os.Environ(), "GOTOOLCHAIN="+v, "GOPROXY=off")
	if out, err := check.CombinedOutput(); err != nil {
		t.Skipf("toolchain %s not available locally: %s", v, out)
	}
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "counter"), os.DirFS(filepath.Join("testdata", "counter"))); err != nil {
		t.Fatal(err)
	}
	minor := strings.Join(strings.Split(strings.TrimPrefix(v, "go"), ".")[:2], ".")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module e2e\n\ngo "+minor+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func laplaceWithToolchain(t *testing.T, v, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(laplaceBin, append([]string{"test", "./counter"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+v)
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
