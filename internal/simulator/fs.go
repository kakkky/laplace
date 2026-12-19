package simulator

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/tetratelabs/wazero"
	esys "github.com/tetratelabs/wazero/experimental/sys"
	"github.com/tetratelabs/wazero/experimental/sysfs"
	"github.com/tetratelabs/wazero/sys"
)

// fsys is the guest's file system: the host's file system read-only, plus an
// in-memory /tmp (memfs) that persists across injected crashes of one run.
//
// Each file has a page cache, which reads and writes see, and a durable image,
// which is what survives a crash. Writes, truncations and O_TRUNC are pending
// until fsync. Metadata operations (create, mkdir, rename, unlink) are durable
// as soon as they return, as with a journaling file system that commits
// metadata synchronously, so fsync of a directory is a no-op. A rename over an
// unsynced file therefore survives a crash while its content may not.
type fsys struct {
	e *execution
	r *rng

	// per mille probabilities that a write or fsync fails
	eio, nospace int
	// errno is the real error of the last operation that failed with EIO.
	errno uint32

	root       *inode
	nextIno    uint64
	generation uint32
}

type inode struct {
	ino     uint64
	mode    fs.FileMode
	mtime   int64
	entries map[string]*inode // directories only

	data    []byte   // the page cache, which reads see
	durable []byte   // what survives a crash
	pending []fileOp // since the last fsync, in order
}

// fileOp is a change to a file: a write of data at off, or a
// truncation to off.
type fileOp struct {
	off      int64
	data     []byte
	truncate bool
}

type memFile struct {
	esys.UnimplementedFile
	fs   *fsys
	n    *inode
	path string
	flag esys.Oflag
	off  int64
	// dirents is the listing being read, taken at the first Readdir after
	// opening or rewinding; off indexes it.
	dirents []esys.Dirent
}

// seekOffset only keeps go vet from mistaking Seek for io.Seeker.
type seekOffset = int64

// wasiENOSPC is ENOSPC as the guest's syscall package numbers it. wazero has
// no ENOSPC and reports it as EIO, so the disk patch asks the host for it.
const wasiENOSPC = 51

func newFS(e *execution, faults bool) *fsys {
	f := &fsys{e: e, r: newRNG(e.seed, streamDisk), nextIno: 1}
	f.root = f.newInode(dirMode)
	if faults {
		level := f.r.intn(3) // 0: healthy, 1: flaky, 2: failing
		f.eio = []int{0, 5, 20}[level]
		f.nospace = []int{0, 5, 20}[level]
	}
	return f
}

func (f *fsys) config() wazero.FSConfig {
	cfg := wazero.NewFSConfig().WithReadOnlyDirMount("/", "/")
	return cfg.(sysfs.FSConfig).WithSysFSMount(f, "/tmp")
}

// fault decides whether a write or fsync of path fails.
func (f *fsys) fault(op, path string) esys.Errno {
	f.errno = 0
	if !f.e.setupDone || f.eio+f.nospace == 0 {
		return 0
	}
	switch {
	case f.r.chance(f.eio, 1000):
		f.e.countFault("eio")
		f.e.decide("disk", "%s /tmp/%s: EIO", op, path)
		return esys.EIO
	case f.r.chance(f.nospace, 1000):
		f.e.countFault("nospace")
		f.e.decide("disk", "%s /tmp/%s: ENOSPC", op, path)
		f.errno = wasiENOSPC
		return esys.EIO
	}
	return 0
}

// takeErrno returns and clears the real errno of the last failed operation,
// or 0 if EIO was the real error.
func (f *fsys) takeErrno() uint32 {
	e := f.errno
	f.errno = 0
	return e
}

// crash models power loss: each file keeps its durable image plus a random
// prefix of its pending writes, the last of which may be torn.
func (f *fsys) crash() {
	f.generation++
	f.root.walk("/tmp", func(p string, n *inode) {
		if n.isDir() || len(n.pending) == 0 {
			return
		}
		img := clone(n.durable)
		keep := f.r.intn(len(n.pending) + 1)
		torn := ""
		for i, w := range n.pending[:keep] {
			if i == keep-1 && !w.truncate && len(w.data) > 1 && f.r.chance(1, 2) {
				cut := 1 + f.r.intn(len(w.data)-1)
				torn = fmt.Sprintf(", the last torn after %d of %d bytes", cut, len(w.data))
				w.data = w.data[:cut]
				f.e.countFault("torn")
			}
			img = w.apply(img)
		}
		lost := len(n.pending) - keep
		if lost > 0 {
			f.e.faultCounts["lost"] += lost
		}
		if lost > 0 || torn != "" {
			f.e.event("disk", fmt.Sprintf("crash: %s keeps %d of %d unsynced writes%s", p, keep, len(n.pending), torn))
		}
		n.data, n.durable, n.pending = img, clone(img), nil
	})
}

