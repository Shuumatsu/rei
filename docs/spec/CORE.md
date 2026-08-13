# rei — the core intermediate representation

> **Status: normative.** This document is part of the rei language specification and
> defines **core**: the typed intermediate representation that every rei implementation
> produces from the surface syntax and consumes to generate code. It specifies **rei v1**.
> Together with `GRAMMAR.md` (lexical and syntactic structure), `STATICS.md` (static
> semantics), `DYNAMICS.md` (dynamic semantics, by translation to Go) and `MODULES.md`
> (the module system) it is the authoritative definition of the language.
>
> Passages marked **Note** are non-normative. Companion design and rationale documents
> are non-normative; where such a document disagrees with this specification, this
> specification governs. `docs/design/IR.md` is the rationale companion to this document.

Core is a **contract, not an implementation detail.** It is the sole interface between a
rei front end and a rei back end:

```
surface AST ──elaborate(⇝)──▶ core ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
             STATICS.md            DYNAMICS.md §2–§5
             DYNAMICS.md §1
```

`STATICS.md` types the surface language; `DYNAMICS.md` §1 defines the elaboration that
produces core and §2–§5 the translation that consumes it. This document defines core
itself: its syntax (§1), its type language (§2), when a core program is **well-formed**
(§3), the obligations of the two transforms that meet at it (§4), and its **external
form** (§5), which is what makes conformance checkable across implementations.

Because core is a contract, adding, removing, or re-shaping a node is a change **to this
specification**, not a refactor. rei is pre-v1 and promises no stability, so such changes
are expected; what the contract requires is that they land here first, and that every
implementation then follow.

**Notation.** As `STATICS.md` §1, with these additions. In this document `e`, `s`, `p`,
`d` range over **core** expressions, statements, patterns and declarations; `e_s` denotes
a surface expression where the two must be distinguished. `ty(e)` is the type a core node
**carries** (§3); `⟨τ̄⟩` is a type-argument vector. `Σ`, `Ξ`, `Γ` are the contexts of §3.2.

Core is **fully annotated**: every expression and pattern carries its type. Its judgments
therefore *verify* a given typing rather than infer one — they are syntax-directed and
decidable (§3.7). This is the property that makes core independently checkable, and the
reason a back end may treat any state §3 forbids as impossible.

---

## 1. Abstract syntax

### 1.1 Modules and declarations

```
M   ::= module(path, ī, d̄, f̄)                       a module: one elaborated source file
i   ::= import(path, alias?)                        a resolved import
f   ::= foreigntype(path, D, sum?, derives, v̄)      an imported rei type's shape (§1.6)

d   ::= fn(stem, χ, f, ā, x̄:τ̄, τ_r, b)              function
      | type(stem, χ, D, ā, B, derives)             type declaration
      | interface(stem, χ, I, ā, ῑ, m̄σ)             interface declaration
      | impl(stem, D, m̄)                            method block
      | alias(stem, χ, N, ā, τ)                     transparent type alias
      | reexport(stem, χ, N, e)                     value re-export (MODULES.md §6.2)

B   ::= sum(v̄) | record(f̄ld) | newtype(τ)           type body
v   ::= variant(C, f̄ld, record?)                    one ADT constructor
fld ::= field(f, τ)                                 a declared field
m   ::= method(χ, m, ρ, τ_self, ā, x̄:τ̄, τ_r, b)     method definition
mσ  ::= methodsig(m, ρ, x̄:τ̄, τ_r)                   interface method signature
ρ   ::= self | &self | &mut self                    receiver kind (§2.2.2)
χ   ::= file | internal | external                  export level (MODULES.md §6)
a   ::= typaram(a, K)                               a type parameter and its bounds
b   ::= block(s̄, e?)                                a body: a block (§1.3)
```

`stem` is the **defining file stem** of a declaration: the fact of which file in the
package declares it. It exists because a package is the concatenation of its files
(`MODULES.md` §4) and two files may declare the same name at different visibility.
`stem` is a fact about the program; the naming *policy* that turns a stem into a target
identifier is specified in `MODULES.md` §9, belongs to the back end, and **must not**
appear in core.

### 1.2 Expressions

Every expression node carries its type (§3). Fields are listed in their **canonical
order**, which §5 encodes.

