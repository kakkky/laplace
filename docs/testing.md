# Testing strategy

How laplace itself is tested. The layers are named Unit / Integration / E2E, as is common in Go projects, with the corresponding test levels of ISTQB (Foundation Level v4.0) alongside.

## 1. Goals

- A change that breaks something is caught early and precisely: the name of a failing test tells which responsibility broke.
- The core property of laplace, that the same seed gives the same run, is checked by tests at all times (section 4 says which layer checks what).

The scope is all of laplace's code (the CLI, the build and the simulated world). Finding bugs in users' code with laplace, and acceptance testing, are out of scope.

## 2. Responsibilities and boundaries

laplace works in the order "read the arguments → build → run in the simulated world → summarize the results". Each step belongs to one package, and the boundaries with the dependencies (files and environment variables of the OS, the Go toolchain, wazero and the guest wasm) are kept at the edges. None of the dependencies is across a network: they are outside laplace's code, and using the real ones is slow or depends on the environment.

![Responsibilities and boundaries](images/responsibilities.svg)

The parts of each package are of three kinds, Logic / Orchestrator / Adapter (their definitions, the shape of a component and the parts of each package are in section 4 of [architecture.md](architecture.md)). Tests follow these kinds: unit tests cover the branches of Logic, and a few integration tests through the real dependencies check Orchestrator and Adapter. Decisions are split out into Logic so that they can be tested this way.

## 3. Test levels and the pyramid

![Test pyramid](images/test-pyramid.svg)

### Unit tests (ISTQB: component testing)

- Target: Logic (the entry points of units of responsibility)
- Dependencies: none. No go command, wazero, environment variables or current time (temporary directories are fine)
- Speed: milliseconds
- Amount: the most. Branches, boundary values and error cases are covered here

### Integration tests (ISTQB: component integration testing)

- Target: the exported entry points of packages (Orchestrator), and Adapter
- Dependencies: the real ones, never replaced with fakes
- What they check: that things connect correctly across the boundaries, with one representative case each. Covering branches is left to the layer below
- Speed: seconds. Builds are shared and tests run in parallel to keep the total short

### E2E tests (ISTQB: system testing)

- Target: the CLI run on packages with real tests (fixtures)
- What they check: the behavior users see. A bug is found with a seed, the same seed replays the same failure, and a correct implementation passes
- Cases planned as fixtures are added as integration test cases until the E2E tests exist

### Non-functional

- Determinism: run the same seed twice and compare the results. Integration tests always check this
- Performance: a change made for speed reports measurements before and after in its PR. There is no continuous performance testing

## 4. Division of the layers

The same thing is not checked in more than one layer. What a lower layer checks, an upper layer checks only for being connected.

- The bottom layer (Unit) covers whether decisions are right
- The middle layer (Integration) checks with representative cases whether things still hold with the real dependencies
- The top layer (E2E) checks whether users can do what they want to do

For the determinism of seeds, for example, the bottom layer checks that the randomness, the clock and the scheduler give the same sequence for the same seed, the middle layer that a real wasm runs the same, and the top layer that a failure can be replayed.

## 5. Test techniques

Test cases are derived from techniques, not from what comes to mind.

- Equivalence partitioning: divide inputs or states into groups and take one from each
- Boundary value analysis: both sides of the border between valid and invalid (counts, versions, upper limits of ranges)
- Decision tables: results that depend on combinations of conditions
- State transition testing: behavior that depends on state, like caches and clocks
- Metamorphic testing: when the right answer cannot be stated, check relations (the same seed gives the same result, another seed changes it)

## 6. What to test (entry points)

- Only **entry points of responsibilities** are tested. An entry point of a responsibility is either
  - an exported entry point of a package (called from other packages), or
  - an entry point of a unit of responsibility within a package. A unit of responsibility may be a file or a type, and files need not be split for it
- Helpers used only within a unit of responsibility are not tested directly, but through its entry points
- Dependencies are not replaced with fakes. Orchestrator and Adapter go through the real ones in integration tests
- An Adapter that runs alone with only the real dependency has a small integration test at its entry point (for example, the Adapter that runs the go command). An Adapter that reaches its dependency only together with its Orchestrator is checked by the integration tests from the entry point of the Orchestrator (for example, the ABI registered with wazero)

These rules keep tests tied to the behavior of responsibilities, not to the details of the implementation.

## 7. Writing tests

- Use testify: `require` for preconditions and `assert` for checks
- Write table-driven tests. Name subtests as "condition: expectation"
- Write each case of a table with one field per line, not all on one line
- One test function per entry point. Only aspects that do not fit the table go into separate test functions suffixed with `_Aspect`
- Name a test function `Test<Function>` for a function and `Test<Type>_<Method>` for a method (for example, `TestNewSched` and `TestSched_NextGoroutine`), followed by `_<Aspect>` for an aspect (for example, `TestSched_NextGoroutine_Seed` and `TestNewSimulatedWorld_Streams`). Do not line up `t.Run` calls directly in a test function: an aspect that does not fit the table goes into its own `_Aspect` function
- A test with only one case is written as it is, without a table
- A top-level helper function in a test file takes `t *testing.T` as its first parameter and calls `t.Helper()` first, even if it cannot fail. It fails with `require`, not panic
- Test files follow the main files, ordered by the `// ---` sections of the main file
- Do not depend on randomness or the current time in tests. A test that uses seeds fixes them or prints them on failure
- Tests do not touch the user's environment (such as the user cache directory)
- Tests that change process-wide state (such as environment variables) are separated, and the rest run in parallel

## 8. Regression tests (confirmation testing)

- Fixing a bug starts with a test that fails before the fix, which is confirmed to fail before fixing
- The test stays as a regression test, with a comment on the case saying what it guards against
- A patch that works around a bug in Go or wazero has a test that checks the workaround works. When the bug is fixed upstream, the test goes with the patch
