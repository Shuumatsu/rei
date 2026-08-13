# rei — static semantics

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **static semantics** of the language: type well-formedness, bound entailment, subsumption, and the typing rules for expressions, statements, patterns and declarations. It is the source of truth for the type checker and specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

The rules below are read over the surface IR (`SURFACE_IR.md`). A program these rules accept has a core form and therefore a meaning (`CORE_IR.md` §4); one they reject has neither. What that meaning guarantees is §13.

---

## 1. Notation

Judgments are written as premises over a conclusion:

```
    premise₁     premise₂
   ───────────────────────  (RULE-NAME)
        conclusion
```

Metavariables: `x` term variable; `a, b, k` type variable; `C` constructor; `D` a declared type (record or ADT); `I` interface; `m` method; `τ, σ` types; `e` expression; `p` pattern; `κ` a capability (bound); `θ` a substitution; `ā` a vector. `[ā ↦ τ̄]` denotes substitution.

There are two typing modes (bidirectional): **synthesis** `⇒` (compute a type) and **checking** `⇐` (verify against a known type).

---

## 2. Abstract syntax

```
τ ::= Int | Int8 | Int16 | Int32 | Int64                 (signed integers)
    | Uint | Uint8 | Uint16 | Uint32 | Uint64            (unsigned integers)
    | Float | Float32 | String | Bool | Byte | Unit      (remaining base types)
    | Dynamic                                            (Go's `any`; satisfies no κ — FFI.md §6)
    | Slice<τ> | Map<τ,τ> | (τ,…,τ)  (n≥1)                 (builtins, tuples)
    | fn(τ,…) -> τ                                         (functions)
    | &τ | &mut τ                                          (references)
    | D<τ,…>                                               (nominal: record or ADT)
    | I<τ,…>                                               (interface, as a value type)
    | a                                                    (type variable)

σ ::= ∀ā. Q ⇒ τ                                           (scheme; top-level only)
Q ::= ∅ | Q, (a : K)                                      (bound context)
K ::= {κ,…}                                               (a set of capabilities; written κ₁+κ₂)
κ ::= Comparable | Ord | Eq | Hash | Show | Clone | I<τ,…>   (a built-in, or a possibly-applied interface)

e ::= ℓ                          literal (Int/Float/String/Bool/Byte/Unit)
    | x                          variable
    | e(e,…)                     application
    | |x,…| e                    closure
    | { s; … ; e }               block (statements then a result expression)
    | (e,…)                      tuple   (n≥1; a 1-tuple is `(e,)`)
    | [e,…]  | [e,…, ..e]        slice literal (optional spread tail)
    | D { f: e, … }              record literal
    | { ..e, f: e, … }           record update
    | D::C(e,…) | .C(e,…) | D::C { f: e, … }   constructor (positional | contextual | record-form)
    | e.f                        field projection (a `::` path member is a qualified `x`, S-Var)
    | e.i                        tuple projection (i a decimal index, from 0)
    | e.m(e,…)                   method call
    | &e | &mut e | *e           reference / dereference
    | match e { p -> e, … }      match
    | if e { e } else { e }      conditional
    | (e : τ)                    ascription

s ::= let p = e | let mut x = e | lv = e | lv op= e | use … | e   (statements)
lv ::= x | lv.f | lv.i | lv[e] | *lv                              (l-values)
p ::= _ | ℓ | x | D::C(p,…) | .C(p,…) | (p,…) | [p,…,..x?] | p|p | x@p
```

This is a **reading** of the surface IR: the forms the rules below quantify over, with every distinction no rule mentions dropped (`SURFACE_IR.md` §1.1).

`use`, `|>`, `$`, and `if let` are **surface sugar**: they are eliminated by elaboration (`ELABORATION.md` §3, §4) and have no primitive typing rule here. They are typed as their rewrites. `unsafe { s̄ }` is likewise transparent — it is typed exactly as the block `{ s̄ }` and lowers to it; the marker only signals intent and adds no typing or runtime of its own in v1.

---

## 3. Contexts

```
Σ   program signature — all top-level declarations: record/ADT/interface declarations,
                        per-type method tables, constructor signatures, and function
                        schemes (built in pass 1).
Ξ   rigid type variables in scope, with their declared bounds (a : K) — from a
                        function's signature and its `where` clause.
Γ   local term context — x : (τ, μ) where μ ∈ {imm, mut}. Locals are monomorphic
                        (a τ, never a σ); only Σ holds schemes.
```

