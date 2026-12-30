// Logic: selects the top-level tests that match -run from the list of tests the test binary
// printed for -test.list, and turns each into a -test.run value that runs only that test.

package command

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// testNameRe matches the names of test functions (tests, examples and fuzz
// tests).
var testNameRe = regexp.MustCompile(`^(Test|Example|Fuzz)\w*$`)

// testFuncMatcher selects the top-level tests that match -run.
type testFuncMatcher struct{}

// testFunc is a top-level test that matches -run.
type testFunc struct {
	name string // the name of the top-level test, such as "TestA"
	// runPattern is the -test.run value that runs only this test, with the
	// subtests selected by -run.
	runPattern string
}

func newTestFuncMatcher() *testFuncMatcher {
	return &testFuncMatcher{}
}

// match returns the top-level tests that match run from testList, the output of -test.list (one
// name per line), in source order.
//
// testing has no flag to select a test by its exact name, only the -test.run
// regexp, so the runPattern of a test is ^TestA$, which matches only this
// test, joined by / with the subtest parts of -run, which are regexps too. For
// example, -run "TestA/sub1|TestA/sub2" gives ^TestA$/sub1|^TestA$/sub2.
func (m *testFuncMatcher) match(run string, testList []byte) ([]testFunc, error) {
	// -run such as "TestA/sub1|TestB" lists patterns separated by |, each
	// with the subtests after /. Split each pattern into the top-level part
	// and the subtest part.
	type runSpec struct {
		topLevelRe *regexp.Regexp // before the first /
		sub        string         // after the first /; empty, selecting all the subtests, without /
	}
	var specs []runSpec
	for _, pattern := range splitUnbracketed(run, '|') {
		levels := splitUnbracketed(pattern, '/')
		re, err := regexp.Compile(levels[0])
		if err != nil {
			return nil, fmt.Errorf("invalid -run %q: %w", run, err)
		}
		specs = append(specs, runSpec{topLevelRe: re, sub: strings.Join(levels[1:], "/")})
	}

	var tests []testFunc
	for testName := range strings.SplitSeq(string(testList), "\n") {
		if !testNameRe.MatchString(testName) {
			continue // benchmarks, output of package initialization, and so on
		}
		// subs are the subtest parts of the patterns that match testName.
		var subs []string
		for _, spec := range specs {
			if spec.topLevelRe.MatchString(testName) {
				subs = append(subs, spec.sub)
			}
		}
		if len(subs) == 0 {
			continue
		}
		namePattern := "^" + regexp.QuoteMeta(testName) + "$"
		if slices.Contains(subs, "") {
			// A pattern that selects all the subtests matches.
			tests = append(tests, testFunc{name: testName, runPattern: namePattern})
			continue
		}
		var patterns []string
		for _, sub := range subs {
			patterns = append(patterns, namePattern+"/"+sub)
		}
		tests = append(tests, testFunc{name: testName, runPattern: strings.Join(patterns, "|")})
	}
	return tests, nil
}

// splitUnbracketed splits s at the occurrences of sep outside [] and (). The
// character after \ never separates. These are the rules by which the testing
// package splits -test.run at | and /.
func splitUnbracketed(s string, sep byte) []string {
	var parts []string
	start := 0               // the start of the current part
	brackets, parens := 0, 0 // the depth in [] and ()
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++ // the next character never separates
		case c == '[':
			brackets++
		case c == ']' && brackets > 0:
			brackets--
		case c == '(' && brackets == 0:
			parens++
		case c == ')' && brackets == 0:
			parens--
		case c == sep && brackets == 0 && parens == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}
