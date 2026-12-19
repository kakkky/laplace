package simulator

import (
	"bytes"
	"strings"
	"testing"

	esys "github.com/tetratelabs/wazero/experimental/sys"
)

func testFS(seed uint64) *fsys {
	e := &execution{sim: &Simulator{}, seed: seed, faultCounts: map[string]int{}, setupDone: true, clock: clock{now: epoch}}
	e.fs = newFS(e, false)
	return e.fs
}

func write(t *testing.T, f *fsys, p string, flag esys.Oflag, data string) esys.File {
	t.Helper()
	file, errno := f.OpenFile(p, esys.O_WRONLY|esys.O_CREAT|flag, 0o644)
	if errno != 0 {
		t.Fatalf("open %s: %v", p, errno)
	}
	if _, errno := file.Write([]byte(data)); errno != 0 {
		t.Fatalf("write %s: %v", p, errno)
	}
	return file
}

func read(t *testing.T, f *fsys, p string) string {
	t.Helper()
	file, errno := f.OpenFile(p, esys.O_RDONLY, 0)
	if errno != 0 {
		t.Fatalf("open %s: %v", p, errno)
	}
	b := make([]byte, 1024)
	n, _ := file.Read(b)
	return string(b[:n])
}

func TestCrashKeepsSyncedDataAndAPrefixOfTheRest(t *testing.T) {
	for seed := range uint64(200) {
		f := testFS(seed)
		file := write(t, f, "log", esys.O_APPEND, "synced\n")
		if errno := file.Sync(); errno != 0 {
			t.Fatal(errno)
		}
		for _, s := range []string{"a\n", "bb\n", "ccc\n"} {
			file.Write([]byte(s))
		}
		f.crash()
		got := read(t, f, "log")
		if !bytes.HasPrefix([]byte("synced\na\nbb\nccc\n"), []byte(got)) || len(got) < len("synced\n") {
			t.Fatalf("seed %d: after crash %q", seed, got)
		}
	}
}

func TestRenameIsDurableButContentIsNot(t *testing.T) {
	lost := false
	for seed := range uint64(50) {
		f := testFS(seed)
		write(t, f, "tmp", 0, "new").Close()
		if errno := f.Rename("tmp", "config"); errno != 0 {
			t.Fatal(errno)
		}
		f.crash()
		if _, errno := f.Stat("tmp"); errno != esys.ENOENT {
			t.Fatalf("seed %d: tmp still exists after rename and crash", seed)
		}
		if got := read(t, f, "config"); got != "new" {
			lost = true
		}
	}
	if !lost {
		t.Fatal("unsynced content always survived the crash")
	}
}

func TestDirectoryOps(t *testing.T) {
	f := testFS(1)
	if errno := f.Mkdir("d", 0o755); errno != 0 {
		t.Fatal(errno)
	}
	for _, name := range []string{"d/b", "d/c", "d/a"} {
		write(t, f, name, 0, name).Close()
	}
	if _, errno := f.OpenFile("d/a", esys.O_WRONLY|esys.O_CREAT|esys.O_EXCL, 0o644); errno != esys.EEXIST {
		t.Fatalf("O_EXCL on existing file: %v", errno)
	}
	if errno := f.Rmdir("d"); errno != esys.ENOTEMPTY {
		t.Fatalf("rmdir non-empty: %v", errno)
	}
	dir, errno := f.OpenFile("d", esys.O_RDONLY|esys.O_DIRECTORY, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	var names []string
	for {
		ents, errno := dir.Readdir(2)
		if errno != 0 {
			t.Fatal(errno)
		}
		for _, e := range ents {
			names = append(names, e.Name)
		}
		if len(ents) < 2 {
			break
		}
	}
	if strings.Join(names, " ") != "a b c" {
		t.Fatalf("readdir = %v, want sorted [a b c]", names)
	}
	if errno := f.Rename("d", "d/a/x"); errno == 0 {
		t.Fatal("renamed a directory into itself")
	}
	for _, name := range names {
		if errno := f.Unlink("d/" + name); errno != 0 {
			t.Fatal(errno)
		}
	}
	if errno := f.Rmdir("d"); errno != 0 {
		t.Fatal(errno)
	}
}
