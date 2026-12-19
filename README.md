<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/logo-dark.svg">
    <img src=".github/logo.svg" alt="laplace" width="400">
  </picture>
</p>

Deterministic simulation testing for Go.

laplace runs your ordinary Go tests in a simulated world where goroutine
scheduling, time, randomness, the network and the disk are all decided by a
single seed. It explores many seeds to find rare concurrency and fault-handling
bugs, and replays any failing seed exactly, as many times as you need.

```console
$ laplace test ./... -count 10000 -faults net
--- FAIL: TestCheckoutChargesOnce (seed=699221696)
        checkout_test.go:33: order 3 charged 2 times
    faults:    delay 1, reset 1
    reproduce: laplace test ./checkout -run '^TestCheckoutChargesOnce$' -seed 699221696 -strategy random -preempt access -faults net -v
    saved:     checkout/testdata/laplace/TestCheckoutChargesOnce/699221696
FAIL	example.com/checkout	6.874s	1 test, 10000 runs, 54 failed

$ laplace test ./checkout -run '^TestCheckoutChargesOnce$' -seed 699221696 -faults net -v
```

## Why

`go test -race -count=10000` waits for the operating system to produce a rare
interleaving by chance, and when it does, there is no way to get it again.
Other languages have tools that take control of the schedule instead (loom and
shuttle for Rust, Fray for Java, Coyote for .NET, the simulators of
FoundationDB and TigerBeetle). Go has not had a practical one: goroutines,
channels and `select` are built into the runtime, with no seam to replace them.

laplace builds the tests for `GOOS=wasip1`, where the program runs on a single
thread and every interaction with the outside world goes through the host, and
runs them on a host that decides everything from the seed. It patches a few
lines of the runtime (through `go build -overlay`, never your code) so that the
host also decides which goroutine runs next.

## Install

```console
$ go get -tool github.com/kakkky/laplace/cmd/laplace
$ go tool laplace test ./...
```

or `go install github.com/kakkky/laplace/cmd/laplace@latest`.

laplace supports Go 1.25, 1.26 and 1.27 (`laplace version` prints the list).

## Usage

`laplace test` takes packages and flags like `go test`. Each test function
runs alone under each seed, so a seed of `TestX`
replays exactly with `-run '^TestX$'` whatever the other tests do. Without
`-seed`, laplace explores `-count` seeds per test; with `-seed`, it replays
one. Failing seeds are saved under `testdata/laplace/<Test>`, like the fuzzing
corpus under `testdata/fuzz`, and replayed first on later runs; committing
them turns a found bug into a regression test.

| Flag | Values | Default | Meaning |
|---|---|---|---|
| `-count` | n ≥ 1 | 1000 | number of seeds to explore per test |
| `-seed` | 0 … 2⁶⁴−1 | | replay this seed only |
| `-exhaustive` | | off | run every schedule within a bound instead of seeds |
| `-schedule` | n ≥ 0 | | replay schedule n of `-exhaustive` only |
| `-parallel` | n ≥ 1 | GOMAXPROCS | seeds run at the same time |
| `-failfast` | | off | stop at the first failing seed |
| `-v` | | off | print each seed; with `-seed`, a timeline of every decision |
| `-json` | | off | events in the format of `go test -json` |
| `-strategy` | `random` `pct` `pos` `portfolio` | `random` | how the next goroutine is chosen |
| `-pctdepth` | d ≥ 1 | 3 | bug depth targeted by `pct` |
| `-preempt` | `sync` `call` `access` | `access` | where goroutines may be switched |
| `-faults` | `net` `disk` `crash` `clock` | none | faults to inject |
| `-race` | | off | data race detector inside the simulation |
| `-tags` | list | | build tags |

A failing seed is replayed once more on wazero's interpreter. If it ends
otherwise there, the report warns that the failure may come from wazero's
compiler rather than the code under test.

Like `go test`, laplace prints a package when it finishes. On a terminal, a
line on stderr meanwhile shows the runs so far.

`-run`, `-skip`, `-timeout`, `-short`, `-shuffle` and `-fullpath` are passed to
the test binary as with `go test`, and `-list` prints the matching tests
without running them.

