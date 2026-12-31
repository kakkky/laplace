// Adapter: keeps the failing seeds of test functions in JSON files under testdata/laplace of a
// package and reads them back, like the corpus of go test -fuzz under testdata/fuzz.

package command

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/kakkky/laplace/internal/pkg/errs"
)

var errMalformedCorpus = errs.New("malformed corpus")

// testFuncCorpus is the corpus of the test functions of a package: the seeds that failed, kept
// with the flags they ran with, so that they run first from then on. Each test function has a file
// testdata/laplace/<Test>.json with an array of entries. Committing the files turns a found bug
// into a regression test.
type testFuncCorpus struct {
	// pkgDir is the directory of the package. The paths of the files are relative to it.
	pkgDir string
}

// corpusEntry is a seed kept in the corpus, with the flags it ran with.
type corpusEntry struct {
	Seed  uint64      `json:"seed"`
	Flags corpusFlags `json:"flags"`
}

// corpusFlags are the flags, other than -seed, that an entry ran with: those that decide the
// world of a run and so its result. Every value is written, so that a change of the defaults
// does not change what an entry means.
type corpusFlags struct {
	Preempt string `json:"preempt"`
}

// newTestFuncCorpus makes the corpus of the package in pkgDir.
func newTestFuncCorpus(pkgDir string) *testFuncCorpus {
	return &testFuncCorpus{pkgDir: pkgDir}
}

// newCorpusFlags makes the flags of the runs with testOpts.
func newCorpusFlags(testOpts testOptions) corpusFlags {
	return corpusFlags{Preempt: testOpts.preempt.String()}
}

// path returns the file of the entries of test, relative to the directory of the package.
func (c *testFuncCorpus) path(test string) string {
	return filepath.Join("testdata", "laplace", test+".json")
}

// seeds returns the seeds of test kept with the flags of testOpts. A seed kept with other flags
// would not run the same with testOpts, so it is left out.
func (c *testFuncCorpus) seeds(test string, testOpts testOptions) ([]uint64, error) {
	entries, err := c.load(test)
	if err != nil {
		return nil, err
	}
	flags := newCorpusFlags(testOpts)
	var seeds []uint64
	for _, e := range entries {
		if e.Flags == flags {
			seeds = append(seeds, e.Seed)
		}
	}
	return seeds, nil
}

// save adds seed of test, which ran with testOpts, to the corpus and returns the path of the
// file. An entry that is already there is not added again.
func (c *testFuncCorpus) save(test string, seed uint64, testOpts testOptions) (string, error) {
	entries, err := c.load(test)
	if err != nil {
		return "", err
	}
	entry := corpusEntry{Seed: seed, Flags: newCorpusFlags(testOpts)}
	path := c.path(test)
	if slices.Contains(entries, entry) {
		return path, nil
	}
	entries = append(entries, entry)
	slices.SortFunc(entries, func(a, b corpusEntry) int {
		return cmp.Or(cmp.Compare(a.Seed, b.Seed), cmp.Compare(a.Flags.Preempt, b.Flags.Preempt))
	})

	content, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return "", err
	}

	abs := filepath.Join(c.pkgDir, path)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(abs, append(content, '\n'), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// load returns the entries in the file of test. Without the file, there are none. A file that is
// not an array of entries is an error, as go test -fuzz does with a malformed corpus file, so
// that a seed kept as a regression test does not silently stop running.
func (c *testFuncCorpus) load(test string) ([]corpusEntry, error) {
	path := c.path(test)
	b, err := os.ReadFile(filepath.Join(c.pkgDir, path))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	// A misspelt key would otherwise be dropped, and the entry would run with other flags.
	dec.DisallowUnknownFields()
	var entries []corpusEntry
	if err := dec.Decode(&entries); err != nil {
		return nil, errMalformedCorpus.With(fmt.Sprintf("malformed corpus %s: %v", path, err))
	}
	for _, e := range entries {
		if err := newEnumFlag("sync", preemptOptions).Set(e.Flags.Preempt); err != nil {
			return nil, errMalformedCorpus.With(fmt.Sprintf("malformed corpus %s: seed %d: invalid preempt %q: %v", path, e.Seed, e.Flags.Preempt, err))
		}
	}
	return entries, nil
}
