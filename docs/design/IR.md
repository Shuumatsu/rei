# rei — the intermediate representations (rationale and implementation status)

> **Status: non-normative.** This is the companion design document to rei's two staged protocols and their shared interchange form, each specified normatively elsewhere: `docs/spec/AST.md` (the surface tree), `docs/spec/CORE.md` (core), and `docs/spec/INTERCHANGE.md` (the encoding both are written in). Where this document and a specification disagree, the specification governs.
>
> This document holds the **rationale** for the representations rei uses (§1–§5) and the record of where the Go implementation stands against them (§6). Each protocol's node inventory and invariants live in its own specification.

The compiler is a sequence of three representations connected by two total transforms:

```
surface AST ──elaborate(⇝)──▶ core (typed) ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
```

Each representation has one job, and shrinks the language it speaks:

| Representation | Package | Job | Keeps |
|---|---|---|---|
| **surface tree** (`AST.md`) | `syntax/ast` (bootstrap: `bootstrap/ast`) | **fidelity** — what the user wrote | all sugar: `\|>`, `$`, `if let`, `use`, `unsafe`, ascription, parens, field punning, contextual `.C`, the `::`/`.` distinction |
| **core** (`CORE.md`) | `ir/core` (bootstrap: `bootstrap/compiler/core`) | **uniformity** — one meaning per construct, every choice resolved | a small typed calculus; no sugar; every node carries its type |
| **Go AST** | `go/ast`, built by `backend/codegen` | **target** | Go |

The surface tree exists because the **LSP** reasons about source exactly as written: go-to-definition on `pkg::item` needs to know it was a path, and hover and semantic tokens need to see the sugar (`|>`, `use`, contextual constructors) rather than its desugaring. Sugar and the surface namespacing therefore survive into the tree the front-end tooling consumes.

The core tree exists because **everything past type-checking wants the smallest language it can get**. Type-checking, exhaustiveness, code generation, and any future analysis each pattern-match over the tree; every surface form they handle is a cost paid at every such site. Core pays that cost once, in `elaborate`.

---

## 1. Why core is a *reified tree*, not side-tables

rei always had a core — `DYNAMICS.md` §1 named it — and the implementation first approximated it with **side-tables** hung off the surface tree (`typecheck.Info`). Every field of `Info` is a fact about an *elaborated* node, keyed by a pointer back into the *surface* node:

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

Reifying core deletes the side-tables: the facts become **structure**, queried by walking the tree. `elaborate` is then the single place desugaring and resolution live, `translate` becomes a total fold with no `Info` lookups, and core is independently checkable (`CORE.md` §3). "Add a core AST" therefore closed a spec/impl gap rather than inventing a layer.

`Info` serves two audiences: the **checker**, which needs working state, and the **LSP**, which needs facts keyed by surface syntax. Neither is on the path to code generation, which is the boundary that matters. `AST.md` §4.2 covers the LSP's structural half — the surface tree is the language server's contract, and reading it as written is what its fidelity fields are for. Its **semantic** half remains the checker's own struct, which is why `lsp/` imports `typing/typecheck` (§6.6). That index is tooling rather than language, so it belongs outside the specification and inside a protocol package.

---

## 2. Why core is a protocol, not a data structure we happen to share

A shared in-process data structure and a specified interchange format fail differently, which is why `CORE.md` is normative rather than a design note.

A data structure can be *almost* decoupled: a field can carry a pointer into another phase's mutable state, a consumer can reach back for one fact the producer forgot, a convention can be documented in a comment and relied on in a `panic`. Each is invisible locally, and each destroys the property that matters — that a phase can be understood, tested, and replaced on its own.

An interchange format admits none of them. Once core must survive `encode`/`decode` (`INTERCHANGE.md` §1), a pointer into solver state has no representation, identity semantics cannot be relied on, and a fact the back end needs but the format omits shows up as a failing round-trip rather than a subtle coupling. Consumer invariance — `translate(dec(enc(M))) = translate(M)`, byte for byte — is therefore the *test for decoupling*, and the reason the interchange form is specified at all.

The project already has one working instance of this pattern: the `.d.rei` package interface, whose codec is a proven isomorphism over the interface it encodes. Core gets the same treatment, and the same encoding.

---

## 3. The elaboration boundary

`elaborate` is **type-directed** (it consults `STATICS.md`) and is the only pass that both reads the surface tree and emits core:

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

Type-directed sugar is why this runs **at** type-checking: `.C`'s owner comes from the expected type, `use`'s early-return form depends on the combinator's `Result`/`Option` type, and method receivers need their resolved type to insert auto-ref (`DYNAMICS.md` §1, §5). Elaboration is therefore the GHC shape — *typecheck the rich tree, emit the small one*.

This is also why decoupling the phases keeps checking and elaboration together. They are one phase with one output contract; what decoupling requires is that the checker become an *implementation detail of that phase*, so nothing downstream and nothing orchestrating the compile names it.

**Diagnostics quote source.** Errors are emitted here, against the surface spans carried on each surface node, so a message names `f $ x`. Core carries no positions, which keeps that property structural.

---

## 4. Why `Lint` is not a test

`CORE.md` §4.3 requires the well-formedness decision procedure to be runnable in production, for a division of blame. Core sits between two phases, so a bug in the emitted program has two possible owners, and without a check at the boundary the symptom appears only at the far end — as Go that will not compile, or as a `panic` deep in the back end. With the check at the boundary, a violation convicts the producer immediately and names the node.

A procedure that runs only in tests leaves that division unmade, because the malformed core that matters arises from inputs the tests do not contain. This is the argument `REVIEW.md` makes for the end-to-end Go-compilation gate, applied one stage earlier.

