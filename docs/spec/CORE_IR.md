# rei — the core IR

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **core IR**: the typed calculus a rei program denotes once its syntax has been resolved. It is the smaller of rei's two abstract syntaxes, and the one code generation reads. It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs. `docs/compiler/IR.md` is the rationale companion to this document.

Core is the language a rei program speaks once every choice its syntax leaves open has been made:

```
surface IR ──elaborate(⇝)──▶ core IR ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
           ELABORATION.md            CODEGEN.md
           TYPING.md
```

`TYPING.md` types the surface language; `ELABORATION.md` defines the transform that produces core and `CODEGEN.md` the one that gives it its meaning. This document defines core itself: its syntax (§1), its type language (§2), and when a core program is **well-formed** (§3).

**Notation.** As `TYPING.md` §1, with these additions. In this document `e`, `s`, `p`, `d` range over **core** expressions, statements, patterns and declarations; `e_s` denotes a surface expression where the two must be distinguished. `ty(e)` is the type a core node **carries** (§3); `⟨τ̄⟩` is a type-argument vector. `Σ`, `Ξ`, `Γ` are the contexts of §3.2.

Core is **fully annotated**: every expression and pattern carries its type. Its judgments therefore *verify* a given typing rather than infer one — they are syntax-directed and decidable (§3.7). Core is thus a typed calculus in its own right, checkable without reference to the syntax it came from.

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
ρ   ::= self | &self | &mut self                    receiver kind (§2.2)
χ   ::= file | internal | external                  export level (MODULES.md §6)
a   ::= typaram(a, K)                               a type parameter and its bounds
b   ::= block(s̄, e?)                                a body: a block (§1.3)
```

`stem` is the **defining file stem** of a declaration: which file in the package declares it. A package is the concatenation of its files (`MODULES.md` §4), and two files may declare the same name at different visibility. `stem` is a fact about the program; the naming *policy* that turns a stem into a Go identifier is `MODULES.md` §9.

### 1.2 Expressions

Every expression node carries its type (§3). Fields are listed in their **canonical order**.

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
    | tuplefield(e, i)                  positional projection e.i  (i from 0)
    | lam(x̄:τ̄, e)                       closure
    | match(e, ār)                      match
    | if(e_c, e_t, e_e)                 conditional (condition form only)
    | con(cref, ē)                      constructor application, args in declared order
    | record(f̄i)                        record literal, fields in declared order
    | recordupd(e, f̄i)                  { ..e, f: e, … }
    | downcast(τ, e)                    as<τ>(e) : Option<τ>   (FFI.md §6)
    | coerce(e)                         an implicit conversion made explicit (§1.5)
    | foreigncall(path, g, ē, variadic?)  a call into an imported Go package
    | block(s̄, e?)                      block as a value

ar  ::= arm(p, e_g?, e)                 one match arm, with an optional guard
fi  ::= fieldinit(f, e)                 one field of a record literal or update
sym ::= symbol(mod?, N, stem?, ς)       a resolved value name
ς   ::= local | param | topfn | builtin | crosspkg     symbol kind
cref::= conref(mod?, D, C)              a resolved constructor
```

`mod` is the **rei module path** of a cross-module reference, empty for a local or same-package name. It is a fact about the program; the selector or import alias used in emitted Go is `MODULES.md` §9.

A constructor is named by a `conref`, never by a `symbol`: a `symbol` has no room for the owning type, and a variant is meaningless without it. Every constructor occurrence is therefore a `con`, and one used as a function value is eta-expanded (`ELABORATION.md` §3.6).

### 1.3 Statements

```
s ::= let(p, μ, e)       bind an irrefutable pattern (§3.5)
    | assign(lv, e)      lv = e; the operator is always `=`
    | exprstmt(e)        evaluate for effect
μ ::= imm | mut          the binding's mutability tier
lv ::= var(…) | select(lv, f) | index(lv, e) | tuplefield(lv, i) | unary(*, lv)
```

`lv` is the l-value grammar: the subset of §1.2 admissible on the left of `assign`, mirroring the places of `TYPING.md` §10. `μ` is that statement's mutability tier: `mut` corresponds to the surface `let mut x`, and by `KS-Let` (§3.4) it is admissible only on a single binder, as in `TYPING.md` §8. `KS-Assign` reads the tier (§2.2).

### 1.4 Patterns

Every pattern node carries its type (§3).

```
p ::= wild                       _
    | litpat(κ_ℓ, ν)             a literal, carrying its decoded value (§1.7)
    | bind(x)                    a binding occurrence
    | conpat(cref, p̄)            a resolved constructor pattern, args in declared order
    | recordpat(f̄p)              field-wise pattern on a record type
    | tuplepat(p̄)
    | slicepat(p̄, p_tail?)
    | orpat(p̄)                   (n ≥ 2)
    | aspat(x, p)                x @ p
fp ::= fieldpat(f, p)            a field pattern; the surface pun { f } is expanded to { f: bind(f) }
```