```
e ::= var(sym, ⟨τ̄⟩)                    resolved value reference
    | lit(κ_ℓ, ν)                      literal, carrying its decoded value ν (§1.7)
    | tuple(ē)                          (n ≥ 1)
    | slicelit(ē, e_tail?)              [ē] / [ē, ..e_tail]
    | slice(e, e_lo?, e_hi?, incl?)     e[lo..hi] / e[lo..=hi]
    | unary(⊙, e)                       ⊙ ∈ { - ! * & }   (& covers &mut — see K-Unary, §3.3)
    | binary(⊗, e₁, e₂)                 ⊗ natively available on the operand type (§1.5)
    | app(e_f, ē, ⟨τ̄⟩)                  application
    | dispatch(e_r, m, ē, ⟨τ̄⟩)          method call (static or dynamic receiver)
    | index(e, e_i)                     e[e_i]
    | select(e, f)                       value projection e.f
    | tuplefield(e, n)                  positional projection e.n
    | lam(x̄:τ̄, e)                       closure
    | match(e, ār)                      match
    | if(e_c, e_t, e_e)                 conditional (condition form only)
    | con(cref, ē)                      constructor application, args in declared order
    | record(f̄i)                        record literal, fields in declared order
    | recordupd(e, f̄i)                  { ..e, f: e, … }
    | downcast(τ, e)                    as<τ>(e) : Option<τ>   (DYNAMICS.md §6)
    | coerce(e)                         an implicit conversion made explicit (§1.5)
    | foreigncall(path, g, ē, variadic?)  a call into an imported Go package
    | block(s̄, e?)                      block as a value

ar  ::= arm(p, e_g?, e)                 one match arm, with an optional guard
fi  ::= fieldinit(f, e)                 one field of a record literal or update
sym ::= symbol(mod?, N, stem?, ς)       a resolved value name
ς   ::= local | param | topfn | ctor | builtin | crosspkg     symbol kind
cref::= conref(mod?, D, C)              a resolved constructor
```

`mod` is the **rei module path** of a cross-module reference, empty for a local or
same-package name. It is a fact about the program; the selector or import alias used in
emitted code is the back end's choice (`MODULES.md` §9, `DYNAMICS.md` §3).

### 1.3 Statements

```
s ::= let(p, μ, e)       bind an irrefutable pattern (§3.5)
    | assign(lv, e)      lv = e; the operator is always `=`
    | exprstmt(e)        evaluate for effect
μ ::= imm | mut          the binding's mutability tier
lv ::= var(…) | select(lv, f) | index(lv, e) | tuplefield(lv, n) | unary(*, lv)
```

`lv` is the l-value grammar: the subset of §1.2 admissible on the left of `assign`,
mirroring the places of `STATICS.md` §10. `μ` is that statement's mutability tier: `mut`
corresponds to the surface `let mut x`, and by `KS-Let` (§3.4) it is admissible only on a
single binder, exactly as in `STATICS.md` §8. The tier is retained rather than erased
because `KS-Assign` needs it (§2.2.2).

### 1.4 Patterns

Every pattern node carries its type (§3).

```
p ::= wild                       _
    | litpat(κ_ℓ, ν)             a literal, carrying its decoded value (§1.7)
    | bind(x)                    a binding occurrence
    | conpat(cref, p̄)            a resolved constructor pattern, args in declared order
    | recordpat(f̄p)              field-wise record / record-variant pattern
    | tuplepat(p̄)
    | slicepat(p̄, p_tail?)
    | orpat(p̄)                   (n ≥ 2)
    | aspat(x, p)                x @ p
fp ::= fieldpat(f, p)            a field pattern; the surface pun { f } is expanded to { f: bind(f) }
```

> **Note.** Compiling `match` to a decision tree — so that core patterns reduce to *test*
> and *bind* primitives — is a possible future simplification of this section. It is
> **not** part of rei v1: the algebraic pattern set above is normative, and exhaustiveness
> is decided on the surface tree (`STATICS.md` §9.2).

### 1.5 What core does not contain

§1.2–§1.4 is the complete node inventory: a surface form absent from it has **no** core
representation, so its absence is structural rather than a convention an implementation
must remember to uphold. Which surface forms those are, and what each becomes, is
`DYNAMICS.md` §1 — the elimination table is not repeated here.