---

## 5. Bootstrap correspondence

The rei-authored self-host mirrors the Go compiler's representations one-for-one:

| Go compiler | rei bootstrap | Role |
|---|---|---|
| `syntax/ast` | `bootstrap/ast/ast.rei` | surface tree (ADTs + `Option` in place of Go interfaces / nils / presence flags) |
| `ir/core` | `bootstrap/compiler/core/core.rei` | core calculus (`CORE.md` §1) |
| `backend/codegen` | `bootstrap/compiler/codegen` | `translate` |

With `AST.md` and `CORE.md` normative, this table states an **obligation**: both are implementations of one specified representation, and the two are checkable against each other. The interchange form is what makes that possible — the same module, encoded by either implementation, produces the same text.

---

## 6. Implementation status against the specifications

The Go implementation predates these documents. Each entry below is a conformance defect with a spec citation.

### 6.1 Solver state in core (`CORE.md` §2.2.1, §2.3, §4.2, §6)

- `ir/core` depends on `typing/types`, whose `Type` includes `Meta` — a unification variable whose `bound` field is filled in place by the solver. A core node therefore holds a pointer into the checker's mutable state, making core a view rather than a value.
- `types.Var` has identity semantics ("two `Var`s are equal iff they are the same `*Var`") and `types.Scheme.Bounds` is keyed by `*Var`. The cost is visible in `drei.go`, which re-interns variables by name on decode (`varResolver`).
- `TyArgs` encodes "let Go infer" as a residual unsolved `Meta` rather than as the `elided` of §2.3. Three places pay for this: `codegen.hasUnboundMeta`, the six `allResolved(TyArgs)` guards in `translate.go`, and `Lint`'s exemption for unsolved metavariables inside `TyArgs`.
- `backend/codegen` calls `types.Force` in four places, reading the front end's solver state.

*Resolution:* split the solved type language into `ir/types` (no `Meta`, variables by name, structurally comparable) and keep `Meta`/unification/substitution private to the checker; zonk at the elaboration boundary, failing on anything unsolved; represent `elided` explicitly.

### 6.2 Literals carry lexemes (`CORE.md` §1.7)

- `core.Lit.Text` is undecoded source text. `translate` calls `strlit.Decode` for strings and passes numerics through as raw text, which relies on rei's numeric surface syntax coinciding with Go's.
- `debug.printf`'s `{}` interpolation is split in the back end (`strlit.FormatSegments`), so rei surface syntax is parsed during code generation. The back end then `panic`s on a non-literal format argument, on an invariant no document states. `debug` appears in no specification.

*Resolution:* decode literals to values in the front end; move format splitting into elaboration and represent the result structurally. This also removes the `backend/codegen → syntax/strlit` dependency.

### 6.3 Target detail inside core (`CORE.md` §1.1, §1.2, §1.6)

- `core.Module.Foreign` and `core.ForeignType.Name` identify an imported type by its Go selector-qualified name (`"syntax.Shape"`) rather than by (module path, type name).
- `core.ForeignCall.Sel` is a Go selector the back end derives from `Path`.
- The doc comments on `AliasDecl`, `ReexportDecl`, `ExportLevel` and `Symbol.Stem` define those fields by their Go lowering rather than by the program fact they record. `Symbol`'s intent is already right ("the naming policy lives in the Resolver, never on the Symbol"), and the Resolver lives in the back end, described there as "a minimal Resolver until the full one lands".

### 6.4 `Lint` is not on the production path (`CORE.md` §4.3)

`Lint` is documented as a test/debug oracle whose `LintEnv` is "only assembled in tests". §4.3 requires both the procedure and a complete `Σ` reachable from the module itself, so that a violation convicts the elaborator at the boundary instead of surfacing as uncompilable Go or a back-end panic.

### 6.5 No interchange form (`INTERCHANGE.md` §3)

`INTERCHANGE.md` requires each protocol to have an encoder **and** a decoder, satisfying its three laws, through **one** shared codec. The current state:

- Core has no codec, so no law is tested — including consumer invariance, the operative test of decoupling.
- The surface tree has `ast.Print`, an encoder. It already backs recorded expectations (`parser/testdata/parse/*.sexp`), which is the job `INTERCHANGE.md` §2.1's `spans` elision set serves; a decoder completes it.
- The package interface's `.d.rei` codec satisfies its laws (`decode ∘ encode = identity`, proven by test), as a third implementation of the same encoding.

So the encoding is implemented twice, specified once, and core has neither half.

### 6.6 The module interface is trapped in the checker (`CORE.md` §6, `INTERCHANGE.md` §3)

`ModuleIface` — the interface `.d.rei` encodes, and the separate-compilation half of the same protocol — lives in `typing/typecheck` with unexported payload types (`adtDef`, `recordDef`, `ifaceDef`, `methodInfo`, `aliasDef`). The driver (`project.go`, `workspace.go`, `depresolve.go`) and the LSP therefore import the checker to orchestrate a build. It also carries `GoImportPath`, `GoPkgName` and `SamePackage`, the same fact/policy split as §6.3.

### 6.7 The import graph, once the above lands

`backend/codegen` imports `typing/types` and `syntax/strlit`. Both edges disappear with §6.1 and §6.2, at which point the layering is *enforced* rather than observed:

```
protocol      ir/types    ir/core → ir/types    ir/iface → ir/types    syntax/ast → base/token
phase         syntax/{lexer,parser}   frontend (checker private)   backend/codegen   ffi
rule          a protocol package imports no phase package;
              a phase package imports no other phase package.
```

A test asserting these edges is what keeps the decoupling from decaying, as `INTERCHANGE.md` §1's consumer-invariance law is what establishes it.
