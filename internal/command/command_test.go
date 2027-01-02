package command

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kakkky/laplace/internal/pkg/testhelper"
)

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		wantExitCode int
		wantStdout   string
		wantStderr   string
	}{
		{
			name:         "no args: invalid usage",
			args:         nil,
			wantExitCode: exitInvalidUsage,
			wantStderr:   "laplace: no command given",
		},
		{
			name:         "an unknown command: invalid usage",
			args:         []string{"bogus"},
			wantExitCode: exitInvalidUsage,
			wantStderr:   `laplace: unknown command "bogus"`,
		},
		{
			name:         "help: the usage",
			args:         []string{"help"},
			wantExitCode: exitSuccess,
			wantStdout:   "Usage:",
		},
		{
			name:         "-h: the usage",
			args:         []string{"-h"},
			wantExitCode: exitSuccess,
			wantStdout:   "Usage:",
		},
		{
			name:         "help test: the usage of laplace test",
			args:         []string{"help", "test"},
			wantExitCode: exitSuccess,
			wantStdout:   "usage: laplace test",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exitCode := Run(tt.args, &stdout, &stderr)
			assert.Equal(t, tt.wantExitCode, exitCode)
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.wantStderr == "" {
				assert.Empty(t, stderr.String())
			}
		})
	}
}

// TestRunVersion checks that it writes the versions of laplace and Go, and writes that the local
// Go is supported.
func TestRunVersion(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, runVersion(testhelper.CacheDir(t), &out))
	assert.Regexp(t, `^laplace \S+\ngo: go\S+ \(supported\)\n$`, out.String())
}

func TestRunTest(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"root_test.go": {
			`package m`,
			`import "testing"`,
			`func TestRoot(t *testing.T) {}`,
		},
		"a/a_test.go": {
			`package a`,
			`import "testing"`,
			`func TestA1(t *testing.T) { t.Log("a1") }`,
			`func TestA2(t *testing.T) {}`,
		},
		"b/b_test.go": {
			`package b`,
			`import "testing"`,
			`func TestB1(t *testing.T) {}`,
			`func TestB2(t *testing.T) { t.Fatal("boom") }`,
		},
		"c/c.go": {
			`package c`,
		},
		"e/e_test.go": {
			`package e`,
			`import "testing"`,
			`func TestE1(t *testing.T) {`,
			`	t.Run("sub1", func(t *testing.T) {})`,
			`	t.Run("sub2", func(t *testing.T) {})`,
			`}`,
			`func TestE2(t *testing.T) {}`,
		},
		"f/f_test.go": {
			`package f`,
			`import "testing"`,
			`func TestF(t *testing.T) { undefinedThing() }`,
		},
		"g/testdata/x.txt": {
			`hello`,
		},
		"g/g_test.go": {
			`package g`,
			`import (`,
			`	"os"`,
			`	"testing"`,
			`)`,
			`func TestG(t *testing.T) {`,
			`	b, err := os.ReadFile("testdata/x.txt")`,
			`	if err != nil {`,
			`		t.Fatal(err)`,
			`	}`,
			`	t.Logf("%q", b)`,
			`}`,
		},
		"h/h.go": {
			`package h`,
			`// #include <stdlib.h>`,
			`import "C"`,
			`func Abs(x int) int { return int(C.abs(C.int(x))) }`,
		},
		"h/h_test.go": {
			`package h`,
			`import "testing"`,
			`func TestAbs(t *testing.T) { Abs(-1) }`,
		},
		"d/d_test.go": {
			`package d`,
			`func {`,
		},
	})

	for _, tt := range []struct {
		name    string
		args    []string
		wantErr error
		// wantOutput is the lines of the output, with durations replaced by X.XXXs
		// and seeds by N.
		wantOutput []string
	}{
		{
			name: "no patterns: the package in the working directory",
			args: nil,
			wantOutput: []string{
				"ok  \tm\tX.XXXs",
			},
		},
		{
			name:    "./...: the result of each package and a final FAIL",
			args:    []string{"./..."},
			wantErr: ErrTestsFailed,
			wantOutput: []string{
				"ok  \tm\tX.XXXs",
				"ok  \tm/a\tX.XXXs",
				"--- FAIL: TestB2 (X.XXXs)",
				"    b_test.go:4: boom",
				"    seed: N",
				"    reproduce: laplace test m/b -run '^TestB2$' -seed N",
				"    saved: testdata/laplace/TestB2.json",
				"FAIL",
				"FAIL\tm/b\tX.XXXs",
				"?   \tm/c\t[no test files]",
				"# m/d",
				"d/d_test.go:2:6: expected 'IDENT', found '{'",
				"FAIL\tm/d [setup failed]",
				"ok  \tm/e\tX.XXXs",
				"# m/f [m/f.test]",
				"f/f_test.go:3:28: undefined: undefinedThing",
				"FAIL\tm/f [build failed]",
				"ok  \tm/g\tX.XXXs",
				"skip\tm/h\tdoes not build for wasip1: m/h uses cgo",
				"FAIL",
			},
		},
		{
			name: "-v: the output of each test and PASS",
			args: []string{"-v", "./a"},
			wantOutput: []string{
				"=== RUN   TestA1",
				"    a_test.go:3: a1",
				"--- PASS: TestA1 (X.XXXs)",
				"=== RUN   TestA2",
				"--- PASS: TestA2 (X.XXXs)",
				"PASS",
				"ok  \tm/a\tX.XXXs",
			},
		},
		{
			name: "-run with subtests: only the selected subtests run",
			args: []string{"-v", "-run", "TestE1/sub[1]|TestE2", "./e"},
			wantOutput: []string{
				"=== RUN   TestE1",
				"=== RUN   TestE1/sub1",
				"--- PASS: TestE1 (X.XXXs)",
				"    --- PASS: TestE1/sub1 (X.XXXs)",
				"=== RUN   TestE2",
				"--- PASS: TestE2 (X.XXXs)",
				"PASS",
				"ok  \tm/e\tX.XXXs",
			},
		},
		{
			name: "-run matching nothing: no tests to run",
			args: []string{"-run", "Nothing", "./a"},
			wantOutput: []string{
				"ok  \tm/a\tX.XXXs [no tests to run]",
			},
		},
		{
			name:    "an invalid -run: the package fails",
			args:    []string{"-run", "(", "./a"},
			wantErr: ErrTestsFailed,
			wantOutput: []string{
				"invalid -run \"(\": error parsing regexp: missing closing ): `(`",
				"FAIL\tm/a\tX.XXXs",
				"FAIL",
			},
		},
		{
			name: "-list: the names of the tests",
			args: []string{"-list", ".", "./a"},
			wantOutput: []string{
				"TestA1",
				"TestA2",
				"ok  \tm/a\tX.XXXs",
			},
		},
		{
			name:    "an unknown flag: invalid usage",
			args:    []string{"./a", "-bogus"},
			wantErr: ErrInvalidUsage,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			err := runTest(tt.args, workDir, testhelper.CacheDir(t), &out)
			require.ErrorIs(t, err, tt.wantErr)
			var want string
			if len(tt.wantOutput) > 0 {
				want = strings.Join(tt.wantOutput, "\n") + "\n"
			}
			got := elapsedRe.ReplaceAllString(out.String(), "X.XXXs")
			got = seedRe.ReplaceAllString(got, "${1}N")
			assert.Equal(t, want, got)
		})
	}
}

