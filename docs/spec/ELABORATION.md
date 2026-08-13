# rei — elaboration

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines **elaboration**: the transform that reads the surface IR (`SURFACE_IR.md`) and writes the core IR (`CORE_IR.md`). It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

Elaboration is the first of the two transforms that carry a program from its syntax to its meaning:

```
source ──parse──▶ surface IR ──elaborate(⇝)──▶ core IR ──translate(⟦·⟧)──▶ Go
                  SURFACE_IR.md                CORE_IR.md
```

`parse` is `SYNTAX.md`; `translate` is `CODEGEN.md`; `elaborate` is this document.

The two abstract syntaxes divide one job: the surface IR keeps **what was written**, core keeps **what it means** (`SURFACE_IR.md`, opening table). Elaboration is where that difference is made — the whole of it, once. Every surface form is either mapped to a core node, removed, or replaced by a combination of core nodes, and this document is the complete account of which.

**Notation.** `e ⇝ e'` is an elaboration step, written over surface forms; a form on the right of `⇝` is elaborated in turn. `D`, `C`, `f`, `m`, `p`, `lv`, `τ` are as `TYPING.md` §1. Core node names are `CORE_IR.md` §1's.

---

## 1. The transform

```
elaborate : surface module × Σ  ⇀  core module
```

Elaboration is **type-directed**: it consults the static semantics (`TYPING.md`) and is defined exactly where they succeed. If `⊢ P ok` (`TYPING.md` §11) then `elaborate(P)` is defined and satisfies `CORE_IR.md` §3; a program the static semantics rejects has no core form, and so no meaning.

It must be type-directed, because its inputs cannot be resolved without types. A contextual `.C` takes its owning type from the expected type; an auto-`&mut` takes its form from the receiver's type; an operator's representation depends on whether its operand type carries the operation natively. Nor may any of these be deferred past it: core admits no unsolved type (`CORE_IR.md` §2.2.1) and no unresolved name (`CORE_IR.md` §3.1).

Elaboration is also the last point at which a diagnostic can quote source. Positions live on the surface IR alone (`SURFACE_IR.md` §2.1), so every error a rei program can provoke is reported from here or earlier, naming what the programmer wrote — `f $ x`, not its expansion.

---

## 2. The map

Every surface form of `SYNTAX.md` §9 appears below exactly once. **Removed** means the form denotes its operand and contributes no node of its own.

### 2.1 Expressions

| surface (`SYNTAX.md` §9.4, §8) | core (`CORE_IR.md` §1.2) |
|---|---|
| `Literal` | `lit(κ_ℓ, ν)` — decoded (§6.3) |
| `Path` to a value, function, or associated function | `var(sym, ⟨τ̄⟩)` |
| `Grouped` `( e )` | **removed** — `e` |
| ascription `(e : τ)` | **removed** — `e`, checked against `τ` |
| `TupleLit` | `tuple(ē)` |
| `SliceLit` | `slicelit(ē, e_tail?)` |
| `RecordLit` | `record(f̄i)` — declared order (§6.4) |
| `RecordUpd` | `recordupd(e, f̄i)` — declared order (§6.4) |
| `Closure` | `lam(x̄:τ̄, e)` |
| `MatchExpr` | `match(e, ār)` |
| `IfExpr`, condition form | `if(e_c, e_t, e_e)` (§3.5) |
| `IfExpr`, `if let` form | `match(e, ār)` (§3.4) |
| `UnsafeExpr` | **removed** — its block (§3.2) |
| `Downcast` | `downcast(τ, e)` |
| `Constructor`, applied | `con(cref, ē)` — declared order (§6.4) |
| `Constructor`, niladic | `con(cref, ·)` (§3.6) |
| `Constructor`, unapplied, arity > 0 | `lam(x̄:τ̄, con(cref, x̄))` (§3.6) |
| `Block` | `block(s̄, e?)` |
| `Call` | `app(e_f, ē, ⟨τ̄⟩)` |
| `Call` of a member of an imported Go package | `foreigncall(path, g, ē, variadic?)` (`FFI.md` §2) |
| `Index` | `index(e, e_i)` |
| `Slice` | `slice(e, e_lo?, e_hi?, incl?)` |
| `Field` | `select(e, f)` |
| `TupleField` | `tuplefield(e, i)` |
| `Method`, and the uniform call `D::m(e, ē)` | `dispatch(e_r, m, ē, ⟨τ̄⟩)` (§3.7) |
| unary `-` `!` `*` `&` `&mut` | `unary(⊙, e)` |
| binary `⊗` the target has natively on the operand type | `binary(⊗, e₁, e₂)` |
| binary `⊗` provided by a capability | `app` / `dispatch` to that method (§6.5) |
| `\|>` | the call it pipes into (§3.3) |
| `$` | the call it applies (§3.3) |

