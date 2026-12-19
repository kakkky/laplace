package wal

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kakkky/laplace"
)

// The test logs every record that Append acknowledged to a second file,
// synced after each line, and checks after a crash that the log still has
// them all.
func TestCommittedRecordsSurviveCrash(t *testing.T) {
	dir := filepath.Join(os.TempDir(), "wal")
	logPath, ackPath := filepath.Join(dir, "log"), filepath.Join(dir, "acked")
	if laplace.Restarted() {
		acked, err := Records(ackPath)
		if err != nil {
			t.Fatal(err)
		}
		recs, err := Records(logPath)
		if err != nil {
			t.Fatal(err)
		}
		have := map[string]bool{}
		for _, r := range recs {
			have[r] = true
		}
		for _, r := range acked {
			if !have[r] {
				t.Fatalf("%s was committed but is missing after the crash (%d of %d committed records survived)", r, len(recs), len(acked))
			}
		}
		return
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := Open(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ack, err := os.OpenFile(ackPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer ack.Close()
	laplace.SetupComplete()

	for i := range 200 {
		rec := fmt.Sprintf("record-%d", i)
		if err := l.Append(rec); err != nil {
			t.Logf("append failed, not committed: %v", err)
			return
		}
		if _, err := ack.WriteString(rec + "\n"); err != nil {
			return
		}
		if err := ack.Sync(); err != nil {
			return
		}
	}
}
