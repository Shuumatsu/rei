# rei — type system & checker

> **Status: deprecated — an early discussion draft, kept for history.** It is not a design document, it was never normative, and it is not maintained. The language is defined by [`docs/spec/`](../spec/README.md) and the compiler is described by [`docs/compiler/`](../compiler/README.md); where this draft disagrees with either, assume it is wrong. See [`README.md`](README.md).

---

An early readable account of the type system: inference, declared bounds, subsumption,
exhaustiveness, mutability/no-nil, interfaces, and the codegen-facing type→Go mappings.
The rules themselves are `docs/spec/TYPING.md`; the type mapping is
`docs/spec/CODEGEN.md` §2.

Notation: `Γ` is the typing environment; `synth(Γ, e) = T` is type **synthesis**
(infer a type), `check(Γ, e, T)` is type **checking** (verify `e` has expected `T`).
`unify(A, B)` is first-order unification with occurs-check. Metavariables (unknowns)
are written `?a`; rigid/quantified variables `a`.

---

## 1. Shape of the system

A small, predictable core — **not** full Hindley–Milner, and deliberately less:

- **Bidirectional** checking (synth ⇄ check) layered on **unification**.
- **No generalization step.** Because top-level signatures are mandatory (`DESIGN.md`
  §4) and locals are monomorphic, the checker never *infers* a polymorphic scheme — it
  only **instantiates** annotated schemes and **unifies** monomorphic types. This
  removes the hardest, most error-prone part of HM (let-generalization + the value
  restriction) outright.