Three eliminations that §1.2's inventory implies but `DYNAMICS.md` §1 does not name:

- **The `::` vs `.` distinction disappears.** A path member is a `var`/`app`, a projection
  is a `select`/`dispatch`; core has no flag recording which the programmer wrote.
- **`binary` is only for operators the target has natively on the operand type.** An
  operator that needs a capability method is an `app`/`dispatch` to that method
  (`K-Binary`, §3.3).
- **Every implicit conversion is explicit.** `Dynamic` boxing, FFI nil-wrapping and
  interface widening are a `coerce` whose carried type is the target; an implicit
  `&`/`&mut`/`*` is a `unary`.

### 1.6 Imported types

`foreigntype` carries the shape of a type declared in **another** rei package that this
module constructs, matches, or derives over, so that translation needs no access to the
defining package's source. It is identified by the pair (module path, type name) — never
by a target-language name.

### 1.7 Literals carry values, not lexemes

```
κ_ℓ ::= int | float | string | byte | bool | unit
```

A `lit` node carries a **decoded value** ν of the kind κ_ℓ: an integer, a floating-point
value, a sequence of bytes, a byte, a boolean, or nothing. Core holds **no source text**.
Consequently lexical concerns — escape decoding, raw-string handling, digit separators,
radix prefixes, and range validation — are discharged during lexing and elaboration
(`GRAMMAR.md`), never by a consumer of core.

> **Note.** A builtin whose surface form requires the raw lexeme — for example splitting a
> format literal at its interpolation holes — must perform that split during elaboration
> and represent the result structurally. It cannot recover the lexeme from core.

---

## 2. The type language

### 2.1 Grammar

Core's types are `STATICS.md` §2's `τ`, and its bounds are that document's `K` and `κ`.
The grammar is not restated here: §2.2 is the **complete** delta, so anything §2.2 does not
list is identical in both languages, by construction rather than by comparison.

### 2.2 Differences from the surface type language

These are the **normative** differences from `STATICS.md` §2. Each is a property an
implementation must establish before it may claim to have produced core.

They are governed by one criterion, and elaboration may not erase anything else:

> **A distinction may be erased only if no judgment of §3 and no rule of `DYNAMICS.md`
> §2–§5 mentions it.**

Core is a typed calculus, not merely a lowering step: it states its own typing rules
(§3) and must be re-checkable against them without consulting the surface tree. A
distinction one of those rules needs is therefore **program information**, and dropping it
would make the corresponding rule unstatable — so "the target does not need it" is *not*
sufficient grounds for erasure. `Meta` (§2.2.1) is erased because it is not a distinction
in the program at all but state in the solver; a scheme (§2.2.3) is not erased but
relocated; sugar (§1.5) is erased because §3 and `DYNAMICS.md` define every judgment on
its expansion instead.

**2.2.1 No unification variables.** The surface type language is inhabited, during
inference, by unification variables (`STATICS.md` §12). Core's is **not**. There is no
metavariable form anywhere in §2, so a core type is a finished value: comparable structurally,
serializable (§5), and independent of any solver state. Elaboration must therefore
resolve every type it records; an unresolved type is a failure of elaboration, reported
against surface syntax, and never a core node.

**2.2.2 Mutability is kept.** Core retains both reference forms, `&τ` and `&mut τ`, the
`mut` tier on bindings (§1.3), and all three receiver kinds (§1.1) — even though
`DYNAMICS.md` §2 erases `&mut τ` to the same Go pointer as `&τ`. Two rules need the
distinction and would otherwise be unstatable:

- `KS-Assign` and `K-Unary` (§3.3, §3.4) are sound only under the mutability
  side-condition of `STATICS.md` §10: writing through a `&τ`, or to an immutable binding,
  is ill-formed core. Without the distinction core could not say so, and — because Go has
  no immutable reference — a violation would translate to Go that compiles and silently
  mutates. Nothing downstream would catch it.
- `DYNAMICS.md` §3 gives `&mut self` a Go **pointer** receiver and `self`/`&self` a value
  receiver, so the receiver kind is load-bearing for translation as well.

This is the criterion above doing its work: erasure follows from what the rules need, not
from what the target happens to represent identically.