func (f *fsys) now() int64 {
	sec, nsec := f.e.clock.walltime()
	return sec*1e9 + int64(nsec)
}

const dirMode = fs.ModeDir | 0o755

func (w fileOp) apply(b []byte) []byte {
	if w.truncate {
		return resize(b, w.off)
	}
	if end := w.off + int64(len(w.data)); end > int64(len(b)) {
		b = resize(b, end)
	}
	copy(b[w.off:], w.data)
	return b
}

func resize(b []byte, n int64) []byte {
	if n <= int64(len(b)) {
		return b[:n]
	}
	return append(b, make([]byte, n-int64(len(b)))...)
}

func clone(b []byte) []byte { return append([]byte(nil), b...) }

func (f *fsys) newInode(mode fs.FileMode) *inode {
	n := &inode{ino: f.nextIno, mode: mode, mtime: f.now()}
	f.nextIno++
	if mode.IsDir() {
		n.entries = map[string]*inode{}
	}
	return n
}

func (n *inode) isDir() bool { return n.mode.IsDir() }

func (n *inode) record(w fileOp) {
	n.data = w.apply(n.data)
	n.pending = append(n.pending, w)
}

// walk visits n, named p, and everything below it in name order.
func (n *inode) walk(p string, visit func(string, *inode)) {
	visit(p, n)
	for _, name := range n.names() {
		n.entries[name].walk(path.Join(p, name), visit)
	}
}

