package command

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// The status line counts the runs and is cleared before other output and at
// the end.
func TestStatusLine(t *testing.T) {
	var line, out bytes.Buffer
	s := startStatus(&line, time.Millisecond)
	s.ran(false)
	s.ran(true)
	time.Sleep(20 * time.Millisecond)
	s.write(&out, []byte("ok  \tpkg\n"))
	s.close()
	got := line.String()
	if !strings.Contains(got, "laplace: 2 runs, 1 failed") {
		t.Errorf("status line %q does not count the runs", got)
	}
	if !strings.HasSuffix(got, "\r\x1b[K") {
		t.Errorf("status line %q is not cleared at the end", got)
	}
	if out.String() != "ok  \tpkg\n" {
		t.Errorf("output %q, want it unchanged", out.String())
	}
}

// Without a terminal, as in CI or a pipe, nothing is shown.
func TestStatusOnlyOnTerminal(t *testing.T) {
	var buf bytes.Buffer
	if s := newStatus(&buf, false); s != nil {
		t.Error("status shown on a writer that is not a terminal")
	}
}
