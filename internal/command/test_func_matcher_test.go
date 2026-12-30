package command

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTestFuncMatcher_Match(t *testing.T) {
	// testList is what the test binary prints for -test.list, one name per line.
	testList := []byte(strings.Join([]string{
		"TestA",
		"TestAB",
		"BenchmarkC",
		"ExampleD",
		"FuzzE",
		"",
	}, "\n"))
	for _, tt := range []struct {
		name    string
		run     string
		want    []testFunc
		wantErr string
	}{
		{
			name: "no -run: every test but benchmarks, in source order",
			run:  "",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$"},
				{name: "TestAB", runPattern: "^TestAB$"},
				{name: "ExampleD", runPattern: "^ExampleD$"},
				{name: "FuzzE", runPattern: "^FuzzE$"},
			},
		},
		{
			name: "a name: a regexp, matching longer names too",
			run:  "TestA",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$"},
				{name: "TestAB", runPattern: "^TestAB$"},
			},
		},
		{
			name: "patterns joined by |: the tests of each",
			run:  "^TestA$|Example",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$"},
				{name: "ExampleD", runPattern: "^ExampleD$"},
			},
		},
		{
			name: "a subtest: run with the subtest part",
			run:  "^TestA$/sub1",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$/sub1"},
			},
		},
		{
			name: "two subtests of the same test: joined by |",
			run:  "^TestA$/sub1|^TestA$/sub2",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$/sub1|^TestA$/sub2"},
			},
		},
		{
			name: "a subtest and the whole test: all the subtests",
			run:  "^TestA$/sub1|^TestA$",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$"},
			},
		},
		{
			name: "nested subtests: everything after the first / kept",
			run:  "^TestA$/sub1/x",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$/sub1/x"},
			},
		},
		{
			name: "| and / in brackets and parentheses: not split",
			run:  "^Test(A|AB)$/sub[|/]1",
			want: []testFunc{
				{name: "TestA", runPattern: "^TestA$/sub[|/]1"},
				{name: "TestAB", runPattern: "^TestAB$/sub[|/]1"},
			},
		},
		{
			name: "| escaped by \\: not split but a literal |, matching nothing here",
			run:  `TestA\|B`,
			want: nil,
		},
		{
			name: "no test matching: none",
			run:  "Nothing",
			want: nil,
		},
		{
			name:    "an invalid regexp: an error",
			run:     "Test(",
			wantErr: `invalid -run "Test("`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newTestFuncMatcher().match(tt.run, testList)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