Most judgments thread `Σ; Ξ; Γ`; components that a rule does not use are dropped.

---

## 4. Type well-formedness  `Σ; Ξ ⊢ τ ok`

A type is well-formed when its constructors are known, arities match, and **each type constructor's declared parameter bounds are entailed for its arguments** — one general rule (`WF-Con`), with no per-type special cases.

```
(a : K) ∈ Ξ                  D has params ā with declared bounds Q_D ∈ Σ
──────────── WF-Var          (Σ;Ξ ⊢ τᵢ ok)    Σ;Ξ ⊨ Q_D[ā ↦ τ̄]
Σ;Ξ ⊢ a ok                   ────────────────────────────────────────── WF-Con
                             Σ;Ξ ⊢ D<τ̄> ok

Σ;Ξ ⊢ τ ok                 (Σ;Ξ ⊢ τᵢ ok)    Σ;Ξ ⊢ τ_r ok
──────────── WF-Ref        ─────────────────────────────── WF-Fn   (+ WF for Slice, tuples: congruence)
Σ;Ξ ⊢ &τ ok                Σ;Ξ ⊢ fn(τ̄) -> τ_r ok
```

`Map` is not special: it is the prelude type `type Map<k, v> where k: Comparable`, so `WF-Con` discharges `k : Comparable` for it exactly as it does for a user type `type Widget<a> where a: Show`. When an argument is a rigid variable, that obligation can be satisfied only by an assumption in `Ξ` — i.e. an explicit `where k: Comparable` on the enclosing definition. A type constructor with no declared bounds has `Q_D = ∅`, so `WF-Con` reduces to the arity and congruence check.

---

## 5. Bound entailment  `Σ; Ξ ⊨ τ : κ`

“Type `τ` has capability `κ`.” Used (a) to discharge a type constructor's parameter bounds in `WF-Con`, and (b) at instantiation, to check that a call satisfies the callee's bounds (§7, `S-Var`).

```
(a : K) ∈ Ξ    κ ∈ K                  κ ∈ {Comparable,Ord,Eq,Hash,Show,Clone}  built-in fact for base/struct τ
──────────────── E-Assm               ──────────────────────────────────────────────── E-Builtin
Σ;Ξ ⊨ a : κ                           Σ;Ξ ⊨ τ : κ

Σ;Ξ ⊨ τ : Ord                         I has params b̄ ;  D's methods cover [b̄↦σ̄] methodset(I)
──────────────── E-OrdCmp             ──────────────────────────────────────────────────── E-Iface
Σ;Ξ ⊨ τ : Comparable                  Σ;Ξ ⊨ D<τ̄> : I<σ̄>
```

`E-OrdCmp` encodes `Ord ⊇ Comparable`. `E-Iface` is purely structural and Go-faithful — `D<τ̄> : I<σ̄>` holds exactly when `D`'s method set covers `I`'s **instantiated** method set `[b̄↦σ̄] methodset(I)`, where `methodset(I)` is `I`'s own signatures together with those of every interface it embeds and `b̄` are `I`'s type parameters; no `impl … for` declaration anywhere. A pointer-receiver (`&mut self`) method belongs to the method set of `&mut D` only, exactly as in Go. A bound `K = κ₁+…+κₙ` is satisfied iff each `κᵢ` is (conjunction). The built-in facts (`E-Builtin`) enumerate which concrete types are `Comparable`/`Ord`/… and which `derive` or method definition provides `Eq`/`Show`/… (the `derive` table in Σ). Entailment consults only the declared `Ξ` and Σ; bounds are never inferred from usage. `derive(Ord)` carries a **field obligation**: every field of the type must itself be `Ord` (code generation emits a lexicographic comparator, and Go has no generic ordering), so `derive(Ord)` on a type with a non-`Ord` field (e.g. a `Slice` or `Bool` field) is rejected. The other derivations have generic runtimes and impose no field obligation.

---

## 6. Subsumption  `⊢ τ ⪯ τ'`

```
                                      Σ;Ξ ⊨ τ : I<σ̄>     (§5, E-Iface)
──────── C-Refl                       ─────────────────────────────── C-Iface
⊢ τ ⪯ τ                               ⊢ τ ⪯ I<σ̄>
```

`C-Refl` is type equality (structural identity, realized by unification, §12). `C-Iface` is Go's *assignability*: a concrete type — or another interface — is usable where the interface `I<σ̄>` is wanted exactly when its method set covers `I`'s (the same structural relation as `E-Iface`, §5). These are the only subsumption rules; rei has no general subtyping and no variance.