Two core expressions have **no** surface form: `coerce`, inserted by §5.2, and — as a use rather than a node — the `⟨τ̄⟩` instantiation vector, solved by §6.6.

### 2.2 Statements

| surface (`SYNTAX.md` §9.3) | core (`CORE_IR.md` §1.3) |
|---|---|
| `LetStmt` `let p = e` | `let(p, imm, e)` |
| `LetStmt` `let mut x = e` | `let(bind(x), mut, e)` |
| `UseStmt` | an `app`/`dispatch` whose last argument is a `lam` (§4) |
| `AssignStmt` `lv = e` | `assign(lv, e)` |
| `AssignStmt` `lv op= e` | `assign(lv, binary(⊗, lv, e))` (§3.8) |
| `Expr` in statement position | `exprstmt(e)` |

A `let`'s optional annotation is a checking position, not a node: `let p : τ = e` checks `e` against `τ` and contributes nothing beyond the types the bound pattern carries.

### 2.3 Patterns

| surface (`SYNTAX.md` §9.5) | core (`CORE_IR.md` §1.4) |
|---|---|
| `_` | `wild` |
| `Literal` | `litpat(κ_ℓ, ν)` — decoded (§6.3) |
| `lowerIdent` | `bind(x)` |
| `ConPath` pattern, positional or record-form | `conpat(cref, p̄)` — declared order (§6.4) |
| `RecordPat` | `recordpat(f̄p)` — puns expanded (§3.9) |
| tuple pattern | `tuplepat(p̄)` |
| slice pattern | `slicepat(p̄, p_tail?)` |
| or-pattern | `orpat(p̄)` |
| as-pattern | `aspat(x, p)` |

A **record-form constructor** pattern is a `conpat`, not a `recordpat`: the constructor tag is what a `match` dispatches on, and `recordpat` carries none. `recordpat` is the pattern of a record *type*.

### 2.4 Declarations

| surface (`SYNTAX.md` §9.1) | core (`CORE_IR.md` §1.1) |
|---|---|
| `FnDecl` | `fn(stem, χ, f, ā, x̄:τ̄, τ_r, b)` |
| `TypeDecl` with a `SumBody` | `type(…, sum(v̄), derives)` |
| `TypeDecl` with a `RecordBody` | `type(…, record(f̄ld), derives)` |
| `TypeDecl` with a `Type` body | `type(…, newtype(τ), derives)` |
| `InterfaceDecl` | `interface(stem, χ, I, ā, ῑ, m̄σ)` |
| `ImplDecl` | `impl(stem, D, m̄)` |
| `UsingDecl` of a type | `alias(stem, χ, N, ā, τ)` |
| `UsingDecl` of a value | `reexport(stem, χ, N, e)` |
| `Import` | `import(path, alias?)` |

The export level `χ` is computed from `pub` and the declaring file (`MODULES.md` §6); the defining file stem is recorded on every declaration (`CORE_IR.md` §1.1). `foreigntype` (`CORE_IR.md` §1.6) has no surface form: it is synthesized by §6.7.

---

## 3. Sugar elimination

Each rewrite below removes a surface form that `CORE_IR.md` §1.2–§1.4 has no node for. Their absence downstream is therefore structural.

### 3.1 Grouping and ascription

```
( e )   ⇝  e
(e : τ) ⇝  e          checked against τ (TYPING.md §7, S-Asc)
```

An ascription is the only way to supply a type argument that inference cannot recover (`SYNTAX.md` §7a). It is consumed here: the type it names survives as the type its operand carries, never as a node.