// TestRunTest_ReplayFailingSeed explores with -count a test whose result
// depends on the seed, finds a failing seed, and checks that replaying it with
// -seed gives the same failure.
func TestRunTest_ReplayFailingSeed(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"m_test.go": {
			`package m`,
			`import "testing"`,
			`// TestMapOrder fails with the seeds that iterate 0 first.`,
			`func TestMapOrder(t *testing.T) {`,
			`	m := map[int]bool{0: true, 1: true, 2: true, 3: true}`,
			`	for k := range m {`,
			`		if k == 0 {`,
			`			t.Fatal("0 came first")`,
			`		}`,
			`		break`,
			`	}`,
			`}`,
		},
	})

	// run runs laplace test with args, checks that the test fails, and returns the output.
	run := func(args ...string) string {
		var out bytes.Buffer
		err := runTest(args, workDir, testhelper.CacheDir(t), &out)
		require.ErrorIs(t, err, ErrTestsFailed)
		return out.String()
	}

	// Exploring 100 seeds fails with one that iterates 0 first, and prints it.
	explored := run("-count", "100")
	m := regexp.MustCompile(`seed: (\d+)`).FindStringSubmatch(explored)
	require.NotNil(t, m, "no failing seed in:\n%s", explored)
	seed := m[1]

	// Replaying that seed gives the same failure with the same seed.
	replayed := run("-seed", seed)
	assert.Contains(t, replayed, "0 came first")
	assert.Contains(t, replayed, "seed: "+seed+"\n")
}

