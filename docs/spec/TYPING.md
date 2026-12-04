# rei — static semantics

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **static semantics** of **rei v1**: type well-formedness, capability entailment, subsumption, bidirectional typing rules for expressions, statements, patterns, and declarations, Maranget exhaustiveness, and place mutability.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

The judgments below operate over the surface IR (`SURFACE_IR.md`). Every program satisfying `⊢ P ok` (§11) elaborates deterministically to a well-formed core module (`ELABORATION.md`, `CORE_IR.md` §3) and satisfies the soundness guarantees of §13.

---

## 1. Notation

Judgments are written with premises above a horizontal bar and conclusion below:

```
    premise₁     premise₂
   ───────────────────────  (RULE-NAME)
        conclusion
```

Metavariables: `x` term variable; `a, b, k` type variable; `C` variant constructor; `D` nominal type (record, ADT, or foreign type); `I` interface; `m` method; `τ` monotype; `σ` polytype scheme; `e` expression; `p` pattern; `κ` capability; `θ` substitution; `ā` finite sequence. `[ā ↦ τ̄]` denotes simultaneous capture-free substitution.

Typing is **bidirectional** with two modes: **synthesis** `⇒` (compute a type) and **checking** `⇐` (verify against a pushed expected type).

---

## 2. Type and term grammar

```
τ ::= Int | Int8 | Int16 | Int32 | Int64                 (signed integers)
    | Uint | Uint8 | Uint16 | Uint32 | Uint64 | Byte     (unsigned integers and byte)
    | Float | Float32                                    (IEEE-754 floats)
    | String | Bool | Unit                               (primitives)
    | Dynamic                                            (boundary top type; PRELUDE.md §1.1)
    | Slice<τ> | Map<τ, τ> | Chan<τ>                     (built-in type constructors; PRELUDE.md §1.2)
    | (τ₁, …, τₙ)              (n ≥ 1)                   (tuples)
    | fn(τ₁, …, τₙ) -> τ                                 (functions)
    | &τ | &mut τ                                        (shared and mutable references)
    | D<τ̄>                                               (nominal record, ADT, or foreign type)
    | I<τ̄>                                               (interface type)
    | a                                                  (rigid type variable)

σ ::= ∀ā. Q ⇒ τ                                          (polymorphic scheme; top-level / static members)
Q ::= ∅ | Q, (a : K)                                     (declared parameter bounds)
K ::= {κ₁, …, κₙ}                                        (capability conjunction, written κ₁ + … + κₙ)
κ ::= Comparable | Ord | Eq | Hash | Show | Clone | I<τ̄> (built-in capability or applied interface)
```

Surface sugar forms (`|>`, `$`, `use`, `if let`, `lv op= e`, field punning) are typed via their elaboration rewrites (`ELABORATION.md` §3–§4). Transparent wrappers (`Paren`, `UnsafeExpr`) check and synthesize identically to their inner expression. Transparent `using` type aliases expand to their target types prior to unification and entailment (`MODULES.md` §6.2).

---

## 3. Contexts

```
Σ   package signature — all declared records, ADTs, interfaces, transparent aliases,
                        per-type method tables, derive sets, top-level function schemes,
                        and surfaced rei/Go imports (built in pass 1).
Ξ   rigid type variables in scope mapped to their declared capability sets (a : K).
Γ   lexical value environment — x : (τ, μ) with μ ∈ {imm, mut}. Local bindings are
                                monomorphic (τ); polymorphic schemes σ live solely in Σ.
```

---

## 4. Type well-formedness (`Σ; Ξ ⊢ τ ok`)

A type is well-formed when every referenced constructor or interface is known in `Σ`, type-argument arities match declared arities, and every type constructor's declared parameter bounds hold:

```
(a : K) ∈ Ξ                  D has params ā with bounds Q_D ∈ Σ
──────────── WF-Var          (Σ; Ξ ⊢ τᵢ ok)    Σ; Ξ ⊨ Q_D[ā ↦ τ̄]
Σ; Ξ ⊢ a ok                  ───────────────────────────────────── WF-Con
                             Σ; Ξ ⊢ D<τ̄> ok

Σ; Ξ ⊢ τ ok                  (Σ; Ξ ⊢ τᵢ ok)    Σ; Ξ ⊢ τ_r ok
────────────── WF-Ref        ─────────────────────────────── WF-Fn
Σ; Ξ ⊢ &μ τ ok               Σ; Ξ ⊢ fn(τ̄) -> τ_r ok
```

`Slice`, `Chan`, and tuples check congruently over their element types. `Map<k, v>` carries `Q_Map = (k : Comparable)` (`PRELUDE.md` §1.2), discharged uniformly through `WF-Con`. When `k` is a rigid variable, `WF-Con` requires `k : Comparable` (or `k : Ord`) in the enclosing declaration's `where` clause.

---

## 5. Capability entailment (`Σ; Ξ ⊨ τ : κ`)

Capability entailment decides whether type `τ` satisfies capability `κ` using exclusively declared assumptions in `Ξ` and declaration facts in `Σ`:

```
(a : K) ∈ Ξ    κ ∈ K                  baseCap(τ, κ)
──────────────────── E-Assm           ───────────── E-Base
Σ; Ξ ⊨ a : κ                          Σ; Ξ ⊨ τ : κ

Σ; Ξ ⊨ τ : Ord                        derive(D, κ) ∈ Σ  ∨  (κ = Comparable ∧ derive(D, Eq|Hash|Ord) ∈ Σ)
─────────────────────── E-OrdCmp      ──────────────────────────────────────────────────────────────────── E-Derive
Σ; Ξ ⊨ τ : Comparable                 Σ; Ξ ⊨ D<τ̄> : κ

κ ∈ {Comparable, Eq, Hash, Show, Clone}    (Σ; Ξ ⊨ τᵢ : κ)
────────────────────────────────────────────────────────── E-Tuple
Σ; Ξ ⊨ (τ₁, …, τₙ) : κ

I has params b̄    methods(τ) covers [b̄ ↦ σ̄] methodset(I)
──────────────────────────────────────────────────────── E-Iface
Σ; Ξ ⊨ τ : I<σ̄>
```

- **Built-in scalar facts (`baseCap`):**
  - Ordered scalars (`Int`, `Int8`, `Int16`, `Int32`, `Int64`, `Uint`, `Uint8`, `Uint16`, `Uint32`, `Uint64`, `Byte`, `Float`, `Float32`, `String`) satisfy all six built-in capabilities: `Comparable`, `Ord`, `Eq`, `Hash`, `Show`, `Clone`.
  - `Bool` and `Unit` satisfy `Comparable`, `Eq`, `Hash`, `Show`, `Clone`.
  - `Dynamic` satisfies zero capabilities.
- **Tuples (`E-Tuple`):** A tuple `(τ₁, …, τₙ)` satisfies a structural built-in capability (`Comparable`, `Eq`, `Hash`, `Show`, `Clone`) iff every element `τᵢ` satisfies it.
- **Derived capabilities (`E-Derive`):** Records and ADTs gain built-in capabilities via `derive(...)` (`SYNTAX.md` §9.1). Deriving `Eq`, `Hash`, or `Ord` also entails `Comparable`.
- **`derive(Ord)` field obligation:** Every field of a record or ADT declaring `derive(Ord)` must entail `Ord` under the type's own `where` bounds `Ξ` (enabling lexicographic comparator generation, `CODEGEN.md` §3).
- **Structural interface satisfaction (`E-Iface`):** `methodset(I)` is the union of `I`'s own method signatures and the instantiated method sets of all interfaces embedded by `I`. A concrete record/ADT `D<τ̄>` or another interface `J<ῡ>` satisfies `I<σ̄>` iff for every method in `[b̄ ↦ σ̄] methodset(I)`, the provider exposes a method of the same name, receiver kind, arity, and unifying parameter and result types. Speculative unification during satisfaction runs inside a transactional rollback (`Trial`) so failed checks leave inference metavariables untouched.