func (n *inode) names() []string {
	names := make([]string, 0, len(n.entries))
	for name := range n.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (f *fsys) stat(n *inode) sys.Stat_t {
	st := sys.Stat_t{Dev: 1, Ino: n.ino, Mode: n.mode, Nlink: 1, Size: int64(len(n.data)), Atim: n.mtime, Mtim: n.mtime, Ctim: n.mtime}
	if n.isDir() {
		st.Nlink, st.Size = 2, 0
	}
	return st
}

// split cleans a path relative to /tmp into its parent directory and base
// name. The root has an empty name.
func split(p string) (dir, name string, trailingSlash bool) {
	trailingSlash = strings.HasSuffix(p, "/")
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "" {
		return "", "", trailingSlash
	}
	dir, name = path.Split(p)
	return dir, name, trailingSlash
}

func (f *fsys) dir(p string) (*inode, esys.Errno) {
	n := f.root
	for _, name := range strings.Split(strings.Trim(p, "/"), "/") {
		if name == "" {
			continue
		}
		if !n.isDir() {
			return nil, esys.ENOTDIR
		}
		if n = n.entries[name]; n == nil {
			return nil, esys.ENOENT
		}
	}
	if !n.isDir() {
		return nil, esys.ENOTDIR
	}
	return n, 0
}

// lookup returns the parent directory of p, its name and the inode it names,
// which is nil if it does not exist.
func (f *fsys) lookup(p string) (parent *inode, name string, n *inode, errno esys.Errno) {
	d, name, slash := split(p)
	if name == "" {
		return nil, "", f.root, 0
	}
	if parent, errno = f.dir(d); errno != 0 {
		return nil, "", nil, errno
	}
	n = parent.entries[name]
	if n != nil && slash && !n.isDir() {
		return nil, "", nil, esys.ENOTDIR
	}
	return parent, name, n, 0
}

func (f *fsys) OpenFile(p string, flag esys.Oflag, perm fs.FileMode) (esys.File, esys.Errno) {
	if flag&(esys.O_CREAT|esys.O_TRUNC) != 0 {
		f.e.crashPoint()
	}
	parent, name, n, errno := f.lookup(p)
	if errno != 0 {
		return nil, errno
	}
	writable := flag&(esys.O_WRONLY|esys.O_RDWR) != 0
	switch {
	case n == nil && flag&esys.O_CREAT == 0:
		return nil, esys.ENOENT
	case n == nil:
		if strings.HasSuffix(p, "/") {
			return nil, esys.EISDIR
		}
		n = f.newInode(perm.Perm())
		n.mtime = f.now()
		parent.entries[name] = n
	case flag&esys.O_CREAT != 0 && flag&esys.O_EXCL != 0:
		return nil, esys.EEXIST
	case n.isDir() && writable:
		return nil, esys.EISDIR
	case !n.isDir() && flag&esys.O_DIRECTORY != 0:
		return nil, esys.ENOTDIR
	}
	if flag&esys.O_TRUNC != 0 && writable && len(n.data) > 0 {
		n.record(fileOp{truncate: true})
		n.mtime = f.now()
	}
	return &memFile{fs: f, n: n, path: strings.TrimPrefix(path.Clean("/"+p), "/"), flag: flag}, 0
}

func (f *fsys) Stat(p string) (sys.Stat_t, esys.Errno) {
	_, _, n, errno := f.lookup(p)
	if errno == 0 && n == nil {
		errno = esys.ENOENT
	}
	if errno != 0 {
		return sys.Stat_t{}, errno
	}
	return f.stat(n), 0
}

func (f *fsys) Lstat(p string) (sys.Stat_t, esys.Errno) { return f.Stat(p) }

func (f *fsys) Mkdir(p string, perm fs.FileMode) esys.Errno {
	f.e.crashPoint()
	parent, name, n, errno := f.lookup(p)
	switch {
	case errno != 0:
		return errno
	case n != nil:
		return esys.EEXIST
	}
	n = f.newInode(fs.ModeDir | perm.Perm())
	n.mtime = f.now()
	parent.entries[name] = n
	return 0
}

func (f *fsys) Chmod(p string, perm fs.FileMode) esys.Errno {
	_, _, n, errno := f.lookup(p)
	switch {
	case errno != 0:
		return errno
	case n == nil:
		return esys.ENOENT
	}
	n.mode = n.mode&fs.ModeType | perm.Perm()
	return 0
}

func (f *fsys) Rename(from, to string) esys.Errno {
	f.e.crashPoint()
	fp, fname, n, errno := f.lookup(from)
	switch {
	case errno != 0:
		return errno
	case n == nil:
		return esys.ENOENT
	case fp == nil:
		return esys.EINVAL // the root
	}
	tp, tname, old, errno := f.lookup(to)
	switch {
	case errno != 0:
		return errno
	case tp == nil:
		return esys.EINVAL
	case old == n:
		return 0
	case n.isDir() && isWithin(to, from):
		return esys.EINVAL
	case old != nil && n.isDir() && !old.isDir():
		return esys.ENOTDIR
	case old != nil && !n.isDir() && old.isDir():
		return esys.EISDIR
	case old != nil && old.isDir() && len(old.entries) > 0:
		return esys.ENOTEMPTY
	}
	delete(fp.entries, fname)
	tp.entries[tname] = n
	return 0
}

func isWithin(p, dir string) bool {
	p, dir = path.Clean("/"+p), path.Clean("/"+dir)
	return strings.HasPrefix(p, dir+"/")
}

func (f *fsys) Rmdir(p string) esys.Errno {
	f.e.crashPoint()
	parent, name, n, errno := f.lookup(p)
	switch {
	case errno != 0:
		return errno
	case n == nil:
		return esys.ENOENT
	case parent == nil:
		return esys.EINVAL
	case !n.isDir():
		return esys.ENOTDIR
	case len(n.entries) > 0:
		return esys.ENOTEMPTY
	}
	delete(parent.entries, name)
	return 0
}

func (f *fsys) Unlink(p string) esys.Errno {
	f.e.crashPoint()
	parent, name, n, errno := f.lookup(p)
	switch {
	case errno != 0:
		return errno
	case n == nil:
		return esys.ENOENT
	case n.isDir():
		return esys.EISDIR
	}
	delete(parent.entries, name)
	return 0
}

func (f *fsys) Link(string, string) esys.Errno { return esys.ENOSYS }

func (f *fsys) Symlink(string, string) esys.Errno { return esys.ENOSYS }

func (f *fsys) Readlink(string) (string, esys.Errno) { return "", esys.EINVAL }

func (f *fsys) Utimens(p string, atim, mtim int64) esys.Errno {
	_, _, n, errno := f.lookup(p)
	switch {
	case errno != 0:
		return errno
	case n == nil:
		return esys.ENOENT
	}
	if mtim != esys.UTIME_OMIT {
		n.mtime = mtim
	}
	return 0
}

func (m *memFile) Dev() (uint64, esys.Errno) { return 1, 0 }

func (m *memFile) Ino() (sys.Inode, esys.Errno) { return m.n.ino, 0 }

func (m *memFile) IsDir() (bool, esys.Errno) { return m.n.isDir(), 0 }

func (m *memFile) IsAppend() bool { return m.flag&esys.O_APPEND != 0 }

func (m *memFile) Stat() (sys.Stat_t, esys.Errno) { return m.fs.stat(m.n), 0 }

func (m *memFile) Close() esys.Errno { return 0 }

func (m *memFile) SetAppend(on bool) esys.Errno {
	if on {
		m.flag |= esys.O_APPEND
	} else {
		m.flag &^= esys.O_APPEND
	}
	return 0
}

func (m *memFile) readable() esys.Errno {
	switch {
	case m.n.isDir():
		return esys.EISDIR
	case m.flag&esys.O_WRONLY != 0:
		return esys.EBADF
	}
	return 0
}

func (m *memFile) writable() esys.Errno {
	switch {
	case m.n.isDir():
		return esys.EISDIR
	case m.flag&(esys.O_WRONLY|esys.O_RDWR) == 0:
		return esys.EBADF
	}
	return 0
}

func (m *memFile) Read(b []byte) (int, esys.Errno) {
	n, errno := m.Pread(b, m.off)
	m.off += int64(n)
	return n, errno
}

func (m *memFile) Pread(b []byte, off int64) (int, esys.Errno) {
	if errno := m.readable(); errno != 0 {
		return 0, errno
	}
	if off < 0 {
		return 0, esys.EINVAL
	}
	if off >= int64(len(m.n.data)) {
		return 0, 0
	}
	return copy(b, m.n.data[off:]), 0
}

func (m *memFile) Seek(off seekOffset, whence int) (int64, esys.Errno) {
	if m.n.isDir() {
		if off != 0 || whence != io.SeekStart {
			return 0, esys.EINVAL
		}
		m.off, m.dirents = 0, nil
		return 0, 0
	}
	switch whence {
	case io.SeekCurrent:
		off += m.off
	case io.SeekEnd:
		off += int64(len(m.n.data))
	}
	if off < 0 {
		return 0, esys.EINVAL
	}
	m.off = off
	return off, 0
}

func (m *memFile) Readdir(n int) ([]esys.Dirent, esys.Errno) {
	if !m.n.isDir() {
		return nil, esys.EBADF
	}
	if m.dirents == nil {
		m.dirents = []esys.Dirent{}
		for _, name := range m.n.names() {
			c := m.n.entries[name]
			m.dirents = append(m.dirents, esys.Dirent{Ino: c.ino, Name: name, Type: c.mode.Type()})
		}
	}
	rest := m.dirents[min(m.off, int64(len(m.dirents))):]
	if n > 0 && n < len(rest) {
		rest = rest[:n]
	}
	m.off += int64(len(rest))
	return slices.Clone(rest), 0
}

func (m *memFile) Write(b []byte) (int, esys.Errno) {
	if m.IsAppend() {
		m.off = int64(len(m.n.data))
	}
	n, errno := m.Pwrite(b, m.off)
	m.off += int64(n)
	return n, errno
}

func (m *memFile) Pwrite(b []byte, off int64) (int, esys.Errno) {
	if errno := m.writable(); errno != 0 {
		return 0, errno
	}
	if off < 0 {
		return 0, esys.EINVAL
	}
	if len(b) == 0 {
		return 0, 0
	}
	m.fs.e.crashPoint()
	if errno := m.fs.fault("write", m.path); errno != 0 {
		return 0, errno
	}
	m.n.record(fileOp{off: off, data: clone(b)})
	m.n.mtime = m.fs.now()
	return len(b), 0
}

func (m *memFile) Truncate(size int64) esys.Errno {
	if errno := m.writable(); errno != 0 {
		return errno
	}
	if size < 0 {
		return esys.EINVAL
	}
	m.fs.e.crashPoint()
	m.n.record(fileOp{off: size, truncate: true})
	m.n.mtime = m.fs.now()
	return 0
}

// Sync makes the file's content durable. Directories need no sync because
// metadata is durable immediately (see fsys).
func (m *memFile) Sync() esys.Errno {
	if m.n.isDir() {
		return 0
	}
	m.fs.e.crashPoint()
	if errno := m.fs.fault("fsync", m.path); errno != 0 {
		return errno
	}
	m.n.durable, m.n.pending = clone(m.n.data), nil
	return 0
}

func (m *memFile) Datasync() esys.Errno { return m.Sync() }

func (m *memFile) Utimens(atim, mtim int64) esys.Errno {
	if mtim != esys.UTIME_OMIT {
		m.n.mtime = mtim
	}
	return 0
}
