# rei — intermediate representations (surface · core · Go)

> **Status: non-normative.** This is a companion design document. The pipeline it
> describes is defined **normatively** in `docs/spec/DYNAMICS.md` §1 (elaboration) and
> §2–§5 (translation); where this document and the spec disagree, the spec governs. This
> document adds what the spec does not: the **core tree as a data structure** (its node
> inventory) and the **rationale** for materializing core as a tree rather than as
> side-tables.

The compiler is a sequence of three representations connected by two total transforms:

```
surface AST ──elaborate(⇝)──▶ core (typed) ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
```

Each representation has exactly one job, and shrinks the language it speaks:

| Representation | Package | Job | Keeps |
|---|---|---|---|
| **surface AST** | `syntax/ast` (bootstrap: `bootstrap/ast`) | **fidelity** — what the user wrote | all sugar: `\|>`, `$`, `if let`, `use`, `unsafe`, ascription, parens, field punning, contextual `.C`, the `::`/`.` distinction |
| **core** | `syntax/core` (bootstrap: `bootstrap/core`) | **uniformity** — one meaning per construct, every choice resolved | a small typed calculus; no sugar; every node carries its `types.Type` |
| **Go AST** | `go/ast`, built by `codegen` | **target** | Go |

The surface tree exists because the **LSP** must reason about source exactly as written:
go-to-definition on `pkg::item` must know it was a path, and hover/semantic tokens must
see the sugar (`|>`, `use`, contextual constructors) rather than its desugaring. So sugar
and the surface namespacing **must** survive into the tree the front-end tooling consumes.

The core tree exists because **everything past type-checking wants the smallest language
it can get**. Type-checking, exhaustiveness, code generation, and any future analysis each
pattern-match over the tree; every surface form they must handle is a cost paid at every
such site. Core pays that cost once, in `elaborate`.

---

## 1. Why core is a *reified tree*, not side-tables

rei already *has* a core — DYNAMICS.md §1 names it — but the implementation has so far
approximated it with **side-tables** hung off the surface tree (`sema.Info`) rather than a
distinct tree. Every field of `Info` is a fact about an *elaborated* node, keyed by a
pointer back into the *surface* node:

| `sema.Info` field | What it records | In a core tree it is… |
|---|---|---|
| `Types: map[ast.Expr]Type` | the type of every expression | a `ty` field **on every node** |
| `Apps: map[*ast.Binary]Expr` | `f $ x` → its real call | the node simply **is** `App` |
| `Pipes: map[*ast.Pipe]Expr` | `x \|> f` → its real call | the node simply **is** `App` |
| `Uses: map[*ast.UseStmt]*UseInfo` | `use p <- f(ā)` → call + closure | an `App` whose last arg is a `Lam` |
| `Cons: map[ast.Node]*ConRef` | resolved variant (esp. contextual `.C`) | `Con { variant }` holds the ref |
| `Idents: map[*ast.Ident]IdentInfo` | how a name resolved | `Var { sym }` holds the symbol |
| `CallTypeArgs: map[ast.Node][]Type` | a generic call's instantiation | `App { ty_args }` |

This is a **split-brain**: the program's meaning is recorded twice — once as surface
structure, once as a parallel map — and two passes (`sema` writes, `codegen` reads) must
agree on pointer identity for every node. It violates the project's single-source-of-truth
rule, and it forces `codegen` to *join* maps against the tree on every node it lowers.

Reifying core deletes the side-tables: the facts become **structure**, queried by walking
the tree. `elaborate` is then the single place desugaring and resolution live, `codegen`
becomes a total fold with no `Info` lookups, and core is independently **lint-checkable**
(see §5). "Add a core AST" therefore means *close the spec/impl gap*, not invent a layer.

---

## 2. The core node set

Core reuses the existing semantic types (`typesys`, `types.Type`) for annotations — there
is **no second type syntax**. `using` aliases are expanded, modules are resolved, and
`&`/`&mut` collapse (both erase to `*T`, DYNAMICS.md §2). Every core expression carries its
`ty: Type`.