---

## 6. Subsumption and coercion (`Σ; Ξ ⊢ τ ⪯ τ'`)

```
                                    τ concrete or interface    Σ; Ξ ⊨ τ : I<σ̄>
────────────── C-Refl               ────────────────────────────────────────── C-Iface
Σ; Ξ ⊢ τ ⪯ τ                        Σ; Ξ ⊢ τ ⪯ I<σ̄>

τ resolved monotype (τ ∉ Var)
───────────────────────────── C-Dynamic
Σ; Ξ ⊢ τ ⪯ Dynamic
```

`C-Iface` includes structural satisfaction of imported Go interfaces by foreign types (`FFI.md` §3.2). Subsumption applies in checking positions via `Sub` (§7): function and constructor arguments, `let x: τ = e` initializers, assignments, `if`/`match` branches, and individual elements of a `Slice<τ>` literal (`C-Slice`). Composite types remain invariant (`Slice<D>` does not subsume to `Slice<I>`). Every non-identity subsumption elaborates to an explicit `coerce` node (`ELABORATION.md` §5.2).

---

## 7. Expression typing (`Σ; Ξ; Γ ⊢ e ⇒ τ` and `Σ; Ξ; Γ ⊢ e ⇐ τ`)

### 7.1 Subsumption bridge and numeric literal adaptation

```
Σ; Ξ; Γ ⊢ e ⇒ τ'    Σ; Ξ ⊢ τ' ⪯ τ            ℓ ∈ {IntLit, FloatLit}    fits(ℓ, τ)
───────────────────────────────── Sub         ──────────────────────────────────── C-NumLit
Σ; Ξ; Γ ⊢ e ⇐ τ                               Σ; Ξ; Γ ⊢ ℓ ⇐ τ
```

An integer literal synthesizes `Int` by default (`S-Lit`) and checks directly against any integral width (`Int`, `Int8`..`Int64`, `Uint`, `Uint8`..`Uint64`, `Byte`) via `C-NumLit`. A float literal synthesizes `Float` by default and checks directly against `Float` or `Float32`.

### 7.2 Synthesis rules

