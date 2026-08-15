# rei — compiler architecture

> **Status: non-normative.** This document describes how the rei compiler is built. It constrains no rei program; `docs/spec/` does that. Where this document and the specification disagree about what the compiler *should* do, the specification governs and this document is out of date.

The compiler is a straight line. Source text becomes a surface IR, the surface IR is checked and elaborated to a core IR, and the core IR is translated to Go, which `go build` turns into a binary. Each arrow is specified, and each has one package that implements it.

```
              parse            check + elaborate         translate
  source ───────────────▶ surface IR ───────────────▶ core IR ───────────▶ Go source ──▶ binary
             syntax/             typing/                backend/            go build
```

The representations along that line are one module and the phases are another. `ir/` holds what the compiler passes around; `compiler/` holds the passes.

| Stage | Package | Specified by |
|---|---|---|
| tokens | `syntax/token`, `syntax/lexer`, `syntax/strlit` | `SYNTAX.md` §1–§7 |
| surface IR | `ir/surface`, built by `syntax/parser` | `SYNTAX.md` §9, `SURFACE_IR.md` |
| types | `typing/types` | `TYPING.md` §2 |
| checking | `typing/typecheck` | `TYPING.md` |
| solved types | `ir/core/types` | `CORE_IR.md` §2 |
| core IR | `ir/core` | `CORE_IR.md` |
| elaboration | `typing/elaborate` | `ELABORATION.md` |
| module interfaces | `ir/iface` | `MODULES.md` §8 |
| translation | `backend/codegen` | `CODEGEN.md` |
| the Go boundary | `ffi` | `FFI.md` |
| packages, imports, layout | the root `compiler` package | `MODULES.md` |

---

## 1. Modules

The repository is a Go workspace (`go.work`) with **no root module**, so `go build ./...` from the repository root does not work. Commands run from inside a module, or through the `Taskfile.yml` harness.

| Module | Contains |
|---|---|
| `ir` | the representations: the surface IR, the solved type language, the core IR, the module interface, and the lexical vocabulary they are written in |
| `compiler` | the phases: front end, checker, elaborator, back end, and the driver that orchestrates them |
| `cli` | the `rei` binary (`cli/cmd/rei`) — thin, delegates to the driver |
| `lsp` | the `reilsp` language server (`lsp/cmd/reilsp`) |
| `bootstrap/*` | the rei-authored self-host (`ast`, `parser`, `compiler`), written in rei |

`cli` and `lsp` are the two consumers. Nothing in `compiler` depends on either.

**`ir` depends on nothing.** Its imports are the standard library and itself, so no package in it can name a lexer, a checker, a solver or a back end. That closure is the module's whole contract: a representation is the meeting point of a producer and a consumer, so it belongs to neither, and being unable to reach either is what keeps it a value rather than a view of whichever phase happens to be running. `ir/layering_test.go` asserts it, because in a Go workspace the boundary alone does not — a cross-module import resolves without a `require` line, so the property is a decision the repository keeps, not one the toolchain enforces.

---

## 2. Packages

`ir` is grouped by representation and `compiler` by phase. Each grouping is the point: a directory in `ir/` names a thing the compiler passes around, a directory in `compiler/` names a stage of the pipeline.

```
ir/              — one module, stdlib-only imports
  surface/         the surface language + its s-expression printer
  core/            the core language + its well-formedness checker
    types/           its type language
  iface/           a module's published interface + its .d.rei codec

compiler/
  base/          source, diag              — no phase; everything may use it
  syntax/        token, lexer, strlit, parser
  typing/        types, typecheck, elaborate
  backend/       codegen
  ffi/                                     — the Go boundary, consulted by typing and backend
  stdlib/                                  — embedded prelude sources
  *.go                                     — the driver (parse → check → elaborate → translate → run)
```

**`ir/`** is described by its own `doc.go`. It holds the two languages, and both are **leaves**: nothing reaches out of `surface/` or out of `core/`, and there is no edge between them. `surface` is the node inventory of what the user wrote, with its own operator and literal kinds and a source extent that is a pair of byte offsets — a node names a production of `SYNTAX.md` §8, never a token, and knows nothing of lines. `core` is the typed calculus, with `core/types` its type language (`CORE_IR.md` §2, part of the language rather than a dependency of it; two Go packages because `Var`, `Tuple` and `Con` are each both a term and a type). `iface` is not a language: it is what one compiled package publishes to the next, written in core's types.

**`base/`** is the shared machinery vocabulary: loaded source with a line index, and diagnostics with caret rendering. `source.File` is the only place a byte offset becomes a line and column, so there is no second copy of that mapping anywhere — a token, a tree node and a diagnostic each carry an offset and nothing more.

**`syntax/`** turns text into the surface IR. `token` is the lexical alphabet, `lexer` and `strlit` produce tokens, and `parser` is recursive-descent with a Pratt expression parser. `parser/operators.go` maps a token to a surface operator, and is the only place the two meet. Hand-written throughout — no parser generator.

