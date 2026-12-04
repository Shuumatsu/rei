# rei — compiler architecture

> **Status: non-normative.** This document describes how the rei compiler is organized and verified. [`docs/spec/`](../spec/README.md) defines the language normatively and governs wherever the two differ.

The compiler executes as a linear phase pipeline: source text parses into the positioned surface IR, bidirectional checking and elaboration construct the solved core IR, translation folds core into Go 1.27 source, and `go build` compiles the resulting binary.

```
              parse            check + elaborate         translate
  source ───────────────▶ surface IR ───────────────▶ core IR ───────────▶ Go 1.27 source ──▶ binary
          compiler/syntax     compiler/typing         compiler/backend         go build
```

Closed data representations live in leaf Go modules under `ir/`, compiler passes and orchestration live in `compiler/`, and executable entrypoints and editor tooling live in `tooling/`.

| Stage | Workspace module / package | Normative specification |
|---|---|---|
| lexical tokens & string decoding | `compiler/syntax/token`, `compiler/syntax/lexer`, `compiler/syntax/strlit` | [`SYNTAX.md`](../spec/SYNTAX.md) §1–§7 |
| surface IR | `ir/surface` (`rei.dev/surface`), built by `compiler/syntax/parser` | [`SYNTAX.md`](../spec/SYNTAX.md) §9, [`SURFACE_IR.md`](../spec/SURFACE_IR.md) |
| prelude & `rei.dev/std` | `compiler/stdlib`, `compiler/typing/typecheck`, `compiler/stdmod.go` | [`PRELUDE.md`](../spec/PRELUDE.md) |
| solver types & unification | `compiler/typing/types` | [`TYPING.md`](../spec/TYPING.md) §2, §12 |
| static checking & exhaustiveness | `compiler/typing/typecheck` | [`TYPING.md`](../spec/TYPING.md) |
| solved types | `ir/types` (`rei.dev/types`) | [`CORE_IR.md`](../spec/CORE_IR.md) §2 |
| core IR & well-formedness linter | `ir/core` (`rei.dev/core`) | [`CORE_IR.md`](../spec/CORE_IR.md) |
| elaboration | `compiler/typing/elaborate` | [`ELABORATION.md`](../spec/ELABORATION.md) |
| package interfaces (`.d.rei`) | `ir/iface` (`rei.dev/iface`) | [`MODULES.md`](../spec/MODULES.md) §8 |
| Go 1.27 translation | `compiler/backend/codegen` | [`CODEGEN.md`](../spec/CODEGEN.md) |
| Go FFI introspection | `compiler/ffi` | [`FFI.md`](../spec/FFI.md) |
| packages, workspaces, runner | root `compiler` package (`rei.dev/compiler`) | [`MODULES.md`](../spec/MODULES.md) |

---

## 1. Go workspace modules

`go.work` partitions the active repository into decoupled Go modules orchestrated from `Taskfile.yml`:

| Directory | Go module | Responsibility |
|---|---|---|
| `ir/surface` | `rei.dev/surface` | positioned surface AST, operator precedence table, S-expression printer |
| `ir/types` | `rei.dev/types` | immutable solved type representation and structural equality |
| `ir/core` | `rei.dev/core` | solved core calculus and `core.Lint` well-formedness verifier |
| `ir/iface` | `rei.dev/iface` | compiled package interface model and `.d.rei` S-expression codec |
| `compiler` | `rei.dev/compiler` | compiler phases (`base`, `syntax`, `typing`, `backend`, `ffi`, `stdlib`) and build driver |
| `compiler/layering` | `rei.dev/layering` | mechanical module and package dependency DAG test suite |
| `tooling/cli` | `rei.dev/cli` | `rei` CLI executable (`tooling/cli/cmd/rei`) |
| `tooling/lsp` | `rei.dev/lsp` | `reilsp` language server (`tooling/lsp/cmd/reilsp`) |
| `experimental/bootstrap` | `rei.bootstrap/*` | post-v1 self-hosting compiler modules authored in rei (isolated outside `go.work`) |

**Leaf closure of `ir/*`.** `ir/surface` and `ir/types` have zero external `go.mod` dependencies; `ir/core` and `ir/iface` depend solely on `rei.dev/types`. `compiler/layering` mechanically verifies both `go.mod` edges and Go package `import` graphs on every test run.

---

## 2. Package hierarchy and dependency DAG

```
ir/
  surface/         surface AST + S-expression printer
  types/           solved type language
  core/            core AST + place/irrefutability/lint verifier
  iface/           package interface + .d.rei codec

compiler/
  base/            source, diag              — byte-offset line/column index and diagnostics bag
  syntax/          token, lexer, strlit, parser
  typing/          types, typecheck, elaborate
  backend/         codegen
  ffi/                                       — Go package loader (go/packages + go/types)
  stdlib/                                    — embedded rei.dev/std sources (option, result, list)
  layering/                                  — dependency DAG test suite
  *.go                                       — driver, multi-file project builder, workspace runner

tooling/
  cli/             cmd/rei
  lsp/             cmd/reilsp, internal/{workspace,server}
  vscode/          VSCode language extension
```

### 2.1 Directed acyclic import graph