**2.2.3 No schemes.** `σ ::= ∀ā. Q ⇒ τ` is not a core type. Quantification exists only as
a **declaration form**: the `ā` of a `fn`, `type`, `interface`, `impl` method, or `alias`
(§1.1), each `typaram(a, K)` carrying its bounds. Instantiation is correspondingly
**explicit**: the `⟨τ̄⟩` on `var`, `app` and `dispatch`. Nothing in core is implicitly
polymorphic.

**2.2.4 Type parameters are identified by name.** Within a declaration, `a` denotes the
`typaram` of that name in scope. Core assigns type variables no identity beyond their
name, and bounds are recorded per name. Two core types are equal iff they are
structurally equal.

**2.2.5 Aliases are expanded at every use.** A `using` alias never appears as a type in
core; each use is replaced by its target. An `alias` **declaration** survives (§1.1) only
so that an importing package can be shown the alias (`MODULES.md` §6.2).

### 2.3 Type arguments

```
⟨τ̄⟩ ::= ⟨⟩ | ⟨τ₁,…,τₙ⟩ | elided
```

A type-argument vector is one of three things, and the distinction is normative:

- `⟨⟩` — the reference is not generic; there is nothing to instantiate.
- `⟨τ̄⟩` — the instantiation, **fully solved**, in the order of the callee's type
  parameters. `n` must equal the callee's parameter count.
- `elided` — the front end has *deliberately* delegated instantiation to the target
  language's own inference. This is a choice the front end records, not the residue of an
  unfinished one.

An implementation must not encode "instantiation unknown" as a partially solved vector:
by §2.2.1 there is no form for an unsolved type, so a vector is either complete or
`elided`.

> **Note.** `elided` exists because Go infers type arguments at a call site and emitting
> them is often noise (`DYNAMICS.md` §7). It is a statement about output style. Whether a
> given call elides is an implementation choice; that it is *recorded as such* is not.

### 2.4 Type well-formedness  `Σ; Ξ ⊢ τ ok`

Well-formedness is `STATICS.md` §4 (`WF-*`) and entailment is `STATICS.md` §5 (`E-*`),
both read over §2's type language. Core **adds no rule and changes none**: §2.2's differences
remove forms and relocate quantification, neither of which any `WF-*`/`E-*` premise
mentions, and elaboration does not alter bounds. The rules are therefore not restated
here — `STATICS.md` is their single source of truth.

---

## 3. Well-formedness and typing  `Σ; Ξ; Γ ⊢ e ✓`

### 3.1 The invariants

A core module is **well-formed** when four properties hold. They are what a consumer of
core is entitled to assume, and what `§4`'s `Lint` decides.

1. **Fully typed.** Every expression and pattern carries a type; that type is `ok` (§2.4)
   and is justified by the rules of §3.3–§3.6.
2. **Resolved.** Every `symbol` has a known kind `ς` and names something in `Σ` or `Γ`;
   every `conref` names a declared variant of a declared type; every `select` names a
   declared field of its receiver's type.
3. **No sugar.** Guaranteed structurally by §1.5: the eliminated forms have no node.
4. **No solver state.** Guaranteed structurally by §2.2.1: no type in core can be an
   unsolved variable, and no type-argument vector can be partially solved (§2.3).
5. **Mutability-sound.** Every `assign`, and every reference formed at type `&mut τ`,
   satisfies `mut(·)` (§3.3, §3.4). This
   is listed separately from (1) because it is the one discipline the target cannot
   re-check on our behalf: Go has no immutable reference, so a violation compiles.

### 3.2 Contexts

```
Σ   program signature — as STATICS.md §3, plus the imported-type shapes of §1.6.
Ξ   the type parameters of the enclosing declaration, with their bounds (a : K).
Γ   local term context — x ↦ (τ, μ) with μ ∈ {imm, mut}, as STATICS.md §3. Locals are
    monomorphic: Γ holds a τ, never a σ (§2.2.3).
```

### 3.3 Expressions

The judgment is `Σ;Ξ;Γ ⊢ e ✓`, read "`e` is well-formed core". It presupposes the
carried type `ty(e)` and checks it; it never computes one.