A run that has not finished after two minutes of real time is reported as hung,
with the stacks of its goroutines at that point, like the dump of a `go test`
that times out. Deadlocks that a ticker keeps from looking like deadlocks end
this way. The report tells from its last seconds whether the run was likely
stuck (idle, with virtual time running ahead as only timers fired) or still
busy (slow, or spinning).

### Where goroutines are switched (`-preempt`)

- `sync`: at synchronization points only (channels, mutexes, `select`, sleeps).
  Fastest, but blind to unsynchronized races such as `n++` from two goroutines.
- `call`: also at function calls.
- `access`: also before memory accesses of your packages, using the compiler's
  race instrumentation as interleaving points. About 6× slower on CPU-bound
  code, and finds lost updates and check-then-act bugs.

### Strategies (`-strategy`)

- `random`: picks a runnable goroutine uniformly at each step.
- `pct`: Probabilistic Concurrency Testing (Burckhardt et al., ASPLOS 2010),
  which finds bugs of depth d with a guaranteed probability per run.
- `pos`: Partial Order Sampling (Yuan, Yang and Gu, CAV 2018), adapted to what
  the host can observe.
- `portfolio`: a different strategy per seed, chosen from the seed.

### Exhaustive search (`-exhaustive`)

Instead of sampling seeds, `-exhaustive` runs every schedule of a test whose
deviations from the default order stay within a bound (delay bounding, Emmi,
Qadeer and Rakamaric, POPL 2011), in a fixed order and at most `-count` of
them. For small tests it shows that no schedule within the bound fails. A
schedule is identified by its index in that order, replayed with `-schedule`.

### Faults (`-faults`)

The intensity of each fault is drawn per seed, so some runs see a few faults
and others many.

- `net`: delays, dropped connections, resets, refused connections and
  partitions on the in-process network (`net`, `net/http`, `httptest`).
- `disk`: `EIO` and `ENOSPC` on writes and `fsync` to `/tmp`, an in-memory file
  system with a page cache.
- `crash`: kills the program and restarts it on the same disk, which keeps only
  what was synced. Enabled for tests that call `laplace.Restarted`.
- `clock`: the wall clock (`time.Now`) jumps forward and backward; the
  monotonic clock (`time.Since`) is unaffected. Without it, the wall clock
  still starts at an instant drawn per seed within a year, so that code that
  depends on the date or on the phase within a second does not always see the
  same one.

## API

Ordinary tests need nothing from the package. It adds what `testing` cannot
express, and does nothing outside laplace.

```go
import "github.com/kakkky/laplace"

laplace.Enabled() bool               // running under laplace?
laplace.Seed() uint64                // the current seed
laplace.Restarted() bool             // restarted after an injected crash?
laplace.SetupComplete()              // inject faults only from here on
laplace.Sometimes(cond, msg, args...) // cond must hold in at least one run
laplace.Reachable(msg, args...)       // this point must be reached in some run
```

`Sometimes` and `Reachable` check the exploration rather than the program:
they fail when the seeds never reached the situation a test is meant to cover,
for example a timeout that the injected faults never caused.

## What it does not cover

laplace complements `go test -race` and does not replace it.

- Code that does not build for `wasip1`: cgo, OS-specific APIs. Such packages
  are skipped with the reason.
- Tests that need real processes: testcontainers, external services. In-process
  fakes such as `httptest` and miniredis work.
- Bugs that need real parallelism or the weak memory model: the simulation runs
  one goroutine at a time.
- A loop that neither calls a function nor touches memory never yields; such a
  run is reported as hung after two minutes of real time, without the stacks
  of its goroutines.

## Layout

```
cmd/laplace          main
internal/command     subcommands and flags; the only package that uses the others
internal/toolchain   the Go installation: the only package that runs the go command, to list packages and build tests for wasip1 with the patched compiler and standard library; overlay/ holds everything laplace changes in $GOROOT/src, as files and diffs
internal/simulator   runs them in the simulated world: the wazero host, scheduling strategies, clock, network, disk
e2e                  end-to-end tests and their fixtures
```

The packages under internal do not import each other; command wires them
together.
