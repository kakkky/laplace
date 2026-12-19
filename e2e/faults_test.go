package e2e

import (
	"strconv"
	"strings"
	"testing"
)

func TestE2ENetFaultsFindDoubleCharge(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "checkout", "-count", "200", "-faults", "net")
	if code != 1 || !strings.Contains(out, "charged 2 times") {
		t.Fatalf("exit code %d, want a double charge\n%s", code, out)
	}
	seed := firstFailingSeed(t, out)
	out, code = laplace(t, "checkout", "-seed", strconv.FormatUint(seed, 10), "-faults", "net")
	if code != 1 || !strings.Contains(out, "charged 2 times") {
		t.Fatalf("replaying seed %d did not reproduce (exit %d)\n%s", seed, code, out)
	}
}

func TestE2ENetFaultsIdempotentCheckoutPasses(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "checkout_ok", "-count", "200", "-faults", "net")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, out)
	}
}

func TestE2EWithoutFaultsNetworkIsReliable(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "checkout", "-count", "100")
	if code != 0 {
		t.Fatalf("without -faults the double charge cannot happen; exit %d\n%s", code, out)
	}
}

// expectReproducible explores fixture, expects a failure containing msg and
// replays the first failing seed with the same flags.
func expectReproducible(t *testing.T, fixture, msg string, args ...string) {
	t.Helper()
	out, code := laplace(t, fixture, append([]string{"-count", "300"}, args...)...)
	if code != 1 || !strings.Contains(out, msg) {
		t.Fatalf("exit code %d, want 1 with %q\n%s", code, msg, out)
	}
	seed := firstFailingSeed(t, out)
	for range 2 {
		out2, code2 := laplace(t, fixture, append([]string{"-seed", strconv.FormatUint(seed, 10)}, args...)...)
		if code2 != 1 || !strings.Contains(out2, msg) {
			t.Fatalf("replaying seed %d did not reproduce the failure (exit %d):\n%s", seed, code2, out2)
		}
	}
}

func TestE2ECrashLosesUnsyncedCommit(t *testing.T) {
	t.Parallel()
	expectReproducible(t, "wal", "missing after the crash", "-faults", "disk,crash")
}

func TestE2ESyncedCommitSurvivesCrash(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "wal_ok", "-count", "300", "-faults", "disk,crash")
	if code != 0 || !strings.Contains(out, "crash ") {
		t.Fatalf("exit code %d, want 0 with crashes injected\n%s", code, out)
	}
}

func TestE2EWallClockJump(t *testing.T) {
	t.Parallel()
	expectReproducible(t, "clock", "held for", "-faults", "clock")
}

func TestE2EMonotonicClockIgnoresJumps(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "clock_ok", "-count", "200", "-faults", "clock")
	if code != 0 || !strings.Contains(out, "clock ") {
		t.Fatalf("exit code %d, want 0 with clock jumps injected\n%s", code, out)
	}
}

// The fixture asserts with laplace.Sometimes that saves fail with both EIO
// and ENOSPC, so this also checks that ENOSPC reaches the guest.
func TestE2EAtomicWriteUnderDiskFaults(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "atomicwrite", "-count", "200", "-faults", "disk")
	if code != 0 {
		t.Fatalf("exit code %d, want 0\n%s", code, out)
	}
}