```
ir         surface   types                        (Go standard library only)
           core    → types
           iface   → types

compiler   base/source   syntax/{strlit,token}    (Go standard library only)
           base/diag        → base/source
           syntax/lexer     → base/diag, syntax/{strlit,token}
           syntax/parser    → base/diag, syntax/{lexer,token}, surface
           stdlib           → syntax/parser, surface
           typing/types     → types
           ffi              → typing/types, syntax/token
           typing/typecheck → base/diag, syntax/strlit, typing/types, ffi, stdlib, {types,iface,surface}
           typing/elaborate → base/diag, syntax/strlit, typing/{typecheck,types}, {core,types,iface,surface}
           backend/codegen  → {core,types}
           driver           → compiler phases and ir modules
```

Invariants enforced by `compiler/layering/layering_test.go`:

- **`backend/codegen` imports strictly `rei.dev/core` and `rei.dev/types`.**
- **Solver state (`Meta`, union-find unification) stays encapsulated inside `compiler/typing/types`**, crossing into `rei.dev/types` exclusively through `types.Solved`.
- **Within `compiler/`, `typing/elaborate` is the sole non-driver importer of `typing/typecheck`.**
- **`typing/types` and `rei.dev/iface` depend on `rei.dev/types` with zero dependency on `rei.dev/core`.**
- **`syntax/token` is imported solely by `lexer`, `parser`, `ffi`, and `tooling/{cli,lsp}`.**

---

## 3. Build orchestration (`rei.dev/compiler`)

| File | Responsibility |
|---|---|
| `driver.go` | single-file `Check`, `Build`, `Run`, `RenderDiagnostics` |
| `project.go` | directory package builds (`BuildProject`, `BuildProjectTests`, `RunProject`) and `.d.rei` emission |
| `workspace.go` | topological multi-module builds across `go.work` |
| `depresolve.go` | external dependency resolution (`go.mod` `replace` and `$GOMODCACHE`) and transitive `.d.rei` loading |
| `packages.go`, `stdmod.go` | package `.rei` file discovery and cached `rei.dev/std` materialization |
| `run.go` | scratch Go 1.27 module assembly, split `go build` (exit code 70 on internal error), and signal-forwarded process execution |

---

## 4. Phase boundary between checking, elaboration, and LSP

Elaboration is type-directed (`ELABORATION.md` §1): contextual `.Variant` constructors, projection auto-dereferences, `use` continuations, and explicit `TypeArgs` consume resolved semantic facts through `typecheck.Resolver` and `typecheck.Info` to construct `core.Module`. `tooling/lsp` queries `typing/typecheck` directly to serve hover types, document symbols, and semantic tokens indexed by `rei.dev/surface` byte spans.

---

## 5. Verification tiers

| Tier | Scope | Location |
|---|---|---|
| unit suites | lexer, parser, typechecker, `core.Lint`, `.d.rei` round-trip, diagnostics, FFI, LSP, layering DAG | `*_test.go` across all workspace modules (`task test`) |
| golden suites | parser `.rei` → `.sexp`; codegen `.rei` → `.go` | `compiler/syntax/parser/testdata/`, `compiler/backend/codegen/testdata/` |
| CLI & e2e | full `rei` CLI execution + `go run` of emitted Go | `tooling/cli/cmd/rei/testdata/script/*.txtar` and `scripts/e2e.sh` (`task e2e`) |
| fuzzing | panic-freedom and invariant checks over arbitrary inputs | `FuzzLex`, `FuzzParse`, `FuzzCheck`, `FuzzSemanticTokens` |

---

## 6. Experimental self-hosting (`experimental/bootstrap/`)

`experimental/bootstrap/` contains exploratory post-v1 compiler packages authored in rei (`ast`, `parser`, `compiler/types`, `compiler/core`, `compiler/codegen`), isolated outside `go.work`.

---

## 7. Feature modification map

| Domain | Normative spec & implementation packages |
|---|---|
| lexical & concrete syntax | [`SYNTAX.md`](../spec/SYNTAX.md), [`SURFACE_IR.md`](../spec/SURFACE_IR.md), `compiler/syntax/{token,lexer,strlit,parser}`, `ir/surface` |
| prelude & `rei.dev/std` | [`PRELUDE.md`](../spec/PRELUDE.md), `compiler/stdlib`, `compiler/typing/typecheck/prelude.go`, `compiler/stdmod.go` |
| static typing & exhaustiveness | [`TYPING.md`](../spec/TYPING.md), `compiler/typing/types`, `compiler/typing/typecheck` |
| elaboration & core calculus | [`ELABORATION.md`](../spec/ELABORATION.md), [`CORE_IR.md`](../spec/CORE_IR.md), `compiler/typing/elaborate`, `ir/core`, `ir/types` |
| Go 1.27 code generation | [`CODEGEN.md`](../spec/CODEGEN.md), `compiler/backend/codegen` |
| Go interop | [`FFI.md`](../spec/FFI.md), `compiler/ffi`, `compiler/typing/typecheck/foreign_*.go` |
| modules & `.d.rei` interfaces | [`MODULES.md`](../spec/MODULES.md), `ir/iface`, `compiler/typing/typecheck/{packages,iface_export,iface_import}.go`, root `compiler` |
| dependency layering | §2.1 and `compiler/layering/layering_test.go` |
