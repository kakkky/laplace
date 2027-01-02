# Architecture

How laplace works and how its code is put together. The testing strategy is in [testing.md](testing.md), and the rules for writing code are in [coding-rules.md](coding-rules.md).

The diagrams (`images/*.svg`) are for people to read. Everything they show is also written in the text.

## 1. What laplace does

laplace runs Go tests in a deterministic simulation. It builds the user's tests into a wasip1 test binary and runs it on wazero. Whatever the test binary (the guest) asks the outside for (randomness, the time, the goroutine to run next) is answered by a simulated world decided by one seed. So the same seed gives the same run. laplace runs the tests over many seeds to find bugs, and a bug found with a seed can be replayed with that seed any number of times.

## 2. Overview

![Components and their dependencies](images/components.svg)

Each card is a component, and its color is its kind (Logic / Orchestrator / Adapter, section 4). An arrow points from a component to what it uses.

- `cmd/laplace` → `Run` of `command`
- `command`
  - `Run` / `runTest` → `testArgsParser`, `testFuncMatcher`, `testFuncRecorder`
  - `Run` / `runTest` → `testFuncCorpus` → the OS (reads and writes the files in `testdata/laplace/` of the package)
  - `Run` / `runTest` → `toolchain.Toolchain`, `simulator.Simulator` (the only two arrows across packages)
  - `Run` / `runTest` → the OS (reads environment variables, writes results)
- `toolchain`
  - `Toolchain` → `goVersionManager`, `goListParser`, `goPatcher`, `goCommander`
  - `goPatcher` → `gofileChangeApplier` (how to apply changes), `goCommander` (builds the compiler), the embedded `overlay/`, the OS (writes to the cache)
  - `goCommander` → the go command
- `simulator`
  - `Simulator` → `simulatedWorld` (made for each Run), `wasmRuntime`, `abi`
  - `wasmRuntime` → wazero, `abi` (registers it with the runtime), `simulatedWorld` (connects `rand`, `clock` and `out` to the WASI hooks, and tells `watchdog` about the real-time timers)
  - `abi` → `simulatedWorld` (`sched`, `watchdog`)
  - `simulatedWorld` → `rand`, `clock`, `sched`, `watchdog`, `fingerprint`. At the end of a run, `rand`, `clock` and `sched` add their final states to `fingerprint`
  - wazero ↔ the guest wasm

`toolchain` and `simulator` do not know each other. `command` passes the test binary (`[]byte`) between them.

## 3. The flow of laplace test

![The flow of laplace test](images/overview.svg)

1. `command` reads the arguments (`testArgsParser`)
2. `toolchain.New` inspects the local Go (`go env`) and prepares the patched Go in the cache (section 5). `ListPackages` lists the packages as built for wasip1
3. For each package, `BuildPackageTest` builds the test binary (wasm). If it fails because of dependencies that do not build for wasip1 (cgo, files left out by build constraints), the package is skipped rather than failed
4. `simulator.New` compiles the wasm with wazero (once per package)
5. The test binary is run with `-test.list=.` to list its tests, and `testFuncMatcher` selects the top-level tests that match `-run`
6. For each top-level test, `Simulator.Run` is called with `-count` seeds counting up from `-seed` (seed, seed+1, …). One Run runs only one test, in a new simulated world. Without `-seed`, the seeds count up from a random one, chosen for each test
   - The packages, the tests and the seeds run at the same time with `kakkky/scope`. The packages build and run up to GOMAXPROCS at a time, the same number go test builds at once, and the seed Runs of all of them together are capped at `-parallel` at a time, with a semaphore of `golang.org/x/sync` (the Runs that only list the tests do not count). The tests and the seeds of a package share one Simulator. Each Run has a simulated world of its own, so Runs share no state
   - The output does not depend on which run finishes first. The packages and the tests are written in their order, and the first seed that fails in a test is the first one in the order of the seeds, not the one that finished first. With `-failfast`, one failure starts no new test or seed of that package
   - Before them, the seeds that `testFuncCorpus` kept in `testdata/laplace/<Test>.json` (the corpus) run. The file is an array of entries, and each entry has a seed and the flags it ran with (`flags`: the flags that decide the result, now `preempt`). Every flag is written, the defaults too, so a change of the defaults does not change what an entry means
   - An entry kept with other flags does not run: with another `-preempt`, the test binary is another one, and the same seed is another run. With `-seed`, the corpus does not run
   - An entry that passes stays, as a regression test after the bug is fixed (as in the corpus of go test -fuzz)
   - A corpus file that is not an array of entries (with an unknown key, or a value a flag does not take) fails the test (as a malformed corpus in go test -fuzz)