A record-form **constructor** pattern is a `conpat`, its sub-patterns reordered into declared field order: the constructor tag is what a `match` dispatches on, and `recordpat` carries none.

> **Note.** Compiling `match` to a decision tree, so that core patterns reduce to *test* and *bind* primitives, is a possible future simplification of this section. rei v1 uses the algebraic pattern set above, and exhaustiveness is decided on the surface IR (`TYPING.md` §9.2).

### 1.5 What core does not contain

§1.2–§1.4 is the complete node inventory: a surface form absent from it has **no** core representation, so its absence is structural rather than a convention. `ELABORATION.md` §2 maps every surface form to what it becomes.

Three eliminations follow from §1.2's inventory:

- **The `::` vs `.` distinction disappears.** A path member is a `var`/`app`, a projection is a `select`/`dispatch`; core records no flag for which the programmer wrote.
- **`binary` is only for operators the target has natively on the operand type.** An operator that needs a capability method is an `app`/`dispatch` to that method (`K-Binary`, §3.3).
- **Every implicit conversion is explicit.** `Dynamic` boxing, FFI nil-wrapping and interface widening are a `coerce` whose carried type is the target; an implicit `&`/`&mut`/`*` is a `unary`.

### 1.6 Imported types

`foreigntype` carries the shape of a type declared in **another** rei package that this module constructs, matches, or derives over, so that translation needs no access to the defining package's source. It is identified by the pair (module path, type name).

### 1.7 Literals carry values

```
κ_ℓ ::= int | float | string | byte | bool | unit
```

A `lit` node carries a **decoded value** ν of the kind κ_ℓ: an integer, a floating-point value, a sequence of bytes, a byte, a boolean, or nothing. Core holds **no source text**. Lexical concerns — escape decoding, raw-string handling, digit separators, radix prefixes, and range validation — are discharged during lexing and elaboration (`SYNTAX.md` §5, `ELABORATION.md` §6.3).

> **Note.** A builtin whose surface form requires the raw lexeme, such as splitting a format literal at its interpolation holes, performs that split during elaboration and represents the result structurally (`SURFACE_IR.md` §2.4).

---

## 2. The type language

### 2.1 Grammar

Core's types are `TYPING.md` §2's `τ`, and its bounds are that document's `K` and `κ`. §2.2 is the complete delta, so anything §2.2 does not list is identical in both languages.

### 2.2 Relation to the surface type language

Erasure is governed by one criterion:

> **A distinction is erased only if no judgment of §3 and no rule of `CODEGEN.md` §2–§5 mentions it.**

A distinction one of those rules needs is program information: erasing it would make the corresponding rule unstatable, and the program would have lost part of its meaning.

**2.2.1 No unification variables.** The surface type language is inhabited, during inference, by unification variables (`TYPING.md` §12). Core's is not: there is no metavariable form anywhere in §2, so a core type is a finished value — comparable structurally, encodable (§5), and independent of any solver state. Elaboration resolves every type it records; an unresolved type is a failure of elaboration, reported against surface syntax.

**2.2.2 Mutability is retained.** Core carries both reference forms, `&τ` and `&mut τ`, the `mut` tier on bindings (§1.3), and all three receiver kinds (§1.1), while `CODEGEN.md` §2 erases `&mut τ` to the same Go pointer as `&τ`. Two rules mention the distinction:

- `KS-Assign` and `K-Unary` (§3.3, §3.4) are sound under the mutability side-condition of `TYPING.md` §10: writing through a `&τ`, or to an immutable binding, is ill-formed core. Go has no immutable reference, so such a write translates to Go that compiles and mutates; §3.4 is where it is decided.
- `CODEGEN.md` §3 gives `&mut self` a Go **pointer** receiver and `self`/`&self` a value receiver, so the receiver kind is load-bearing for translation.

**2.2.3 No schemes.** `σ ::= ∀ā. Q ⇒ τ` is not a core type. Quantification is a **declaration form**: the `ā` of a `fn`, `type`, `interface`, `impl` method, or `alias` (§1.1), each `typaram(a, K)` carrying its bounds. Instantiation is **explicit**: the `⟨τ̄⟩` on `var`, `app` and `dispatch`. Nothing in core is implicitly polymorphic.

**2.2.4 Type parameters are identified by name.** Within a declaration, `a` denotes the `typaram` of that name in scope. Core assigns type variables no identity beyond their name, and bounds are recorded per name. Two core types are equal iff they are structurally equal.

**2.2.5 Aliases are expanded at every use.** A `using` alias never appears as a type in core; each use is replaced by its target. An `alias` **declaration** survives (§1.1) so that an importing package can be shown the alias (`MODULES.md` §6.2).