Subsumption is reached only in checking positions, through `Sub` (§7): an assignment, a function argument, an `if`/`match` branch, and — via `C-Slice` — **each element** of a slice literal checked against the expected element type. It does **not** lift to composite types: `Slice<τ> ⪯ Slice<I>` does not hold, exactly as Go's `[]τ` is not assignable to `[]I`. A heterogeneous `Slice<I>` is built by coercing each element, as a Go `[]I{…}` literal does.

Every use of subsumption becomes a `coerce` node in core (`ELABORATION.md` §5.2), so the conversion is explicit downstream.

---

## 7. Typing of expressions  `Σ;Ξ;Γ ⊢ e ⇒ τ`  and  `⊢ e ⇐ τ`

**Subsumption** is the sole bridge from synthesis to checking:

```
Σ;Ξ;Γ ⊢ e ⇒ τ'    ⊢ τ' ⪯ τ
──────────────────────────── Sub
Σ;Ξ;Γ ⊢ e ⇐ τ
```

### Synthesis

```
────────────── S-Lit                 x : ∀ā.Q⇒τ ∈ Γ∪Σ   (Σ;Ξ ⊨ θQ)   θ=[ā↦τ̄]   (Σ;Ξ⊢τᵢ ok)
Σ;Ξ;Γ ⊢ ℓ ⇒ ty(ℓ)                    ───────────────────────────────────────────────────── S-Var
                                      Σ;Ξ;Γ ⊢ x ⇒ θτ

Σ;Ξ;Γ ⊢ f ⇒ fn(τ₁,…,τₙ)->τ    (Σ;Ξ;Γ ⊢ eᵢ ⇐ τᵢ)
──────────────────────────────────────────────────── S-App
Σ;Ξ;Γ ⊢ f(e₁,…,eₙ) ⇒ τ

(Σ;Ξ;Γ ⊢ eᵢ ⇒ τᵢ)                    Σ;Ξ;Γ ⊢ e ⇒ τ    field f:τ_f ∈ τ
──────────────────────────── S-Tup   ──────────────────────────────── S-Field
Σ;Ξ;Γ ⊢ (e₁,…,eₙ) ⇒ (τ₁,…,τₙ)        Σ;Ξ;Γ ⊢ e.f ⇒ τ_f

D::C : fn(τ̄)->D<σ̄> ∈ Σ    (Σ;Ξ;Γ ⊢ eᵢ ⇐ τᵢ)        Σ;Ξ;Γ ⊢ e ⇒ (τ₀,…,τ_{n-1})   0 ≤ i < n
─────────────────────────────────────────── S-Con   ───────────────────────────────────── S-TupleField
Σ;Ξ;Γ ⊢ D::C(ē) ⇒ D<σ̄>                              Σ;Ξ;Γ ⊢ e.i ⇒ τᵢ

Σ;Ξ;Γ ⊢ e ⇐ τ                        Σ;Ξ;Γ ⊢ e ⇒ τ
──────────────────── S-Asc           ──────────────── S-Ref
Σ;Ξ;Γ ⊢ (e:τ) ⇒ τ                    Σ;Ξ;Γ ⊢ &e ⇒ &τ

Σ;Ξ;Γ ⊢ e ⇒ τ    e ▷ place (§10)     Σ;Ξ;Γ ⊢ e ⇒ &τ   (or &mut τ)
──────────────────────────────── S-RefMut   ──────────────── S-Deref
Σ;Ξ;Γ ⊢ &mut e ⇒ &mut τ   (requires mut(e))  Σ;Ξ;Γ ⊢ *e ⇒ τ

method m of τ : fn(self,τ̄)->τ_r   (Σ;Ξ;Γ ⊢ eᵢ ⇐ τᵢ)
────────────────────────────────────────────────── S-Method
Σ;Ξ;Γ ⊢ e.m(ē) ⇒ τ_r        (auto-ref/deref §10)

x:a ∈ Γ   (a:K) ∈ Ξ   I<σ̄> ∈ K   I has params b̄   (m : fn(self,τ̄)->τ_r) ∈ methodset(I)   (Σ;Ξ;Γ ⊢ eᵢ ⇐ [b̄↦σ̄]τᵢ)
────────────────────────────────────────────────────────────────────────────────────────────────────────── S-MethodVar
Σ;Ξ;Γ ⊢ x.m(ē) ⇒ [b̄↦σ̄]τ_r
```