7. After all the seeds of a test have run, the first failing seed is run again to check that its Status and fingerprint (section 6) stay the same. If they change, something the seed does not decide got in, and laplace warns about it. With `LAPLACE_CHECK_DETERMINISM=1`, every seed is run again. A run stopped at the real-time limit is not run again, since where it stops depends on real time
8. If the first failing seed gives the same result when run again, `testFuncCorpus` keeps it in the corpus. A seed already there is not added again
9. `testFuncRecorder` summarizes the results and prints them in the same form as go test. On a failure, it prints the first failing seed and a command that reproduces it. The seeds of the corpus count toward the runs and failures, and it prints how many seeds came from the corpus and the corpus file that keeps the failing seed

## 4. Packages

- `cmd/laplace`: only calls `command.Run`
- `internal/command`: the command line. Builds with `toolchain`, runs in `simulator` and summarizes the results
- `internal/toolchain`: the Go installation laplace drives. Prepares the patched Go, runs `go list` and builds test binaries
- `internal/simulator`: runs the test binary on wazero, connected to the simulated world
- `internal/pkg/errs`: the type for defining kinds of errors (`errs.New` makes a kind, `With` replaces the message, and `errors.Is` matches by kind). The variables of the kinds live in the packages that return them
- `internal/pkg/testhelper`: helpers shared by tests

### Parts of each package

Each part of a package is one of three kinds:

- **Logic**: decisions and transformations whose output is determined by their input. It does not touch dependencies (the OS, the Go toolchain, wazero, the guest wasm)
- **Orchestrator**: makes the flow. It leaves decisions to Logic and the interaction with dependencies to Adapter, and does neither itself
- **Adapter**: sits at the edge, next to the dependencies, and only translates between them and the code (it calls dependencies or receives calls from them). Orchestrator uses it

A decision tangled in Orchestrator or Adapter is split out into Logic. Only decisions with many branches, hard to cover with integration tests, are split out; a thin transformation of a few lines stays where it is. This is the same idea as "Functional Core, Imperative Shell": decisions go into a core without side effects (Logic), and the flow and the interaction with dependencies into a thin shell around it (Orchestrator and Adapter). How this relates to tests is in sections 2 and 3 of [testing.md](testing.md).

The shape of a component:

- A component is represented by a struct with the same name as its file (`gofile_change_applier.go` and `gofileChangeApplier`). The struct has a new (`newGofileChangeApplier`) and, as a rule, one entry method (`patch`). One that holds resources also has a close, the counterpart of new
- A component may have several entries as long as it keeps to one concern. For example, the public Orchestrator of a package, `Toolchain`, has one for each operation called from outside; `clock`, a part of the simulated world, has one for each kind of request from the guest (read, sleep and yield); and `testFuncRecorder` has two for the outcome (whether it passed, and its output)
- There is one Orchestrator per package. It makes the components below it in `New` and makes the flow with them. The components below are unexported, and other packages use them only through the Orchestrator (the supported Go versions are shown through `Toolchain.CheckGoVersion`, not `goVersionManager`)
- A component may leave work to another component (received in new or made in new), and its own role stays the same (the Adapter `goPatcher` leaves deciding how to apply changes to the Logic `gofileChangeApplier`)

The parts of each package:

- command
  - Logic: `testArgsParser` (splits the arguments of laplace test into flags and patterns and turns them into options), `testFuncMatcher` (selects the tests that match `-run` from the list of tests) and `testFuncRecorder` (the outcome of running a test function with each seed, which decides whether it passed and assembles output like go test)
  - Orchestrator: `Run` and `runTest`, the flow of building with toolchain, running in simulator (the packages, the tests and the seeds at the same time, the number of runs kept down with a semaphore of `golang.org/x/sync`) and summarizing the results
  - Adapter: `testFuncCorpus` (for each test function, writes the failing seeds and their flags to `testdata/laplace/<Test>.json` and reads them back). The other exchanges with dependencies (reading environment variables, writing results) are a single line each, so they stay in the Orchestrator
