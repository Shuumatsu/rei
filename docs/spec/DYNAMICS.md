# rei — dynamic semantics (by translation to Go)

> **Status: normative.** This document is part of the rei language specification and
> defines the **dynamic semantics** of the language, given by translation to Go. It
> specifies **rei v1**. Together with `GRAMMAR.md` (lexical and syntactic structure),
> `AST.md` (the surface tree), `STATICS.md` (static semantics), `CORE.md` (the core
> representation), `INTERCHANGE.md` (the interchange form) and `MODULES.md` (the module system) it is
> the authoritative definition of the language.
>
> Passages marked **Note** are non-normative. Companion design and rationale documents
> are non-normative; where such a document disagrees with this specification, this
> specification governs.

rei has **no standalone operational semantics.** The meaning of a rei program `P` is the
behavior of the Go program `⟦P⟧` under Go's own semantics. This document defines
**elaboration** (surface → core) and **code generation** (core → Go); where a code-
generation implementation disagrees with these rules, these rules govern. The
intermediate representation the two transforms meet at — its syntax, its type language,
and when it is well-formed — is defined by `CORE.md`; this document defines the
transforms, not their subject.

Pipeline:

```
surface AST ──elaborate(⇝)──▶ core (typed) ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
              STATICS.md          CORE.md         §2–§5
```

`elaborate` removes sugar and inserts auto-ref using the types from `STATICS.md`; `⟦·⟧`
is a total function on **well-formed** core (`CORE.md` §3). The meaning principle is:

> For well-typed `P`, the observable behavior of `P` **is** the behavior of
> `⟦elaborate(P)⟧`.

Consequently rei's guarantees beyond Go (totality of `match`, absence of nil-deref) are
**theorems about the translation** (the obligations in §8 / `STATICS.md` §13), not
separate axioms.

Notation: `e ⇝ e'` is an elaboration step; `⟦e⟧` is the Go translation of `e`; `⟦τ⟧` of a
type; `x̂` is the Go identifier chosen for rei binding `x` (after shadow-renaming, §5).

---

## 1. Elaboration (surface → core)  `e ⇝ e'`

Elaboration is type-directed (it consults `STATICS.md`). It eliminates the following
surface forms so that code generation never sees them. None of them has a core
representation (`CORE.md` §1.5), so their absence downstream is structural rather than a
convention; the full set of obligations elaboration owes its output is `CORE.md` §4.1.

**Pipes.** `x |> f(a, …) ⇝ f(x, a, …)` and `x |> f ⇝ f(x)`. Left-associative, so
`x |> f |> g ⇝ g(f(x))`.

**Contextual constructors.** With expected/known owning type `D`: `.C(ē) ⇝ D::C(ē)`
(`C-DotCon` resolved the `D`).

**`if let`.** `if let p = e { a } else { b } ⇝ match e { p -> a, _ -> b }`.

**Compound assignment.** `lv op= e ⇝ lv = lv op e` (the place of `lv` is evaluated once).

**Auto-ref / auto-deref.** A method call `e.m(…)` whose receiver kind differs from `e`'s
type is wrapped: insert `&e` / `&mut e` or `*e` to match (`STATICS.md` §10).

**Auto-deref of a projection base.** A projection whose base is a reference derefs it:
`e.f ⇝ (*e).f`, and likewise for `e[i]`, `e[lo..hi]` and `e.n`, when `e : &τ` or `&mut τ`.
This is not cosmetic. `STATICS.md` §10's `mut(lv)` reaches a reference only through the
`*lv'` case, so a write like `c.value = …` on `c : &mut Counter` is well-formed **only** as
`(*c).value = …`; without the deref the write appears to be to the immutable binding `c`.
Making it explicit is what lets `CORE.md` §3.4 decide the write instead of deferring it to
Go, which — having no immutable reference — would accept either form. A back end may still
print the Go selector without the deref, since Go performs it implicitly (§7).

**`use` — the monadic flattener.** `use p₁,…,pₙ <- f(ā)` followed by the rest of the block
`k` elaborates to a call passing `k` as a trailing closure:

```
use p̄ <- f(ā)
k                 ⇝     f(ā, |p̄| { k })
```

This is the general meaning. When `f` is a **recognized** Result/Option combinator
(`result::try`, `option::then`, …), code generation specializes it to the early-return form
(§5) instead of emitting the closure — the same meaning, idiomatic Go.

A `use` may not be a block's final statement (it has no continuation); this is a static
error (`GRAMMAR.md` §10), so elaboration always has a continuation `k`.

> **Note.** rei has no implicit error-type widening. On the error path of a recognized
> `use` the error type must already match the enclosing `Result`'s error type; convert
> with `result::map_err` where it differs.

---

## 2. Type translation  `⟦τ⟧` (core rei type → Go type)

The domain of `⟦·⟧` is the **core** type language (`CORE.md` §2), not the surface one:
every type is solved and every instantiation is explicit.

| core `τ` | `⟦τ⟧` |
|---|---|
| `Int Float String Bool Byte Unit` | `int float64 string bool byte struct{}` |
| `Slice<τ>` | `[]⟦τ⟧` |
| `Map<κ,τ>` | `map[⟦κ⟧]⟦τ⟧` |
| `(τ₁,…,τₙ)` | `TupleN[⟦τ₁⟧,…,⟦τₙ⟧]` (generated, §3) |
| `fn(τ̄)->τ` | `func(⟦τ̄⟧) ⟦τ⟧` |
| `&τ`, `&mut τ` | `*⟦τ⟧` (the read/write distinction is erased **here** — it survives in core, where `CORE.md` §3.4 needs it, and is checked there) |
| record `D<τ̄>` | `D[⟦τ̄⟧]` (a struct) |
| ADT `D<τ̄>` | interface `D[⟦τ̄⟧]` (§3) |
| interface `I<τ̄>` | Go interface `I[⟦τ̄⟧]` (the non-generic case is a plain `I`) |
| type var `a` | Go type parameter `A` |

A bound context `Q` becomes Go type-parameter constraints: `a:Comparable ↦ A comparable`,
`a:Ord ↦ A cmp.Ordered`, `a:I<σ̄> ↦ A I[⟦σ̄⟧]` (a non-generic interface is the `σ̄=∅` case), and a
conjunction maps to an embedding interface `interface{ comparable; I }`. Conjunction and operator
constraints are **type-parameter constraints only** — they have no boxed value form; only a single
method-interface `I<σ̄>` is *also* a value type `I[⟦σ̄⟧]` (the `interface I<τ̄>` row above).

---

## 3. Declaration translation

**Record** `type D<ā> = { f: τ, … }`:
```go
type D[Ā any] struct { F ⟦τ⟧; … }     // field names exported (leading capital)
```

**ADT** `type D<ā> = C₁(τ…) | C₂ | C₃ { f: τ, … } | …` — a sealed interface plus one
**namespaced** struct per constructor. A **positional** variant's fields are named
`F0, F1, …` (the same convention as tuples); a **record** variant's fields keep their
labels (exported); each variant's struct is its own, independent of `TupleN`:
```go
type D[Ā any] interface { isD() }
type DC1[Ā any] struct { F0 ⟦τ⟧; … }   // positional  C₁(τ…)
type DC2[Ā any] struct {}              // niladic     C₂
type DC3[Ā any] struct { F ⟦τ⟧; … }    // record      C₃ { f: τ, … }  (labels kept)
func (DC1[Ā]) isD() {}
func (DC2[Ā]) isD() {}
func (DC3[Ā]) isD() {}
```
A positional application `D::C₁(ē)` translates to `DC1[…]{ ⟦ē⟧ }` (a positional composite
literal); the record form `D::C₃ { f: e, … }` to `DC3[…]{ F: ⟦e⟧, … }` (keyed). The sealed
marker `isD()` makes the variant set closed, which is what the totality theorem (§8)
relies on. The ADT's Go
interface additionally **lists the signatures of every method defined on `D`** (via
`impl D`), so an ADT value is usable wherever those methods — and hence any interface
they structurally satisfy — are expected.

