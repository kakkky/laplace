package e2e

import (
	"strconv"
	"strings"
	"testing"
)

func TestE2ERaceInvisibleWithoutDetector(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "race_bug", "-count", "50")
	if code != 0 {
		t.Fatalf("the race does not affect the result, so it should pass without -race; exit %d\n%s", code, out)
	}
}

func TestE2ERaceDetected(t *testing.T) {
	t.Parallel()
	out, code := laplace(t, "race_bug", "-race", "-count", "50")
	if code != 1 || !strings.Contains(out, "WARNING: DATA RACE") || !strings.Contains(out, "race detected during execution of test") {
		t.Fatalf("exit code %d, want 1 with a race report\n%s", code, out)
	}
	for _, want := range []string{"race_test.go:15", "race_test.go:18"} {
		if !strings.Contains(out, want) {
			t.Errorf("report does not point at %s\n%s", want, out)
		}
	}
	seed := firstFailingSeed(t, out)
	out2, code2 := laplace(t, "race_bug", "-race", "-seed", strconv.FormatUint(seed, 10))
	if code2 != 1 || !strings.Contains(out2, "WARNING: DATA RACE") {
		t.Fatalf("replaying seed %d did not reproduce the race (exit %d):\n%s", seed, code2, out2)
	}
}

func TestE2ERaceNoFalsePositives(t *testing.T) {
	t.Parallel()
	for _, preempt := range []string{"access", "sync"} {
		t.Run(preempt, func(t *testing.T) {
			out, code := laplace(t, "race_ok", "-race", "-count", "200", "-preempt", preempt)
			if code != 0 {
				t.Fatalf("exit code %d, want 0\n%s", code, out)
			}
		})
	}
}
