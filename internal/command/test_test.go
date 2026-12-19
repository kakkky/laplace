package command

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseTestFlags(t *testing.T) {
	f, err := parseTestFlags([]string{"./a", "-count", "5", "./b", "-run", "TestX", "-short", "-faults", "net,disk", "--", "-weird"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"./a", "./b", "-weird"}; !slices.Equal(f.packages, want) {
		t.Errorf("packages = %q, want %q", f.packages, want)
	}
	if f.count != 5 || !f.countSet {
		t.Errorf("count = %d (set %v), want 5", f.count, f.countSet)
	}
	if want := []string{"-test.run=TestX", "-test.short=true"}; !slices.Equal(f.testArgs, want) {
		t.Errorf("testArgs = %q, want %q", f.testArgs, want)
	}
	if !f.faults.Net || !f.faults.Disk || f.faults.Crash {
		t.Errorf("faults = %+v", f.faults)
	}
}

func TestParseTestFlagsDefaults(t *testing.T) {
	f, err := parseTestFlags(nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.count != 1000 || f.strategy != "random" || f.preempt != "access" || f.pctdepth != 3 || !slices.Equal(f.packages, []string{"."}) {
		t.Errorf("unexpected defaults %+v", f)
	}
}

func TestParseTestFlagsErrors(t *testing.T) {
	for _, args := range [][]string{
		{"-seed", "1", "-count", "2"},
		{"-strategy", "nope"},
		{"-preempt", "never"},
		{"-faults", "net,fire"},
		{"-count", "0"},
		{"-bogus"},
		{"-exhaustive", "-seed", "1"},
		{"-schedule", "3", "-count", "2"},
		{"-exhaustive", "-strategy", "pct"},
	} {
		if _, err := parseTestFlags(args); err == nil {
			t.Errorf("parseTestFlags(%q) succeeded", strings.Join(args, " "))
		}
	}
}

// Saved seeds must replay with the flags that found them.
func TestReproFlagsRoundTrip(t *testing.T) {
	f, err := parseTestFlags([]string{"-strategy", "pct", "-pctdepth", "2", "-preempt", "call", "-faults", "crash,net", "-race"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := parseTestFlags(f.reproFlags())
	if err != nil {
		t.Fatal(err)
	}
	if g.strategy != f.strategy || g.pctdepth != f.pctdepth || g.preempt != f.preempt || g.faults != f.faults || g.race != f.race {
		t.Errorf("round trip changed flags: %+v -> %+v", f, g)
	}
}

func TestSavedSeedRoundTrip(t *testing.T) {
	dir := t.TempDir()
	f, err := parseTestFlags([]string{"-strategy", "pct", "-pctdepth", "2", "-faults", "net"})
	if err != nil {
		t.Fatal(err)
	}
	path := saveSeed(dir, "TestX", 731, f.reproFlags())
	if path == "" {
		t.Fatal("seed not saved")
	}
	saved := loadSaved(dir)
	if len(saved) != 1 {
		t.Fatalf("loaded %d seeds, want 1", len(saved))
	}
	g := saved[0]
	if g.seed != 731 || g.path != path || g.flags.strategy != "pct" || g.flags.pctdepth != 2 || !g.flags.faults.Net {
		t.Fatalf("loaded %+v", g)
	}
}

func TestJSONOutputIsOneEventPerLine(t *testing.T) {
	var buf bytes.Buffer
	r := &reporter{w: &buf, json: true}
	r.start("example.com/p")
	r.printf("example.com/p", "", "two\nlines\n")
	r.pkgOK("example.com/p", 1, 3, map[string]int{"delay": 2}, time.Second)
	var actions []string
	for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("not JSON: %q", line)
		}
		actions = append(actions, e.Action)
		if e.Action == "pass" && (e.Laplace == nil || e.Laplace.Seeds != 3 || e.Laplace.Faults["delay"] != 2) {
			t.Errorf("pass event without laplace data: %+v", e)
		}
	}
	if want := []string{"start", "output", "output", "output", "pass"}; !slices.Equal(actions, want) {
		t.Errorf("actions %q, want %q", actions, want)
	}
}

// -schedule replays a schedule of the exhaustive enumeration, and the flags
// saved with it say so.
func TestScheduleImpliesExhaustive(t *testing.T) {
	f, err := parseTestFlags([]string{"-schedule", "17"})
	if err != nil {
		t.Fatal(err)
	}
	if !f.exhaustive || !f.replaying() || f.replayed() != 17 {
		t.Fatalf("flags %+v", f)
	}
	g, err := parseTestFlags(f.reproFlags())
	if err != nil || !g.exhaustive {
		t.Fatalf("repro flags %q lost -exhaustive: %v", f.reproFlags(), err)
	}
}
