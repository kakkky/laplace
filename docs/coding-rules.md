# Coding rules

The rules for writing the code of laplace. How packages are split into parts (Logic / Orchestrator / Adapter) is in section 4 of [architecture.md](architecture.md), and how tests are written is in [testing.md](testing.md). Everything else is here.

## 1. Files and packages

- A file has only one role (Logic / Orchestrator / Adapter). The role is written on the first line of the comment at the top of the file (`// Logic: applies the changes in overlay/ to ...`)
  - In a file with a package doc, a blank line separates the role line from the package doc so that it does not get into godoc
- The file named after the package (`toolchain/toolchain.go`) is the entry of the package. It holds the public Orchestrator (the type, `New` and the methods called from outside) and the helper functions and types only it uses
  - The file is divided by concern with `// --- xxx ---`. Test files follow the same order
- Logic and Adapter live in the files of their roles, even with exported names
- Do not split files just to have more of them. A helper used in one place stays in its file if the role is the same
- Do not make a subdirectory per role. It would be another package, which cannot use unexported names and leads to import cycles
- Export only what is really needed from outside the package. The components below are unexported and used through the Orchestrator

## 2. Order of declarations in a file

Constants → types → new functions → methods → helper functions. In a file divided with `// --- xxx ---`, keep this order within each section.

Exceptions:

- When implementations of one interface sit side by side (`randomSchedStrategy` and `fifoSchedStrategy` in `sched.go`), put "the type → its methods" together for each implementation. Listing the types first puts each type far from its methods
- A type used only by a helper function does not go with the types above. It goes at the end of the file next to that helper, as "the type → its methods → the helper"

## 3. Naming

- Name things after what they actually do or what calls them, not after what they are meant to achieve
  - A method that a timer calls only to record the time is named after the timer (`watchdog.pretimeout`, `watchdog.timeout`)
  - A method that answers a question is named as the question (`shouldStop`)
  - Name by observation, not interpretation, and use matching words for pairs (idle / busy, not likely stuck / still busy)
- A field that holds a time ends in `At`. Several events recorded on several clocks are named `<event><clock>At` (`pretimeoutRealAt`, `timeoutVirtualAt`)
- Keep the naming rules within a type consistent. Check that comments explaining the behavior do not contradict the names
- Do not make a type whose name collides with a package, an import or a common variable name (a `goroot` type colliding with the `goroot` variable, a `wazero` type colliding with the `wazero` import). Renaming the colliding import is fine (`rand.go` imports `math/rand/v2` as `mathrand` because of the type `rand`)

### Naming in simulator

- The methods of the parts that answer the guest are named after the hooks of wazero's `ModuleConfig` (`WithWalltime` → `walltime`, `WithNanotime` → `nanotime`, `WithNanosleep` → `nanosleep`, `WithOsyield` → `osyield`). WASI's `clock_time_get` is split into walltime and nanotime in wazero, so the names of wazero match one to one
- The names of WASI functions (`random_get`, `clock_time_get` and so on) are not used as identifiers, only in comments that say which system call something answers
- The fields of `simulatedWorld` are named after their roles, without prefixes such as `guest` (`rand`, `clock`, `sched`). All the parts of the world answer the guest, so a prefix is redundant
- A part of the world is made with `newXxx(seed, f *fingerprint)`, and adds only its final state with `addToFingerprint()` at the end of the run
- A part draws its own random stream with `newRandStream(seed, streamXxx)`. `streamXxx` is named after the use of the stream
- The functions of the laplace ABI are named `<part>_<question>` (`watchdog_should_stop`)

## 4. Branches

- Branch on enum-like values or strings with switch, not if
- List every possible value as a case, with empty cases for those that do nothing (`case PreemptSync:`). Then a new value needs only one more case
- A lookup table is a switch too, not a map. A flag that takes one of several names uses `enumFlag` in `command`

## 5. Types and data

- A struct that only carries a result (such as `simulator.Progress`) has no methods. The decision is made by the Logic part that makes the value (`watchdog.progress`), and the result goes into fields
- A decision whose result is a kind is returned as a type, not a bool (`Activity` with `ActivityIdle` / `ActivityBusy`). The type lives in the file of the part that makes it (even when exported)
- A part that gathers data has a new too (`newTestFuncResult`)
- A structure (type or struct) known to be needed by later work on the roadmap may be made now, even if it is thin. Do not fold it into functions for YAGNI. A thin wrapper such as a constructor with nothing in it is not a structure, though, and is not made

## 6. Errors

- Kinds of errors are made with `internal/pkg/errs` (`var ErrBuildFailed = errs.New("build failed")`). The variables of the kinds live in the packages that return them
- To give a message, return `ErrXxx.With(msg)`. Callers tell the kind with `errors.Is`
- To only add context, wrap with `fmt.Errorf("go list: %w", err)`

## 7. Comments

- Comments are written in English
- Let names say what code does. Comments say why, where it is not obvious (hidden constraints, workarounds, surprising behavior)
- Code that works around a bug outside laplace (in Go or wazero) says what it works around and where it happens (versions, architectures)