**Function** `fn f(x̄:τ̄)->τ_r where Q`:
```go
func F[constraints(Q)](x̂ ⟦τ̄⟧) ⟦τ_r⟧ { ⟦body⟧ }
```
`pub` ⇒ an exported (capitalized) Go name; private ⇒ a lowercase name. The full
tier→Go-name mapping (external vs package-internal vs file-private, with file-qualification
on collision) and the package→Go-package layout (one Go package per directory, `internal/`)
are specified in `MODULES.md` §9.

**Methods** `impl D<ā> { fn m(self, x̄:τ̄)->τ_r … }` lower to a **shared free function** that takes
the receiver as its first argument and carries the type parameters — the owner's `Ā` followed by
the method's own `B̄` (a generic method):
```go
func mD[Ā constraints(Q_D), B̄ any](r ⟦self⟧D[Ā], x̂ ⟦τ̄⟧) ⟦τ_r⟧ { ⟦body⟧ }   // mD = reimethod_D_m
```
plus a Go **method** that delegates to it. Because a Go method cannot declare type parameters, the
method's own `B̄` are **erased to `any`** on that method (and on the §3 interface entry for a sum
type); the receiver supplies `Ā`:
```go
func (r ⟦self⟧D[Ā]) M(x̂ ⟦τ̄⟧[B̄↦any]) ⟦τ_r⟧[B̄↦any] { return mD[Ā, any…](r, x̂) }
```
`⟦self⟧` is `*` for `&mut self` (a pointer receiver) and empty for `self`/`&self`; for a sum type
the receiver is the ADT interface value. A **call** `e.m(ē)` lowers to the shared free function
with explicit type arguments — `mD[⟦Ā⟧, ⟦B̄⟧](⟦e⟧, ⟦ē⟧)` — so the result stays fully typed even
where Go could not infer a parameter that occurs only inside the interface-typed receiver; the
erased Go method is therefore a method-set entry (structural satisfaction, dynamic dispatch) rather
than the path of a static call. For a non-generic method (`B̄` empty) this is exactly the prior
form: `mD[Ā]` and `M`, neither erased. A method call on a constrained type parameter (the
`where v: I<σ̄>` case, `S-MethodVar`) lowers to `⟦v⟧.M(…)`.

> **Note.** Dynamic dispatch of a generic method is type-erased: through the boxed interface its
> result is `any`, and a method whose own type parameter appears in a callback parameter (e.g.
> `f: fn(a) -> b`) cannot be invoked dynamically (Go function types are invariant, so the erased
> `func(A) any` does not accept a concrete `func(A) B`). Static calls — the common case — go to the
> shared free function and are unaffected.

**Tuples.** `TupleN[A1,…,An] struct { F0 A1; …; F{N-1} An }` is generated on demand;
`(e₁,…,eₙ)` translates to `TupleN[…]{⟦e₁⟧,…}`; a tuple pattern projects the fields.

---

## 4. Expression translation  `⟦e⟧` (representative rules)

```
⟦ℓ⟧              = the Go literal
⟦x⟧              = x̂                              (the renamed Go identifier, §5)
⟦f(ē)⟧           = ⟦f⟧(⟦ē⟧)
⟦|x̄| e⟧          = func(x̂̄ ⟦τ̄⟧) ⟦τ_r⟧ { return ⟦e⟧ }
⟦e.f⟧            = ⟦e⟧.F                          (or auto-deref'd; field exported)
⟦e.m(ē)⟧         = ⟦e⟧.M(⟦ē⟧)                     (auto-&/&mut/* already inserted)
⟦&e⟧ / ⟦&mut e⟧  = &⟦e⟧                           ;   ⟦*e⟧ = *⟦e⟧
⟦(e:τ)⟧          = ⟦e⟧
⟦D::C(ē)⟧         = DC[…]{ ⟦ē⟧ }
⟦{ s̄; e }⟧       = a Go block: ⟦s̄⟧ … ; result via the enclosing return/assign
⟦unsafe { s̄ }⟧   = ⟦{ s̄ }⟧                        (transparent: the marker has no runtime)
```

