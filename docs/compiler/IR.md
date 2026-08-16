# rei — the intermediate representations (rationale and implementation status)

> **Status: non-normative.** This is the companion design document to rei's two staged protocols and their shared interchange form, each specified normatively elsewhere: `docs/spec/SURFACE_IR.md` (the surface IR), `docs/spec/CORE_IR.md` (the core IR), and `docs/compiler/PROTOCOL.md` (the encoding both are written in). Where this document and a specification disagree, the specification governs.
>
> This document holds the **rationale** for the representations rei uses (§1–§5) and the record of where the Go implementation stands against them (§6). Each protocol's node inventory and invariants live in its own specification.

The compiler is a sequence of three representations connected by two total transforms:

```
surface IR ──elaborate(⇝)──▶ core IR (typed) ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
```

Each representation has one job, and shrinks the language it speaks:

| Representation | Package | Job | Keeps |
|---|---|---|---|
| **surface IR** (`SURFACE_IR.md`) | `surface` (bootstrap: `bootstrap/ast`) | **fidelity** — what the user wrote | all sugar: `\|>`, `$`, `if let`, `use`, `unsafe`, ascription, parens, field punning, contextual `.C`, the `::`/`.` distinction |
| **core IR** (`CORE_IR.md`) | `core` over `types` (bootstrap: `bootstrap/compiler/core`) | **uniformity** — one meaning per construct, every choice resolved | a small typed calculus; no sugar; every node carries its type |
| **Go AST** | `go/ast`, built by `backend/codegen` | **target** | Go |

The module interface (`MODULES.md` §8) is the fourth representation and the one that crosses a compilation boundary rather than a phase boundary: `iface` over `types`, with `.d.rei` as its serialized form.

The surface IR exists because the **LSP** reasons about source exactly as written: go-to-definition on `pkg::item` needs to know it was a path, and hover and semantic tokens need to see the sugar (`|>`, `use`, contextual constructors) rather than its desugaring. Sugar and the surface namespacing therefore survive into the representation the front-end tooling consumes.

The core IR exists because **everything past type-checking wants the smallest language it can get**. Type-checking, exhaustiveness, code generation, and any future analysis each pattern-match over the tree; every surface form they handle is a cost paid at every such site. Core pays that cost once, in `elaborate`.

---

## 1. Why core is a *reified tree*, not side-tables

rei always had a core — the dynamic semantics named it — and the implementation first approximated it with **side-tables** hung off the surface IR (`typecheck.Info`). Every field of `Info` is a fact about an *elaborated* node, keyed by a pointer back into the *surface* node:

| `typecheck.Info` field | What it records | In a core tree it is… |
|---|---|---|
| `Types: map[ast.Expr]Type` | the type of every expression | the type **carried by every node** |
| `Apps: map[*ast.Binary]Expr` | `f $ x` → its real call | the node **is** `app` |
| `Pipes: map[*ast.Pipe]Expr` | `x \|> f` → its real call | the node **is** `app` |
| `Uses: map[*ast.UseStmt]*UseInfo` | `use p <- f(ā)` → call + closure | an `app` whose last arg is a `lam` |
| `Cons: map[ast.Node]*ConRef` | resolved variant (esp. contextual `.C`) | `con` holds the `conref` |
| `Idents: map[*ast.Ident]IdentInfo` | how a name resolved | `var` holds the `symbol` |
| `CallTypeArgs: map[ast.Node][]Type` | a generic call's instantiation | the `⟨τ̄⟩` on `app` |

That shape is a **split-brain**: the program's meaning is recorded twice — once as surface structure, once as a parallel map — and two passes (the checker writes, codegen reads) must agree on pointer identity for every node. It violates the project's single-source-of-truth rule, and it forces the back end to *join* maps against the tree on every node it lowers.

Reifying core deletes the side-tables: the facts become **structure**, queried by walking the tree. `elaborate` is then the single place desugaring and resolution live, `translate` becomes a total fold with no `Info` lookups, and core is independently checkable (`CORE_IR.md` §3). "Add a core AST" therefore closed a spec/impl gap rather than inventing a layer.

`Info` serves two audiences: the **checker**, which needs working state, and the **LSP**, which needs facts keyed by surface syntax. Neither is on the path to code generation, which is the boundary that matters. `SURFACE_IR.md` §4.2 covers the LSP's structural half — the surface IR is the language server's contract, and reading it as written is what its fidelity fields are for. Its **semantic** half remains the checker's own struct, which is why `lsp/` imports `typing/typecheck` (§6). That index is tooling rather than language, so it belongs outside the specification.

---

## 2. Why core is a protocol, not a data structure we happen to share

A shared in-process data structure and a specified interchange format fail differently, which is why `CORE_IR.md` is normative rather than a design note.