In `S-Method`, "method `m` of `τ`" ranges over the methods defined on `τ`'s own type (rei `impl T` methods and Go methods) — never methods contributed by an interface. Interface satisfaction is the structural relation `E-Iface` (§5), not method lookup. When the receiver is a **type variable** `a`, `S-MethodVar` instead resolves `m` through an interface named in a `where a: I<σ̄>` bound (`Ξ`), using `I`'s method set instantiated at `σ̄`; this is the static-dispatch counterpart and lowers to a call on the Go constrained type parameter. A method on a generic type may also introduce **its own** type variables beyond the owner's — a *generic method*. They are unbounded (a method has no `where` clause) and rigid in the body; a call instantiates them like any scheme (`S-Var`). It lowers to a free function carrying them (`CODEGEN.md` §3), so it has a Go representation. An **interface** method, however, may mention only the interface's own parameters (a Go interface method cannot be generic).

A method may also be called **on the type**, with its receiver as the first argument — uniform function call: `D::m(e, ē)` is typed exactly as `e.m(ē)` (the receiver `e` is checked against `D`, a `&mut self` method requires it to be a mutable place), and an associated function `D::f(ē)` is the no-receiver case of the same form. Both reach the same core node (`ELABORATION.md` §3.7).

A block synthesizes from its result expression after threading its statements (§8):

```
Σ;Ξ;Γ ⊢ s̄ ⊣ Γ'      Σ;Ξ;Γ' ⊢ e ⇒ τ
────────────────────────────────────── S-Block
Σ;Ξ;Γ ⊢ { s̄ ; e } ⇒ τ
```

### Checking (the forms synthesis cannot do alone)

```
Σ;Ξ; Γ, x̄:(τ̄,imm) ⊢ e ⇐ τ_r                       D is the ADT of `.C`   D::C:fn(τ̄)->D<σ̄>   (⊢eᵢ⇐τᵢ)
────────────────────────────────── C-Lam          ──────────────────────────────────────────────── C-DotCon
Σ;Ξ;Γ ⊢ |x̄| e ⇐ fn(τ̄)->τ_r                        Σ;Ξ;Γ ⊢ .C(ē) ⇐ D<σ̄>

Σ;Ξ;Γ ⊢ e₁ ⇐ Bool   Σ;Ξ;Γ ⊢ e₂ ⇐ τ   Σ;Ξ;Γ ⊢ e₃ ⇐ τ          (Σ;Ξ;Γ ⊢ eᵢ ⇐ τ)
──────────────────────────────────────────────────── C-If      ──────────────────── C-Slice
Σ;Ξ;Γ ⊢ if e₁ {e₂} else {e₃} ⇐ τ                              Σ;Ξ;Γ ⊢ [ē] ⇐ Slice<τ>

Σ;Ξ;Γ ⊢ e ⇒ τ_s   (Σ;Ξ ⊢ pᵢ ⇐ τ_s ⊣ Γᵢ)   (Σ;Ξ;Γ,Γᵢ ⊢ eᵢ ⇐ τ)   exhaustive(τ_s, p̄)   (§9)
──────────────────────────────────────────────────────────────────────────────────────── C-Match
Σ;Ξ;Γ ⊢ match e { p̄ -> ē } ⇐ τ
```

An `if` with no `else` is `if e₁ {e₂} else {()}` (`ELABORATION.md` §3.5), so `C-If` types it only at `Unit`.

Record literal and record update check field-wise against `D`'s declared field types (congruence; omitted). A **record-form** constructor `D::C { f: e, … }` checks the same way against the variant's labelled fields — every declared field present exactly once — while a **positional** variant uses `D::C(ē)`, checked by arity (`S-Con`). Using the wrong form (a `{…}` payload on a positional variant, or `(…)` on a record variant) is a static error. **Ambiguity is a static error, not a default:** if a checking-only form appears where no expected type is available (for example a bare `.C`, or `None` with no expected type), the program is **ill-typed** — there is no rule that types it.

---

## 8. Statements  `Σ;Ξ;Γ ⊢ s ⊣ Γ'`

```
Σ;Ξ;Γ ⊢ e ⇒ τ    Σ;Ξ ⊢ p ⇐ τ ⊣ Γ_p             Σ;Ξ;Γ ⊢ e ⇒ τ
──────────────────────────────────── Let       ────────────────────────────── LetMut
Σ;Ξ;Γ ⊢ (let p = e) ⊣ Γ ⊕ Γ_p                  Σ;Ξ;Γ ⊢ (let mut x = e) ⊣ Γ ⊕ {x:(τ,mut)}

Σ;Γ ⊢ lv ▷ place    mut(lv)    Σ;Ξ;Γ ⊢ e ⇐ ty(lv)
──────────────────────────────────────────────── Assign
Σ;Ξ;Γ ⊢ (lv = e) ⊣ Γ
```