### 2.3 Type arguments

```
⟨τ̄⟩ ::= ⟨⟩ | ⟨τ₁,…,τₙ⟩ | elided
```

A type-argument vector is one of three things:

- `⟨⟩` — the reference is not generic; there is nothing to instantiate.
- `⟨τ̄⟩` — the instantiation, **fully solved**, in the order of the callee's type parameters. `n` equals the callee's parameter count.
- `elided` — instantiation is delegated to Go's own inference at the call site.

By §2.2.1 there is no form for an unsolved type, so a vector is either complete or `elided`.

> **Note.** `elided` exists because Go infers type arguments at a call site and emitting them is often noise. Which calls elide is not fixed by this document; that the choice is recorded rather than left implicit is.

### 2.4 Type well-formedness  `Σ; Ξ ⊢ τ ok`

Well-formedness is `TYPING.md` §4 (`WF-*`) and entailment is `TYPING.md` §5 (`E-*`), both read over §2's type language. Core adds no rule and changes none: §2.2's differences remove forms and relocate quantification, neither of which any `WF-*`/`E-*` premise mentions, and elaboration does not alter bounds.

---

## 3. Well-formedness and typing  `Σ; Ξ; Γ ⊢ e ✓`

### 3.1 The invariants

A core module is **well-formed** when five properties hold.

1. **Fully typed.** Every expression and pattern carries a type; that type is `ok` (§2.4) and is justified by the rules of §3.3–§3.6.
2. **Resolved.** Every `symbol` has a known kind `ς` and names something in `Σ` or `Γ`; every `conref` names a declared variant of a declared type; every `select` names a declared field of its receiver's type.
3. **No sugar.** Structural, by §1.5: the eliminated forms have no node.
4. **No solver state.** Structural, by §2.2.1: no type in core is an unsolved variable, and no type-argument vector is partially solved (§2.3).
5. **Mutability-sound.** Every `assign`, and every reference formed at type `&mut τ`, satisfies `mut(·)` (§3.3, §3.4). This is listed separately from (1) because it is the one discipline Go cannot re-check: Go has no immutable reference, so a violation would compile.

### 3.2 Contexts

```
Σ   program signature — as TYPING.md §3, plus the imported-type shapes of §1.6.
Ξ   the type parameters of the enclosing declaration, with their bounds (a : K).
Γ   local term context — x ↦ (τ, μ) with μ ∈ {imm, mut}, as TYPING.md §3. Locals are
    monomorphic: Γ holds a τ, never a σ (§2.2.3).
```

### 3.3 Expressions

The judgment is `Σ;Ξ;Γ ⊢ e ✓`, read "`e` is well-formed core". It presupposes the carried type `ty(e)` and checks it.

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

Σ;Ξ;Γ ⊢ e_r ✓   ty(e_r) = (τ₀,…,τ_{n-1})   0 ≤ i < n   ty(e) = τᵢ
──────────────────────────────────────────────────────────────── K-TupleField
Σ;Ξ;Γ ⊢ tuplefield(e_r, i) ✓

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

Σ;Ξ;Γ ⊢ e_x ✓   ty(e_x) ⇝coerce ty(e)   (TYPING.md §6, FFI.md §4, §6)
──────────────────────────────────────────────────────── K-Coerce
Σ;Ξ;Γ ⊢ coerce(e_x) ✓

(Σ;Ξ;Γ ⊢ eᵢ ✓)   path names an imported Go package in Σ   g is a member of it   ty(e) is its marshaled result
─────────────────────────────────────────────────────────────────────────────────────────────────────────── K-Foreign
Σ;Ξ;Γ ⊢ foreigncall(path, g, ē, variadic) ✓

Σ;Ξ;Γ ⊢ s̄ ⊣ Γ'   Σ;Ξ;Γ' ⊢ e_r ✓   ty(e_r) = ty(e)          Σ;Ξ;Γ ⊢ s̄ ⊣ Γ'   ty(e) = Unit
───────────────────────────────────────────────── K-Block    ───────────────────────────── K-BlockUnit
Σ;Ξ;Γ ⊢ block(s̄, e_r) ✓                                      Σ;Ξ;Γ ⊢ block(s̄, ·) ✓
```

`tuple`, `slicelit`, `slice` and `index` are congruence cases: each operand is `✓`, and the carried type is the one `TYPING.md` §7 assigns the corresponding surface form. Two further rules are stated:

```
⊗ is available natively on ty(e₁) in the target (CODEGEN.md §2)
Σ;Ξ;Γ ⊢ e₁ ✓   Σ;Ξ;Γ ⊢ e₂ ✓   ty(e₁) = ty(e₂)   ty(e) = result type of ⊗
──────────────────────────────────────────────────────────────────────── K-Binary
Σ;Ξ;Γ ⊢ binary(⊗, e₁, e₂) ✓