### 3.2 `unsafe`

```
unsafe { s̄ }  ⇝  { s̄ }
```

The marker signals intent and adds no typing and no runtime of its own in v1 (`TYPING.md` §2).

### 3.3 Pipes and low-precedence application

```
x |> f(ā)  ⇝  f(x, ā)
x |> f     ⇝  f(x)
f $ x      ⇝  f(x)
```

`|>` is left-associative, so `x |> f |> g ⇝ g(f(x))`; `$` is right-associative, so `f $ g $ x ⇝ f(g(x))` (`SYNTAX.md` §8). When the piped-into head is a method, the result is a `dispatch` by §3.7.

### 3.4 `if let`

```
if let p = e { a } else { b }  ⇝  match e { p -> a, _ -> b }
if let p = e { a }             ⇝  match e { p -> a, _ -> () }
```

The `else`-less form is well-typed only at `Unit`, as §3.5.

### 3.5 `if` without `else`

```
if e { a }  ⇝  if e { a } else { () }
```

`CORE_IR.md`'s `if(e_c, e_t, e_e)` has three operands and `K-If` requires both branches at the node's type, so a missing alternative is supplied here as the unit literal. A one-armed `if` is therefore well-typed exactly when its consequent is `Unit`.

### 3.6 Constructors

A **contextual** constructor takes its owning type from the expected type, which `TYPING.md` §7 (`C-DotCon`) has determined:

```
.C(ē)  ⇝  D::C(ē)
```

A **bare** constructor is the prelude case of the same rewrite (`SYNTAX.md` §7d). After it, every constructor is qualified, and its representation depends on whether it is applied:

| written | core |
|---|---|
| `D::C(ē)`, or `D::C { f: e, … }` | `con(cref, ē)`, arguments in declared field order |
| `D::C` where `C` is niladic | `con(cref, ·)` |
| `D::C` where `C` has arity n > 0, unapplied | `lam(x̄:τ̄, con(cref, x̄))` |

The last row is eta-expansion: a constructor used as a first-class function value (`slice::map(Shape::Circle)`, `SYNTAX.md` §7d) becomes the closure that applies it, so core needs no node for a partially-named constructor.

### 3.7 Uniform function call

A method called on the type is the same node as a method called on a value (`TYPING.md` §7):

```
D::m(e, ē)  ⇝  e.m(ē)  ⇝  dispatch(e, m, ē, ⟨τ̄⟩)
```

An **associated function** — a member of `D` declared with no receiver — is not a method call: `D::f(ē)` is an `app` of the `var` that names it.

### 3.8 Compound assignment

```
lv op= e  ⇝  lv = lv op e
```

The place denoted by `lv` is evaluated once. The right-hand side elaborates as any other binary operator does (§2.1): natively to `binary`, or by capability to a call.

### 3.9 Punning

A record field or field pattern written in the shorthand form is expanded:

```
{ …, f, … }        ⇝  { …, f: f, … }              (record literal or update)
{ …, f, … }        ⇝  recordpat(…, fieldpat(f, bind(f)), …)   (pattern)
```

The surface IR records punning as a distinct fidelity field (`SURFACE_IR.md` §2.3); core carries the expansion only.

---

## 4. `use`

`use p₁,…,pₙ <- CALL`, followed by the rest of its enclosing block `k`, elaborates by passing `k` to `CALL` as a trailing closure argument:

```
use p̄ <- f(ā)
k                 ⇝     f(ā, |p̄| { k })
```

This is the meaning of the form, and it is the only meaning: the block's remainder becomes the continuation, and nothing about `f` is assumed. The static requirements `SYNTAX.md` §10 states — that a `use` is not its block's last statement, and that `CALL`'s final parameter is a closure `fn(τ₁,…,τₙ) -> β` with `β` the block's result type — guarantee that `k` exists and that the rewrite type-checks.

`CODEGEN.md` §5 specializes a **recognized** combinator to an early return. That is a code-generation choice over the core this rewrite produces, with the same meaning; elaboration emits the call and the closure in every case.

> **Note.** rei has no implicit error-type widening. On the error path the error type must already match the enclosing `Result`'s; convert with `result::map_err` where it differs.