- toolchain
  - Logic: `gofileChangeApplier` (uses the .txt files in overlay as they are and applies the .diff files to the Go source), `goVersionManager` (holds the supported Go versions and decides whether the local Go is supported) and `goListParser` (reads the output of `go list` and narrows it down to the packages the test depends on)
  - Orchestrator: `Toolchain` (`New` and its methods), the flow of preparing the patched Go, listing packages and building tests with the go command
  - Adapter: `goPatcher` (prepares the patched Go in the cache, leaving deciding how to apply changes to `gofileChangeApplier`) and `goCommander` (builds and runs go commands)
- simulator
  - Logic: `simulatedWorld` and its parts (`sched`, `clock`, `rand`, `fingerprint`, `watchdog`)
  - Orchestrator: `Simulator`, the flow of making a world, running the wasm on wazero and summarizing the result
  - Adapter: `wasmRuntime` (compiles the test binary with wazero, runs one run connected to the simulated world and translates the exit code into a Status) and `abi` (registers the laplace ABI with wazero and translates calls from the wasm into calls to the parts of the simulated world)

## 5. Build: the patched Go

laplace patches the guest's runtime and the compiler for wasm. The patches live in `internal/toolchain/overlay/` and are embedded in the laplace binary.

- `overlay/stdpkg`: changes to the standard library (built into test binaries)
  - `runtime/laplace_abi_wasip1.go.txt`: imports the functions of the host module `laplace` with `//go:wasmimport`
  - `runtime/proc.go.diff` and `runtime/laplace_sched.go.txt`: let the host choose the goroutine to run next. They move the global runq to the tail of the local runq to make a single list (whose first goroutine is Go's own choice), and when two or more goroutines are runnable, have the host choose with `sched_next_goroutine`. When at most one is runnable, they still ask `watchdog_should_stop` now and then whether to stop
  - `runtime/laplace_preempt.go.txt`: the function called at every entry to a function outside the standard library with `-preempt call`. It preempts when the count the host decided (`sched_next_preempt_call`) is reached
  - `runtime/traceback.go.diff`: stops unwinding stacks at mcall. On wasm, mcall is not marked SPWRITE and puts the argument of fn (g) where its return PC would be, so a memory profile sample taken under mcall that unwinds g0 past mcall reads the address of g as a PC and crashes with invalid runtime symbol table. This is a known bug of Go ([golang/go#83467](https://github.com/golang/go/issues/83467)), and the patch can be dropped for Go versions that fix it
- `overlay/tools`: changes to the tools (the compiler)
  - `cmd/internal/obj/wasm/wasmobj.go.diff`: in the stack check of a large frame, the addition overflows when stackguard holds stackPreempt and the check passes. This changes it to a subtraction, as on other architectures. It happens often in laplace, which preempts at function entries
  - `cmd/compile/internal/wasm/ssa.go.diff` and `laplace.go.txt`: wazero miscompiles ordered comparisons of the result of an i64.and with 0, so these emit such comparisons in a form wazero handles correctly
  - `cmd/compile/internal/base/flag.go.diff`: accepts `-race` on wasm

The rules for change files:

- Both are laid out like `$GOROOT/src`. A file ending in `.txt` is added at its path without the suffix. A file ending in `.diff` is a unified diff to the existing file at its path without the suffix
- A diff is applied by its context, not by its line numbers, so it keeps applying across Go releases as long as the lines around a change are unchanged. A hunk whose context does not match exactly once is an error. The line numbers in a hunk header are only a hint and are not used
- The real Go installation is never written to

What `goPatcher` prepares in the cache:

- The compiler rebuilt with `overlay/tools`, and a GOROOT that uses it (made of symlinks to the original GOROOT, with only `compile` swapped)
- A GOCACHE for that GOROOT alone. The patched compiler reports the same version as the original one, so without a build cache of its own, the results of the original compiler would be used
- The overlay.json with `overlay/stdpkg` applied, passed to `go test -c -overlay` when building test binaries

`goCommander` runs the go command. With the patched GOROOT, it sets `GOTOOLCHAIN=local` so that the go command does not switch to another version following go.mod. For the guest, it sets `GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0`.

With `-preempt call`, `-gcflags=<pkg>=-l -d=maymorestack=runtime.laplaceMayMoreStackPreempt` is added to each package outside the standard library that the tests depend on. What laplace explores is the order the user's code runs in, so the standard library (runtime included) is left as it is. `-l` disables inlining so that the entries to small functions remain as places to preempt.

## 6. Run: the simulated world

![One run](images/simulated-world.svg)

For each Run, one `simulatedWorld` is made from the seed. `wasmRuntime` runs the test binary connected to that world. The guest's requests reach the parts of the world through wazero's WASI settings (the hooks of `ModuleConfig`) and the laplace ABI.

- `rand`: answers `random_get`. The Go runtime decides the order of map iteration and the choices of select with this randomness, so the seed decides those too
- `clock`: answers `clock_time_get` (the wall clock and the monotonic clock), the wait of `poll_oneoff` and `sched_yield`. When the guest sleeps, it skips the time instead of waiting. It advances a little on every read and every yield. The wall clock is shifted within a year per seed
- `sched`: answers `sched_next_goroutine` (the goroutine to run next) and `sched_next_preempt_call` (the function entry to preempt at next). It leaves the choices to a strategy (`random` or `fifo`)
- `watchdog`: answers `watchdog_should_stop`. It stops a run that exceeds the real-time limit (`LAPLACE_RUNTIMEOUT`), so that the guest prints the stacks of all goroutines and ends. Whether virtual time advanced faster than real time from a little before the stop (pretimeout) until the stop tells whether the run was waiting (idle) or computing (busy)
- `out`: receives stdout and stderr interleaved in the order they were written
- Files and environment variables: those of the host are exposed as they are. The seed does not decide them, so a test that depends on them is not deterministic (the fingerprint shows it)

Randomness has a separate stream for each use. `newRandStream(seed, streamXxx)` mixes the seed and the value of the use into the ChaCha8 seed. With separate streams, drawing more or fewer times for one use does not shift the streams of the others.

The fingerprint is the fingerprint of one run. At the end of a run, each part adds its final state (`rand` the bytes read, `clock` the time, `sched` the number of decisions), and they are hashed with the output and the Status. Events are not recorded one by one. Runs with the same seed have the same fingerprint, so a different one means that something the seed does not decide got in. When a run stops depends on real time, so `watchdog` adds nothing to the fingerprint.

The Status of a Run is decided by how it ended:

- `StatusPassed`: exit code 0
- `StatusFailed`: exit code 1
- `StatusAborted`: any other exit code (such as a panic)
- `StatusStopped`: stopped by watchdog. A stopped guest ends with fatal (exit code 2), so this is checked before the exit code

When the binary stops (traps) without an exit code, Run returns an error.

## 7. The laplace ABI

The laplace ABI is the set of functions the host provides to the guest as the host module named `laplace`.

- `sched_next_goroutine(runnableGoids *uint64, runnableLen uint32) uint64`: passes the IDs of the runnable goroutines and gets the ID of the one to run next. 0 means "stop" (goroutine IDs start at 1)
- `sched_next_preempt_call() uint32`: gets at which entry to a function, counting from now, to preempt next
- `watchdog_should_stop() uint32`: gets whether to stop because the run exceeded the real-time limit (nonzero to stop)

The names, parameter types and result types of the functions must match between the host side, `internal/simulator/abi.go`, and the guest side, `internal/toolchain/overlay/stdpkg/runtime/laplace_abi_wasip1.go.txt`. To add a function to the ABI, add one to `abiFuncs` in `abi.go` with its translation function, and add `//go:wasmimport laplace <name>` on the guest side. Name it `<part>_<question>`.

The host module is registered once per wazero runtime and is not bound to any world. On every call, it takes the world of the run that Run put in ctx and lets it answer. A translation function only reads the arguments, passes them to a part and writes the results; the part makes the decision.

## 8. Cache

What laplace makes is put under `os.UserCacheDir()/laplace` (or under the temporary directory if there is none) and reused from then on.

- The patched GOROOT, its GOCACHE and the overlay.json (`toolchain`)
- The compiled modules of wazero (`simulator`)