Σ;Ξ;Γ ⊢ e_x ✓    ⊙ = &  ⟹  ty(e) ∈ { &ty(e_x), &mut ty(e_x) },  and Γ ⊢ mut(e_x) when ty(e) = &mut τ
⊙ = *  ⟹  ty(e_x) ∈ { &ty(e), &mut ty(e) }      ⊙ ∈ {-, !}  ⟹  ty(e) = ty(e_x), natively available on it
──────────────────────────────────────────────────────────────────────────────────────────────────────── K-Unary
Σ;Ξ;Γ ⊢ unary(⊙, e_x) ✓
```

`K-Binary` makes the operator discipline of §1.5 a rule: an operator the target lacks on that type has no `binary` representation. This is where `TYPING.md` §13 (Go-typeability) is discharged for operators.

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

`mut(lv)` and the place judgment `▷ place` are `TYPING.md` §10, read over §1.3's l-value grammar. `μ(Γ_p)` tiers the pattern's binders: `mut` for `μ = mut`, `imm` otherwise.

`Γ ⊕ Γ_p` is update-with-shadowing (`TYPING.md` §8): a later binding shadows an earlier one, possibly at a different type. Distinct Go identifiers for shadowed bindings are `CODEGEN.md` §5.

### 3.5 Patterns  `Σ; Ξ ⊢ p ⇐ τ ⊣ Γ'`

Pattern typing is `TYPING.md` §9.1 with the resolutions of §1.4 already performed: a `conpat` carries its `conref`, and a punned field is expanded. `orpat` requires an identical binding set and types across all alternatives. The binders within one pattern are distinct.

A pattern is **irrefutable** iff it is `wild`, `bind`, an `aspat` whose inner pattern is irrefutable, a `tuplepat` all of whose elements are, a `recordpat` all of whose field patterns are, or a `conpat` whose type has exactly one variant and whose arguments all are. `litpat`, `slicepat` and `orpat` are refutable, as is any `conpat` on a type with more than one variant.

`KS-Let` admits an irrefutable pattern only: `translate` binds a `let` without a failure path (`CODEGEN.md` §4).

### 3.6 Declarations and modules

```
Ξ = ā   (Σ;Ξ ⊢ τᵢ ok)   Σ;Ξ ⊢ τ_r ok   Σ;Ξ;{x̄:τ̄} ⊢ b ✓   ty(b) = τ_r
─────────────────────────────────────────────────────────────────── KD-Fn
Σ ⊢ fn(stem, χ, f, ā, x̄:τ̄, τ_r, b) ✓

Ξ = ā, (b̄ : ∅)   Σ;Ξ ⊢ τ_self ok   (Σ;Ξ ⊢ τᵢ ok)   Σ;Ξ ⊢ τ_r ok   Σ;Ξ;{self:τ_ρ, x̄:τ̄} ⊢ b ✓   ty(b) = τ_r
────────────────────────────────────────────────────────────────────────────────────────────────────── KD-Method
Σ ⊢ method(χ, m, ρ, τ_self, b̄, x̄:τ̄, τ_r, b) ✓        where τ_ρ = τ_self / &τ_self / &mut τ_self per ρ
```

`type`, `interface` and `alias` declarations are `ok` iff every type they mention is `ok` under their own parameters (§2.4) and their shape obligations of `TYPING.md` §11 hold. A `reexport`'s target is `✓` and resolves to a function. A **module** is well-formed iff every declaration is, every `import` path is in `Σ`, and each `foreigntype` (§1.6) agrees with the shape `Σ` records for that type.

The coherence conditions of `TYPING.md` §11 — no duplicate constructor, at most one method of a name per type — are surface-level conditions on `Σ`, which elaboration does not alter.

### 3.7 Decidability

Every judgment of §3 is decidable without unification: each rule's premises are equalities between **given** types (§3.1, §2.2.1), lookups in `Σ`/`Ξ`/`Γ`, and structural recursion into strictly smaller nodes. Whether a core module is well-formed is therefore a decidable question, answerable from the module alone.

---

## 4. Totality

Core is where a rei program acquires a meaning, and the two transforms that meet here are total in the directions that matter:

1. **Every well-typed program has a core form.** If `⊢ P ok` (`TYPING.md` §11) then `elaborate(P)` is defined (`ELABORATION.md`), and it satisfies §3.
2. **Every well-formed core module has a Go form.** `translate` is total on modules satisfying §3, and every node kind of §1 has a translation (`CODEGEN.md`).

Together: a program the static semantics accepts has exactly one meaning, and `CODEGEN.md` §6 states what that meaning guarantees.

Core carries no source positions (§1), so a program's diagnostics are all reported against the surface IR, which does (`SURFACE_IR.md` §2.1).