```
symbol(mod,N,stem,ς) resolves in Σ∪Γ to ∀ā.Q⇒τ    ⟨τ̄⟩ instantiates ā (§2.3)    Σ;Ξ ⊨ Q[ā↦τ̄]    ty(e)=τ[ā↦τ̄]
──────────────────────────────────────────────────────────────────────────────────────────────────────────── K-Var
Σ;Ξ;Γ ⊢ var(symbol(mod,N,stem,ς), ⟨τ̄⟩) ✓

ν is a value of kind κ_ℓ    ty(e) = ty(κ_ℓ)         Σ;Ξ;Γ ⊢ e_f ✓    ty(e_f) = fn(τ̄)->τ_r
─────────────────────────────────────────── K-Lit   (Σ;Ξ;Γ ⊢ eᵢ ✓)   (ty(eᵢ) = τᵢ)    ty(e) = τ_r
Σ;Ξ;Γ ⊢ lit(κ_ℓ, ν) ✓                               ─────────────────────────────────────────── K-App
                                                    Σ;Ξ;Γ ⊢ app(e_f, ē, ⟨τ̄⟩) ✓

Σ;Ξ;Γ ⊢ e_r ✓    m of ty(e_r) : fn(ρ, τ̄) -> τ_ρ in Σ    ⟨τ̄⟩ instantiates m's params
(Σ;Ξ;Γ ⊢ eᵢ ✓)   (ty(eᵢ) = τᵢ)    ty(e) = τ_ρ
──────────────────────────────────────────────────────────────────────────────────── K-Dispatch
Σ;Ξ;Γ ⊢ dispatch(e_r, m, ē, ⟨τ̄⟩) ✓

cref names variant C of D<τ̄> in Σ    C's declared fields are τ̄_C, in order
(Σ;Ξ;Γ ⊢ eᵢ ✓)   (ty(eᵢ) = τ_Cᵢ)    |ē| = |τ̄_C|    ty(e) = D<τ̄>
──────────────────────────────────────────────────────────────────────── K-Con
Σ;Ξ;Γ ⊢ con(cref, ē) ✓

ty(e) = D<τ̄>, a record with declared fields f̄:τ̄_f in order    f̄i covers f̄ exactly once, in order
(Σ;Ξ;Γ ⊢ eᵢ ✓)   (ty(eᵢ) = τ_fᵢ)
───────────────────────────────────────────────────────────────────────────────────────────── K-Record
Σ;Ξ;Γ ⊢ record(f̄i) ✓

Σ;Ξ;Γ ⊢ e_b ✓   ty(e_b) = ty(e) = D<τ̄>   f̄i ⊆ D's fields, each at most once, in declared order
────────────────────────────────────────────────────────────────────────────────────────────── K-RecordUpd
Σ;Ξ;Γ ⊢ recordupd(e_b, f̄i) ✓

Σ;Ξ;Γ ⊢ e_r ✓    field f : τ_f of ty(e_r)    ty(e) = τ_f
──────────────────────────────────────────────────────── K-Select
Σ;Ξ;Γ ⊢ select(e_r, f) ✓

Σ;Ξ;Γ ⊢ e_r ✓   ty(e_r) = (τ₁,…,τₙ)   1 ≤ n' ≤ n   ty(e) = τ_n'
─────────────────────────────────────────────────────────────── K-TupleField
Σ;Ξ;Γ ⊢ tuplefield(e_r, n') ✓

Σ;Ξ;Γ, x̄:τ̄ ⊢ e_b ✓   ty(e_b) = τ_r   ty(e) = fn(τ̄)->τ_r
──────────────────────────────────────────────────────── K-Lam
Σ;Ξ;Γ ⊢ lam(x̄:τ̄, e_b) ✓

Σ;Ξ;Γ ⊢ e_c ✓   ty(e_c) = Bool   Σ;Ξ;Γ ⊢ e_t ✓   Σ;Ξ;Γ ⊢ e_e ✓   ty(e_t) = ty(e_e) = ty(e)
───────────────────────────────────────────────────────────────────────────────────────── K-If
Σ;Ξ;Γ ⊢ if(e_c, e_t, e_e) ✓

Σ;Ξ;Γ ⊢ e_s ✓   (Σ;Ξ ⊢ pᵢ ⇐ ty(e_s) ⊣ Γᵢ)   (Σ;Ξ;Γ,Γᵢ ⊢ e_gᵢ ✓, ty(e_gᵢ)=Bool)   (Σ;Ξ;Γ,Γᵢ ⊢ eᵢ ✓, ty(eᵢ)=ty(e))
─────────────────────────────────────────────────────────────────────────────────────────────────────────────── K-Match
Σ;Ξ;Γ ⊢ match(e_s, ār) ✓

Σ;Ξ;Γ ⊢ e_x ✓   ty(e_x) = Dynamic   Σ;Ξ ⊢ τ ok   ty(e) = Option<τ>
────────────────────────────────────────────────────────────────── K-Downcast
Σ;Ξ;Γ ⊢ downcast(τ, e_x) ✓

Σ;Ξ;Γ ⊢ e_x ✓   ty(e_x) ⇝coerce ty(e)   (DYNAMICS.md §6)
──────────────────────────────────────────────────────── K-Coerce
Σ;Ξ;Γ ⊢ coerce(e_x) ✓

(Σ;Ξ;Γ ⊢ eᵢ ✓)   path names an imported Go package in Σ   g is a member of it   ty(e) is its marshaled result
─────────────────────────────────────────────────────────────────────────────────────────────────────────── K-Foreign
Σ;Ξ;Γ ⊢ foreigncall(path, g, ē, variadic) ✓

Σ;Ξ;Γ ⊢ s̄ ⊣ Γ'   Σ;Ξ;Γ' ⊢ e_r ✓   ty(e_r) = ty(e)          Σ;Ξ;Γ ⊢ s̄ ⊣ Γ'   ty(e) = Unit
───────────────────────────────────────────────── K-Block    ───────────────────────────── K-BlockUnit
Σ;Ξ;Γ ⊢ block(s̄, e_r) ✓                                      Σ;Ξ;Γ ⊢ block(s̄, ·) ✓
```

