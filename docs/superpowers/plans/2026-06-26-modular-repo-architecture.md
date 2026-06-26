# Modular Repo Architecture Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the Rei compiler from one root Go module into a repo-level Go workspace of focused modules: shared, syntax, typesys, ffi, stdlib, sema, codegen, driver, cli, and the existing bootstrap modules.

**Architecture:** The migration is bottom-up. Shared primitives move first, then syntax, type/interop/stdlib cores, semantic analysis, codegen, driver orchestration, and finally the CLI. The root Go module is temporary during migration and is removed after the executable leaves `cmd/rei`.

**Tech Stack:** Go 1.26 workspaces, Go modules, existing Rei compiler packages, existing `go test` suites, existing bootstrap Rei modules.

---

## Design source

Implement the approved spec:

- `docs/superpowers/specs/2026-06-26-modular-repo-architecture-design.md`

## Final module paths

Use these canonical paths after migration:

| Old import | New import |
| --- | --- |
| `rei/internal/token` | `rei.dev/shared/token` |
| `rei/internal/source` | `rei.dev/shared/source` |
| `rei/internal/diag` | `rei.dev/shared/diag` |
| `rei/internal/ast` | `rei.dev/syntax/ast` |
| `rei/internal/lexer` | `rei.dev/syntax/lexer` |
| `rei/internal/parser` | `rei.dev/syntax/parser` |
| `rei/internal/types` | `rei.dev/typesys` |
| `rei/internal/ffi` | `rei.dev/ffi` |
| `rei/internal/stdlib` | `rei.dev/stdlib` |
| `rei/internal/sema` | `rei.dev/sema` |
| `rei/internal/codegen` | `rei.dev/codegen` |
| `rei/internal/driver` | `rei.dev/driver` |

The package clause names stay unchanged. For example, files moved to `typesys/` continue to say `package types`, so existing selector usage such as `types.Int` remains valid.

## File structure after migration

```text
shared/
  go.mod
  token/
  source/
  diag/
syntax/
  go.mod
  ast/
  lexer/
  parser/
typesys/
  go.mod
  *.go
ffi/
  go.mod
  *.go
stdlib/
  go.mod
  *.go
sema/
  go.mod
  *.go
codegen/
  go.mod
  *.go
driver/
  go.mod
  *.go
cli/
  go.mod
  cmd/rei/
bootstrap/ast/
  go.mod
bootstrap/parser/
  go.mod
go.work
```

The root `go.mod` and `go.sum` are removed in the final task because the root should no longer own compiler packages.

The root `go.work` owns local module resolution. Because compiler modules require each other at `v0.0.0`, keep version-specific workspace `replace` directives in `go.work` for each local `rei.dev/*` module. Do not add module-local `replace` directives.

Do not use module-local `go mod tidy` as a migration verification step while these modules are unpublished and resolved by the workspace. `go mod tidy` resolves a single module graph and will try to fetch local `rei.dev/* v0.0.0` modules remotely unless module-local replaces are added. Use root `go work sync` plus module-local tests instead.

## Verification commands

Use these commands throughout the plan. Run commands from the repo root unless the step says to change directory.

```bash
go env GOWORK
```

Expected output:

```text
/Users/akatsuki/workspace/rei/go.work
```

For module-local testing, run:

```bash
go test ./...
```

Expected output: all packages in the current module pass.

For final workspace verification, run these module-local commands:

```bash
cd shared && go test ./...
cd ../syntax && go test ./...
cd ../typesys && go test ./...
cd ../ffi && go test ./...
cd ../stdlib && go test ./...
cd ../sema && go test ./...
cd ../codegen && go test ./...
cd ../driver && go test ./...
cd ../cli && go test ./...
cd ../bootstrap/ast && go test ./...
cd ../parser && go test ./...
```

Expected output: compiler module commands exit 0. The bootstrap modules may report `no packages to test` and exit non-zero when they only contain Rei sources and generated artifacts are absent; that is acceptable if the subsequent Rei bootstrap check/build commands pass.

For final Rei bootstrap validation, run from the `cli` module so the command is independent of whether `go run ./cli/cmd/rei` is accepted from a workspace root with no root `go.mod`:

```bash
cd cli && go run ./cmd/rei check ../bootstrap/parser
go run ./cmd/rei build ../bootstrap/parser
```