- **No general subtyping.** Types unify by equality. The *only* non-identity relation
  is **interface assignability** (§6, Go's structural rule), and it fires only in
  checking mode against a known expected type — never via inference/joins.
- **Declared qualifications (Rust-style).** *Every* bound on a type variable (`Ord`,
  interfaces, even `Comparable` for a `Map` key) is written in a `where` clause, checked
  at call sites, and emitted as a Go generic constraint (§5). Nothing is inferred or
  implied — using a capability you didn't declare is an error that names the fix.

So the engine is: *instantiate + unify + bidirectional subsumption*, plus declared-bound
checking. That is the whole thing — no generalization, no subtype inference, no
constraint inference.

---

## 2. Internal types

```
T ::= Int | Float | String | Bool | Byte | Unit          -- primitives
    | Slice<T> | Map<T, T> | (T, …, T)                     -- builtins, tuples
    | fn(T, …) -> T                                       -- functions
    | &T | &mut T                                         -- references
    | C<T, …>                                             -- nominal: record / ADT / interface ctor C
    | a                                                   -- rigid type variable (quantified)
    | ?a                                                  -- metavariable (unification unknown)

Scheme ::= ∀ a… . Q => T                                 -- only at top-level decls
Q      ::= set of constraints on the a…  (see §5)
```

Nominal type constructors (`C`) carry an identity (which declaration introduced them),
so `Timeout` from module `net` ≠ a different `Timeout` elsewhere. Records, ADTs,
and interfaces are all nominal **as types** — an interface name has identity for
unification. Whether a *concrete* type satisfies an interface, however, is **structural**:
decided by method set, not by any declaration (§9).

A top-level `fn` signature is read directly as a `Scheme`: every lowercase type name
becomes a quantified `a`; the `Q` comes from the declared `where` bounds (§5). The body
is checked with the `a…` as **rigid** types.

---

## 3. Bidirectional rules (the important cases)

`check(Γ, e, T)` defaults to `unify(synth(Γ, e), T)` *subsumed* (§6) — but several
forms must be **checked**, because synthesis alone is ambiguous:

| Form | Mode | Rule |
|---|---|---|
| literal, `x`, `f(a…)`, `e.field`, `e.m(a…)` | synth | usual; `x` **instantiates** its scheme with fresh `?a` |
| closure `\|p\| body` | check vs `fn(A…)->B` | bind `p:A…`, `check(body, B)` |
| closure (no expected type) | synth | params get `?a`; body synthesized; `?a` must be pinned by use, else **error: annotate** |
| `.Variant(args)` (leading dot) | check only | expected type gives the owning ADT; resolve, check args against field types |
| `Type.Variant(args)` | synth | owning type explicit |
| bare `Ok/Err/Some/None` | synth (partial) | `None : Option<?a>`, `Ok(x) : Result<T, ?e>` — leaves `?` to be pinned by check/unify or ascription |
| `match`, `if` | check vs `T` | every branch `check(·, T)`; in synth, all branches synth and **unify** |
| `[e…]` list literal | check vs `Slice<T>` preferred | else synth from elements (must unify) |
| `(e₁,…,eₙ)` tuple (n≥2) | synth (or check vs `(T₁,…,Tₙ)`) | componentwise; result `(synth e₁, …, synth eₙ)` |
| record `R{f:v…}` / update `{..b, f:v}` | synth | literal: fields checked vs `R`'s declared types; update: `b:R`, overrides checked, result `R` |
| `(e : T)` ascription | — | `check(e, T)`, result `T` |
| `&e`, `&mut e` | synth | `&T` / `&mut T` from `synth(e)`; `&mut` requires a mutable place (§8) |

**No-expected-type ambiguity is an explicit, local error**, not a silent default —
e.g. `let x = None` with no further use → "cannot infer type of `None`; add `: Option<…>`".
Mandatory signatures mean this is rare and always has a precise span.

---

## 4. Instantiation & unification (no generalization)

- **Instantiate** `∀ a… . Q => T` at a use site: substitute each `a` with a fresh `?a`,
  and register `Q[a := ?a]` as pending constraints on those metavars.
- **Unify** as usual; `unify(?a, T)` binds `?a := T` after occurs-check. Unifying two
  rigid `a`, `b` succeeds only if identical. Unifying `&T`/`&mut T` is invariant in `T`
  and in mutability (`&T` ≠ `&mut T`).
- **Locals are monomorphic**: a `let`-bound value is *not* generalized, so using it at
  two incompatible types is a unify error (the documented restriction — make it a
  top-level `fn` to be generic).
- There is **no** generalization pass and therefore no value-restriction concern.

---

## 5. Constraints & bounds (declared, Rust-style)

Bounds are **declared** with a `where` clause — the checker does **not** infer them
from body usage. It *checks* a declared bound is satisfied at each call site and
*emits* the matching Go type-param constraint; it never guesses the bound.

Constraints are a fixed, small set (the representation used for checking + codegen):

```
κ ::= Any                       -- no requirement            → Go `any`
    | Comparable                -- == / Map key              → Go `comparable`
    | Ordered                   -- <, >, sort                → Go `cmp.Ordered`  (⊇ Comparable)
    | Methods{ m: sig, … }      -- a user interface          → Go interface (named or anonymous)
```

A `where` clause states them; it adds **no** type-parameter list (vars stay implicit):

```rei
fn largest(xs: Slice<a>) -> Option<a>  where a: Ord                          { … }
//  → func Largest[A cmp.Ordered](xs []A) Option[A]
fn group(xs: Slice<a>, key: fn(a)->k) -> Map<k, Slice<a>>  where k: Comparable { … }
fn render(xs: Slice<a>) -> String  where a: Show + Drawable                  { … }
```

Rules:
- Bound names are the built-ins (`Comparable`/`Ord`/`Eq`/`Hash`/`Show`/`Clone`) or any
  `interface` — which may be generic and applied (`where it: Iterator<a>`) — combined with `+`;
  each maps to a Go type-param constraint (`a: I<σ̄> ↦ A I[σ̄]`). A `+`-conjunction, and the
  operator capabilities `Comparable`/`Ord`, are **constraint-only** (no boxed value-type form); a
  single method-interface like `Show` is usable both as a bound and as a value type.
- **Using a capability you didn't declare is an error** that names the fix: `a < a`
  without `where a: Ord` → *"`a` is compared with `<`; add `where a: Ord`."* (Exactly
  Rust: use `<` without `T: Ord` and you must add the bound.)
- **Satisfaction is checked at call sites**: instantiating `a := T` verifies `T` meets
  the declared bound, as Go would — a precise call-site error otherwise.
- **No implied bounds — and no special types.** A generic type may carry bounds on its
  parameters; using it requires satisfying them, by the *same* rule as any capability.
  `Map` is not special — it is just the prelude type `Map<k, v> where k: Comparable`, so
  forming `Map<k, v>` obliges `k: Comparable` exactly as a user `Widget<a> where a: Show`
  obliges `a: Show`. For a rigid `k` the only discharge is your own `where k: Comparable`;
  omit it and you get the usual "add the bound" error.

```rei
fn keys(m: Map<k, v>) -> Slice<k>  where k: Comparable { … }   // satisfies Map's own k: Comparable
// → func Keys[K comparable, V any](m map[K]V) []K
```

---

## 6. Subsumption & assignability

Types relate by **equality** (unification, §4). There is exactly one non-identity
relation — **interface assignability**, Go's structural rule — and it is the language's
only coercion (`TYPING.md` §6):

```
⊢ τ ⪯ τ                                       (C-Refl: structural identity, via unify)
⊢ τ ⪯ I<σ̄>    if τ's method set covers I<σ̄>   (C-Iface: §9)
```

Rules:

- `⪯` is reached **only in checking mode** — a function argument, an assignment, an
  `if`/`match` branch, and (per element) a list literal checked against its expected
  element type. It is never used to *infer* a type, so two `match`/`if` branches of
  different types do **not** auto-join: you annotate the expected type, or — with no
  expected type — it is a unify error.
- Assignability is **not** general subtyping and does **not** distribute through
  constructors. `Slice<Circle>` is **not** `Slice<Show>` (exactly as Go's `[]Circle` is not
  `[]io.Reader`); a heterogeneous `Slice<Show>` is built by coercing **each element**, as a
  Go `[]Show{…}` literal does. There is no variance.
- The coercion is **unique** — the target interface is always known at the checking
  position — and lowers to a plain Go interface assignment (boxing the concrete value),
  with no allocation beyond Go's own interface value.

**Error propagation** has no widening: the only propagation form is `use` (there is no
`?` operator — `use` subsumes it). When `use`'s right-hand side is a recognized
`Result`/`Option` combinator (`result.try`, `option.then`, …) inside `fn … -> Result<_, E>`,
the error type must already be `E`; convert a differing error explicitly with
`result.map_err` (exactly Rust's `?`/`From` story, written out). `use` matches the
enclosing monad: a `result.try` chain only in a `Result`-returning fn, an `option.then`
chain only in an `Option`-returning fn (no implicit Option↔Result bridge).

---

## 7. Patterns & exhaustiveness

### 7.1 Typing of patterns

`pat(Γ, p, T) = Γ'` checks pattern `p` against scrutinee type `T`, producing bindings:

| Pattern | Requires | Binds |
|---|---|---|
| `_` | — | nothing |
| literal `ℓ` | `T` = its type | nothing |
| `x` | — | `x : T` |
| `.Variant(p…)` / `Type.Variant(p…)` | `T` is the owning ADT; variant ∈ it | fields → `p…` |
| `(p₁,…)` | `T = (T₁,…)` | componentwise |
| `[p…, ..rest]` | `T = Slice<E>` | elems `:E`, `rest:Slice<E>` |
| `p₁ \| p₂` | both against `T`, **same bindings & types** | the shared bindings |
| `x @ p` | `p` against `T` | `x : T` plus `p`'s bindings |

Leading-dot `.Variant` resolves its ADT from `T` (the scrutinee), mirroring §3.

### 7.2 Exhaustiveness

Computed by the usefulness/coverage algorithm (Maranget-style) over the relevant
constructor set:

- **ADT scrutinee**: exhaustive iff every constructor is covered (recursively in
  fields) or a wildcard/variable arm exists.
- **`Bool`**: `true` + `false` is exhaustive. **`Int`/`String`/`Byte`/`Float`**:
  infinite ⇒ a wildcard/binding arm is **required**.
- **interface scrutinee**: open world ⇒ a wildcard is **required** (you can never
  enumerate all implementers).
- **Redundant** (unreachable) arms are reported as warnings; **guards** (`if`) make an
  arm non-covering for exhaustiveness (a guarded arm can fail).

Even when proven exhaustive, codegen emits a `default: panic("unreachable")` to satisfy
Go's missing-return analysis (`DESIGN.md` §6).

---

## 8. Mutability, places & no-nil

**Places (l-values)** are: a binding, `place.field`, `place[i]`, `*ref`. A place is
**mutable** iff it is a `let mut` binding, or a projection of a mutable place, or a
deref of a `&mut`.

Checked rules:

- **Assignment** `lv = e` / `lv op= e`: `lv` must be a mutable place; `check(e, type(lv))`.
- **`&mut e`**: `e` must be a mutable place. **`&e`**: any place.
- **No write through `&T`**: a place reached via a `&T` deref is immutable.
- **No exclusivity/aliasing analysis** — multiple `&mut` may coexist (GC-safe; `DESIGN.md`
  §5). This is the deliberate non-goal.

**No-nil** is structural, not a check: there is no `nil` literal to reject; references
arise only from `&place`, so they are always valid; absence is `Option<T>`, which the
exhaustiveness rule forces you to `match`. The sole nil ingress is the FFI boundary,
wrapped to `Option`/`Result` at binding-generation time (`DESIGN.md` §9), so imported Go
values enter the checker already non-nullable.

**Auto-ref / auto-deref** (method calls only, Go/Rust-style): `v.m(a…)` will implicitly
take `&v`/`&mut v` to match the receiver, or deref `v : &T` to reach a method on `T`.
`&mut`-receiver methods require `v` to be a mutable place.

### Scoping, shadowing & discard

- **Shadowing is allowed (OCaml-style).** A `let` may reuse a name already bound in the
  same scope; it creates a **new, independent** binding (possibly a different type) that
  shadows the old one for subsequent code. References resolve to the nearest binding in
  scope. This is *not* mutation: `let x = read()` then `let x = parse(x)` rebinds `x`
  (String→Int, say), whereas `x = e` is assignment (needs `let mut`, same type). Codegen
  **alpha-renames** shadows to distinct Go identifiers (Go forbids same-scope
  redeclaration); closures capture the binding visible at their definition.
- **`_` binds nothing.** It may repeat, cannot be read, and is valid in any pattern
  position — `let _ = e` (evaluate, discard), `let (a, _, c) = t`, `match`, closure/fn
  params (`fn f(_: Int)`). `_name` is a normal binding that just silences the unused lint.

---

## 9. Interfaces, methods & deriving

- **Resolution** of `v.m(a…)` searches the methods of `v`'s static type, in order:
  methods defined for the type (`impl T`), then Go methods. Interfaces contribute no
  methods of their own to a type — they only describe a shape a type may satisfy.
- **Satisfaction is structural**: a type satisfies an interface `I` iff its method set
  covers `I`'s methods (each name, with matching receiver and signature). There is no
  `impl … for` declaration — defining the methods is what makes the type an `I` (§DESIGN 7).
- **Coherence**: at most one method of a given name per type. For a sum type, the
  methods defined for it are collected module-wide and their signatures are **embedded
  into that type's Go interface** before codegen.
- **Interface as constraint vs type**: using `I` as a value type ⇒ dynamic dispatch
  (boxed Go interface). Using a type variable that calls `I`'s methods ⇒ a `Methods`
  constraint (§5), i.e. static dispatch via Go generics. Same `interface` decl, both
  roles.

### Generics × interfaces × methods — Go's rules, rei's syntax

Methods, bounds, and interfaces interact exactly as in Go; only the surface differs (no `[T]`
lists, no `func (r R) M()`, no `interface{…}` literals).

- **Methods on generic types**: `impl Box<a> { fn get(&self) -> a }` carries the owner's type
  parameters on the receiver and inherits their declared bounds from the `type` decl; it emits
  `func (b Box[A]) Get() A`. A method introduces **no** type parameters or bounds of its own, and
  carries no `where` clause.
- **No generic methods**: a method whose signature would need its own type parameter (an `xs.map<b>`)
  has no Go representation, so it is rejected with an error naming the free-function fix. Combinators
  are free functions — `list.map(xs, f)`, not `xs.map(f)`.
- **Static vs dynamic dispatch**: a type variable bounded by an interface — `fn f(x: a) where a: Show`
  — is monomorphized via Go generics (`func F[A Show](x A)`), and `x.show()` resolves through the
  bound (`S-MethodVar`). A value *of* interface type — `fn f(x: Show)` — is a boxed Go interface,
  dispatched at runtime. Same `interface` decl, both roles.
- **Assignability (Go's rule, not subtyping)**: a concrete value flows into an interface-typed slot
  — argument, binding, or list element — when it structurally satisfies the interface, with no cast
  (STATICS §6, `C-Iface`). It is the only non-identity coercion, it is checked wherever the target
  type is known, and it does **not** lift to composites: `Slice<Square>` is not a `Slice<Area>`; a
  heterogeneous `Slice<Area>` is built by coercing each element, exactly as Go's `[]Area{…}`.
- **Generic interfaces**: `interface Iterator<a> { fn next(&mut self) -> Option<a> }` works as a
  bound (`where it: Iterator<a>` ↦ `[A any, It Iterator[A]]`) and as a value type (`Iterator<Int>`
  ↦ `Iterator[int]`). Satisfaction is checked against the **instantiated** method set: `D` is an
  `Iterator<Int>` iff it has `next(&mut self) -> Option<Int>`.
- **Embedding**: `interface ReadWriter: Reader + Writer { … }` has the union of its own and the
  embedded interfaces' methods (Go interface embedding); embedding must be acyclic.
- **Pointer receivers (Go's rule)**: a `&mut self` method is in the method set of `&mut T` only, so
  a value satisfies an interface needing it only through its `&mut`/addressable form.

**Deriving** elaborates *before* type-checking bodies, generating method impls:

| derive | generates | requires (recursively) |
|---|---|---|
| `Eq` | `eq(self, other) -> Bool` (deep) | each field `: Eq` |
| `Ord` | `cmp(self, other) -> Order` | each field `: Ord` |
| `Show` | `show(self) -> String` | each field `: Show` |
| `Hash` | hash (⇒ usable as `Map` key) | each field `: Hash` |
| `Clone` | deep copy | each field `: Clone` |

A `derive` requirement that can't be met (a field whose type isn't `Eq`) is a precise
error at the `derive` site. Derivation is structural over fields (records) and
constructors (ADTs). The generated methods satisfy the corresponding capability
structurally, exactly like hand-written ones — `derive(Show)` and a hand-written
`show(self) -> String` are interchangeable.

---

## 10. Type → Go mapping (codegen-facing summary)

| rei | Go |
|---|---|
| `Int Float String Bool Byte Unit` | `int float64 string bool byte struct{}` |
| `Slice<T>` / `Map<K,V>` / `(A,B)` | `[]T` / `map[K]V` / generated `Tuple2[A,B]` |
| `fn(A)->B` | `func(A) B` |
| `&T` / `&mut T` | `*T` (read/write distinction erased; checked only in rei) |
| record `type P = {…}` | `struct {…}` |
| ADT `type S = …` | sealed interface `S` + one struct **`SVariant`** per constructor |
| constructor `S.Variant` | `SVariant{…}` (namespaced ⇒ clash-free; prefix droppable when unambiguous) |
| interface `I` | Go interface `I` |
| quantified `a` with `Q` | type param `[A <constraint(Q)>]` (§5) |

Leading-dot/contextual constructors and interface coercions are fully resolved by the
checker, so codegen sees only explicit, typed nodes.

---

## 11. What the checker emits

A **typed core IR**: the AST with every node annotated with its concrete type, plus —

- resolved paths (`.Variant` → `S.Variant`; method → concrete impl/Go method),
- inserted **interface-assignment** coercions (boxing a concrete type into an interface
  it satisfies),
- per-`match` an **exhaustiveness verdict** (+ the default-panic flag),
- per generic definition its solved **constraint set** (for Go type params),
- auto-ref/auto-deref insertions made explicit.

Desugaring of `use`/`|>`/`if let` happens *after* this (on typed IR), so the lowering in
`DESIGN.md` §8 operates with full type information (needed to choose the idiomatic
early-return form).

---

## 12. Diagnostics

- Errors are **span-anchored** and phrased as expected-vs-actual, never as raw
  "cannot unify ?a17 with ?a42".
- Mandatory top-level signatures give every body a fixed frame, so a mismatch lands at
  a real source location rather than propagating.
- Specific, common messages get bespoke text: non-exhaustive `match` (lists the missing
  constructors), `None`/`Ok` with no inferable type ("add `: Option<…>`"),
  write to a non-`mut` place, `&mut` of an immutable place, unsatisfied constraint at a
  call (which type, which requirement), failed `derive` (which field).

---

## 13. Regenerated examples (current conventions)

### Generic + declared bounds

```rei
pub fn index_by(xs: Slice<a>, key: fn(a) -> k) -> Map<k, a>  where k: Comparable { … }
pub fn sorted(xs: Slice<a>) -> Slice<a>  where a: Ord { … }
```
Both bounds are declared — `k: Comparable` (it's a `Map` key) and `a: Ord` — and omitting
either is an error that names the fix.
```go
func IndexBy[A any, K comparable](xs []A, key func(A) K) map[K]A { … }
func Sorted[A cmp.Ordered](xs []A) []A { … }
```

### ADT: namespaced constructors + contextual dot

```rei
type Shape = Circle(Float) | Rect { width: Float, height: Float }

pub fn area(s: Shape) -> Float {
  match s {
    .Circle(r)              -> 3.14159 * r * r   // .Circle resolved from scrutinee type Shape
    .Rect { width, height } -> width * height
  }
}
```
```go
type Shape interface{ isShape() }
type ShapeCircle struct{ F0 float64 }            // positional variant → F0, F1, …
type ShapeRect   struct{ Width, Height float64 } // record variant → named fields
func (ShapeCircle) isShape() {}
func (ShapeRect) isShape()   {}

func Area(s Shape) float64 {
	switch s := s.(type) {
	case ShapeCircle:
		return 3.14159 * s.F0 * s.F0
	case ShapeRect:
		return s.Width * s.Height
	default:
		panic("unreachable")
	}
}
```

---

## 14. Checker pipeline order

1. **Resolve** names/imports; load Go bindings as nominal types (§DESIGN 9).
2. **Collect** type/interface decls; collect all methods
   (`impl T`) module-wide; run `derive` elaboration.
3. **Check** each top-level `fn` body against its annotated scheme (params rigid), via
   bidirectional synth/check + unify; verify declared `where` bounds
   cover the capabilities the body uses.
4. **Verify** exhaustiveness/redundancy for every `match`.
5. **Resolve** declared `where` bounds → Go type-param constraints; check satisfaction at
   call sites; error if a used capability (incl. `Map` key) lacks a declared bound.
6. **Emit** typed core IR (§11) for desugaring + codegen.

No monomorphization, no generalization, no whole-program inference — every step is
module-local and signature-anchored.

---

## 15. Deferred (consistent with prior docs)

- Let-polymorphism (§1) — see `DESIGN.md` §12.
- `for`/`while` typing (await the iterator protocol).
- Associated functions/types on interfaces; default interface methods.
- Option↔Result bridging in `use` chains (intentionally absent).
- Higher-kinded types (still out).
