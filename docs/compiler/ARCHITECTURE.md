# rei — compiler architecture

> **Status: non-normative.** This document describes how the rei compiler is built. It constrains no rei program; `docs/spec/` does that. Where this document and the specification disagree about what the compiler *should* do, the specification governs and this document is out of date.

The compiler is a straight line. Source text becomes a surface IR, the surface IR is checked and elaborated to a core IR, and the core IR is translated to Go, which `go build` turns into a binary. Each arrow is specified, and each has one package that implements it.

```
              parse            check + elaborate         translate
  source ───────────────▶ surface IR ───────────────▶ core IR ───────────▶ Go source ──▶ binary
             syntax/           typing/ + ir/            backend/            go build
```

| Stage | Package | Specified by |
|---|---|---|
| tokens | `syntax/lexer`, `syntax/strlit` | `SYNTAX.md` §1–§7 |
| surface IR | `syntax/ast`, built by `syntax/parser` | `SYNTAX.md` §9, `SURFACE_IR.md` |
| types | `typing/types` | `TYPING.md` §2 |
| checking | `typing/typecheck` | `TYPING.md` |
| core IR | `ir/core` | `CORE_IR.md` |
| elaboration | `ir/elaborate` | `ELABORATION.md` |
| translation | `backend/codegen` | `CODEGEN.md` |
| the Go boundary | `ffi` | `FFI.md` |
| packages, imports, layout | the root `compiler` package | `MODULES.md` |

---

## 1. Modules

The repository is a Go workspace (`go.work`) with **no root module**, so `go build ./...` from the repository root does not work. Commands run from inside a module, or through the `Taskfile.yml` harness.

| Module | Contains |
|---|---|
| `compiler` | the whole compiler: front end, checker, IRs, back end, and the driver that orchestrates them |
| `cli` | the `rei` binary (`cli/cmd/rei`) — thin, delegates to the driver |
| `lsp` | the `reilsp` language server (`lsp/cmd/reilsp`) |
| `bootstrap/*` | the rei-authored self-host (`ast`, `parser`, `compiler`), written in rei |

`cli` and `lsp` are the two consumers. Nothing in `compiler` depends on either.

---

## 2. Packages, by phase

Inside the `compiler` module, packages are grouped by the phase they belong to. The grouping is the point: a directory names a stage of the pipeline, not a kind of object.

```
compiler/
  base/          token, source, diag       — no phase; everything may use it
  syntax/        lexer, strlit, parser, ast
  typing/        types, typecheck
  ir/            core, elaborate
  backend/       codegen
  ffi/                                     — the Go boundary, consulted by typing and backend
  stdlib/                                  — embedded prelude sources
  *.go                                     — the driver (parse → check → elaborate → translate → run)
```

**`base/`** is the shared vocabulary: token kinds and positions, loaded source with a line index, and diagnostics with caret rendering. It depends on nothing.

**`syntax/`** turns text into the surface IR. `lexer` and `strlit` produce tokens; `parser` is recursive-descent with a Pratt expression parser; `ast` is the node inventory plus an s-expression printer. Hand-written throughout — no parser generator.

**`typing/`** decides which programs are legal. `types` is the type representation with first-order unification; `typecheck` is name resolution, bidirectional checking, bound entailment, places and mutability, and Maranget exhaustiveness.

**`ir/`** holds the second IR and the transform that produces it. `core` is the typed calculus plus its well-formedness checker; `elaborate` reads the surface IR and emits core. Elaboration is fused with checking — see §4.

**`backend/codegen`** is a total fold over core into a `go/ast` tree, printed with `go/format`.

**`ffi/`** introspects Go packages through `go/packages` and `go/types` and presents each export as a rei signature.

### 2.1 The dependency rule

Within `compiler`, the actual edges are:

```
base/token   base/source   syntax/strlit   typing/types      (no internal dependencies)
base/diag    → base/{source,token}
syntax/ast   → base/token
syntax/lexer → base/{diag,token}, syntax/strlit
syntax/parser→ base/{diag,token}, syntax/{ast,lexer}
ffi          → base/token, typing/types
stdlib       → syntax/{ast,parser}
typing/typecheck → base/{diag,token}, syntax/{ast,strlit}, typing/types, ffi, stdlib
ir/core      → typing/types
ir/elaborate → base/{diag,token}, syntax/ast, typing/{typecheck,types}, ir/core
backend/codegen → ir/core, typing/types, syntax/strlit
driver       → everything
```

