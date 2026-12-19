// Package toolchain is the Go installation that laplace drives: it runs its
// go command and builds its compiler from changed sources.
package toolchain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Toolchain is the Go installation of the go command on PATH, honoring
// GOTOOLCHAIN.
type Toolchain struct {
	GOVERSION string // e.g. "go1.27.1"
	goroot    string
	// toolDir is the name of the directory of the host's tools under
	// $GOROOT/pkg/tool, such as "darwin_arm64".
	toolDir string
	// cache is where laplace keeps overlays, compilers and build caches for
	// this installation.
	cache string
}

// New locates the Go installation.
func New() (*Toolchain, error) {
	cmd := exec.Command("go", "env", "-json", "GOROOT", "GOVERSION", "GOMODCACHE", "GOTOOLDIR")
	cmd.Env = hostEnv()
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	var env struct{ GOROOT, GOVERSION, GOMODCACHE, GOTOOLDIR string }
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, err
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	// Two installations of the same version (say /usr/local/go and one
	// downloaded by GOTOOLCHAIN) produce overlays with different paths.
	h := sha256.Sum256([]byte(env.GOROOT))
	t := &Toolchain{
		goroot:    env.GOROOT,
		GOVERSION: env.GOVERSION,
		toolDir:   filepath.Base(env.GOTOOLDIR),
		cache:     filepath.Join(base, "laplace", env.GOVERSION+"-"+hex.EncodeToString(h[:4])),
	}
	// The go command refuses overlays for files under GOMODCACHE, which is
	// where GOTOOLCHAIN installs the toolchains it downloads, so such a GOROOT
	// is used through a symlink outside of it.
	if rel, err := filepath.Rel(env.GOMODCACHE, env.GOROOT); err == nil && filepath.IsLocal(rel) {
		if t.goroot, err = t.linkGOROOT(); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// goCmd returns the go command of this installation, for the host.
func (t *Toolchain) goCmd(args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(t.goroot, "bin", "go"), args...)
	// GOROOT is set explicitly because the go command would otherwise
	// resolve the symlink, and overlay paths would no longer match.
	cmd.Env = append(hostEnv(), "GOROOT="+t.goroot, "GOTOOLCHAIN=local")
	return cmd
}

// CacheDir is where laplace keeps what it builds for this installation.
func (t *Toolchain) CacheDir() string { return t.cache }

// CheckSupported returns an error naming the supported versions if this
// installation is not one of them.
func (t *Toolchain) CheckSupported() error {
	if supported(t.GOVERSION) {
		return nil
	}
	return fmt.Errorf("%s is not supported by laplace (supported: %s); select a supported toolchain with GOTOOLCHAIN, e.g. GOTOOLCHAIN=%s", t.GOVERSION, SupportedVersions(), supportedVersions[len(supportedVersions)-1])
}

func (t *Toolchain) linkGOROOT() (string, error) {
	link := filepath.Join(t.cache, "goroot")
	if dst, err := os.Readlink(link); err == nil && dst == t.goroot {
		return link, nil
	}
	if err := os.MkdirAll(t.cache, 0o755); err != nil {
		return "", err
	}
	tmp := fmt.Sprintf("%s.tmp-%d", link, os.Getpid())
	os.Remove(tmp)
	if err := os.Symlink(t.goroot, tmp); err != nil {
		return "", err
	}
	return link, os.Rename(tmp, link)
}

// hostEnv is the process environment without GOOS/GOARCH overrides, for go
// commands that must build for the host.
func hostEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOOS=") && !strings.HasPrefix(kv, "GOARCH=") {
			env = append(env, kv)
		}
	}
	return env
}
