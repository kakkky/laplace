// Adapter: compiles the test binary with the wazero runtime, runs it with the settings of one run
// (arguments, environment variables, file system, output, randomness and clock) connected to the
// simulated world, and translates the exit wazero returns into a Status.

package simulator

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// clockResolution answers the guest's clock_res_get: 1ns, as clock returns
// nanoseconds as they are.
const clockResolution = sys.ClockResolution(1)

// maxPretimeoutMargin is the upper bound of pretimeoutMargin.
const maxPretimeoutMargin = 10 * time.Second

// wasmRuntime runs the compiled test binary connected to the simulated world.
type wasmRuntime struct {
	runtime wazero.Runtime
	// cache is the compilation cache when cacheDir is given. It is nil otherwise.
	cache    wazero.CompilationCache
	compiled wazero.CompiledModule
	// workDir is the working directory of the test binary.
	workDir string
	// runTimeout is the real time one run may take. Zero means no limit.
	runTimeout time.Duration
}

// newWasmRuntime makes a wazero runtime, registers WASI and abi with it and compiles wasm. If
// cacheDir is not empty, it is used as the compilation cache. If runTimeout is not zero, a run is
// stopped after that much real time.
func newWasmRuntime(ctx context.Context, wasm []byte, cacheDir, workDir string, runTimeout time.Duration, abi *abi) (*wasmRuntime, error) {
	r := &wasmRuntime{workDir: workDir, runTimeout: runTimeout}
	runtimeConfig := wazero.NewRuntimeConfig()
	if cacheDir != "" {
		cache, err := wazero.NewCompilationCacheWithDir(cacheDir)
		if err != nil {
			return nil, err
		}
		r.cache = cache
		runtimeConfig = runtimeConfig.WithCompilationCache(cache)
	}
	r.runtime = wazero.NewRuntimeWithConfig(ctx, runtimeConfig)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r.runtime); err != nil {
		r.close(ctx)
		return nil, err
	}
	if err := abi.register(ctx, r.runtime); err != nil {
		r.close(ctx)
		return nil, err
	}
	compiled, err := r.runtime.CompileModule(ctx, wasm)
	if err != nil {
		r.close(ctx)
		return nil, err
	}
	r.compiled = compiled
	return r, nil
}

// run runs the test binary once as opts says, connected to w, and returns how it ended. If it
// stops without an exit code (it traps), run returns an error (and the Status means nothing).
//
// With runTimeout, it tells w.watchdog pretimeoutMargin before runTimeout and at runTimeout. After
// runTimeout, the guest prints the stacks of all goroutines and ends, and run returns
// StatusStopped.
func (r *wasmRuntime) run(ctx context.Context, w *simulatedWorld, opts RunOptions) (Status, error) {
	if r.runTimeout > 0 {
		pretimeoutTimer := time.AfterFunc(r.runTimeout-pretimeoutMargin(r.runTimeout), func() { w.watchdog.pretimeout(time.Now()) })
		defer pretimeoutTimer.Stop()
		timeoutTimer := time.AfterFunc(r.runTimeout, func() { w.watchdog.timeout(time.Now()) })
		defer timeoutTimer.Stop()
	}
	instance, err := r.runtime.InstantiateModule(contextWithWorld(ctx, w), r.compiled, moduleConfig(opts, r.workDir, w))
	if instance != nil {
		instance.Close(ctx)
	}
	var exitErr *sys.ExitError
	switch {
	case w.watchdog.stopped():
		// A guest told to stop by watchdog ends with fatal (exit code 2, the same as a panic), so
		// this is checked before the exit code to return StatusStopped.
		return StatusStopped, nil
	case err == nil:
		return StatusPassed, nil
	case errors.As(err, &exitErr):
		switch exitErr.ExitCode() {
		case 0:
			return StatusPassed, nil
		case 1:
			return StatusFailed, nil
		default:
			return StatusAborted, nil
		}
	default:
		// The binary stopped (trapped) without an exit code.
		return StatusPassed, err
	}
}

// close closes the wazero runtime and the compilation cache.
func (r *wasmRuntime) close(ctx context.Context) error {
	err := r.runtime.Close(ctx)
	if r.cache != nil {
		err = errors.Join(err, r.cache.Close(ctx))
	}
	return err
}

// moduleConfig returns the settings of the test binary for running it once as opts says. The
// working directory is workDir, and the output, randomness and clock are connected to w.
func moduleConfig(opts RunOptions, workDir string, w *simulatedWorld) wazero.ModuleConfig {
	args := []string{"test.wasm"}
	if opts.RunPattern != "" {
		args = append(args, "-test.run="+opts.RunPattern)
	}
	if opts.ListPattern != "" {
		args = append(args, "-test.list="+opts.ListPattern)
	}
	if opts.Verbose {
		args = append(args, "-test.v")
	}
	cfg := wazero.NewModuleConfig().
		// A named module can be instantiated only once at a time in a runtime.
		WithName("").
		WithArgs(args...).
		// Like Go's misc/wasm/go_wasip1_wasm_exec, expose the host file system
		// and environment as they are. Go on wasip1 takes PWD as its working
		// directory, so PWD alone is set to workDir.
		WithFSConfig(wazero.NewFSConfig().WithDirMount("/", "/")).
		WithStdout(&w.out).
		WithStderr(&w.out).
		WithRandSource(w.rand).
		WithWalltime(w.clock.walltime, clockResolution).
		WithNanotime(w.clock.nanotime, clockResolution).
		WithNanosleep(w.clock.nanosleep).
		WithOsyield(w.clock.osyield)
	env := os.Environ()
	if workDir != "" {
		// WithEnv overwrites a key given again, so PWD becomes workDir whether
		// or not the host has one.
		env = append(env, "PWD="+workDir)
	}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			cfg = cfg.WithEnv(k, v)
		}
	}
	return cfg
}

// pretimeoutMargin is how long before runTimeout pretimeout comes, which is the real time over
// which how the run went before it stopped is measured. For a short runTimeout, it is half of it.
func pretimeoutMargin(runTimeout time.Duration) time.Duration {
	return min(maxPretimeoutMargin, runTimeout/2)
}