// TestRunTest_Corpus finds a failing seed, and checks that it is kept in the corpus, that it runs
// first from then on, and that -seed runs only that seed.
func TestRunTest_Corpus(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"m_test.go": {
			`package m`,
			`import "testing"`,
			`// TestMapOrder fails with the seeds that iterate 0 first.`,
			`func TestMapOrder(t *testing.T) {`,
			`	m := map[int]bool{0: true, 1: true, 2: true, 3: true}`,
			`	for k := range m {`,
			`		if k == 0 {`,
			`			t.Fatal("0 came first")`,
			`		}`,
			`		break`,
			`	}`,
			`}`,
		},
	})
	corpusFile := filepath.Join(workDir, "testdata", "laplace", "TestMapOrder.json")

	// run runs laplace test with args, checks that the test fails, and returns the output.
	run := func(args ...string) string {
		var out bytes.Buffer
		err := runTest(args, workDir, testhelper.CacheDir(t), &out)
		require.ErrorIs(t, err, ErrTestsFailed)
		return out.String()
	}

	// Exploring finds a failing seed and keeps it in the corpus.
	explored := run("-count", "100")
	m := regexp.MustCompile(`seed: (\d+)`).FindStringSubmatch(explored)
	require.NotNil(t, m, "no failing seed in:\n%s", explored)
	seed := m[1]
	assert.Contains(t, explored, "    saved: testdata/laplace/TestMapOrder.json\n")
	b, err := os.ReadFile(corpusFile)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"seed": `+seed+`, "flags": {"preempt": "sync"}}]`, string(b))

	// Without -seed, the seed of the corpus runs first, then the -count seed, and both are counted.
	next := run("-count", "1")
	assert.Regexp(t, `    seed: `+seed+` \((1|2) of 2 seeds failed, 1 of the seeds from the corpus\)\n`, next)
	assert.Contains(t, next, "    saved: testdata/laplace/TestMapOrder.json\n")

	// -seed runs only that seed, not the corpus.
	replayed := run("-seed", seed)
	assert.Contains(t, replayed, "    seed: "+seed+"\n")
	assert.NotContains(t, replayed, "from the corpus")
}

// TestRunTest_Parallel checks that running seeds and tests at the same time gives the same output
// as running them one at a time (the tests in the order of the source, and the first seed that
// fails the first one in the order of the seeds, not the one that finished first).
func TestRunTest_Parallel(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"m_test.go": {
			`package m`,
			`import "testing"`,
			`// TestMapOrder fails with the seeds that iterate 0 first.`,
			`func TestMapOrder(t *testing.T) {`,
			`	m := map[int]bool{0: true, 1: true, 2: true, 3: true}`,
			`	for k := range m {`,
			`		if k == 0 {`,
			`			t.Fatal("0 came first")`,
			`		}`,
			`		break`,
			`	}`,
			`}`,
			`func TestA(t *testing.T) { t.Log("a") }`,
			`func TestB(t *testing.T) { t.Log("b") }`,
		},
	})

	// runWith runs laplace test with the flags -v -seed 0 -count 40 and only -parallel as parallel.
	// It returns the output with the elapsed time replaced by X.XXXs.
	runWith := func(parallel string) string {
		var out bytes.Buffer
		err := runTest([]string{"-v", "-seed", "0", "-count", "40", "-parallel", parallel}, workDir, testhelper.CacheDir(t), &out)
		require.ErrorIs(t, err, ErrTestsFailed)
		return elapsedRe.ReplaceAllString(out.String(), "X.XXXs")
	}
	sequential := runWith("1")
	require.Regexp(t, `    seed: \d+ \(\d+ of 40 seeds failed\)\n`, sequential)
	// The seed decides only how the guest runs; which worker takes which seed first is decided by
	// real time. An ordering bug shows only when the interleaving is unlucky, so -parallel 8 is
	// tried a few times.
	for range 3 {
		assert.Equal(t, sequential, runWith("8"))
	}
}

// TestRunTest_FailFast checks that with -failfast, one failure starts no new seed of that test.
func TestRunTest_FailFast(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"m_test.go": {
			`package m`,
			`import "testing"`,
			`func TestFail(t *testing.T) { t.Fatal("boom") }`,
		},
	})

	for _, tt := range []struct {
		name     string
		args     []string
		wantSeed string
	}{
		{
			name:     "without -failfast: all the seeds run",
			args:     []string{"-seed", "0", "-count", "5", "-parallel", "1"},
			wantSeed: "    seed: 0 (5 of 5 seeds failed)\n",
		},
		{
			name:     "-failfast: the seeds after the failing one do not start",
			args:     []string{"-seed", "0", "-count", "5", "-parallel", "1", "-failfast"},
			wantSeed: "    seed: 0\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := runTest(tt.args, workDir, testhelper.CacheDir(t), &out)
			require.ErrorIs(t, err, ErrTestsFailed)
			assert.Contains(t, out.String(), tt.wantSeed)
		})
	}
}