`tuple`, `slicelit`, `slice`, `index` and `unary` are congruence cases: each operand is
`✓`, and the carried type is the one `STATICS.md` §7 assigns the corresponding surface
form. Two further rules are not congruences and are stated:

```
⊗ is available natively on ty(e₁) in the target (DYNAMICS.md §2)
Σ;Ξ;Γ ⊢ e₁ ✓   Σ;Ξ;Γ ⊢ e₂ ✓   ty(e₁) = ty(e₂)   ty(e) = result type of ⊗
──────────────────────────────────────────────────────────────────────── K-Binary
Σ;Ξ;Γ ⊢ binary(⊗, e₁, e₂) ✓

Σ;Ξ;Γ ⊢ e_x ✓    ⊙ = &  ⟹  ty(e) ∈ { &ty(e_x), &mut ty(e_x) },  and Γ ⊢ mut(e_x) when ty(e) = &mut τ
⊙ = *  ⟹  ty(e_x) ∈ { &ty(e), &mut ty(e) }      ⊙ ∈ {-, !}  ⟹  ty(e) = ty(e_x), natively available on it
──────────────────────────────────────────────────────────────────────────────────────────────────────── K-Unary
Σ;Ξ;Γ ⊢ unary(⊙, e_x) ✓
```

`K-Binary` is the operator discipline of §1.5 made a rule: an operator the target does
not have on that type is not representable as `binary`, so an implementation cannot emit
one by accident. This is where `STATICS.md` §13 (Go-typeability) is discharged for
operators.

### 3.4 Statements  `Σ; Ξ; Γ ⊢ s ⊣ Γ'`

```
Σ;Ξ;Γ ⊢ e ✓   Σ;Ξ ⊢ p ⇐ ty(e) ⊣ Γ_p   p is irrefutable (§3.5)   μ = mut ⟹ p = bind(x)
──────────────────────────────────────────────────────────────────────────────────── KS-Let
Σ;Ξ;Γ ⊢ let(p, μ, e) ⊣ Γ ⊕ μ(Γ_p)

lv ∈ the l-value grammar (§1.3)   Σ;Ξ;Γ ⊢ lv ✓   Γ ⊢ mut(lv)   Σ;Ξ;Γ ⊢ e ✓   ty(e) = ty(lv)
────────────────────────────────────────────────────────────────────────────────────────── KS-Assign
Σ;Ξ;Γ ⊢ assign(lv, e) ⊣ Γ

Σ;Ξ;Γ ⊢ e ✓
──────────────────────────── KS-Expr
Σ;Ξ;Γ ⊢ exprstmt(e) ⊣ Γ
```

