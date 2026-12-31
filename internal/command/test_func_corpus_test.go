package command

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTestFuncCorpus_Seeds(t *testing.T) {
	for _, tt := range []struct {
		name string
		// content is the content of testdata/laplace/TestA.json, or "" if there is no file.
		content  string
		testOpts testOptions
		want     []uint64
		// wantErr is the string the errMalformedCorpus message should contain. It is empty when
		// the seeds should be read.
		wantErr string
	}{
		{
			name:     "no file: no seeds",
			content:  "",
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			want:     nil,
		},
		{
			name:     "seeds kept with several flags: those kept with the flags of the options, in the order of the file",
			content:  `[{"seed": 9, "flags": {"preempt": "sync"}}, {"seed": 7, "flags": {"preempt": "call"}}, {"seed": 8, "flags": {"preempt": "sync"}}]`,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			want:     []uint64{9, 8},
		},
		{
			name:     "no seed kept with the flags of the options: no seeds",
			content:  `[{"seed": 7, "flags": {"preempt": "call"}}]`,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			want:     nil,
		},
		{
			name:     "not JSON: an error",
			content:  "9\n",
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			wantErr:  "malformed corpus testdata/laplace/TestA.json: json: cannot unmarshal number",
		},
		{
			name:     "an unknown key: an error",
			content:  `[{"seed": 9, "flags": {"preemt": "call"}}]`,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			wantErr:  `malformed corpus testdata/laplace/TestA.json: json: unknown field "preemt"`,
		},
		{
			name:     "a flag with a value it does not take: an error",
			content:  `[{"seed": 9, "flags": {"preempt": "never"}}]`,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			wantErr:  `malformed corpus testdata/laplace/TestA.json: seed 9: invalid preempt "never"`,
		},
		{
			name:     "no flags: an error",
			content:  `[{"seed": 9}]`,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			wantErr:  `malformed corpus testdata/laplace/TestA.json: seed 9: invalid preempt ""`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pkgDir := t.TempDir()
			if tt.content != "" {
				writeCorpusFile(t, pkgDir, "TestA", tt.content)
			}
			seeds, err := newTestFuncCorpus(pkgDir).seeds("TestA", tt.testOpts)
			if tt.wantErr != "" {
				assert.ErrorIs(t, err, errMalformedCorpus)
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, seeds)
		})
	}
}

func TestTestFuncCorpus_Save(t *testing.T) {
	for _, tt := range []struct {
		name string
		// existing is the content of the file before saving, or "" if there is none.
		existing string
		seed     uint64
		testOpts testOptions
		wantErr  error
		// wantContent is the lines of the file after saving.
		wantContent []string
	}{
		{
			name:     "no file: a file with the entry",
			seed:     7,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			wantContent: []string{
				`[`,
				`  {`,
				`    "seed": 7,`,
				`    "flags": {`,
				`      "preempt": "sync"`,
				`    }`,
				`  }`,
				`]`,
			},
		},
		{
			name:     "entries already there: the entry added in the order of seeds",
			existing: `[{"seed": 9, "flags": {"preempt": "sync"}}, {"seed": 7, "flags": {"preempt": "sync"}}]`,
			seed:     8,
			testOpts: testOptions{preempt: newEnumFlag("call", preemptOptions)},
			wantContent: []string{
				`[`,
				`  {`,
				`    "seed": 7,`,
				`    "flags": {`,
				`      "preempt": "sync"`,
				`    }`,
				`  },`,
				`  {`,
				`    "seed": 8,`,
				`    "flags": {`,
				`      "preempt": "call"`,
				`    }`,
				`  },`,
				`  {`,
				`    "seed": 9,`,
				`    "flags": {`,
				`      "preempt": "sync"`,
				`    }`,
				`  }`,
				`]`,
			},
		},
		{
			name:     "the same seed with other flags: added",
			existing: `[{"seed": 7, "flags": {"preempt": "sync"}}]`,
			seed:     7,
			testOpts: testOptions{preempt: newEnumFlag("call", preemptOptions)},
			wantContent: []string{
				`[`,
				`  {`,
				`    "seed": 7,`,
				`    "flags": {`,
				`      "preempt": "call"`,
				`    }`,
				`  },`,
				`  {`,
				`    "seed": 7,`,
				`    "flags": {`,
				`      "preempt": "sync"`,
				`    }`,
				`  }`,
				`]`,
			},
		},
		{
			name:     "the entry already there: the file left as it is",
			existing: `[{"seed": 7, "flags": {"preempt": "sync"}}]`,
			seed:     7,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			wantContent: []string{
				`[{"seed": 7, "flags": {"preempt": "sync"}}]`,
			},
		},
		{
			// The file may hold entries someone wrote by hand, which overwriting it would lose.
			name:     "a malformed file: an error, and the file left as it is",
			existing: `[{`,
			seed:     7,
			testOpts: testOptions{preempt: newEnumFlag("sync", preemptOptions)},
			wantErr:  errMalformedCorpus,
			wantContent: []string{
				`[{`,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pkgDir := t.TempDir()
			if tt.existing != "" {
				writeCorpusFile(t, pkgDir, "TestA", tt.existing+"\n")
			}
			path, err := newTestFuncCorpus(pkgDir).save("TestA", tt.seed, tt.testOpts)
			switch {
			case tt.wantErr != nil:
				assert.ErrorIs(t, err, tt.wantErr)
			default:
				require.NoError(t, err)
				assert.Equal(t, filepath.Join("testdata", "laplace", "TestA.json"), path)
			}
			b, err := os.ReadFile(filepath.Join(pkgDir, "testdata", "laplace", "TestA.json"))
			require.NoError(t, err)
			assert.Equal(t, strings.Join(tt.wantContent, "\n")+"\n", string(b))
		})
	}
}

// TestTestFuncCorpus_Save_Seeds checks that seeds reads back the seeds that save writes, in the
// flags they ran with.
func TestTestFuncCorpus_Save_Seeds(t *testing.T) {
	corpus := newTestFuncCorpus(t.TempDir())
	call := testOptions{preempt: newEnumFlag("call", preemptOptions)}
	sync := testOptions{preempt: newEnumFlag("sync", preemptOptions)}
	_, err := corpus.save("TestA", 7, call)
	require.NoError(t, err)
	_, err = corpus.save("TestA", 3, sync)
	require.NoError(t, err)

	seeds, err := corpus.seeds("TestA", call)
	require.NoError(t, err)
	assert.Equal(t, []uint64{7}, seeds)
}

// writeCorpusFile writes content as the corpus file of test in pkgDir.
func writeCorpusFile(t *testing.T, pkgDir, test, content string) {
	t.Helper()
	dir := filepath.Join(pkgDir, "testdata", "laplace")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, test+".json"), []byte(content), 0o644))
}
