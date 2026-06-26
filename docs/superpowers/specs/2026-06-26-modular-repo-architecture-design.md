# Modular Repo Architecture Design

Date: 2026-06-26
Status: Approved design, pending implementation plan

## Context

Rei currently has a repo-level Go workspace for the bootstrap Rei modules, but the Go compiler implementation is still mostly organized as one root Go module with packages under `cmd/` and `internal/`. That does not match the intended long-term architecture.

The target is a full modular repo:

- repo-level `go.work` is the authority for local development;
- CLI, shared primitives, compiler cores, driver orchestration, and bootstrap projects are separate Go modules;
- modules communicate through imports, not duplicated source or compatibility shims;
- the bootstrap Rei projects remain intentionally separate because they are experiments written in Rei itself;
- module paths keep the `rei.dev` prefix for now.

This change is architectural, not just a mechanical mapping from current folders to new modules. Boundaries should follow responsibility and dependency direction.

## Goals

1. Make package boundaries explicit through Go module boundaries.
2. Avoid split-brain compiler code: each compiler component has one canonical location and import path.
3. Keep the repo buildable from the root workspace with `go test ./...`-style verification where practical.
4. Preserve the current Rei bootstrap AST and parser modules as separate Rei-facing projects.
5. Keep the first migration conservative: move code into better module boundaries without redesigning compiler internals that do not need to change yet.

## Non-goals

- Do not rewrite the compiler pipeline.
- Do not introduce a new package manager or non-Go workspace mechanism.
- Do not rename the public module prefix away from `rei.dev`.
- Do not merge bootstrap Rei experiments into the Go compiler modules.
- Do not create temporary duplicate package trees to preserve old imports.

## Recommended module layout

The repo should contain these Go modules:

```text
shared/             module rei.dev/shared
syntax/             module rei.dev/syntax
typesys/            module rei.dev/typesys
ffi/                module rei.dev/ffi
stdlib/             module rei.dev/stdlib
sema/               module rei.dev/sema
codegen/            module rei.dev/codegen
driver/             module rei.dev/driver
cli/                module rei.dev/cli

bootstrap/ast       module rei.bootstrap/astlib
bootstrap/parser    module rei.bootstrap/parserlib
```

The root `go.work` should include all of these modules. The existing root `go.mod` should not remain the owner of compiler packages after migration. It may be removed if unused, or kept as a tiny root-only tooling/docs module if Go tooling requires it, but compiler imports should resolve to the new modules.

## Module responsibilities

### `rei.dev/shared`

Shared low-level primitives that other modules may import without pulling in compiler behavior:

- `token`
- `source`
- `diag`

This module must stay small. It should not import syntax, semantic analysis, codegen, or driver packages.

### `rei.dev/syntax`

Surface syntax and parsing:

- `ast`
- `lexer`
- `parser`
- syntax-specific formatting or AST helpers when needed

This is one module because AST, lexer, and parser evolve together and are used as a coherent surface-language layer. It depends on `rei.dev/shared`.

### `rei.dev/typesys`

Type representation and type-level utilities:

- type constructors and formatting;
- substitutions/unification helpers where they belong today or are introduced later;
- no AST ownership.

This module should be independent from syntax where possible. If a future feature needs source locations in type errors, it may depend on `shared`, but it should not depend on parser, sema, driver, or codegen.

### `rei.dev/ffi`

Go interop and package inspection:

- Go package/type loading;
- conversion of Go-visible type data into Rei type representations.

It depends on `rei.dev/typesys`. It should not depend on sema, driver, codegen, or CLI.

### `rei.dev/stdlib`

Embedded Rei standard library sources and prelude declarations:

- embedded stdlib source text;
- prelude declaration parsing;
- data needed by semantic analysis and driver orchestration.

It may depend on `rei.dev/syntax` to parse embedded Rei declarations. It should not depend on sema, driver, or codegen.

### `rei.dev/sema`

Semantic analysis:

- checking;
- module interface data;
- `.d.rei` handling;
- type environment construction;
- import/type resolution;
- diagnostics emitted during semantic analysis.

It depends on `syntax`, `shared`, `typesys`, `ffi`, and `stdlib`.

### `rei.dev/codegen`

Go code generation and lowering:

- Go emitter;
- runtime import decisions;
- pattern-match lowering;
- use of semantic metadata needed for generated code.

It depends on `syntax`, `shared`, `typesys`, `ffi` if still directly needed, and `sema` for the existing semantic info structures. A later cleanup may extract a smaller codegen-facing interface, but that is not required for this migration.