**Expressions** (≈18 nodes vs. the surface tree's ~30; the survivors are simpler):

```
// every node also carries  ty: Type
Var        { sym }                         // resolved: local | param | top-fn | ctor-value | builtin
Lit        { kind, lit }
Tuple      { elems }
SliceLit   { elems, tail? }                // a Slice literal [e, …, ..tail?]
Slice      { recv, lo?, hi?, inclusive }   // range sub-slice recv[lo..hi] (Slice only)
Unary      { op, x }                       // - ! *  &     ← auto-ref/deref inserted here
Binary     { op, l, r }                    // ONLY operators Go has natively on this type
App        { fn, args, ty_args }           // THE call node
Dispatch   { recv, method, args, ty_args } // dynamic interface/ADT method dispatch
Index      { recv, index }
Field      { recv, name }                  // value projection ONLY (no path flag)
TupleField { recv, index }
Lam        { params, body }                // closures — both surface forms unified
Match      { scrutinee, arms }
If         { cond, then, else_ }           // condition form only
Con        { variant, args }               // resolved variant; args in declared field order
Record     { ty, fields }                  // fields in declared order
RecordUpd  { base, fields }
Downcast   { ty, x }                       // as<T> — a genuine runtime operation
Coerce     { x, to }                       // Dynamic-box / FFI nil-wrap — DYNAMICS.md §6, made explicit
Block      { stmts }                       // block-as-value (codegen result-placement)
```

**Statements:** `Let { pat, init }`, `Assign { lvalue, value }` (op is always `=`),
`ExprStmt`. `UseStmt` does not exist in core. `mut` is erased (a static check; Go bindings
are all assignable).

**Patterns:** the algebraic set is kept but **resolved** — a constructor pattern's owner is
always qualified, puns are expanded. (A heavier, more uniform alternative is to compile
`match` to a decision tree so core patterns reduce to *test + bind* primitives; deferred
past v1.)

**Declarations:** `FnDecl`, `TypeDecl` (record/ADT), `InterfaceDecl`, `ImplDecl` — mirrors
the surface decls but normalized (alias decls already expanded; bounds attached as resolved
`types.Con`). Per DYNAMICS.md §3 methods *translate* to shared free functions; whether that
normalization happens in `elaborate` or in `translate` is an implementation choice and is
deliberately left to the codegen author.

---

## 3. What collapses at elaboration

The entire sugar layer is **removed** — deleted, not relocated to a map:

| Surface form | Core form |
|---|---|
| `x \|> f(ā)`, `f $ x` | `App` (DYNAMICS.md §1) |
| `use p̄ <- f(ā)` then `k` | `App(f, [ā, Lam(p̄, k)])` |
| `if let p = e { a } else { b }` | `Match(e, [p → a, _ → b])` |
| `lv op= e` | `Assign(lv, Binary(op, lv, e))` |
| `( e )`, `(e : τ)`, `unsafe { … }` | the inner node (all transparent) |
| contextual `.C` / bare `C` constructor | `Con { variant }` with the owner resolved |
| `recv::m` vs `recv.m` (the `path: Bool` flag) | a `Var`/`App` (path) vs `Field`/`Dispatch` (projection) — **the flag vanishes** |
| field punning `{ x }` | `{ x: x }` |
| `e.m(ē)` static vs. dynamic | `App(m_freefn, [e, ē])` vs. `Dispatch(e, m, ē)` (DYNAMICS.md §3) |
| `==` / `<` on a derived-`Eq`/`Ord` type | `Dispatch`/`App` to the capability method; **`Binary` is only for native Go ops** |

---

## 4. The elaboration boundary

`elaborate` is **type-directed** (it consults the rules in `STATICS.md`) and is the *only*
pass that may both read the surface tree and emit core:

```
elaborate : surface.Module × Resolver → core.Module
```

It performs six jobs — each is a `sema.Info` table or a `codegen` branch in today's design:

1. **Name resolution** — every identifier / `::`-path → a `Symbol`; the `.` vs `::`
   namespaces disambiguated. *(absorbs `Idents`, the `path` flag)*
2. **Type inference & checking** — annotate every node with `types.Type`; ascriptions
   consumed. *(absorbs `Types`)*
3. **Sugar removal** — pipes, `$`, `use`, `if let`, compound assignment rewritten.
   *(absorbs `Pipes`, `Apps`, `Uses`)*
4. **Coercion insertion** — auto-`&`/`&mut`/`*`, `Dynamic` boxing, FFI nil-wrapping made
   explicit as `Unary` / `Coerce` nodes.
5. **Dispatch resolution** — static call → `App(freefn)`, dynamic → `Dispatch`; operators →
   a native `Binary` or a capability call.
6. **Normalization** — record/constructor fields → declared order; alias types expanded.
   *(absorbs `Cons`, `CallTypeArgs`)*

Type-directed sugar is *why* this must run **at** type-checking and not before it: `.C`'s
owner comes from the expected type, `use`'s early-return form depends on the combinator's
`Result`/`Option` type, and method receivers need their resolved type to insert auto-ref
(DYNAMICS.md §1, §5). Elaboration is therefore the GHC shape — *typecheck the rich tree,
emit the small one* — never *desugar then typecheck*.

**Diagnostics still quote source.** Errors are emitted here, against the surface spans
carried on each surface node, so a message names `f $ x`, never its desugaring.

---

## 5. Invariants and core-lint

Because core is self-contained and typed, it can be **re-verified** independently of the
elaborator that produced it (cf. GHC `-dcore-lint`). A `core.Lint` pass checks:

- **No sugar.** No node is a `\|>`, `$`, `use`, `if let`, ascription, paren, `unsafe`, or a
  contextual/bare constructor — these have no core representation, so their absence is
  structural, not a convention.
- **Fully typed.** Every node has a `ty`; every `App`/`Dispatch` is type-consistent with
  its callee; every `Con`/`Record` matches its declared field shape.
- **Resolved.** Every `Var` names a bound `Symbol`; every `Con` names a real variant.

The translation soundness obligations (DYNAMICS.md §8 — Go-typeability, totality, no
nil-deref, sugar-preservation) are properties of `translate` over **lint-clean** core.

---

## 6. Bootstrap correspondence

The rei-authored self-host mirrors the Go compiler's representations one-for-one:

| Go compiler | rei bootstrap | Role |
|---|---|---|
| `syntax/ast` | `bootstrap/ast/ast.rei` | surface AST (ADTs + `Option` in place of Go interfaces / nils / presence flags) |
| `syntax/core` | `bootstrap/core/core.rei` | core calculus (this document, §2) |
| `codegen` (`go/ast`) | `bootstrap/codegen` | `translate` |

The surface tree is the fidelity layer under either the side-table or the reified-core
design, so `bootstrap/ast/ast.rei` is a clean *surface* AST regardless; `bootstrap/core`
is its desugared, typed companion.