`mut(lv)` and the place judgment `▷ place` are `STATICS.md` §10, read over §1.3's l-value
grammar; they are not restated here. `μ(Γ_p)` tiers the pattern's binders: `mut` for
`μ = mut`, `imm` otherwise.

This is the rule §2.2.2 exists for. Because Go has no immutable reference, a violation of
`mut(lv)` does **not** surface as a Go compile error — it becomes a silent mutation. It is
therefore precisely the class of defect that must be decided here, at the boundary, rather
than left to the target.

`Γ ⊕ Γ_p` is update-with-shadowing (`STATICS.md` §8): a later binding shadows an earlier
one, possibly at a different type. Resolving shadowing into distinct target identifiers is
the back end's obligation (`DYNAMICS.md` §5), not a core-level renaming.

### 3.5 Patterns  `Σ; Ξ ⊢ p ⇐ τ ⊣ Γ'`

Pattern typing is `STATICS.md` §9.1 with the resolutions of §1.4 already performed: a
`conpat` carries its `conref` (no contextual form to resolve) and a punned field is
expanded. `orpat` requires an identical binding set and types across all alternatives.
The binders within one pattern are distinct.

A pattern is **irrefutable** iff it is `wild`, `bind`, an `aspat` whose inner pattern is
irrefutable, a `tuplepat` all of whose elements are, a `recordpat` all of whose field
patterns are, or a `conpat` whose type has exactly one variant and whose arguments all
are. `litpat`, `slicepat` and `orpat` are refutable, as is any `conpat` on a type with
more than one variant.

**Irrefutability is required by `KS-Let`.** A refutable pattern in a binding position is
ill-formed core, not a condition for a consumer to detect: `translate` binds a `let`
without a failure path (`DYNAMICS.md` §4).

### 3.6 Declarations and modules

```
Ξ = ā   (Σ;Ξ ⊢ τᵢ ok)   Σ;Ξ ⊢ τ_r ok   Σ;Ξ;{x̄:τ̄} ⊢ b ✓   ty(b) = τ_r
─────────────────────────────────────────────────────────────────── KD-Fn
Σ ⊢ fn(stem, χ, f, ā, x̄:τ̄, τ_r, b) ✓

Ξ = ā, (b̄ : ∅)   Σ;Ξ ⊢ τ_self ok   (Σ;Ξ ⊢ τᵢ ok)   Σ;Ξ ⊢ τ_r ok   Σ;Ξ;{self:τ_ρ, x̄:τ̄} ⊢ b ✓   ty(b) = τ_r
────────────────────────────────────────────────────────────────────────────────────────────────────── KD-Method
Σ ⊢ method(χ, m, ρ, τ_self, b̄, x̄:τ̄, τ_r, b) ✓        where τ_ρ = τ_self / &τ_self / &mut τ_self per ρ
```

`type`, `interface` and `alias` declarations are `ok` iff every type they mention is `ok`
under their own parameters (§2.4) and their shape obligations of `STATICS.md` §11 hold. A
`reexport`'s target must be `✓` and resolve to a function. A **module** is well-formed iff
every declaration is, every `import` path is in `Σ`, and each `foreigntype` (§1.6) agrees
with the shape `Σ` records for that type.

Core does **not** restate the coherence conditions of `STATICS.md` §11 (no duplicate
constructor; at most one method of a name per type). They are surface-level conditions on
`Σ`, and `Σ` is unchanged by elaboration.

### 3.7 Decidability

Every judgment of §3 is decidable, and deciding it requires no unification: each rule's
premises are equalities between **given** types (§3.1.1, §2.2.1), lookups in `Σ`/`Ξ`/`Γ`,
and structural recursion into strictly smaller nodes. `Lint` (§4.3) is therefore a total
decision procedure for well-formedness, not an approximation of one.

---

## 4. The transforms that meet at core

### 4.1 `elaborate` — the producer

```
elaborate : surface module × Σ  ⇀  core module
```

Elaboration is defined by `DYNAMICS.md` §1 and is type-directed: it consults
`STATICS.md`. Its obligations toward this document are:

1. **Well-formedness.** When it succeeds, its output satisfies §3. This is a
   post-condition of the front end, not a hope about it.