`Γ ⊕ Γ_p` is update-with-shadowing: a later binding **shadows** an earlier one (the same name is allowed, possibly at a different type). Bindings introduced by `let` are `imm`. A `let` with an annotation, `let p : τ = e`, checks `e ⇐ τ` in place of the synthesis premise. `use` and `op=` reduce to the above by elaboration.

---

## 9. Patterns and exhaustiveness

### 9.1 Pattern typing  `Σ;Ξ ⊢ p ⇐ τ ⊣ Γ'`

```
─────────────────── P-Wild        ───────────────── P-Var        ty(ℓ)=τ
Σ;Ξ ⊢ _ ⇐ τ ⊣ ∅                   Σ;Ξ ⊢ x ⇐ τ ⊣ {x:(τ,imm)}      ───────────────── P-Lit
                                                                  Σ;Ξ ⊢ ℓ ⇐ τ ⊣ ∅

D::C : fn(τ̄)->D<σ̄>    (Σ;Ξ ⊢ pᵢ ⇐ τᵢ ⊣ Γᵢ)          (Σ;Ξ ⊢ pᵢ ⇐ τᵢ ⊣ Γᵢ)
──────────────────────────────────────── P-Con      ──────────────────────────── P-Tup
Σ;Ξ ⊢ D::C(p̄) ⇐ D<σ̄> ⊣ ⋃Γᵢ                          Σ;Ξ ⊢ (p̄) ⇐ (τ̄) ⊣ ⋃Γᵢ

Σ;Ξ ⊢ p ⇐ τ ⊣ Γ_p                                  Σ;Ξ ⊢ p₁ ⇐ τ ⊣ Γ   Σ;Ξ ⊢ p₂ ⇐ τ ⊣ Γ
──────────────────────────── P-As                  ──────────────────────────────────── P-Or
Σ;Ξ ⊢ x@p ⇐ τ ⊣ Γ_p ⊕ {x:(τ,imm)}                  Σ;Ξ ⊢ p₁|p₂ ⇐ τ ⊣ Γ      (same Γ both)
```

A contextual `.C(p̄)` resolves `D` from the scrutinee type `τ`. A **record-form** constructor pattern `D::C { f̄ }` and a plain **record pattern** `{ f̄ }` match field-wise by label (the record analogue of `P-Con`); field-punning `{ f }` binds `f` to that field. `P-Or` requires **identical** binding sets and types on both sides. `_` binds nothing and may repeat; the `x` binders within one pattern must be distinct.

### 9.2 Exhaustiveness  `Σ ⊢ exhaustive(τ, p̄)`

Defined via Maranget usefulness: `p̄` is exhaustive at `τ` iff the wildcard `_` is **not** useful against the matrix `[p̄]`. Concretely:

- `τ` an ADT `D`: exhaustive iff every constructor of `D` is covered (recursively in its fields), **or** some `pᵢ` is `_`/`x`.
- `τ = Bool`: `true` and `false` are both covered, or a wildcard is present.
- `τ ∈ {Int, Float, String, Byte}`: a wildcard/`x` arm is required (infinite domain).
- `τ` an interface: the implementer set is open, so a wildcard/`x` arm is required.
- A guarded arm (`p if g`) does **not** count toward coverage.

A non-exhaustive `match` is **ill-typed**. (Code generation still emits a `default: panic` arm to satisfy Go, but that arm is proven unreachable here; see `CODEGEN.md` §4, §7.)

Exhaustiveness is decided on this representation, not on core: it is a condition on what was written, and `C-Match` is where it is required.

---

## 10. Places and mutability

```
x:(τ,μ) ∈ Γ                     Σ;Γ ⊢ lv ▷ place   field f of ty(lv)        Σ;Γ ⊢ lv ▷ place   ty(lv)=&mut τ
──────────── Pl-Var             ─────────────────────────────────── Pl-Fld  ───────────────────────────────── Pl-Deref
Σ;Γ ⊢ x ▷ place                 Σ;Γ ⊢ lv.f ▷ place                          Σ;Γ ⊢ *lv ▷ place
```