Two properties are worth keeping:

- **`backend/codegen` does not depend on `syntax/*` except `strlit`, and does not depend on `typing/typecheck` at all.** The back end reads core and nothing else. The remaining `syntax/strlit` edge is a defect, recorded in `IR.md` §6.2.
- **`ir/core` depends on `typing/types`**, which still contains the checker's unification variables. This is the largest divergence from `CORE_IR.md`; see `IR.md` §6.1.

---

## 3. The driver

The root `compiler` package orchestrates a build and is what `cli` and `lsp` call.

| File | Responsibility |
|---|---|
| `driver.go` | single-file `Build`: parse → check → elaborate → translate |
| `project.go` | one package (a directory of `.rei` files) |
| `workspace.go` | a multi-package build across a module |
| `depresolve.go` | import graph, topological order |
| `packages.go`, `stdmod.go` | package discovery, the embedded standard library |
| `run.go` | compile the emitted Go and run it |

---

## 4. Why checking and elaboration are one phase

Elaboration is type-directed (`ELABORATION.md` §1): a contextual `.C` takes its owner from the expected type, an auto-`&mut` from the receiver's type, and an operator's representation from whether the operand type carries it natively. None can be decided before typing, so `ir/elaborate` runs *with* `typing/typecheck` rather than after it, and imports it.

The consequence for the layering: the checker is an **implementation detail of one phase** whose output contract is core. Nothing downstream of elaboration names it. `lsp/` is the exception — it needs semantic facts keyed by surface syntax, which core deliberately does not carry — and so imports `typing/typecheck` directly. That index is tooling rather than language; `IR.md` §1 and §6.6 discuss it.

---

## 5. Testing tiers

| Tier | What it covers | Where |
|---|---|---|
| unit tables | lexer, parser, checker, diag, ffi, lsp | in-package `*_test.go` |
| golden files | parser `.rei` → `.sexp`; codegen `.rei` → `.go` | `syntax/parser/testdata/`, `backend/codegen/testdata/` |
| end-to-end | the CLI driven as a user would, **compiling and running the emitted Go** | `cli/cmd/rei/testdata/script/*.txtar` |
| fuzzing | lexer, parser, checker, LSP semantic tokens must never panic | `FuzzLex`, `FuzzParse`, `FuzzCheck`, `FuzzSemanticTokens` |

Regenerate goldens with `-update` after an intentional change.

The end-to-end tier is the load-bearing one: it is the only place `CODEGEN.md` §6's Go-typeability guarantee is mechanically checked. `REVIEW.md` argues that gate is the single most valuable invariant in the repo, and `IR.md` §4 applies the same argument one stage earlier, to core.

---

## 6. The bootstrap

`bootstrap/` is the self-host: the same representations, written in rei.

| Go | rei |
|---|---|
| `syntax/ast` | `bootstrap/ast/ast.rei` |
| `syntax/parser` | `bootstrap/parser/` |
| `ir/core` | `bootstrap/compiler/core/core.rei` |
| `typing/types` | `bootstrap/compiler/types/types.rei` |
| `backend/codegen` | `bootstrap/compiler/codegen/` |

Both are implementations of one specified language, which makes the correspondence an obligation rather than a convenience — `IR.md` §5. `bootstrap/compiler/codegen/FINDINGS.md` records what writing the compiler in rei revealed about rei.

---

## 7. Where to change what

| To change… | Touch |
|---|---|
| what a program may look like | `docs/spec/SYNTAX.md`, then `syntax/lexer`, `syntax/parser`, `syntax/ast` |
| which programs are legal | `docs/spec/TYPING.md`, then `typing/typecheck` |
| what a form means | `docs/spec/ELABORATION.md`, then `ir/elaborate` (and `ir/core` if a node is added) |
| what the emitted Go looks like | `docs/spec/CODEGEN.md`, then `backend/codegen` |
| how Go is surfaced | `docs/spec/FFI.md`, then `ffi` |

A language feature typically threads through in that order, and lands with a parser golden, a codegen golden, and a `testscript`.
