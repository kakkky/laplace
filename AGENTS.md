# AGENTS.md

laplace is a CLI that runs Go tests in a deterministic simulation. It builds tests for wasip1 and runs them on wazero, deciding randomness, time and the order of goroutines from a seed, so that the same seed replays the same run.

## Read first

- [docs/architecture.md](docs/architecture.md): the overall flow, the packages and components, the patched Go, the simulated world and the laplace ABI
- [docs/coding-rules.md](docs/coding-rules.md): file layout, order of declarations, naming, branches, errors and comments
- [docs/testing.md](docs/testing.md): the test levels, what to test and how to write tests

`docs/images/*.svg` are diagrams for people. Everything in them is written in the text of the docs, so there is no need to read them.

## Commands

```sh
go build ./cmd/laplace   # build
go test ./...            # all tests (integration tests use the real patched Go and wazero, so they take a while)
go vet ./...
gofmt -l .
```

## How to work

- Code comments and the documents in docs/ are written in Japanese while drafting and in review, and translated into English right before committing. Committed English text is left as it is unless it needs to change
- A commit message is one line in English, `<prefix>: <description>` (for example, `feat: stop runs that exceed the real-time limit and print their goroutines`), without a body
- A bug fix starts with a test that fails before the fix (section 8 of [docs/testing.md](docs/testing.md))
- When a diagram in `docs/images/` changes, the text and terms of the docs that embed it change in the same change
- A change to the laplace ABI changes both the host side (`internal/simulator/abi.go`) and the guest side (`internal/toolchain/overlay/stdpkg/runtime/laplace_abi_wasip1.go.txt`)
- When the way parts are split or the rules for writing code change, the corresponding document in docs/ changes in the same change