`Pl-Fld` covers positional projection `lv.i` and indexing `lv[e]` alike. A positional projection is therefore a place — `&mut t.0` is well-formed — even though `SYNTAX.md` §9.3's `LValue` does not admit one as an assignment target.

`mut(lv)` holds iff: `lv = x` and `x:(_,mut) ∈ Γ`; or `lv = lv'.f` / `lv'.i` / `lv'[e]` and `mut(lv')`; or `lv = *lv'` and `ty(lv') = &mut τ`. Writing through a `&τ` (`Pl-Deref` with a shared reference) does **not** satisfy `mut`. `&mut e` (`S-RefMut`) requires `mut(e)`. A method with a `&mut self` receiver requires the receiver to be a `mut` place (auto-`&mut`).

> **Note.** No aliasing or exclusivity is required: several `&mut` to one cell may coexist. This is deliberate; the language enforces mutability but not exclusivity.

Go has no immutable reference, so this discipline is rei's alone: a write Go would accept is rejected here, and nowhere later (`CORE_IR.md` §3.1, invariant 5).

---

## 11. Declarations and programs

Σ is built in **pass 1** (collect all type/ADT/interface/`impl`/`derive` declarations and run `derive` to populate the method table); typing is **pass 2**. Σ collects the declarations of the **package** being checked — all `.rei` files of its directory share one Σ — together with the surfaced interfaces of imported packages; module/package structure, the three visibility tiers, and qualified-name (`::`) resolution are specified in `MODULES.md`, and the surfacing of an imported **Go** package in `FFI.md` §2.

```
Ξ = bounds(where)    (Σ;Ξ ⊢ τᵢ ok)    Σ;Ξ ⊢ τ_r ok    Σ;Ξ; {xᵢ:(τᵢ,imm)} ⊢ body ⇐ τ_r
──────────────────────────────────────────────────────────────────────────────────── D-Fn
Σ ⊢ (fn f(x̄:τ̄) -> τ_r where Q { body })  ok           where Ξ = vars(τ̄,τ_r) with bounds Q
```

`D-Fn` is where **mandatory annotations** bite: `τ̄` and `τ_r` are given (the scheme is not inferred), the body is *checked* against `τ_r` with the parameters **rigid**, and every type that appears must be `ok` — so an undeclared capability surfaces as a failed `WF`/`⊨` obligation that names the missing `where`. `impl D<ā>` is `ok` iff `D` is declared in the current module and each method is well-formed: a unique name and a valid receiver. A method's signature may mention `ā` (the owner's type parameters), concrete types, **and** type variables of its own — a *generic method*. Inside each body the owner's declared bounds `Q_D` are in scope, together with the method's own type variables, **unbounded**, as additional rigid parameters (`Ξ = (ā : Q_D), (b̄ : ∅)`); a method declares no `where` clause, so it adds no bounds. An `interface I<b̄>: J̄ { … }` is `ok` iff its method signatures mention only `b̄` (an interface method cannot be generic), every embedded `J̄` is an interface, and embedding is acyclic. A program is `ok` iff Σ is coherent (no duplicate constructor, and at most one method of a given name per type — counting embedded methods) and every declaration is `ok`.

---

## 12. Algorithmic realization (non-normative)

> **Note.** The declarative rules above are realized by: **instantiating** schemes with fresh unification variables at `S-Var`; **unifying** at `Sub`/`C-Refl` (occurs-checked, first-order), with `C-Iface` realized by the structural method-set check rather than unification; and pushing expected types in the `⇐` rules (bidirectional). There is **no generalization** step — schemes come only from `D-Fn` annotations and locals are monomorphic — so there is no value restriction. Bound obligations (`⊨`) are collected during `WF`/`S-Var` and discharged against `Ξ`/Σ.

---

## 13. What well-typedness guarantees

Let `⟦·⟧` be the translation of `CODEGEN.md`. A program this document accepts is intended to satisfy:

1. **Type preservation / Go-typeability.** If `⊢ P ok` then `⟦P⟧` is a well-typed Go program.
2. **Match totality.** If `Σ ⊢ exhaustive(τ, p̄)`, the `default: panic` arm of the emitted type-switch is dynamically unreachable.
3. **No rei-nil-dereference.** No dereference originating in well-typed rei evaluates a nil pointer; all nil ingress is confined to the FFI shims, which return `Option`/`Result` (`FFI.md` §4).

These are what the type system buys, and they are the same three properties `CODEGEN.md` §6 states as properties of the translation.
