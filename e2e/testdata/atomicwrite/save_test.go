package atomicwrite

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/kakkky/laplace"
)

func TestSaveIsAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	want := "version 0"
	if err := Save(path, []byte(want)); err != nil {
		t.Fatal(err)
	}
	laplace.SetupComplete()

	for i := 1; i <= 100; i++ {
		data := fmt.Sprintf("version %d", i)
		err := Save(path, []byte(data))
		laplace.Sometimes(errors.Is(err, syscall.EIO), "save fails with EIO")
		laplace.Sometimes(errors.Is(err, syscall.ENOSPC), "save fails with ENOSPC")
		if err == nil {
			want = data
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("read %q, want %q", got, want)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d files left in the directory, want 1", len(entries))
	}
}
