# rei — code generation

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines **translation**: the transform that reads the core IR (`CORE_IR.md`) and writes Go source. Because rei has no standalone operational semantics, this document is also its **dynamic semantics**. It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

Translation is the second of the two transforms that carry a program from its syntax to its meaning:

```
source ──parse──▶ surface IR ──elaborate(⇝)──▶ core IR ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
                  SURFACE_IR.md                CORE_IR.md
```

`parse` is `SYNTAX.md`; `elaborate` is `ELABORATION.md`; `translate` is this document.

**Notation.** `⟦e⟧` is the Go translation of a core expression, `⟦τ⟧` of a core type; `x̂` is the Go identifier for a rei binding `x` after shadow-renaming (§5). Core node names are `CORE_IR.md` §1's.

---

## 1. The translation

```
translate : core module → Go source
```

**The meaning principle.** The meaning of a rei program `P` is the behavior of the Go program `⟦elaborate(P)⟧` under Go's own semantics. rei has no separate operational semantics, and its guarantees beyond Go — totality of `match`, absence of nil-dereference — are therefore **theorems about this translation** (§6), not axioms of their own.

`⟦·⟧` is **total** on core that is well-formed in the sense of `CORE_IR.md` §3, and every node kind of `CORE_IR.md` §1 has a translation. On core that is not well-formed it is undefined, which is why every impossibility the rules below rely on — a `panic`, an exhaustive type-switch with no reachable default — is a state `CORE_IR.md` §3 forbids.

The rules of §2–§5 fix the translation **up to Go's own equivalences**: where Go's rules make two spellings the same program, either may be emitted. A selector through a pointer may omit the dereference core makes explicit (`ELABORATION.md` §5.1), and a call may omit type arguments Go infers (`CORE_IR.md` §2.3).

---

## 2. Type translation  `⟦τ⟧`

The domain of `⟦·⟧` is the **core** type language (`CORE_IR.md` §2): every type is solved and every instantiation is explicit.

| core `τ` | `⟦τ⟧` |
|---|---|
| `Int Float String Bool Byte Unit` | `int float64 string bool byte struct{}` |
| `Slice<τ>` | `[]⟦τ⟧` |
| `Map<κ,τ>` | `map[⟦κ⟧]⟦τ⟧` |
| `(τ₁,…,τₙ)` | `TupleN[⟦τ₁⟧,…,⟦τₙ⟧]` (generated, §3) |
| `fn(τ̄)->τ` | `func(⟦τ̄⟧) ⟦τ⟧` |
| `&τ`, `&mut τ` | `*⟦τ⟧` (the read/write distinction is erased **here** — it survives in core, where `CORE_IR.md` §3.4 needs it, and is checked there) |
| record `D<τ̄>` | `D[⟦τ̄⟧]` (a struct) |
| ADT `D<τ̄>` | interface `D[⟦τ̄⟧]` (§3) |
| interface `I<τ̄>` | Go interface `I[⟦τ̄⟧]` (the non-generic case is a plain `I`) |
| `Dynamic` | `any` (`FFI.md` §6) |
| type var `a` | Go type parameter `A` |

A bound context `Q` becomes Go type-parameter constraints: `a:Comparable ↦ A comparable`, `a:Ord ↦ A cmp.Ordered`, `a:I<σ̄> ↦ A I[⟦σ̄⟧]` (a non-generic interface is the `σ̄=∅` case), and a conjunction maps to an embedding interface `interface{ comparable; I }`. Conjunction and operator constraints are **type-parameter constraints only** — they have no boxed value form; only a single method-interface `I<σ̄>` is *also* a value type `I[⟦σ̄⟧]` (the `interface I<τ̄>` row above).

---

## 3. Declaration translation

**Record** `type D<ā> = { f: τ, … }`:
```go
type D[Ā any] struct { F ⟦τ⟧; … }     // field names exported (leading capital)
```