---

## 5. Insertions

Elaboration adds nodes the programmer did not write, wherever the target's semantics or core's well-formedness requires them to be explicit.

### 5.1 Auto-reference and auto-dereference

A method call whose receiver kind differs from its receiver's type is wrapped to match: `&e`, `&mut e` or `*e` (`TYPING.md` §10). A `&mut` receiver requires the receiver to be a mutable place, which `TYPING.md` §10 has checked.

A projection whose base is a reference dereferences it:

```
e.f  ⇝  (*e).f            when e : &τ or &mut τ
```

and likewise for `e[i]`, `e[lo..hi]` and `e.n`. This is not cosmetic. `TYPING.md` §10's `mut(lv)` reaches a reference only through its `*lv'` case, so a write like `c.value = …` on `c : &mut Counter` is well-formed core **only** as `(*c).value = …`; without the dereference the write appears to be to the immutable binding `c`. Making it explicit is what lets `CORE_IR.md` §3.4 decide the write rather than defer it to Go, which — having no immutable reference — accepts either form.

### 5.2 Coercion

Every implicit conversion becomes a node (`CORE_IR.md` §1.5). An inserted `coerce(e)` carries the target type, and is emitted for:

- **`Dynamic` boxing** — a value in a position expecting `Dynamic` (`FFI.md` §6).
- **Interface widening** — a value in a position expecting an interface it structurally satisfies (`TYPING.md` §6, `C-Iface`).
- **FFI nil-wrapping** — a Go value marshaled into its rei shape (`FFI.md` §4).

Subsumption is reached only in checking positions (`TYPING.md` §6), so the set of places an insertion can occur is exactly the set of checking positions: an argument, an assignment's right-hand side, a branch of an `if`/`match`, and each element of a slice literal.

---

## 6. Resolution and normalization

The remaining differences between the two representations are decisions, not rewrites. Each is settled here, and `CORE_IR.md` §3.1 states the resulting invariant.

**6.1 Names.** Every identifier and every `::` path becomes a `symbol` carrying its kind `ς`, and — for a cross-module reference — the rei module path of its origin (`CORE_IR.md` §1.2). Resolution is `MODULES.md` §5. The `::`/`.` distinction the surface IR records (`SURFACE_IR.md` §2.3) is consumed: it selects the namespace to resolve in, and core keeps no flag for which was written.

**6.2 Constructors and fields.** Every constructor occurrence becomes a `conref` naming a declared variant of a declared type; every projection names a declared field of its receiver's type.

**6.3 Literals.** Every literal is decoded to a value of its kind (`CORE_IR.md` §1.7). Escape decoding, raw strings, digit separators, radix prefixes and range validation are discharged here and in lexing; core holds no source text. A builtin whose meaning depends on the raw lexeme — splitting a format literal at its interpolation holes — performs that split here and represents the result structurally, because no consumer of core can read a lexeme (`SURFACE_IR.md` §2.4).

**6.4 Field order.** A record literal, a record update, a record-form constructor application, and a record-form constructor pattern are all reordered into the **declared** order of their type's fields. A record-form constructor thereby becomes positional, and `K-Con`/`K-Record` (`CORE_IR.md` §3.3) can check by position.

**6.5 Operators.** An operator the target has natively on the operand type becomes `binary`; any other becomes an `app` or `dispatch` to the capability method that provides it (`CORE_IR.md` §3.3, `K-Binary`). This is where `TYPING.md` §13's Go-typeability obligation is discharged for operators.

**6.6 Types.** Every node is annotated with its solved type, and every generic reference carries its instantiation `⟨τ̄⟩`, either fully solved or explicitly `elided` (`CORE_IR.md` §2.3). A type still holding solver state at this boundary is a failure of elaboration, reported against surface syntax. Alias uses are expanded to their targets (`CORE_IR.md` §2.2.5), while the `alias` declaration itself survives so an importing package can be shown it.

**6.7 Imported shapes.** For each type of another rei package that this module constructs, matches, or derives over, a `foreigntype` recording that type's shape is added to the module (`CORE_IR.md` §1.6), so that translation needs no access to the defining package's source.