```
────────────────────── S-Lit          x : ∀ā. Q ⇒ τ ∈ Γ ∪ Σ    θ = [ā ↦ τ̄]    (Σ; Ξ ⊨ θQ)
Σ; Ξ; Γ ⊢ ℓ ⇒ defaultTy(ℓ)            ─────────────────────────────────────────────────── S-Var
                                      Σ; Ξ; Γ ⊢ x ⇒ θτ

Σ; Ξ; Γ ⊢ e_f ⇒ fn(τ₁,…,τₙ)->τ_r    (Σ; Ξ; Γ ⊢ eᵢ ⇐ τᵢ)
──────────────────────────────────────────────────────── S-App
Σ; Ξ; Γ ⊢ e_f(e₁,…,eₙ) ⇒ τ_r

(Σ; Ξ; Γ ⊢ eᵢ ⇒ τᵢ)                   Σ; Ξ; Γ ⊢ e ⇒ τ   deref(τ) = D<σ̄>   (f : τ_f) ∈ fields(D<σ̄>)
───────────────────────────── S-Tup   ──────────────────────────────────────────────────────────── S-Field
Σ; Ξ; Γ ⊢ (e₁,…,eₙ) ⇒ (τ₁,…,τₙ)       Σ; Ξ; Γ ⊢ e.f ⇒ τ_f

Σ; Ξ; Γ ⊢ e ⇒ τ   deref(τ) = (τ₀,…,τ_{n-1})   0 ≤ i < n
─────────────────────────────────────────────────────── S-TupleField
Σ; Ξ; Γ ⊢ e.i ⇒ τᵢ

Σ; Ξ; Γ ⊢ e ⇒ τ   deref(τ) = Slice<τ_e>   Σ; Ξ; Γ ⊢ e_i ⇐ Int
───────────────────────────────────────────────────────────── S-IndexSlice
Σ; Ξ; Γ ⊢ e[e_i] ⇒ τ_e

Σ; Ξ; Γ ⊢ e ⇒ τ   deref(τ) = Map<τ_k, τ_v>   Σ; Ξ; Γ ⊢ e_k ⇐ τ_k
──────────────────────────────────────────────────────────────── S-IndexMap
Σ; Ξ; Γ ⊢ e[e_k] ⇒ τ_v

Σ; Ξ; Γ ⊢ e ⇒ τ   deref(τ) = Slice<τ_e>   (Σ; Ξ; Γ ⊢ e_lo ⇐ Int)   (Σ; Ξ; Γ ⊢ e_hi ⇐ Int)
───────────────────────────────────────────────────────────────────────────────────────── S-RangeSlice
Σ; Ξ; Γ ⊢ e[e_lo? ..(=)? e_hi?] ⇒ Slice<τ_e>

Σ; Ξ ⊢ τ ok   Σ; Ξ; Γ ⊢ e ⇐ τ          Σ; Ξ; Γ ⊢ e ⇐ Dynamic   Σ; Ξ ⊢ τ ok
───────────────────────────── S-Asc    ─────────────────────────────────── S-Downcast
Σ; Ξ; Γ ⊢ (e : τ) ⇒ τ                  Σ; Ξ; Γ ⊢ as<τ>(e) ⇒ Option<τ>

Σ; Ξ; Γ ⊢ e ⇒ τ                        Σ; Ξ; Γ ⊢ e ⇒ τ   Γ ⊢ mutPlace(e)    Σ; Ξ; Γ ⊢ e ⇒ &μ τ
─────────────────── S-Ref              ───────────────────────────────── S-RefMut  ────────────── S-Deref
Σ; Ξ; Γ ⊢ &e ⇒ &τ                      Σ; Ξ; Γ ⊢ &mut e ⇒ &mut τ                   Σ; Ξ; Γ ⊢ *e ⇒ τ
```

### 7.3 Operators