// TestRunTest_CheckDeterminism checks that, with LAPLACE_CHECK_DETERMINISM=1, a
// test that the seed does not decide is reported as failing even if it passes.
// It uses t.Setenv, so it does not run in parallel.
func TestRunTest_CheckDeterminism(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"nd/nd_test.go": {
			`package nd`,
			`import (`,
			`	"os"`,
			`	"testing"`,
			`	"time"`,
			`)`,
			`// The file of the host grows on every run, so the seed does not decide how long TestCounter sleeps.`,
			`func TestCounter(t *testing.T) {`,
			`	b, _ := os.ReadFile("counter.txt")`,
			`	os.WriteFile("counter.txt", append(b, 'x'), 0o644)`,
			`	time.Sleep(time.Duration(len(b)) * time.Millisecond)`,
			`}`,
		},
		"d/d_test.go": {
			`package d`,
			`import (`,
			`	"testing"`,
			`	"time"`,
			`)`,
			`func TestSleep(t *testing.T) { time.Sleep(time.Second) }`,
		},
	})

	for _, tt := range []struct {
		name    string
		env     string // LAPLACE_CHECK_DETERMINISM
		args    []string
		wantErr error
		// wantOutput is the lines of the output, with durations replaced by X.XXXs
		// and seeds by N.
		wantOutput []string
	}{
		{
			name:    "a nondeterministic test: fails",
			env:     "1",
			args:    []string{"./nd"},
			wantErr: ErrTestsFailed,
			wantOutput: []string{
				"laplace: TestCounter is not deterministic: replaying seed N gave a different result",
				"    reproduce: LAPLACE_CHECK_DETERMINISM=1 laplace test m/nd -run '^TestCounter$' -seed N",
				"FAIL",
				"FAIL\tm/nd\tX.XXXs",
				"FAIL",
			},
		},
		{
			name: "a deterministic test: passes",
			env:  "1",
			args: []string{"-count", "3", "./d"},
			wantOutput: []string{
				"ok  \tm/d\tX.XXXs",
			},
		},
		{
			name: "a nondeterministic test without the check: passes",
			args: []string{"./nd"},
			wantOutput: []string{
				"ok  \tm/nd\tX.XXXs",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LAPLACE_CHECK_DETERMINISM", tt.env)
			var out bytes.Buffer
			err := runTest(tt.args, workDir, testhelper.CacheDir(t), &out)
			require.ErrorIs(t, err, tt.wantErr)
			got := elapsedRe.ReplaceAllString(out.String(), "X.XXXs")
			got = seedRe.ReplaceAllString(got, "${1}N")
			assert.Equal(t, strings.Join(tt.wantOutput, "\n")+"\n", got)
		})
	}
}

// TestRunTest_RunTimeout checks that a run that exceeds the real time of LAPLACE_RUNTIMEOUT
// fails with the stacks of all goroutines and why it was stopped, and that a value that is not a
// positive duration is an invalid usage. It uses t.Setenv, so it does not run in parallel.
func TestRunTest_RunTimeout(t *testing.T) {
	workDir := testhelper.SetupTempModule(t, "m", map[string][]string{
		"m_test.go": {
			`package m`,
			`import (`,
			`	"sync"`,
			`	"testing"`,
			`	"time"`,
			`)`,
			`// The ticker keeps running, so the runtime does not detect the deadlock.`,
			`func TestStuck(t *testing.T) {`,
			`	tk := time.NewTicker(time.Second)`,
			`	defer tk.Stop()`,
			`	go func() {`,
			`		for range tk.C {`,
			`		}`,
			`	}()`,
			`	var mu sync.Mutex`,
			`	mu.Lock()`,
			`	mu.Lock()`,
			`}`,
		},
	})

	for _, tt := range []struct {
		name    string
		env     string // LAPLACE_RUNTIMEOUT
		wantErr error
		// wantOutput is the lines the output should contain.
		wantOutput []string
	}{
		{
			name:    "a test that does not finish in time: the goroutines and why it was stopped",
			env:     "2s",
			wantErr: ErrTestsFailed,
			wantOutput: []string{
				"fatal error: laplace: the run did not finish within the real-time limit",
				"m.TestStuck",
				"laplace: TestStuck did not finish within 2s of real time; idle",
				"FAIL\tm\t",
			},
		},
		{
			name:    "not a duration: invalid usage",
			env:     "soon",
			wantErr: ErrInvalidUsage,
		},
		{
			name:    "not positive: invalid usage",
			env:     "0s",
			wantErr: ErrInvalidUsage,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LAPLACE_RUNTIMEOUT", tt.env)
			var out bytes.Buffer
			err := runTest(nil, workDir, testhelper.CacheDir(t), &out)
			require.ErrorIs(t, err, tt.wantErr)
			for _, want := range tt.wantOutput {
				assert.Contains(t, out.String(), want)
			}
		})
	}
}

// elapsedRe matches durations in the output, such as 1.234s and 0.00s.
var elapsedRe = regexp.MustCompile(`\d+\.\d+s`)

// seedRe matches the seeds in the output, in "seed: N" and "-seed N".
var seedRe = regexp.MustCompile(`(seed:? )\d+`)