A data structure can be *almost* decoupled: a field can carry a pointer into another phase's mutable state, a consumer can reach back for one fact the producer forgot, a convention can be documented in a comment and relied on in a `panic`. Each is invisible locally, and each destroys the property that matters — that a phase can be understood, tested, and replaced on its own.

An interchange format admits none of them. Once core must survive `encode`/`decode` (`PROTOCOL.md` §1), a pointer into solver state has no representation, identity semantics cannot be relied on, and a fact the back end needs but the format omits shows up as a failing round-trip rather than a subtle coupling. Consumer invariance — `translate(dec(enc(M))) = translate(M)`, byte for byte — is therefore the *test for decoupling*, and the reason the interchange form is specified at all.

The project already has one working instance of this pattern: the `.d.rei` package interface, whose codec is a proven isomorphism over the interface it encodes. Core gets the same treatment, and the same encoding.

---

## 3. The elaboration boundary

`elaborate` is specified by `ELABORATION.md`. It is **type-directed** (it consults `TYPING.md`) and is the only pass that both reads the surface IR and emits core:

```
elaborate : surface.Module × Σ → core.Module
```

It performs six jobs — each of which is an `Info` table or a codegen branch in the side-table design:

1. **Name resolution** — every identifier / `::`-path → a `symbol`; the `.` vs `::` namespaces disambiguated. *(absorbs `Idents`, the `path` flag)*
2. **Type inference & checking** — annotate every node with its type; ascriptions consumed. *(absorbs `Types`)*
3. **Sugar removal** — pipes, `$`, `use`, `if let`, compound assignment rewritten. *(absorbs `Pipes`, `Apps`, `Uses`)*
4. **Coercion insertion** — auto-`&`/`&mut`/`*`, `Dynamic` boxing, FFI nil-wrapping made explicit as `unary` / `coerce` nodes.
5. **Dispatch resolution** — static call → `app`, dynamic → `dispatch`; operators → a native `binary` or a capability call.
6. **Normalization** — record/constructor fields → declared order; alias uses expanded; literals decoded to values; every type solved and every instantiation made explicit. *(absorbs `Cons`, `CallTypeArgs`)*

Type-directed sugar is why this runs **at** type-checking: `.C`'s owner comes from the expected type, `use`'s early-return form depends on the combinator's `Result`/`Option` type, and method receivers need their resolved type to insert auto-ref (`ELABORATION.md` §5.1). Elaboration is therefore the GHC shape — *typecheck the rich tree, emit the small one*.

This is also why decoupling the phases keeps checking and elaboration together. They are one phase with one output contract; what decoupling requires is that the checker become an *implementation detail of that phase*, so nothing downstream and nothing orchestrating the compile names it.

**Diagnostics quote source.** Errors are emitted here, against the surface spans carried on each surface node, so a message names `f $ x`. Core carries no positions, which keeps that property structural.

---

## 4. Why `Lint` is not a test

`CORE_IR.md` §4.3 requires the well-formedness decision procedure to be runnable in production, for a division of blame. Core sits between two phases, so a bug in the emitted program has two possible owners, and without a check at the boundary the symptom appears only at the far end — as Go that will not compile, or as a `panic` deep in the back end. With the check at the boundary, a violation convicts the producer immediately and names the node.

A procedure that runs only in tests leaves that division unmade, because the malformed core that matters arises from inputs the tests do not contain. This is the argument `REVIEW.md` makes for the end-to-end Go-compilation gate, applied one stage earlier.

---

## 5. Bootstrap correspondence

The rei-authored self-host mirrors the Go compiler's representations one-for-one; `ARCHITECTURE.md` §6 gives the mapping. Where the Go side uses interfaces, nils and presence flags, the rei side uses ADTs and `Option`.

With `SURFACE_IR.md` and `CORE_IR.md` normative, that mapping is an **obligation** rather than a coincidence: both are implementations of one specified representation, and the two are therefore checkable against each other. The interchange form (`PROTOCOL.md`) is what makes that possible — the same module, encoded by either implementation, produces the same text.

---

## 6. The layering, and what is still missing

The type language is split: `types` holds the solved types of `CORE_IR.md` §2 and nothing else — no metavariable, variables by name, structurally comparable — while `Meta`, unification and substitution stay private to the checker. `types.Solved` is the one-way door, applied at the elaboration boundary and when publishing an interface, and it fails on anything unsolved. The consequences are the point of the split:

- A core node is a value. It cannot hold a pointer into solver state, so `CORE_IR.md` §3.1's fourth invariant ("no solver state") is structural rather than checked, and `Lint` no longer has a case for it.
- "Let Go infer this instantiation" is `core.TypeArgs.Elided` (§2.3), not a residual metavariable the back end pattern-matches for. The `hasUnboundMeta` walk that guarded six emit sites is gone.
- Literals carry decoded values (§1.7). Format-literal splitting happens in elaboration and reaches the back end structurally, as alternating segments and values.
- **`backend/codegen` imports `core` and `types`, and nothing else.** It reads core, with no access to surface syntax, the checker, or its solver.
- `iface` carries the module interface, with the `.d.rei` codec beside it. Its encoder is total, because there is no unrepresentable type to reject; its decoder needs no variable-interning scope, because a published parameter is a name. Interning happens where identity is actually required — the importing checker — which is also what makes an imported definition private to that checker.

The rule those consequences rest on is that a language names no phase, and it is stated as a **module boundary**: each language is its own module — `rei.dev/surface`, `rei.dev/types`, `rei.dev/core`, `rei.dev/iface` — requiring nothing but another language, while every phase lives in `rei.dev/compiler`.

```
languages  surface   types    core → types    iface → types
compiler   base/{source,diag}   syntax/{token,lexer,strlit,parser}   typing/{types,typecheck,elaborate}   backend/codegen   ffi   stdlib
```

Each language is its own module and depends on nothing but another language. `surface` and `types` have an empty `go.mod`; `core` and `iface` require `types`. An operator is a production of `SYNTAX.md` §8 rather than a token, and a source extent is a pair of byte offsets rather than a line and column, so a language names neither a lexer nor a file.

`types` is a module rather than a package inside `core` because it has consumers the term language does not: the checker's solver and a published interface are both stated in types, and neither has any use for a core expression.

Closure is what a module boundary is good for and what it does not enforce. It is good for it because a representation with no path out cannot acquire a phase's mutable state, a phase's identity semantics, or a phase's build order — and because reclassifying a package is then an edit to `go.mod` rather than one more import line. It does not enforce it because in a Go workspace a cross-module import resolves without a `require`, so the property is asserted in `layering/`, a module whose only job is to read the others and hold them to a table. Every edge above is an *absence*, and adding the import that removes one breaks nothing else.

`typing/elaborate` is the one pass that spans two representations — it reads the surface IR and emits core — and the only package that may name the checker (§3, §4). `lsp/` imports the checker for its semantic index, which is tooling rather than language (§1).

### 6.1 Cross-package identity is a Go selector (`CORE_IR.md` §1.6, §2.1)

One fact about a rei program is recorded in the target's terms: **which package a type comes from**. The checker qualifies a cross-package type by prefixing `iface.GoPkgName`, so the name reaches the IRs pre-joined, as a string:

- `types.Con.Name` is `"mathx.Shape"` for an imported type — a Go selector inside a rei type name. `CORE_IR.md` §2.1 gives `Con` a name and arguments, and the package a type comes from is neither.
- `core.ForeignType.Name` is the same string. `CORE_IR.md` §1.6 identifies an imported type by the pair (module path, type name).
- `backend/codegen` splits that string back apart (`crossPkgType`) to recover the package it was told at elaboration time.

The three are one defect and are fixed together: `Con` carries the defining module path structurally, `ForeignType` becomes (path, name), and the selector is computed where selectors belong, from the import table in `translate`. Splitting the fix would leave core holding two conventions for one fact. The change reaches the `.d.rei` encoding, since a published `Con` is encoded by name.

`core.ForeignCall` is not an instance of this. It is a call into a Go package, which `FFI.md` makes part of the language; its `Path` and `Sel` are the Go import path and the defining package's name, and a path does not determine a name.

### 6.2 `Lint` is not on the production path (`CORE_IR.md` §4.3)

`Lint` is a test oracle whose `LintEnv` is only assembled in tests. §4.3 requires both the procedure and a complete `Σ` reachable from the module itself, so that a violation convicts the elaborator at the boundary instead of surfacing as uncompilable Go or a back-end panic.

### 6.3 Core has no interchange form (`PROTOCOL.md` §3)

`PROTOCOL.md` requires each protocol to have an encoder **and** a decoder satisfying its three laws. The current state:

- Core has no codec, so no law is tested — including consumer invariance, `translate(dec(enc(M))) = translate(M)`, the operative test of decoupling (§2).
- The surface IR has `surface.Print`, an encoder written directly against strings. It already backs recorded expectations (`parser/testdata/parse/*.sexp`), which is the job `PROTOCOL.md` §2.1's `spans` elision set serves; a decoder completes it. It elides absent optional fields instead of writing `#f`, so it does not yet satisfy the fixed arity of `PROTOCOL.md` §2.
- The module interface's codec satisfies its laws, proven by round-trip test. Its s-expression layer is unexported inside `iface`.

So the encoding is implemented twice, specified once, and core has neither half. `PROTOCOL.md` §3.3 requires one codec for all three: the s-expression layer becomes a package of its own, `surface.Print` is restated over it at fixed arity, and core gets both halves. That codec is what would make core's decoupling a tested property rather than an asserted import graph.
