package command

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTestArgsParser_Parse(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		wantOpts     testOptions
		wantPatterns []string
		// wantErr is the string the ErrInvalidUsage message should contain. It is empty when the
		// parse should succeed.
		wantErr string
	}{
		{
			name: "no args: the defaults, no seed and the package in the working directory",
			args: nil,
			wantOpts: testOptions{
				count:    1,
				preempt:  newEnumFlag("sync", preemptOptions),
				parallel: runtime.GOMAXPROCS(0),
			},
			wantPatterns: []string{"."},
		},
		{
			name: "flags between patterns: both taken, as in go test",
			args: []string{"-v", "./a", "-run", "TestA", "./b", "-count", "3"},
			wantOpts: testOptions{
				run:      "TestA",
				verbose:  true,
				count:    3,
				preempt:  newEnumFlag("sync", preemptOptions),
				parallel: runtime.GOMAXPROCS(0),
			},
			wantPatterns: []string{"./a", "./b"},
		},
		{
			name: "-seed, -list and -preempt: taken",
			args: []string{"-seed", "5", "-list", "Test", "-preempt", "call"},
			wantOpts: testOptions{
				list:     "Test",
				count:    1,
				seed:     new(uint64(5)),
				preempt:  newEnumFlag("call", preemptOptions),
				parallel: runtime.GOMAXPROCS(0),
			},
			wantPatterns: []string{"."},
		},
		{
			name: "-parallel and -failfast: taken",
			args: []string{"-parallel", "3", "-failfast"},
			wantOpts: testOptions{
				count:    1,
				preempt:  newEnumFlag("sync", preemptOptions),
				parallel: 3,
				failfast: true,
			},
			wantPatterns: []string{"."},
		},
		{
			name:    "-parallel below 1: an error",
			args:    []string{"-parallel", "0"},
			wantErr: "test: invalid -parallel 0 (want >= 1)",
		},
		{
			name:    "-count below 1: an error",
			args:    []string{"-count", "0"},
			wantErr: "test: invalid -count 0 (want >= 1)",
		},
		{
			name:    "-seed that is not a number: an error",
			args:    []string{"-seed", "x"},
			wantErr: `test: invalid value "x" for flag -seed`,
		},
		{
			name:    "an unknown -preempt: an error with the names it takes",
			args:    []string{"-preempt", "never"},
			wantErr: "want sync or call",
		},
		{
			name:    "an unknown flag after a pattern: an error",
			args:    []string{"./a", "-bogus"},
			wantErr: "test: flag provided but not defined: -bogus",
		},
		{
			name:    "-h: only the usage",
			args:    []string{"-h"},
			wantErr: testUsage,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts, patterns, err := newTestArgsParser().parse(tt.args)
			if tt.wantErr != "" {
				assert.ErrorIs(t, err, ErrInvalidUsage)
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOpts, opts)
			assert.Equal(t, tt.wantPatterns, patterns)
		})
	}
}
