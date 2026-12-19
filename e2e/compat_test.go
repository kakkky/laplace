package e2e

import (
	"strings"
	"testing"
)

// In-process fakes such as miniredis run unchanged in the simulation.
func TestE2EMiniredis(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "redis", "-count", "20")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, out)
	}
}

// Packages that cannot be built for wasip1 are skipped with the reason
// instead of failing the run.
func TestE2ESkipsUnsupportedPackage(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "cgo")
	if code != 0 || !strings.Contains(out, "skip\te2e/cgo\t") || !strings.Contains(out, "does not build for wasip1") {
		t.Fatalf("exit code %d, want a skip with a reason\n%s", code, out)
	}
}

// Comparisons with 0 run as written, although wazero miscompiles some of the
// forms the Go compiler emits for them.
func TestE2ECompareWithZero(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "zerocmp", "-count", "5")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, out)
	}
}

// The memory profiler unwinds the system stack under mcall without crashing.
func TestE2EMemProfileUnderMcall(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "memprofile", "-count", "3")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, out)
	}
}

// A run that does not finish in time is stopped with the goroutines it had,
// so that where it is stuck shows without replaying it, and is told apart
// from a run that is only slow.
func TestE2EHungRunPrintsGoroutines(t *testing.T) {
	t.Parallel()
	out, code := laplaceEnv(t, []string{"LAPLACE_RUNTIMEOUT=5s"}, "hang", "-count", "1")
	if code != 1 || !strings.Contains(out, "run did not finish within 5s") || !strings.Contains(out, "likely stuck") ||
		!strings.Contains(out, "[sync.Mutex.Lock]") || !strings.Contains(out, "hang.TestStuck(") {
		t.Fatalf("exit code %d, want a hung run with its goroutines\n%s", code, out)
	}
	if strings.Contains(out, "not deterministic") {
		t.Errorf("a hung run was replayed to check determinism\n%s", out)
	}
}