Expected output: both commands exit 0. The build command writes generated Go to stdout.

For stale import verification, run from the repo root:

```bash
rg 'rei/internal|rei/cmd|module rei$' -g '*.go' -g 'go.mod' -g 'go.work'
```

Expected output: no matches.

## Task 1: Capture baseline

**Files:**
- Read: `go.mod`
- Read: `go.work`
- Read: `cmd/rei/main.go`
- Read: `internal/**`
- Read: `bootstrap/ast/go.mod`
- Read: `bootstrap/parser/go.mod`

- [ ] **Step 1: Confirm clean worktree**

Run:

```bash
git status --short
```

Expected: no output.

- [ ] **Step 2: Confirm current workspace**

Run:

```bash
go env GOWORK
```

Expected:

```text
/Users/akatsuki/workspace/rei/go.work
```

- [ ] **Step 3: Run baseline Go tests**

Run:

```bash
go test ./...
```

Expected: root-module tests pass before migration.

- [ ] **Step 4: Run baseline bootstrap parser validation**

Run:

```bash
go run ./cmd/rei check bootstrap/parser
go run ./cmd/rei build bootstrap/parser
```

Expected: both commands exit 0.

## Task 2: Add workspace module skeletons

**Files:**
- Create: `shared/go.mod`
- Create: `syntax/go.mod`
- Create: `typesys/go.mod`
- Create: `ffi/go.mod`
- Create: `stdlib/go.mod`
- Create: `sema/go.mod`
- Create: `codegen/go.mod`
- Create: `driver/go.mod`
- Create: `cli/go.mod`
- Modify: `go.work`

- [ ] **Step 1: Create module directories**

Run:

```bash
mkdir -p shared syntax typesys ffi stdlib sema codegen driver cli
```

Expected: command exits 0.

- [ ] **Step 2: Create `shared/go.mod`**

Content:

```go
module rei.dev/shared

go 1.26
```

- [ ] **Step 3: Create `syntax/go.mod`**

Content:

```go
module rei.dev/syntax

go 1.26

require rei.dev/shared v0.0.0
```

- [ ] **Step 4: Create `typesys/go.mod`**

Content:

```go
module rei.dev/typesys

go 1.26
```

- [ ] **Step 5: Create `ffi/go.mod`**

Content:

```go
module rei.dev/ffi

go 1.26

require (
	rei.dev/typesys v0.0.0
	golang.org/x/tools v0.46.0
)
```

- [ ] **Step 6: Create `stdlib/go.mod`**

Content:

```go
module rei.dev/stdlib

go 1.26

require (
	rei.dev/syntax v0.0.0
)
```

- [ ] **Step 7: Create `sema/go.mod`**

Content:

```go
module rei.dev/sema

go 1.26

require (
	rei.dev/ffi v0.0.0
	rei.dev/shared v0.0.0
	rei.dev/stdlib v0.0.0
	rei.dev/syntax v0.0.0
	rei.dev/typesys v0.0.0
)
```

- [ ] **Step 8: Create `codegen/go.mod`**

Content:

```go
module rei.dev/codegen

go 1.26

require (
	rei.dev/ffi v0.0.0
	rei.dev/sema v0.0.0
	rei.dev/shared v0.0.0
	rei.dev/syntax v0.0.0
	rei.dev/typesys v0.0.0
)
```

- [ ] **Step 9: Create `driver/go.mod`**

Content:

```go
module rei.dev/driver

go 1.26

require (
	golang.org/x/mod v0.37.0
	rei.dev/codegen v0.0.0
	rei.dev/sema v0.0.0
	rei.dev/shared v0.0.0
	rei.dev/stdlib v0.0.0
	rei.dev/syntax v0.0.0
)
```

- [ ] **Step 10: Create `cli/go.mod`**

Content:

```go
module rei.dev/cli

go 1.26

require (
	github.com/rogpeppe/go-internal v1.15.0
	github.com/urfave/cli/v3 v3.10.0
	rei.dev/driver v0.0.0
	rei.dev/shared v0.0.0
	rei.dev/syntax v0.0.0
)
```

- [ ] **Step 11: Update `go.work` with temporary root module still included**

Content:

```go
go 1.26

use (
	.
	./shared
	./syntax
	./typesys
	./ffi
	./stdlib
	./sema
	./codegen
	./driver
	./cli
	./bootstrap/ast
	./bootstrap/parser
)

replace (
	rei.dev/codegen v0.0.0 => ./codegen
	rei.dev/driver v0.0.0 => ./driver
	rei.dev/ffi v0.0.0 => ./ffi
	rei.dev/sema v0.0.0 => ./sema
	rei.dev/shared v0.0.0 => ./shared
	rei.dev/stdlib v0.0.0 => ./stdlib
	rei.dev/syntax v0.0.0 => ./syntax
	rei.dev/typesys v0.0.0 => ./typesys
)
```

- [ ] **Step 12: Sync workspace metadata**

Run:

```bash
go work sync
```

Expected: command exits 0.

- [ ] **Step 13: Verify existing root module still passes**

Run:

```bash
go test ./...
```

Expected: root-module tests still pass because no packages have moved yet.

- [ ] **Step 14: Commit module skeletons**

Run:

```bash
git add go.work shared/go.mod syntax/go.mod typesys/go.mod ffi/go.mod stdlib/go.mod sema/go.mod codegen/go.mod driver/go.mod cli/go.mod go.work.sum
git commit -m "chore: add compiler workspace module skeletons"
```

Expected: commit succeeds.

## Task 3: Move shared primitives

**Files:**
- Move: `internal/token/` -> `shared/token/`
- Move: `internal/source/` -> `shared/source/`
- Move: `internal/diag/` -> `shared/diag/`
- Modify imports in: `cmd/rei/*.go`, `internal/**/*.go`, `shared/**/*.go`
- Modify: `go.mod` during temporary root-module phase

- [ ] **Step 1: Move shared package directories**

Run:

```bash
mv internal/token shared/token
mv internal/source shared/source
mv internal/diag shared/diag
```

Expected: command exits 0.

- [ ] **Step 2: Rewrite shared imports**

Apply these replacements in all Go files:

```text
"rei/internal/token"  -> "rei.dev/shared/token"
"rei/internal/source" -> "rei.dev/shared/source"
"rei/internal/diag"   -> "rei.dev/shared/diag"
```

- [ ] **Step 3: Add temporary root-module require**

Add this line inside the root `go.mod` direct `require` block:

```go
	rei.dev/shared v0.0.0
```

- [ ] **Step 4: Format moved and edited Go files**

Run:

```bash
gofmt -w shared cmd internal
```

Expected: command exits 0.

- [ ] **Step 5: Test shared module**

Run:

```bash
cd shared && go test ./...
```

Expected: `token`, `source`, and `diag` tests pass.

- [ ] **Step 6: Test temporary root module**

Run from repo root:

```bash
go test ./...
```

Expected: root-module tests pass with shared packages imported through the workspace.

- [ ] **Step 7: Commit shared migration**

Run:

```bash
git add go.mod go.work.sum shared internal cmd
git commit -m "refactor: move shared compiler primitives"
```

Expected: commit succeeds.

## Task 4: Move syntax layer

**Files:**
- Move: `internal/ast/` -> `syntax/ast/`
- Move: `internal/lexer/` -> `syntax/lexer/`
- Move: `internal/parser/` -> `syntax/parser/`
- Modify imports in: `cmd/rei/*.go`, `internal/**/*.go`, `syntax/**/*.go`
- Modify: `go.mod` during temporary root-module phase

- [ ] **Step 1: Move syntax package directories**

Run:

```bash
mv internal/ast syntax/ast
mv internal/lexer syntax/lexer
mv internal/parser syntax/parser
```

Expected: command exits 0.

- [ ] **Step 2: Rewrite syntax imports**

Apply these replacements in all Go files:

```text
"rei/internal/ast"    -> "rei.dev/syntax/ast"
"rei/internal/lexer"  -> "rei.dev/syntax/lexer"
"rei/internal/parser" -> "rei.dev/syntax/parser"
```

- [ ] **Step 3: Add temporary root-module require**

Add this line inside the root `go.mod` direct `require` block:

```go
	rei.dev/syntax v0.0.0
```

- [ ] **Step 4: Format moved and edited Go files**

Run:

```bash
gofmt -w syntax cmd internal
```

Expected: command exits 0.

- [ ] **Step 5: Test syntax module**

Run:

```bash
cd syntax && go test ./...
```

Expected: AST, lexer, parser, parser golden, parser fuzz-seed, and parser formatting tests pass.

- [ ] **Step 6: Test temporary root module**

Run from repo root:

```bash
go test ./...
```

Expected: root-module tests pass with syntax packages imported through the workspace.

- [ ] **Step 7: Commit syntax migration**

Run:

```bash
git add go.mod go.work.sum syntax internal cmd
git commit -m "refactor: move syntax compiler layer"
```

Expected: commit succeeds.

## Task 5: Move typesys, ffi, and stdlib cores

**Files:**
- Move: `internal/types/*.go` -> `typesys/`
- Move: `internal/ffi/*.go` -> `ffi/`
- Move: `internal/stdlib/*` -> `stdlib/`
- Modify imports in: `cmd/rei/*.go`, `internal/**/*.go`, `typesys/**/*.go`, `ffi/**/*.go`, `stdlib/**/*.go`
- Modify: `go.mod` during temporary root-module phase
- Modify generated by workspace sync: `go.work.sum`

- [ ] **Step 1: Move type-system files**

Run:

```bash
mv internal/types/*.go typesys/
rmdir internal/types
```

Expected: command exits 0.

- [ ] **Step 2: Move ffi files**

Run:

```bash
mv internal/ffi/*.go ffi/
rmdir internal/ffi
```

Expected: command exits 0.

- [ ] **Step 3: Move stdlib files**

Run:

```bash
mv internal/stdlib/* stdlib/
rmdir internal/stdlib
```

Expected: command exits 0. This moves `stdlib.go` and the embedded `*.rei` sources together so `//go:embed *.rei` keeps working.

- [ ] **Step 4: Rewrite core imports**

Apply these replacements in all Go files:

```text
"rei/internal/types"  -> "rei.dev/typesys"
"rei/internal/ffi"    -> "rei.dev/ffi"
"rei/internal/stdlib" -> "rei.dev/stdlib"
```

- [ ] **Step 5: Add temporary root-module requires**

Add these lines inside the root `go.mod` direct `require` block:

```go
	rei.dev/ffi v0.0.0
	rei.dev/stdlib v0.0.0
	rei.dev/typesys v0.0.0
```

- [ ] **Step 6: Format moved and edited Go files**

Run:

```bash
gofmt -w typesys ffi stdlib cmd internal
```

Expected: command exits 0.

- [ ] **Step 7: Sync workspace metadata**

Run:

```bash
go work sync
```

Expected: command exits 0 and creates or updates `go.work.sum` if the workspace needs additional sums.

- [ ] **Step 8: Test moved core modules**

Run:

```bash
cd typesys && go test ./...
cd ../ffi && go test ./...
cd ../stdlib && go test ./...
```

Expected: type-system tests pass; ffi and stdlib packages compile.

- [ ] **Step 9: Test temporary root module**

Run from repo root:

```bash
go test ./...
```

Expected: root-module tests pass with core packages imported through the workspace.

- [ ] **Step 10: Commit core migration**

Run:

```bash
git add go.mod go.work.sum typesys ffi stdlib internal cmd
git commit -m "refactor: move compiler core modules"
```

Expected: commit succeeds.

## Task 6: Move sema and codegen

**Files:**
- Move: `internal/sema/*.go` -> `sema/`
- Move: `internal/sema/testdata/` -> `sema/testdata/`
- Move: `internal/codegen/*.go` -> `codegen/`
- Move: `internal/codegen/testdata/` -> `codegen/testdata/`
- Modify imports in: `cmd/rei/*.go`, `internal/**/*.go`, `sema/**/*.go`, `codegen/**/*.go`
- Modify: `go.mod` during temporary root-module phase
- Modify generated by workspace sync: `go.work.sum`

- [ ] **Step 1: Move sema files**

Run:

```bash
mv internal/sema/*.go sema/
mv internal/sema/testdata sema/testdata
rmdir internal/sema
```

Expected: command exits 0.

- [ ] **Step 2: Move codegen files and testdata**

Run:

```bash
mv internal/codegen/*.go codegen/
mv internal/codegen/testdata codegen/testdata
rmdir internal/codegen
```

Expected: command exits 0.

- [ ] **Step 3: Rewrite sema and codegen imports**

Apply these replacements in all Go files:

```text
"rei/internal/sema"    -> "rei.dev/sema"
"rei/internal/codegen" -> "rei.dev/codegen"
```

- [ ] **Step 4: Add temporary root-module requires**

Add these lines inside the root `go.mod` direct `require` block:

```go
	rei.dev/codegen v0.0.0
	rei.dev/sema v0.0.0
```

- [ ] **Step 5: Format moved and edited Go files**

Run:

```bash
gofmt -w sema codegen cmd internal
```

Expected: command exits 0.

- [ ] **Step 6: Sync workspace metadata**

Run:

```bash
go work sync
```

Expected: command exits 0.

- [ ] **Step 7: Test moved sema and codegen modules**

Run:

```bash
cd sema && go test ./...
cd ../codegen && go test ./...
```

Expected: semantic-analysis and codegen tests pass.

- [ ] **Step 8: Test temporary root module**

Run from repo root:

```bash
go test ./...
```

Expected: root-module tests pass with sema and codegen imported through the workspace.

- [ ] **Step 9: Commit sema/codegen migration**

Run:

```bash
git add go.mod go.work.sum sema codegen internal cmd
git commit -m "refactor: move semantic analysis and codegen modules"
```

Expected: commit succeeds.

## Task 7: Move driver

**Files:**
- Move: `internal/driver/*.go` -> `driver/`
- Modify imports in: `cmd/rei/*.go`, `driver/**/*.go`
- Modify: `go.mod` during temporary root-module phase
- Modify generated by workspace sync: `go.work.sum`

- [ ] **Step 1: Move driver files**

Run:

```bash
mv internal/driver/*.go driver/
rmdir internal/driver
```

Expected: command exits 0.

- [ ] **Step 2: Rewrite driver imports**

Apply this replacement in all Go files:

```text
"rei/internal/driver" -> "rei.dev/driver"
```

- [ ] **Step 3: Add temporary root-module require**

Add this line inside the root `go.mod` direct `require` block:

```go
	rei.dev/driver v0.0.0
```

- [ ] **Step 4: Format moved and edited Go files**

Run:

```bash
gofmt -w driver cmd
```

Expected: command exits 0.

- [ ] **Step 5: Sync workspace metadata**

Run:

```bash
go work sync
```

Expected: command exits 0.

- [ ] **Step 6: Test driver module**

Run:

```bash
cd driver && go test ./...
```

Expected: project/workspace/bootstrap/showcase driver tests pass.

- [ ] **Step 7: Test temporary root CLI package**

Run from repo root:

```bash
go test ./...
```

Expected: root-module CLI tests pass with driver imported through the workspace.

- [ ] **Step 8: Commit driver migration**

Run:

```bash
git add go.mod go.work.sum driver cmd
git commit -m "refactor: move driver module"
```

Expected: commit succeeds.

## Task 8: Move CLI and remove root Go module ownership

**Files:**
- Move: `cmd/rei/` -> `cli/cmd/rei/`
- Modify: `cli/cmd/rei/main.go`
- Delete: `go.mod`
- Delete: `go.sum`
- Modify: `go.work`
- Modify generated by workspace sync: `go.work.sum`

- [ ] **Step 1: Move CLI executable package**

Run:

```bash
mkdir -p cli/cmd
mv cmd/rei cli/cmd/rei
rmdir cmd
```

Expected: command exits 0.

- [ ] **Step 2: Rewrite CLI imports in `cli/cmd/rei/main.go`**

Apply these replacements:

```text
"rei/internal/ast"    -> "rei.dev/syntax/ast"
"rei/internal/diag"   -> "rei.dev/shared/diag"
"rei/internal/driver" -> "rei.dev/driver"
"rei/internal/lexer"  -> "rei.dev/syntax/lexer"
"rei/internal/parser" -> "rei.dev/syntax/parser"
"rei/internal/source" -> "rei.dev/shared/source"
"rei/internal/token"  -> "rei.dev/shared/token"
```

- [ ] **Step 3: Delete empty root compiler module metadata**

Delete:

```text
go.mod
go.sum
```

- [ ] **Step 4: Update final `go.work`**

Content:

```go
go 1.26

use (
	./shared
	./syntax
	./typesys
	./ffi
	./stdlib
	./sema
	./codegen
	./driver
	./cli
	./bootstrap/ast
	./bootstrap/parser
)

replace (
	rei.dev/codegen v0.0.0 => ./codegen
	rei.dev/driver v0.0.0 => ./driver
	rei.dev/ffi v0.0.0 => ./ffi
	rei.dev/sema v0.0.0 => ./sema
	rei.dev/shared v0.0.0 => ./shared
	rei.dev/stdlib v0.0.0 => ./stdlib
	rei.dev/syntax v0.0.0 => ./syntax
	rei.dev/typesys v0.0.0 => ./typesys
)
```

- [ ] **Step 5: Format CLI**

Run:

```bash
gofmt -w cli
```

Expected: command exits 0.

- [ ] **Step 6: Sync workspace**

Run:

```bash
go work sync
```

Expected: command exits 0 and creates or updates `go.work.sum` if needed.

- [ ] **Step 7: Test CLI module**

Run:

```bash
cd cli && go test ./...
```

Expected: CLI testscript tests pass from the new `cli/cmd/rei` package.

- [ ] **Step 8: Verify root no longer owns Go packages**

Run from repo root:

```bash
rg 'module rei$' -g 'go.mod'
```

Expected: no output.

- [ ] **Step 9: Commit CLI/root migration**

Run:

```bash
git add go.work go.work.sum cli
git add -u
git commit -m "refactor: move cli module and remove root go module"
```

Expected: commit succeeds.

## Task 9: Final workspace verification and cleanup

**Files:**
- Read: `go.work`
- Read: every `go.mod`
- Read: every Go source file

- [ ] **Step 1: Confirm repo-level workspace**

Run:

```bash
go env GOWORK
```

Expected:

```text
/Users/akatsuki/workspace/rei/go.work
```

- [ ] **Step 2: Verify workspace module list**

Run:

```bash
go work edit -json
```

Expected: `Use` entries include `./shared`, `./syntax`, `./typesys`, `./ffi`, `./stdlib`, `./sema`, `./codegen`, `./driver`, `./cli`, `./bootstrap/ast`, and `./bootstrap/parser`; no entry is `"."`. `Replace` entries include version-specific replacements for `rei.dev/codegen`, `rei.dev/driver`, `rei.dev/ffi`, `rei.dev/sema`, `rei.dev/shared`, `rei.dev/stdlib`, `rei.dev/syntax`, and `rei.dev/typesys` at `v0.0.0`.

- [ ] **Step 3: Run module-local tests**

Run:

```bash
cd shared && go test ./...
cd ../syntax && go test ./...
cd ../typesys && go test ./...
cd ../ffi && go test ./...
cd ../stdlib && go test ./...
cd ../sema && go test ./...
cd ../codegen && go test ./...
cd ../driver && go test ./...
cd ../cli && go test ./...
cd ../bootstrap/ast && go test ./...
cd ../parser && go test ./...
```

Expected: every compiler module command exits 0. The bootstrap module commands may report `no packages to test` and exit non-zero when generated Go is absent; treat that as acceptable if the subsequent bootstrap parser check/build commands pass.

- [ ] **Step 4: Run final bootstrap parser validation**

Run from the `cli` module:

```bash
cd cli && go run ./cmd/rei check ../bootstrap/parser
go run ./cmd/rei build ../bootstrap/parser
```

Expected: both commands exit 0.

- [ ] **Step 5: Search for stale imports and root module leftovers**

Run:

```bash
rg 'rei/internal|rei/cmd|module rei$' -g '*.go' -g 'go.mod' -g 'go.work'
```

Expected: no output.

- [ ] **Step 6: Search for empty old package directories**

Run:

```bash
find internal cmd -type d
```

Expected: command exits non-zero because both `internal/` and `cmd/` no longer exist, or prints no package directories if one empty parent remains temporarily before deletion.

- [ ] **Step 7: Inspect final worktree**

Run:

```bash
git status --short
```

Expected: no uncommitted changes after the final migration commit.

## Notes for execution

- Use `apply_patch` for hand edits to `go.mod`, `go.work`, and imports when edits are small.
- Bulk import rewrites may use mechanical editor tooling, then must be followed by `gofmt`.
- Do not add compatibility packages under the old `internal/` paths.
- Stop if a cycle appears; a cycle means one module boundary has been violated and should be fixed before continuing.