**`typing/`** decides which programs are legal and lowers them. `types` is the type representation with first-order unification; `typecheck` is name resolution, bidirectional checking, bound entailment, places and mutability, and Maranget exhaustiveness; `elaborate` reads the surface IR and emits core, fused with checking, see §4.

**`backend/codegen`** is a total fold over core into a `go/ast` tree, printed with `go/format`.

**`ffi/`** introspects Go packages through `go/packages` and `go/types` and presents each export as a rei signature.

### 2.1 The dependency rule

A package is either a **representation** — a value with no machinery — or a **phase**. The rule is that a representation names no phase, and the module boundary is where it is stated: every representation lives in `ir`, every phase in `compiler`, and `ir` imports nothing outside itself. A phase may name a representation freely; that is what a representation is for.

```
ir         surface   core/types                   (no dependencies)
           core    → core/types
           iface   → core/types

compiler   base/source   syntax/{strlit,token}    (no dependencies)
           base/diag        → base/source
           syntax/lexer     → base/diag, syntax/{strlit,token}
           syntax/parser    → base/diag, syntax/{lexer,token}, ir/surface
           stdlib           → syntax/parser, ir/surface
           typing/types     → ir/core/types
           ffi              → typing/types, syntax/token
           typing/typecheck → base/diag, syntax/strlit, typing/types, ffi, stdlib, ir/{core/types,iface,surface}
           typing/elaborate → base/diag, syntax/strlit, typing/{typecheck,types}, ir/{core,core/types,iface,surface}
           backend/codegen  → ir/{core,core/types}
           driver           → everything
```

Three properties are load-bearing:

- **`backend/codegen` imports `ir/core` and `ir/core/types`, and nothing else.** The back end reads core. It sees no surface syntax, no checker, and no solver.
- **`typing/types` is private to the front end.** `Meta`, unification and substitution live there and reach no IR. The one edge outwards is `types.Solved`, which exports a solved type into `ir/core/types` and fails on anything unsolved — the door elaboration passes every type through.
- **Only `typing/elaborate` names the checker**, because it is the one pass that spans two representations (§4).
- **`syntax/token` reaches no further than parsing.** The lexer's alphabet is visible to `lexer`, `parser`, `ffi` (which asks whether a Go name is a rei keyword) and the language server (which re-lexes for semantic tokens). Checking and elaboration read operators and literal kinds off the tree, so neither can re-derive a form from how it was spelled.

Two tests assert this graph, one per module: `ir/layering_test.go` for the closure and the forest, `compiler/layering_test.go` for the phase edges. They are the only tests that can — every edge above is an *absence*, and adding the import that removes one breaks nothing else.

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

Elaboration is type-directed (`ELABORATION.md` §1): a contextual `.C` takes its owner from the expected type, an auto-`&mut` from the receiver's type, and an operator's representation from whether the operand type carries it natively. None can be decided before typing, so `typing/elaborate` runs *with* `typing/typecheck` rather than after it, and imports it.

The consequence for the layering: the checker is an **implementation detail of one phase** whose output contract is core. Nothing downstream of elaboration names it. `lsp/` is the exception — it needs semantic facts keyed by surface syntax, which core deliberately does not carry — and so imports `typing/typecheck` for that index. It is tooling rather than language; `IR.md` §1 discusses it.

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
| `ir/surface` | `bootstrap/ast/ast.rei` |
| `syntax/parser` | `bootstrap/parser/` |
| `ir/core` | `bootstrap/compiler/core/core.rei` |
| `ir/core/types`, `typing/types` | `bootstrap/compiler/types/types.rei` (one module, both roles) |
| `backend/codegen` | `bootstrap/compiler/codegen/` |

Both are implementations of one specified language, which makes the correspondence an obligation rather than a convenience — `IR.md` §5. The rei side names its type variables (`Var(String)`, and a `Scheme` whose bounds are keyed by name), which is what `CORE_IR.md` §2.2.4 requires and what `ir/core/types` now does. `bootstrap/compiler/codegen/FINDINGS.md` records what writing the compiler in rei revealed about rei.

---

## 7. Where to change what

| To change… | Touch |
|---|---|
| what a program may look like | `docs/spec/SYNTAX.md`, then `syntax/lexer`, `syntax/parser`, `ir/surface` |
| which programs are legal | `docs/spec/TYPING.md`, then `typing/typecheck` |
| what a form means | `docs/spec/ELABORATION.md`, then `typing/elaborate` (and `ir/core` if a node is added) |
| what the emitted Go looks like | `docs/spec/CODEGEN.md`, then `backend/codegen` |
| how Go is surfaced | `docs/spec/FFI.md`, then `ffi` |
| what a dependency publishes | `docs/spec/MODULES.md` §8, then `ir/iface` and both of the checker's conversions |
| which packages may see which | §2.1, then `ir/layering_test.go` and `compiler/layering_test.go` |

A language feature typically threads through in that order, and lands with a parser golden, a codegen golden, and a `testscript`.