**`match`** `match e { pᵢ -> eᵢ }` on an ADT scrutinee → a Go type-switch; a wildcard
becomes `default`; an exhaustive match (no wildcard) still receives a
`default: panic("unreachable")` (unreachable by `STATICS.md` §9):
```go
switch s := ⟦e⟧.(type) {
case DCi[…]:  /* bind pᵢ's fields from s */  ⟦eᵢ⟧
…
default: panic("unreachable: non-exhaustive match")
}
```
A literal or `Bool` scrutinee → an `if`/`switch` on values. A guard (`p if g`) becomes an
inner `if`.

**`if`** → a Go `if`/`else` (both branches are expressions; their value flows to the
enclosing position).

**Blocks as values.** Because Go statements are not expressions, a rei block used as a
value is lowered by **result-placement**: its final expression is emitted into the
position that consumes the block (a `return`, an assignment to the binding, or a fresh
temporary). For example, `let y = { …; r }` lowers to `…; ŷ := ⟦r⟧`.

---

## 5. `use` code generation and shadowing

**General form** (any callback): the elaborated `f(ā, |p̄| { k })` translates by the
closure rule of §4 — correct for every combinator.

**Recognized form** (Result/Option propagation) is specialized to an early return:
```
use p <- result::try(e)      ⟦·⟧      r := ⟦e⟧
k                                     if !r.IsOk() { return Err[…](r.Err()) }
                                      p̂ := r.Value()
                                      ⟦k⟧
```
The propagated error type is unchanged: `Err(r.Err())` re-wraps the same `E`.

**Shadowing** (`STATICS.md` §8, `Γ ⊕`): each shadowing `let` of a name already in scope
gets a **fresh** Go identifier (`x`, `x__2`, …); `x̂` resolves a reference to the binding
in scope at that point. `_` lowers to Go `_` (or to a discard temporary when a value must
be evaluated for effect).

---

## 6. FFI translation (Go interop)

`import "pkg"` causes the binder to load `pkg` via `go/packages` and `go/types` and to
present each export as a core rei signature using the mapping below; no annotations are
required, and the mapping is deterministic. A Go construct that does not map cleanly
becomes **opaque** (it can be held and passed, but not inspected); the import still
succeeds.

A function or method whose signature has a part with no rei representation (an
unrepresentable parameter or result type, e.g. `uintptr`/`unsafe.Pointer`, or an
unsupported generic constraint) is **surfaced opaque-with-reason**, not dropped:
the import still succeeds and the name still resolves, but *calling* it is a
precise error naming the offending part (`cannot call os.foo: parameter 2 has
unsupported type uintptr`) — never the misleading "package has no exported
function". A sibling with a representable signature in the same package is
unaffected and callable.

**The boundary does nil-safety, not conventions.** The compiler's only transform at the
FFI boundary is to keep `nil` out of rei: every nilable Go value is wrapped in `Option`
(`nil → None`), losslessly, and this **cannot be skipped** — rei has no `nil`. It does
**not** fold Go's calling conventions: a `(T, error)` is surfaced as the *tuple*
`(T, Option<Error>)`, never auto-folded to `Result<T, Error>`. The reason is fidelity — a
Go API may return a meaningful value *and* an error (`io.Reader.Read` returns
`(n>0, io.EOF)`), and folding to `Result` would discard one. Folding a nil-safe shape into
the idiomatic `Result`/`Option` is the **standard library's** job, done explicitly
(`result::from_go`, `option::from_ok`), so a library that deviates from convention is never
silently mis-marshaled.

**Type mapping (Go → rei).**