### `rei.dev/driver`

Project, package, and workspace orchestration:

- check/build command implementation;
- workspace package discovery;
- dependency graph and source dependency compilation;
- coordination between parser, sema, stdlib, and codegen.

It is allowed to depend on compiler core modules. Nothing below it should depend on it.

### `rei.dev/cli`

Command-line UX only:

- argument parsing;
- command routing;
- process exit behavior;
- user-facing command output.

It depends on `rei.dev/driver`. The executable should live under this module, for example `cli/cmd/rei`.

### Bootstrap modules

The existing bootstrap modules remain separate:

- `bootstrap/ast` as `rei.bootstrap/astlib`
- `bootstrap/parser` as `rei.bootstrap/parserlib`

They are deliberately split-brain relative to the Go compiler because they validate and exercise Rei as an implementation language. They should continue to import compiler-generated Go output through the normal Rei build flow, not by sharing Go compiler internals.

## Dependency direction

The intended import direction is:

```text
cli
└── driver
    ├── codegen
    │   ├── sema
    │   ├── syntax
    │   ├── typesys
    │   └── shared
    ├── sema
    │   ├── ffi
    │   │   └── typesys
    │   ├── stdlib
    │   │   └── syntax
    │   ├── syntax
    │   ├── typesys
    │   └── shared
    ├── syntax
    ├── stdlib
    └── shared
```

Forbidden dependency directions:

- `shared` importing anything above it;
- `syntax` importing sema, codegen, driver, or CLI;
- `typesys` importing syntax, sema, codegen, driver, or CLI;
- `stdlib` importing sema, codegen, driver, or CLI;
- compiler core modules importing `cli`;
- bootstrap modules importing Go compiler internals directly.

## Workspace and module rules

The root `go.work` should be the local development entry point. It should include:

- every compiler Go module;
- every bootstrap Go module;
- no duplicate module paths.

Each module should declare normal `require` edges for other local modules using `v0.0.0`. The workspace resolves those modules locally. Avoid module-local `replace` directives unless there is a specific tooling constraint that cannot be solved by `go.work`.

The migration must account for Go `internal/` visibility. Packages that need cross-module imports cannot stay under root `internal/`; they must move into module-owned package paths. This is one reason the migration should be a real reorganization rather than a direct root-module split.

## Migration strategy

Implementation should proceed bottom-up:

1. Create module directories and `go.mod` files.
2. Move leaf/shared packages first: token, source, diag.
3. Move syntax packages and update imports to `rei.dev/shared/...`.
4. Move types, ffi, and stdlib.
5. Move sema and codegen.
6. Move driver.
7. Move CLI entrypoint to the CLI module.
8. Update `go.work`.
9. Run workspace-wide tests and bootstrap parser build/check validation.

Move files rather than copying them. If an old import path remains after a step, treat it as a migration bug unless there is an explicit compatibility reason.

## Testing and verification

At minimum, the implementation must verify:

- `go env GOWORK` points to the repo-level `go.work`;
- Go tests pass across the workspace modules;
- the Rei CLI can still check and build the bootstrap parser project;
- parser conformance and existing compiler tests still pass;
- `rg "rei.dev/internal|rei.dev/cmd"` finds no stale compiler imports after migration.

If `go test ./...` from the root is not directly meaningful after removing the root compiler module, the verification command should be replaced by workspace-module-aware commands, for example listing modules from `go.work` and testing each module from its own directory.

## Risks and mitigations

- **Risk: cyclic module dependencies.** Mitigate by moving bottom-up and enforcing the dependency direction above.
- **Risk: stale old imports.** Mitigate with repository-wide import searches after each major migration step.
- **Risk: `internal/` visibility breakage.** Mitigate by moving cross-module packages out of root `internal/` entirely.
- **Risk: root module ambiguity.** Mitigate by making `go.work` authoritative and avoiding compiler packages under the root module after migration.
- **Risk: bootstrap validation regresses.** Mitigate by keeping bootstrap modules in the workspace and running the existing bootstrap parser check/build commands.

## Open implementation choices

These are implementation details, not design blockers:

- Whether the root `go.mod` is removed or retained as a root tooling module depends on what remains at repo root after package movement.
- Whether `syntax` exposes packages as `rei.dev/syntax/ast`, `rei.dev/syntax/parser`, etc., or keeps some smaller helper packages internal to the module can be decided during migration based on actual imports.
- Whether `codegen` continues to depend directly on `sema` or receives a smaller interface can be deferred. The first migration should preserve behavior and avoid a semantic redesign.
