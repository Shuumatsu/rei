# rei — type system & checker

Third design doc, after `DESIGN.md` (what/why) and `GRAMMAR.md` (surface syntax).
This turns every decision so far into **checkable rules**: inference, declared bounds,
nominal-union widening (v2), exhaustiveness, mutability/no-nil, interfaces, and the
codegen-facing type→Go mappings.

> **Status of this doc:** rationale + worked examples (the readable account). The
> **formal source of truth** for the checker is `STATICS.md` (typing judgments); the
> dynamic semantics is `DYNAMICS.md` (translation to Go). If this prose and `STATICS.md`
> ever disagree, `STATICS.md` wins.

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
  is **union widening** (§6), and it fires only in checking mode against a known
  expected type — never via inference/joins.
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
    | List<T> | Map<T, T> | (T, …, T)                     -- builtins, tuples
    | fn(T, …) -> T                                       -- functions
    | &T | &mut T                                         -- references
    | C<T, …>                                             -- nominal: record / ADT / union / interface ctor C
    | a                                                   -- rigid type variable (quantified)
    | ?a                                                  -- metavariable (unification unknown)

Scheme ::= ∀ a… . Q => T                                 -- only at top-level decls
Q      ::= set of constraints on the a…  (see §5)
```

Nominal type constructors (`C`) carry an identity (which declaration introduced them),
so `Timeout` from module `net` ≠ a different `Timeout` elsewhere. Records, ADTs,
unions, and interfaces are all nominal.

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
| `[e…]` list literal | check vs `List<T>` preferred | else synth from elements (must unify) |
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
from body usage (v1). It *checks* a declared bound is satisfied at each call site and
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
fn largest(xs: List<a>) -> Option<a>  where a: Ord                          { … }
//  → func Largest[A cmp.Ordered](xs []A) Option[A]
fn group(xs: List<a>, key: fn(a)->k) -> Map<k, List<a>>  where k: Comparable { … }
fn render(xs: List<a>) -> String  where a: Show + Drawable                  { … }
```