Binary operators synthesize their operand type symmetrically (when either operand is a numeric literal, it checks against the other operand's synthesized type):

- **Arithmetic (`+`, `-`, `*`, `/`, `%`) and unary `-`:** Require a concrete numeric type (`IsIntegral(τ) ∨ IsFloating(τ)`), returning `τ`. Type variables are rejected.
- **Bitwise and shift (`&`, `|`, `^`, `<<`, `>>`):** Require a concrete integral type (`IsIntegral(τ)`), returning `τ`. Type variables are rejected.
- **Equality (`==`, `!=`):** Unify operands to `τ`, record capability obligation `Σ; Ξ ⊨ τ : Comparable`, and return `Bool`.
- **Relational (`<`, `<=`, `>`, `>=`):** Unify operands to `τ`, record capability obligation `Σ; Ξ ⊨ τ : Ord`, and return `Bool`.
- **Logical (`&&`, `||`) and unary `!`:** Check operands against `Bool` and return `Bool`.

### 7.4 Methods, associated functions, and UFCS

- **Instance dispatch (`e.m(ē)`):** Strips at most one reference layer from `e`'s type (`base = deref(ty(e))`):
  1. When `base` is a concrete record or ADT `D<σ̄>`, resolves `m` in `D`'s `impl` table. If `m` declares `&mut self` and `ty(e)` is a non-reference value, `e` must satisfy `mutPlace(e)` (§10). Substitutes `[ā ↦ σ̄]` for `D`'s parameters and instantiates any method-own type parameters `b̄` with fresh unification variables.
  2. When `base` is an interface `I<σ̄>`, resolves `m` in `methodset(I<σ̄>)`.
  3. When `base` is a rigid type variable `a`, resolves `m` in the instantiated method set of an interface bound `I<σ̄> ∈ Ξ(a)`.
  4. When `base` is a foreign Go type `pkg::T`, resolves `m` in `pkg::T`'s surfaced method table (`FFI.md` §3.2).
- **Static member scheme (`D::m`):** For an `impl` member `m` on `D<ā>` (with owner bounds `Q_D` and method-own unbounded parameters `b̄`):
  - Associated function (`RecvNone`): `∀ā, b̄. Q_D ⇒ fn(τ̄) -> τ_r`.
  - Instance method with `self` or `&self`: `∀ā, b̄. Q_D ⇒ fn(D<ā>, τ̄) -> τ_r`.
  - Instance method with `&mut self`: `∀ā, b̄. Q_D ⇒ fn(&mut D<ā>, τ̄) -> τ_r`.
  Both static calls `D::m(ē)` (UFCS) and first-class member values `D::m` instantiate this scheme directly.

### 7.5 Checking rules (`⇐`)

```
Σ; Ξ; Γ, p̄:τ̄ ⊢ e ⇐ τ_r                            D::C : fn(τ̄) -> D<σ̄>    (Σ; Ξ; Γ ⊢ eᵢ ⇐ τᵢ)
───────────────────────────────── C-Lam           ──────────────────────────────────────────── C-DotCon
Σ; Ξ; Γ ⊢ |p̄| e ⇐ fn(τ̄) -> τ_r                    Σ; Ξ; Γ ⊢ .C(ē) ⇐ D<σ̄>

Σ; Ξ; Γ ⊢ e_c ⇐ Bool   Σ; Ξ; Γ ⊢ b_t ⇐ τ   Σ; Ξ; Γ ⊢ e_e ⇐ τ
───────────────────────────────────────────────────────────── C-If
Σ; Ξ; Γ ⊢ if e_c b_t else e_e ⇐ τ

(Σ; Ξ; Γ ⊢ eᵢ ⇐ τ)   (Σ; Ξ; Γ ⊢ e_tail ⇐ Slice<τ>)?
─────────────────────────────────────────────────── C-Slice
Σ; Ξ; Γ ⊢ [ē, ..e_tail?] ⇐ Slice<τ>

Σ; Ξ; Γ ⊢ e_s ⇒ τ_s   (Σ; Ξ ⊢ pᵢ ⇐ τ_s ⊣ Γᵢ)   (Σ; Ξ; Γ, Γᵢ ⊢ gᵢ ⇐ Bool)?
(Σ; Ξ; Γ, Γᵢ ⊢ eᵢ ⇐ τ)   Σ ⊢ exhaustive(τ_s, arms)
────────────────────────────────────────────────────────────────────────── C-Match
Σ; Ξ; Γ ⊢ match e_s { p̄ if ḡ? -> ē } ⇐ τ
```

- **Closures:** When every parameter carries an explicit `: τᵢ` annotation, a closure also synthesizes `fn(τ̄) -> τ_r`; unannotated closure parameters require an expected `fn` type (`C-Lam`).
- **Constructors and records:** Positional variants require `C(ē)` matching arity; record variants `C { f: e, … }` and record literals `D { f: e, … }` require every declared field exactly once (except foreign Go structs, where omitted fields zero-initialize; `FFI.md` §3.1). Unapplied payload constructors `D::C` synthesize `fn(τ̄) -> D<σ̄>`. Contextual `.C` requires an expected ADT type (`C-DotCon`).
- **Conditional without `else`:** `if e_c b_t` unifies the expected type with `Unit` and checks `b_t ⇐ Unit`.

---

## 8. Statements and blocks (`Σ; Ξ; Γ ⊢ s ⊣ Γ'`)

```
Σ; Ξ; Γ ⊢ e ⇒ τ    Σ; Ξ ⊢ p ⇐ τ ⊣ Γ_p             Σ; Ξ; Γ ⊢ e ⇒ τ
───────────────────────────────────── Let         ─────────────────────────────────── LetMut
Σ; Ξ; Γ ⊢ (let p = e) ⊣ Γ ⊕ Γ_p                   Σ; Ξ; Γ ⊢ (let mut x = e) ⊣ Γ ⊕ {x:(τ, mut)}

Γ ⊢ mutPlace(lv)    Σ; Ξ; Γ ⊢ lv ⇒ τ    Σ; Ξ; Γ ⊢ e ⇐ τ
─────────────────────────────────────────────────────── Assign
Σ; Ξ; Γ ⊢ (lv = e) ⊣ Γ
```

- Annotated `let p : τ = e` checks `e ⇐ τ` in place of synthesis.
- `Γ ⊕ Γ'` updates `Γ` with lexical shadowing: re-declaring an in-scope name introduces a fresh independent binding that may have any type.
- A `Block` opens a nested lexical scope, threads its statements sequentially, and produces either its final un-terminated expression's type (`HasValue == true`) or `Unit` (`HasValue == false`).

---

## 9. Patterns and exhaustiveness

### 9.1 Pattern typing (`Σ; Ξ ⊢ p ⇐ τ ⊣ Γ_p`)

- **Wildcard (`_`)**: binds `∅` at any `τ`.
- **Variable (`x`)**: binds `{x : (τ, imm)}`.
- **Literal (`ℓ`)**: unifies `τ` with `ty(ℓ)` and binds `∅`.
- **As-pattern (`x @ p`)**: checks `p ⇐ τ ⊣ Γ_p` and binds `Γ_p ⊕ {x : (τ, imm)}`.
- **Or-pattern (`p₁ | … | pₙ`)**: checks each `pᵢ ⇐ τ ⊣ Γᵢ` and requires identical variable domain across all `Γᵢ` with unifying types.
- **Tuple (`(p₁, …, pₙ)`)**: requires `τ = (τ₁, …, τₙ)` and checks element-wise.
- **Constructor (`ConPat`)**: requires `τ = D<σ̄>`, checks positional or record-form sub-patterns against the instantiated variant fields, and resolves `ConRef`.
- **Record (`{ f, g: p }`)**: requires `τ = D<σ̄>` (a record), binding punned `f` directly and checking `p` against `g`'s instantiated field type; omitted fields act as wildcards.
- **Slice (`[p₁, …, pₖ, ..rest?]`)**: unifies `τ` with `Slice<τ_e>`, checks each `pᵢ ⇐ τ_e`, and binds `rest : (Slice<τ_e>, imm)` when named.

### 9.2 Deferred Maranget exhaustiveness and usefulness

Exhaustiveness obligations are recorded at each `match` and discharged once the enclosing function or method body finishes unification, ensuring scrutinee metavariables have resolved to concrete type constructors (an unsolved scrutinee metavariable is a static error).

Using Maranget's usefulness predicate `U(P, q)` over normalized pattern matrices (where guarded arms `p if g` are excluded from coverage):

1. **Exhaustiveness (error):** `match` is exhaustive iff `U(P, [_])` is false:
   - **ADTs:** finite constructor set consisting of all variants of `D` (recursively specialized over variant fields).
   - **Records and tuples:** single-constructor product types specialized over their fields/elements.
   - **`Bool`:** finite constructor set `{true, false}`.
   - **Scalars (`Int*`, `Uint*`, `Float*`, `String`, `Byte`), `Slice`, `Map`, `Chan`, interfaces, `Dynamic`:** open/infinite domains requiring an unguarded wildcard, variable binder, or `[..rest]` arm.
2. **Redundancy (warning):** Each unguarded arm `rᵢ` is tested against prior unguarded arms `P_{<i}`; if `U(P_{<i}, rᵢ)` is false, the compiler emits an unreachable-arm warning.

---

## 10. Places and mutability (`mutPlace`)

An expression `lv` is a **place**, and is **mutable** (`mutPlace(lv)`), inductively as follows:

- **Variable (`x`):** a place iff `x ∈ Γ`; mutable iff `Γ(x) = (_, mut)`.
- **Dereference (`*e`):** a place when `ty(e) = &μ τ`; mutable iff `μ = mut`.
- **Projection (`e.f`, `e.i`, `e[idx]`, `e[lo..hi]`):**
  - When `ty(e) = &μ τ` (implicit auto-dereference), `e.f` / `e.i` / `e[idx]` / `e[lo..hi]` is a place, and is mutable iff `μ = mut`.
  - Otherwise, it is a place iff `e` is a place, and is mutable iff `mutPlace(e)`.

Syntactic assignment (`lv = e`, `SYNTAX.md` §9.3) additionally restricts `lv` to `*? ident (.ident | [expr])*` (excluding tuple components `.0` and range slices `e[lo..hi]`), whereas `&mut e` accepts any mutable place including `&mut t.0` and `&mut s[lo..hi]`.

> **Note.** rei enforces **mutability control** without aliasing exclusivity: multiple `&mut τ` references to the same underlying allocation may coexist.

---

## 11. Declarations and package checking

Package checking proceeds in two passes across all `.rei` files in the package directory (`MODULES.md` §4):

1. **Pass 1 (Signature collection `Σ`):** Collects sibling `pub` surfaces, resolves `using` aliases and facade re-exports, collects records, ADTs, `derive` clauses, interfaces, `impl` method tables, and top-level function schemes, and validates constraint names, `derive(Ord)` field obligations, and forward type references.
2. **Pass 2 (Body checking):**
   - **Functions (`FnDecl`):** Type variables occurring in parameter types, result type, and `where` bounds become rigid variables in `Ξ`. Parameters bind as `imm` in `Γ`. The body checks against `τ_r`, followed by discharging accumulated capability obligations (`⊨`) and exhaustiveness obligations.
   - **Methods (`ImplDecl`):** Owner type parameters bind with the owner's `where` bounds in `Ξ`; method-own type parameters bind unbounded in `Ξ`. For record methods, `self` binds at `D<ā>`, `&D<ā>`, or `&mut D<ā>` per receiver kind; for ADT methods, `self` binds at the sealed interface value `D<ā>`.
   - **Interfaces (`InterfaceDecl`):** Validates that every embedded constraint names a known interface and that the embedding graph is acyclic.

---

## 12. Algorithmic realization (non-normative)

> **Note.** Polymorphism is rank-1 and top-level: schemes arise solely from annotated declarations, and local `let` bindings remain monomorphic (requiring zero let-generalization or value restriction). Instantiation (`S-Var`, static members, generic methods) replaces quantified variables with fresh union-find metavariables (`Meta`) and queues capability obligations, solved by occurs-checked first-order Robinson unification and discharged at the end of the enclosing declaration body.

---

## 13. Soundness guarantees

For every program `P` accepted by `⊢ P ok`, translation `⟦elaborate(P)⟧` (`CODEGEN.md`) guarantees:

1. **Go type preservation:** `⟦elaborate(P)⟧` is a valid, type-correct Go 1.27 program.
2. **Match totality:** No `default: panic("unreachable: non-exhaustive match")` emitted for an exhaustive `match` is reachable at runtime.
3. **Absence of rei-originated nil dereferences:** Every reference `&τ` / `&mut τ` points to a live allocation, and every nilable Go value entering through FFI is wrapped in `Option` (`FFI.md` §1, §4).
4. **Immutable reference integrity:** Writes through shared `&τ` references or immutable `let` bindings are rejected statically (`CORE_IR.md` §3.1).