**ADT** `type D<ā> = C₁(τ…) | C₂ | C₃ { f: τ, … } | …` — a sealed interface plus one **namespaced** struct per constructor. A **positional** variant's fields are named `F0, F1, …` (the same convention as tuples); a **record** variant's fields keep their labels (exported); each variant's struct is its own, independent of `TupleN`:
```go
type D[Ā any] interface { isD() }
type DC1[Ā any] struct { F0 ⟦τ⟧; … }   // positional  C₁(τ…)
type DC2[Ā any] struct {}              // niladic     C₂
type DC3[Ā any] struct { F ⟦τ⟧; … }    // record      C₃ { f: τ, … }  (labels kept)
func (DC1[Ā]) isD() {}
func (DC2[Ā]) isD() {}
func (DC3[Ā]) isD() {}
```
A `con` node whose variant is positional translates to `DC1[…]{ ⟦ē⟧ }` (a positional composite literal); one whose variant is a record translates to `DC3[…]{ F: ⟦e⟧, … }` (keyed, recovering the labels from the variant's declared fields — core carries the arguments in that order, `CORE_IR.md` §1.2). The sealed marker `isD()` makes the variant set closed, which is what the totality guarantee (§6) relies on. The ADT's Go interface additionally **lists the signatures of every method defined on `D`**, so an ADT value is usable wherever those methods — and hence any interface they structurally satisfy — are expected.

**Function** `fn(stem, χ, f, ā, x̄:τ̄, τ_r, b)`:
```go
func F[constraints(Q)](x̂ ⟦τ̄⟧) ⟦τ_r⟧ { ⟦b⟧ }
```
The export level `χ` decides Go's case: **external** ⇒ an exported (capitalized) Go name; **package-internal** or **file-private** ⇒ an unexported one. The full tier→Go-name mapping (with file-qualification on collision) and the package→Go-package layout are `MODULES.md` §9.

**Methods** `impl D<ā> { fn m(self, x̄:τ̄)->τ_r … }` lower to a **shared free function** that takes the receiver as its first argument and carries the type parameters — the owner's `Ā` followed by the method's own `B̄` (a generic method):
```go
func mD[Ā constraints(Q_D), B̄ any](r ⟦self⟧D[Ā], x̂ ⟦τ̄⟧) ⟦τ_r⟧ { ⟦b⟧ }   // mD = reimethod_D_m
```
plus a Go **method** that delegates to it. Because a Go method cannot declare type parameters, the method's own `B̄` are **erased to `any`** on that method (and on the interface entry for a sum type); the receiver supplies `Ā`:
```go
func (r ⟦self⟧D[Ā]) M(x̂ ⟦τ̄⟧[B̄↦any]) ⟦τ_r⟧[B̄↦any] { return mD[Ā, any…](r, x̂) }
```
`⟦self⟧` is `*` for `&mut self` (a pointer receiver) and empty for `self`/`&self`; for a sum type the receiver is the ADT interface value. A `dispatch` node lowers to the shared free function with explicit type arguments — `mD[⟦Ā⟧, ⟦B̄⟧](⟦e_r⟧, ⟦ē⟧)` — so the result stays fully typed even where Go could not infer a parameter that occurs only inside the interface-typed receiver; the erased Go method is therefore a method-set entry (structural satisfaction, dynamic dispatch) rather than the path of a static call. For a non-generic method (`B̄` empty) this is exactly the prior form: `mD[Ā]` and `M`, neither erased. A `dispatch` on a constrained type parameter (the `where v: I<σ̄>` case, `TYPING.md` §7 `S-MethodVar`) lowers to `⟦v⟧.M(…)`.

> **Note.** Dynamic dispatch of a generic method is type-erased: through the boxed interface its result is `any`, and a method whose own type parameter appears in a callback parameter (e.g. `f: fn(a) -> b`) cannot be invoked dynamically (Go function types are invariant, so the erased `func(A) any` does not accept a concrete `func(A) B`). Static calls — the common case — go to the shared free function and are unaffected.

**Interfaces** `interface(stem, χ, I, ā, ῑ, m̄σ)` become a Go interface of the same method set, embedding the Go interfaces of `ῑ`.

**Aliases and re-exports.** An `alias` becomes a Go type alias (`type X = T`, generic aliases included); a `reexport` is `MODULES.md` §9.

**Tuples.** `TupleN[A1,…,An] struct { F0 A1; …; F{N-1} An }` is generated on demand; `tuple(ē)` translates to `TupleN[…]{⟦ē⟧}`; `tuplefield(e, i)` projects `⟦e⟧.Fi`; a tuple pattern projects the fields.

---

## 4. Expression and statement translation

```
⟦lit(κ_ℓ, ν)⟧        = the Go literal denoting ν
⟦var(sym, ⟨τ̄⟩)⟧      = the Go name sym resolves to (§3, MODULES.md §9), instantiated at ⟦τ̄⟧
⟦app(e_f, ē, ⟨τ̄⟩)⟧   = ⟦e_f⟧[⟦τ̄⟧](⟦ē⟧)              (type arguments omitted when ⟨τ̄⟩ is elided)
⟦dispatch(e_r,m,ē,⟨τ̄⟩)⟧ = the shared free function of §3
⟦lam(x̄:τ̄, e)⟧        = func(x̂̄ ⟦τ̄⟧) ⟦τ_r⟧ { return ⟦e⟧ }
⟦select(e, f)⟧       = ⟦e⟧.F                        (field exported)
⟦tuplefield(e, i)⟧   = ⟦e⟧.Fi
⟦index(e, e_i)⟧      = ⟦e⟧[⟦e_i⟧]
⟦slice(e,lo,hi,incl)⟧ = ⟦e⟧[⟦lo⟧:⟦hi⟧]               (an inclusive bound emits ⟦hi⟧+1)
⟦unary(&, e)⟧        = &⟦e⟧      ;   ⟦unary(*, e)⟧ = *⟦e⟧   ;   ⟦unary(⊙, e)⟧ = ⊙⟦e⟧
⟦binary(⊗, e₁, e₂)⟧  = ⟦e₁⟧ ⊗ ⟦e₂⟧
⟦con(cref, ē)⟧       = DC[…]{ ⟦ē⟧ }                  (§3)
⟦record(f̄i)⟧         = D[…]{ F: ⟦e⟧, … }
⟦recordupd(e, f̄i)⟧   = a copy of ⟦e⟧ with the listed fields assigned
⟦coerce(e)⟧          = ⟦e⟧                           (Go performs the conversion — FFI.md §4, §6)
⟦downcast(τ, e)⟧     = a comma-ok type assertion, packed into Option<τ> (FFI.md §6)
⟦foreigncall(path,g,ē,variadic)⟧ = the native Go call (FFI.md §2)
⟦block(s̄, e)⟧        = a Go block: ⟦s̄⟧ …, result by placement (below)
```

**Statements.**

```
⟦let(p, μ, e)⟧       = x̂ := ⟦e⟧ for a bind pattern; otherwise the destructuring
                       assignments the pattern denotes (irrefutable by CORE_IR.md §3.5,
                       so no failure path is emitted)
⟦assign(lv, e)⟧      = ⟦lv⟧ = ⟦e⟧
⟦exprstmt(e)⟧        = ⟦e⟧ as a Go statement (or a discard temporary where Go
                       requires the value to be used)
```

**`match`** on an ADT scrutinee becomes a Go type-switch; a `wild` or `bind` arm becomes `default`; an exhaustive match with no such arm still receives a `default: panic("unreachable")`, unreachable by `TYPING.md` §9.2:
```go
switch s := ⟦e⟧.(type) {
case DCi[…]:  /* bind pᵢ's fields from s */  ⟦eᵢ⟧
…
default: panic("unreachable: non-exhaustive match")
}
```
A literal or `Bool` scrutinee becomes an `if`/`switch` on values. An arm guard becomes an inner `if`.

**`if`** becomes a Go `if`/`else`; both branches are expressions, and their value flows to the enclosing position.

**Blocks as values.** Because Go statements are not expressions, a core `block` used as a value is lowered by **result-placement**: its final expression is emitted into the position that consumes the block — a `return`, an assignment to the binding, or a fresh temporary. `let y = { …; r }` lowers to `…; ŷ := ⟦r⟧`.

---

## 5. `use` and shadowing

Elaboration produces one shape for `use`: a call whose last argument is a closure (`ELABORATION.md` §4). That shape translates by the closure rule of §4 for every combinator; exactly one set of callees is specialized.

**Recognized combinators.** The recognized set is `result::try` and `option::then`. A call of one of these whose last argument is a `lam` is specialized to an early return:
```
use p <- result::try(e)      ⟦·⟧      r := ⟦e⟧
k                                     if !r.IsOk() { return Err[…](r.Err()) }
                                      p̂ := r.Value()
                                      ⟦k⟧
```
The propagated error type is unchanged: `Err(r.Err())` re-wraps the same `E`. The specialization is a code shape, not a meaning: §6 guarantee 4 requires it to agree with the general closure form.

**Shadowing.** Each shadowing `let` of a name already in scope gets a **fresh** Go identifier (`x`, `x__2`, …); `x̂` resolves a reference to the binding in scope at that point. Core admits shadowing by `Γ ⊕ Γ_p` (`CORE_IR.md` §3.4, `TYPING.md` §8) and names no Go identifiers, so the renaming is decided here. A `wild` pattern lowers to Go `_`, or to a discard temporary when a value must be evaluated for effect.

---

## 6. Guarantees

These are what rei buys over hand-written Go. Each is a property of `⟦·⟧` over core that is well-formed in the sense of `CORE_IR.md` §3, and each is `TYPING.md` §13 read from the other side.

1. **Go-typeability.** `⊢ P ok` ⇒ `⟦P⟧` type-checks under `go build`. Each `⟦τ⟧`, each constraint, and each generated struct and interface is well-formed Go.
2. **Totality.** Every `default: panic` arm emitted for an exhaustive `match` is dynamically unreachable.
3. **No rei-nil-dereference.** Every `⟦unary(*, e)⟧` and every field access originates either from a reference formed by `&`/`&mut` of a live place, or from an FFI value already wrapped to `Option`/`Result`; so it is never nil in rei-typed code (`FFI.md` §4).
4. **Semantics preservation of sugar.** `⟦elaborate(e)⟧` agrees with the direct meaning of `use`, `|>`, `$` and `if let`; in particular the recognized-`use` early-return form of §5 equals the general closure form.