Rules:
- Bound names are the built-ins (`Comparable`/`Ord`/`Eq`/`Hash`/`Show`/`Clone`) or any
  `interface`, combined with `+`; each maps to a Go type-param constraint.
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
fn keys(m: Map<k, v>) -> List<k>  where k: Comparable { … }   // satisfies Map's own k: Comparable
// → func Keys[K comparable, V any](m map[K]V) []K
```

**Deferred (v2):** *inferring* capability bounds from usage (so `where` becomes optional)
— see §15. It's a conservative add (inference only ever *removes* required annotations),
so nothing here blocks it.

---

## 6. Nominal unions & widening

> **Scope: v2.** Unions, `⪯`, and type-patterns are deferred (`DESIGN.md` §13). v1 has
> `type` ADTs only and propagates cross-layer errors with `result.map_err`. v1's single
> `subsume(actual, expected)` seam (just `unify`) is where the `⪯` case below slots in
> later — adding it is conservative (no v1 program changes).

A union `U` is a **flattened, distinct set** of member types `members(U) = {T₁,…,Tₙ}`.
`union B = X | A` and `union A = …` ⇒ `members(B) = {X} ∪ members(A)`.

**Widening relation** `T ⪯ U` (the *only* coercion in the language):

```
T ⪯ T                                              (reflexive)
T ⪯ U   if U is a union and T ∈ members(U)
S ⪯ U   if S, U are unions and members(S) ⊆ members(U)
```

Rules:

- `⪯` is applied **only in checking mode** (`check(Γ, e, U)` where `synth(e)=T` and
  `T ⪯ U`): the checker inserts a **widen coercion** instead of unifying. It is never
  used to *infer* a type, so two `match`/`if` branches of different member types do
  **not** auto-join — you annotate the expected union (or there is no expected type ⇒
  unify error).
- Widening is **not** general subtyping: it does **not** distribute through
  constructors. `List<Timeout>` is **not** `List<NetError>`; `fn(NetError)->_` is not
  `fn(Timeout)->_`. Everything except the top-level union position is invariant.

**Why `⪯` is a subtype relation yet causes none of subtyping's problems** — it is
quarantined by two invariants, each killing one classic failure mode:

- **Invariant 1 — check-mode only, against a _concrete_ union.** `⪯` fires only when the
  expected type is already a known union. Against an inference metavariable we **unify**,
  never widen — so a generic call `g(timeout)` infers `?a := Timeout`, not some union, and
  the inference engine never solves subtype constraints or joins. (This is why the
  unannotated `if/else` is a *unify error*, not a join.) → subtyping never infects inference.
- **Invariant 2 — invariant under every constructor.** `⪯` never sinks into `List<·>`,
  `Map<·>`, `fn(·)->·`, `&·`, `&mut ·`. This is exactly what blocks the unsound case:

  ```rei
  let mut t: Timeout = …
  let r: &mut NetError = &mut t     // REJECTED: &mut Timeout ⋠ &mut NetError
  //  were it allowed:  *r = conn_refused   // a ConnRefused written into a Timeout cell — unsound
  ```
  → no covariant-container / mutable-reference hole.

So `⪯` is **shallow** (depth-1, top-level position only), reflexive, transitive, and its
coercion is **unique** (target always known) — i.e. *coercive subtyping at explicit
positions*, which is sound and tractable, not implicit structural subtyping. "More
widening sites" stays safe as long as both invariants hold; the forbidden moves are
widening in synthesis (Inv. 1) or through a constructor (Inv. 2).

**Codegen of a widen `T ⪯ U`:**
- `T` a single member ⇒ **identity** — `T` already implements `U`'s marker interface
  (`isU()`), so it's a free interface assignment.
- `S ⊆ U` (union→union) ⇒ a generated `coerce_S_U(S) U` that type-switches each member
  and returns it (each member implements `isU()`); cheap, no allocation.

**Error propagation** uses exactly `⪯`, and the *only* propagation form is `use`
(there is no `?` operator — `use` subsumes it). When `use`'s right-hand side is a
recognized `Result`/`Option` combinator (`result.try`, `option.then`, …), inside
`fn … -> Result<_, E>`:

```
use p <- result.try(e)     where e : Result<T, E'>    requires E' ⪯ E   ⇒   p : T
   desugars (early-return form) to:
   match e { Ok(p) -> «rest», Err(r) -> return Err(widen E'→E (r)) }
```

So the widening that propagation needs lives in the recognized-combinator lowering of
`use` (`DESIGN.md` §8), not in `result.try`'s own (monomorphic-in-`E`) type. `use`
matches the enclosing monad: a `result.try` chain only in a `Result`-returning fn, an
`option.then` chain only in an `Option`-returning fn (no implicit Option↔Result bridge
in v1).

---

## 7. Patterns, narrowing & exhaustiveness

### 7.1 Typing of patterns

`pat(Γ, p, T) = Γ'` checks pattern `p` against scrutinee type `T`, producing bindings:

| Pattern | Requires | Binds |
|---|---|---|
| `_` | — | nothing |
| literal `ℓ` | `T` = its type | nothing |
| `x` | — | `x : T` |
| `.Variant(p…)` / `Type.Variant(p…)` | `T` is the owning ADT; variant ∈ it | fields → `p…` |
| `name: M` (type-pattern) | `T` is a union (or interface) and `M ∈ members(T)` | `name : M` (narrowed) |
| `(p₁,…)` | `T = (T₁,…)` | componentwise |
| `[p…, ..rest]` | `T = List<E>` | elems `:E`, `rest:List<E>` |
| `p₁ \| p₂` | both against `T`, **same bindings & types** | the shared bindings |
| `x @ p` | `p` against `T` | `x : T` plus `p`'s bindings |

Leading-dot `.Variant` resolves its ADT from `T` (the scrutinee), mirroring §3.

### 7.2 Exhaustiveness

Computed by the usefulness/coverage algorithm (Maranget-style) over the relevant
constructor set:

- **ADT scrutinee**: exhaustive iff every constructor is covered (recursively in
  fields) or a wildcard/variable arm exists.
- **Union scrutinee**: exhaustive iff every `member ∈ members(U)` is covered (by a
  type-pattern or a constructor pattern of that member) or a wildcard exists.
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

- **Resolution** of `v.m(a…)` searches, in order: inherent methods (`impl T`), interface
  methods of interfaces `T` implements, then Go methods. Ambiguity (two interfaces give
  `m` with different sigs and both are in scope as the static type) is an error.
- **`impl I for T`** is checked to cover `I` exactly (each method, matching receiver and
  signature). Satisfaction stays structural (§DESIGN 7) — `impl … for` is the checked
  spelling, not a nominal gate.
- **Coherence**: at most one inherent method of a given name per type; at most one
  `impl I for T`. For a sum/union type, every implemented interface is collected
  module-wide and **embedded into that type's Go interface** before codegen.
- **Interface as constraint vs type**: using `I` as a value type ⇒ dynamic dispatch
  (boxed Go interface). Using a type variable that calls `I`'s methods ⇒ a `Methods`
  constraint (§5), i.e. static dispatch via Go generics. Same `interface` decl, both
  roles.

**Deriving** elaborates *before* type-checking bodies, generating method impls:

| derive | generates | requires (recursively) |
|---|---|---|
| `Eq` | `eq(self, other) -> Bool` (deep) | each field/member `: Eq` |
| `Ord` | `cmp(self, other) -> Order` | each field/member `: Ord` |
| `Show` | `show(self) -> String` | each field/member `: Show` |
| `Hash` | hash (⇒ usable as `Map` key) | each field/member `: Hash` |
| `Clone` | deep copy | each field/member `: Clone` |

A `derive` requirement that can't be met (a field whose type isn't `Eq`) is a precise
error at the `derive` site. Derivation is structural over fields (records), constructors
(ADTs), and members (unions).

---

## 10. Type → Go mapping (codegen-facing summary)

| rei | Go |
|---|---|
| `Int Float String Bool Byte Unit` | `int float64 string bool byte struct{}` |
| `List<T>` / `Map<K,V>` / `(A,B)` | `[]T` / `map[K]V` / generated `Tuple2[A,B]` |
| `fn(A)->B` | `func(A) B` |
| `&T` / `&mut T` | `*T` (read/write distinction erased; checked only in rei) |
| record `type P = {…}` | `struct {…}` |
| ADT `type S = …` | sealed interface `S` + one struct **`SVariant`** per constructor |
| constructor `S.Variant` | `SVariant{…}` (namespaced ⇒ clash-free; prefix droppable when unambiguous) |
| union `union U = …` | interface `U`; each member implements `isU()` (+ transitively for nested) |
| interface `I` | Go interface `I` |
| quantified `a` with `Q` | type param `[A <constraint(Q)>]` (§5) |

Leading-dot/contextual constructors and widenings are fully resolved by the checker, so
codegen sees only explicit, typed nodes.

---

## 11. What the checker emits

A **typed core IR**: the AST with every node annotated with its concrete type, plus —

- resolved paths (`.Variant` → `S.Variant`; method → concrete impl/Go method),
- inserted **widen** coercions (with single-member vs union→union tag),
- per-`match` an **exhaustiveness verdict** (+ the default-panic flag),
- per generic definition its solved **constraint set** (for Go type params),
- auto-ref/auto-deref insertions made explicit.

Desugaring of `use`/`|>`/`if let` happens *after* this (on typed IR), so the lowering in
`DESIGN.md` §8 operates with full type information (needed to choose the idiomatic
early-return form and to place error widening).

---

## 12. Diagnostics

- Errors are **span-anchored** and phrased as expected-vs-actual, never as raw
  "cannot unify ?a17 with ?a42".
- Mandatory top-level signatures give every body a fixed frame, so a mismatch lands at
  a real source location rather than propagating.
- Specific, common messages get bespoke text: non-exhaustive `match` (lists the missing
  constructors/members), `None`/`Ok` with no inferable type ("add `: Option<…>`"),
  write to a non-`mut` place, `&mut` of an immutable place, unsatisfied constraint at a
  call (which type, which requirement), failed `derive` (which field).

---

## 13. Regenerated examples (current conventions)

### Generic + declared bounds

```rei
pub fn index_by(xs: List<a>, key: fn(a) -> k) -> Map<k, a>  where k: Comparable { … }
pub fn sorted(xs: List<a>) -> List<a>  where a: Ord { … }
```
Both bounds are declared — `k: Comparable` (it's a `Map` key) and `a: Ord` — and omitting
either is an error that names the fix.
```go
func IndexBy[A any, K comparable](xs []A, key func(A) K) map[K]A { … }
func Sorted[A cmp.Ordered](xs []A) []A { … }
```

### Errors: namespaced widening + exhaustive type-patterns

```rei
union RepoError = NotFound | DbDown
union AppError  = ParseError | NotFound | Unauthorized | DbDown   // RepoError ⊆ AppError

pub fn handle(req: Request) -> Result<User, AppError> {
  use id   <- result.try(parse_id(req.raw_id))   // ParseError ⪯ AppError  (single member ⇒ free)
  use user <- result.try(fetch_user(id))         // RepoError  ⪯ AppError  (union→union ⇒ coerce_)
  if user.active { Ok(user) } else { Err(Unauthorized { user: id }) }   // record member, widened into AppError
}

pub fn status(e: AppError) -> Int {
  match e {                            // exhaustive over the 4 members (checked)
    _: ParseError   -> 400
    _: NotFound     -> 404
    _: Unauthorized -> 403
    _: DbDown       -> 503
  }
}
```

### ADT: namespaced constructors + contextual dot

```rei
type Shape = Circle(radius: Float) | Rect(w: Float, h: Float)

pub fn area(s: Shape) -> Float {
  match s {
    .Circle(r)  -> 3.14159 * r * r     // .Circle resolved from scrutinee type Shape
    .Rect(w, h) -> w * h
  }
}
```
```go
type Shape interface{ isShape() }
type ShapeCircle struct{ Radius float64 }
type ShapeRect   struct{ W, H float64 }
func (ShapeCircle) isShape() {}
func (ShapeRect) isShape()   {}

func Area(s Shape) float64 {
	switch s := s.(type) {
	case ShapeCircle:
		return 3.14159 * s.Radius * s.Radius
	case ShapeRect:
		return s.W * s.H
	default:
		panic("unreachable")
	}
}
```

---

## 14. Checker pipeline order

1. **Resolve** names/imports; load Go bindings as nominal types (§DESIGN 9).
2. **Collect** type/union/interface decls; flatten unions; collect all `impl`s
   module-wide; run `derive` elaboration.
3. **Check** each top-level `fn` body against its annotated scheme (params rigid), via
   bidirectional synth/check + unify (+ widen in v2); verify declared `where` bounds
   cover the capabilities the body uses.
4. **Verify** exhaustiveness/redundancy for every `match`.
5. **Resolve** declared `where` bounds → Go type-param constraints; check satisfaction at
   call sites; error if a used capability (incl. `Map` key) lacks a declared bound.
6. **Emit** typed core IR (§11) for desugaring + codegen.

No monomorphization, no generalization, no whole-program inference — every step is
module-local and signature-anchored.

---

## 15. Deferred (consistent with prior docs)

- **Usage-based constraint inference** — making `where` optional by reading capability
  bounds off body usage (`<` ⇒ `Ord`, `.m()` ⇒ a method bound). v1 declares them.
  Conservative add (only ever removes required annotations).
- Nominal unions + widening + type-patterns (§6); let-polymorphism (§1) — see `DESIGN.md` §13.
- `for`/`while` typing (await the iterator protocol).
- Associated functions/types on interfaces; default interface methods.
- Option↔Result bridging in `use` chains; an `anyerror`-like top union (intentionally absent).
- Higher-kinded types (still out).
