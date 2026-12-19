package command

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type savedSeed struct {
	path  string
	test  string
	seed  uint64
	flags testFlags
}

// Failing seeds are saved under testdata/laplace/<Test>/<seed>, like the
// fuzzing corpus under testdata/fuzz, and replayed before every exploration.
// Committing them turns a found bug into a regression test.

const savedHeader = "laplace seed v1"

// saveSeed saves a failing seed of test with the flags needed to replay it.
func saveSeed(dir, test string, seed uint64, flags []string) string {
	path := filepath.Join(dir, "testdata", "laplace", test, strconv.FormatUint(seed, 10))
	body := fmt.Sprintf("%s\n%s\n", savedHeader, strings.Join(flags, " "))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return ""
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return ""
	}
	return path
}

func loadSaved(dir string) []savedSeed {
	paths, _ := filepath.Glob(filepath.Join(dir, "testdata", "laplace", "*", "*"))
	var out []savedSeed
	for _, p := range paths {
		seed, err := strconv.ParseUint(filepath.Base(p), 10, 64)
		if err != nil {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		header, rest, _ := strings.Cut(string(b), "\n")
		if header != savedHeader {
			continue
		}
		f, err := parseTestFlags(strings.Fields(rest))
		if err != nil {
			continue
		}
		out = append(out, savedSeed{path: p, test: filepath.Base(filepath.Dir(p)), seed: seed, flags: f})
	}
	return out
}