2. **Totality on well-typed input.** If `⊢ P ok` (`STATICS.md` §11) then `elaborate(P)`
   is defined.
3. **Diagnostics stay on the surface.** Core carries no source positions, by §1. Every
   diagnostic is emitted during elaboration, against surface syntax, so a message names
   what the programmer wrote (`f $ x`) and never its elaboration.
4. **Nothing deferred.** Every choice §1.5 lists as eliminated, and every type §2.2.1
   requires solved, is settled here. Elaboration may not leave a decision for its
   consumer to repeat.

### 4.2 `translate` — the consumer

```
translate : core module → target source
```

Translation is defined by `DYNAMICS.md` §2–§5. Its obligations are:

1. **Totality on well-formed core.** `translate` is a total function on modules
   satisfying §3. Every node kind of §1 has a translation.
2. **No re-derivation.** It may not recompute a fact core already carries, and may not
   consult the surface tree — it has no access to one.
3. **Every impossibility cites a rule.** Where a back end rules a state out — a panic, an
   `unreachable`, an exhaustive `switch` with no default — §3 must **forbid** that state.
   An invariant a back end relies on but §3 does not decide is a conformance defect in
   this specification or in the back end, and must be fixed in one of them rather than
   documented in a comment.

### 4.3 `Lint` — the decision procedure

An implementation must provide a decision procedure for §3 over a core module, and must
be able to run it on the production path (behind a diagnostic flag at minimum). Its
purpose is to locate a defect at the boundary it originates from: a `Lint` failure
convicts the front end, whereas a malformed target program convicts the back end. A
procedure exercised only by tests does not discharge this obligation, because the states
it is meant to catch arise from inputs tests do not contain.

---

## 5. External form

Core has a **canonical external form**: a textual s-expression encoding. It exists
because a specification whose subject cannot leave one process cannot be conformed to by
two implementations. The same encoding serves the package interface of `MODULES.md` §8.

**Encoding.** A node is `(head field₁ … fieldₙ)`, where `head` is the node's name from §1
and the fields are in the **canonical order** §1 lists. Atoms are: symbols (bare), strings
(double-quoted, with `\"`, `\\`, `\n`, `\t`, `\r`, and `\xNN` escapes), and integers
(decimal, optionally signed). An absent optional field is `#f`; a vector is a
parenthesized sequence. Types are encoded by `STATICS.md` §2's `τ` under the same scheme.
Because the encoding is a function of §1's node inventory and field order, it cannot drift
from the syntax it encodes: changing a node changes the encoding, visibly.

**Laws.** Let `enc` and `dec` be the encoder and decoder. An implementation must satisfy:

1. **Round-trip.** `dec ∘ enc = id` on well-formed modules — the decoded module is *equal*
   to the original, not merely equivalent. Structural equality is available because core
   holds no pointer identity (§2.2.4) and no solver state (§2.2.1); this law is how those
   two properties are tested.
2. **Canonicity.** `enc ∘ dec = id` on well-formed encodings: a module has exactly one
   encoding, so encodings can be compared and used as golden artifacts.
3. **Translation invariance.** `translate(dec(enc(M))) = translate(M)`, byte for byte. A
   back end may depend on nothing that the external form does not carry.

**Note.** Law 3 is the operative test of this whole document. If it holds, core is a
protocol: a front end and a back end can be developed, tested and replaced
independently, and two implementations of rei can be checked against each other by
comparing core rather than output.

---

## 6. Conformance obligations

An implementation of rei conforms to this document iff:

1. `elaborate` discharges §4.1 — its output is §3-well-formed whenever it succeeds.
2. `translate` discharges §4.2 — total on §3-well-formed core, consulting nothing else.
3. A decision procedure for §3 exists and is runnable on the production path (§4.3).
4. The external form satisfies §5's three laws.
5. No representation of the program's meaning is maintained alongside core. A consumer of
   core is given core and nothing more: the facts of §1 and §2 are the whole contract, so
   a side-table keyed by surface syntax, a solver state, or a target-naming decision
   reachable from core is a conformance failure.

Obligations 1–2 are how this document meets `STATICS.md` §13 and `DYNAMICS.md` §8: those
soundness obligations are properties of `translate` over core that satisfies §3.