| Go | rei | notes |
|---|---|---|
| `int` `int64` `uint32` … `float32/64` | `Int` `Int64` `Uint32` … `Float32`/`Float` | full width set; `Int` = `int`, `Float` = `float64` |
| `string` `bool` `byte` `rune` | `String` `Bool` `Byte` `Int32` | `rune`/`int32` are indistinguishable to `go/types` |
| `[]T` | `Slice<T>` | zero-copy: a rei `Slice<T>` **is** a Go `[]T` (shared backing array, Go aliasing/mutable semantics); `nil → []` |
| `[N]T` | *(unsupported)* | a fixed array is a value type (copied, fixed length), not interchangeable with `[]T`; surfaced as a clear "unsupported type" error, never a silent copy/miscompile |
| `map[K]V` | `Map<K, V>` | `nil → empty` |
| `*T` | `Option<&T>` | `nil → None`; else a reference, no copy |
| `error` | `Option<Error>` | `nil → None`; `Error` is the prelude open interface (= Go `error`) |
| `(T, error)` | `(T, Option<Error>)` | a tuple — fold with `result::from_go` if value-XOR-error |
| `(*T, error)` | `(Option<&T>, Option<Error>)` | a tuple — nothing discarded |
| `(T, bool)` (comma-ok) | `(T, Bool)` | a tuple — fold with `option::from_ok` |
| `(A, B, …)` | `(A, B, …)` | tuple |
| `interface { M() … }` | `interface { m() … }` | rei interface (open); a nil interface → `None` |
| `any` / `interface{}` | `Dynamic` | the top of the boundary: EVERY rei type coerces *into* it (Go auto-boxes any value to `any`); recover a concrete type out of it only via the checked downcast `as<T>` |
| `chan T` (`<-chan` / `chan<-`) | `Chan<T>` (recv / send variants) | |
| `func(A) B` | `fn(A) -> B` | a func returning `(B, error)` is surfaced raw; the caller folds |
| `func(T, ...U)` (variadic) | variadic call `f(t, u₁, u₂, …)` | a **call-site** feature: the leading fixed params are checked positionally, then ZERO or more trailing args are each checked against the element type `U` (with coercion — so anything coerces into a `...any`'s `Dynamic`). Code generation emits the trailing args DIRECTLY into the native Go call — `pkg.F(t, u₁, u₂)` — letting Go handle the variadic (no list, no `xs...`). So `fmt.Println("a", "b")`, `fmt.Printf("n=%d\n", 7)`, and `fmt.Println()` (zero args) surface and run |
| `struct { X int }` (exported fields) | record `pkg::S { x: Int }` | literal-constructible |
| `struct` with unexported fields | opaque `pkg::S` | constructed via the package's functions |
| `type Celsius float64` (defined) | nominal `pkg::Celsius` | distinct from `Float`; methods surface |
| `const ( A = iota; … )` | values of a nominal type | open ⇒ a `match` requires a wildcard |
| `func F[T any](…)` (Go generic) | generic `fn f(…)` | Go constraints → rei `where` bounds |
| method `func (r T)` / `func (r *T)` | `fn m(self)` / `fn m(&mut self)` | value vs. pointer receiver |

A Go export's leading capital is lowercased on import (`Read` → `read`); code generation
maps the name back on emission.

**Marshaling (nil-safety, automatic).** Each nilable Go leaf is wrapped so no nil enters
rei-typed code; a multi-return packs into a tuple, wrapping each element:

```
Go *T      ↦   Option<&T>       nil ↦ None ; else Some(&*p)
Go error   ↦   Option<Error>    nil ↦ None ; else Some(e)
Go (A, B)  ↦   (⟦A⟧, ⟦B⟧)        each element wrapped as above
```

**Convention folding (library, explicit).** The standard library turns a nil-safe shape
into the idiomatic `Result`/`Option` when the API truly follows the convention:

```
result::from_go  : (a, Option<Error>) -> Result<a, Error>     // value XOR error
result::from_err : Option<Error>      -> Result<Unit, Error>  // a bare error
option::from_ok  : (a, Bool)          -> Option<a>            // comma-ok
```

e.g. `use n <- result::try(result::from_go(strconv::atoi(s)))`. A library that deviates —
returning a value *alongside* an error, or a bool that is not comma-ok — is served by
destructuring the raw tuple directly, with no convention assumed.

**`Dynamic` coercion (top of the boundary).** `Dynamic` is the rei view of Go's
`any`/`interface{}`. Because in Go every value is assignable to `any`, EVERY rei type
coerces *into* `Dynamic` in argument and assignment position — `let d: Dynamic = 5`,
`let s: Dynamic = "hi"`, and passing an `Int`, `String`, or `Bool` where a `Dynamic`
parameter is expected all check, and code generation is the identity (Go auto-boxes the
value). This is sound: the boxed `any` holds exactly that concrete value. The *reverse*
direction (`Dynamic → T`) is never implicit; recovering a concrete type requires the
checked downcast `as<T>(d) -> Option<T>` (a failed assertion yields `None`).

**Variadic calls (call-site).** A Go variadic `func(T, ...U)` is not surfaced as a
`Slice<U>` parameter; it is a call-site feature. The surfaced signature marks the function
variadic and carries `U` as its trailing element type. A call `f(t, u₁, u₂, …)` checks
the fixed leading params positionally, then each of zero or more trailing args against `U`
(with the coercion above — so a `...any` element `Dynamic` accepts any value). Code
generation emits the trailing args directly into the native Go variadic call,
`pkg.F(t, u₁, u₂)` — no intermediate list and no `xs...` spread. Together with the
`Dynamic` coercion this makes the everyday `fmt` calls work: `fmt::println("hello")`,
`fmt::println("a", "b")`, `fmt::println(1, "two", true)` (mixed types coerce to `Dynamic`),
`fmt::println()` (zero variadic args), and `fmt::printf("n=%d\n", 7)` (fixed format + a
variadic arg).

**Exporting rei to Go** inverts the mapping. An exported `pub fn … -> Result<T, E>`:
- with `E : Error` (an error type) ⇒ idiomatic `func F(…) (T, error)`; the boundary
  converts `Ok(v) → (v, nil)` and `Err(e) → (zero, e)`.
- with `E` not a Go error ⇒ the `Result[T, E]` struct (Go callers use
  `.IsOk()` / `.Value()` / `.Err()`).

A rei type whose method set covers a Go interface satisfies that interface structurally,
in both directions — the same structural rule that governs satisfaction of rei's own
interfaces (`E-Iface`, STATICS §5), not a special FFI case.

---

## 7. Readability

Code generation builds a Go syntax tree (`go/ast`) and prints it through
`go/format`, so the output is `gofmt`-clean. The generated Go does not carry
`//line` directives, so Go compiler errors and runtime panics report positions in
the generated `.go` rather than the originating `.rei`. Front-end diagnostics
(parse, type, exhaustiveness, nil-safety) still report `.rei` positions directly.

---

## 8. Translation soundness obligations

The translation must satisfy the following (these are `STATICS.md` §13, restated as
code-generation duties). Each is a property of `⟦·⟧` over core that is **well-formed** in
the sense of `CORE.md` §3; on core that is not, the translation is not required to do
anything, which is why the well-formedness check is an obligation on the front end
(`CORE.md` §4.1, §4.3) rather than a defensive measure in the back end.

1. **Go-typeability.** `⊢ P ok` ⇒ `⟦P⟧` type-checks under `go build`. (Each `⟦τ⟧`, each
   constraint, and each generated struct/interface is well-formed Go.)
2. **Totality.** Every `default: panic` arm emitted for an exhaustive `match` is
   dynamically unreachable.
3. **No rei-nil-deref.** Every `⟦*e⟧`/field access originates either from a reference
   formed by `&`/`&mut` of a live place, or from an FFI value already wrapped to
   `Option`/`Result`; so it is never nil in rei-typed code.
4. **Semantics preservation of sugar.** `⟦elaborate(e)⟧` agrees with the direct meaning of
   `use`/`|>`/`if let`; in particular the recognized-`use` early-return form equals the
   general closure form.

These obligations are checked by golden tests (`testdata/*.rei` → expected `*.go`) and by
compiling and running the output, as the code generator is built.
