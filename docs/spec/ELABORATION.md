# rei — elaboration

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines **elaboration** (`compiler/typing/elaborate`): the type-directed transform from the surface IR (`SURFACE_IR.md`) to the core IR (`CORE_IR.md`) in **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

```
source ──parse──▶ surface IR ──elaborate(⇝)──▶ core IR ──translate(⟦·⟧)──▶ Go
                  SURFACE_IR.md                CORE_IR.md
```

Elaboration consumes a type-checked `surface.Module` (or multi-file package) together with the checker's resolved semantic tables (`Resolver` and `Info`) and produces a position-free, sugar-free, fully typed `core.Module`.

---

## 1. Domain and contract

```
elaborate : surface package × Σ  ⇀  core.Module
```

Elaboration is defined on every program accepted by `TYPING.md`. Every type decision — contextual constructor ownership (`.C`), receiver auto-dereferencing, generic type-argument instantiation, `Dynamic` boxing, and literal width adaptation — is resolved before core construction, leaving `rei.dev/core` free of solver metavariables and syntactic sugar.

---

## 2. Surface-to-core correspondence

### 2.1 Declarations

| Surface (`SURFACE_IR.md` §1.1) | Core (`CORE_IR.md` §1.1) |
|---|---|
| `Import` (+ transitive rei type modules) | `Import{Path, Alias}` + `ForeignType` (§6.4) |
| `FnDecl` | `FnDecl{Stem, Export, Name, TypeParams, Params, Result, Body}` |
| `TypeDecl` (`SumBody`) | `TypeDecl{…, Body: SumBody, Derives}` |
| `TypeDecl` (`RecordBody`) | `TypeDecl{…, Body: RecordBody, Derives}` |
| `InterfaceDecl` | `InterfaceDecl{Stem, Export, Name, TypeParams, Embeds, Methods}` |
| `ImplDecl` instance method (`self`/`&self`/`&mut self`) | `Method` inside `ImplDecl{Stem, Type, Methods}` |
| `ImplDecl` associated function (`RecvNone`) | top-level `FnDecl` named `Owner_fn` (§3.7) |
| `UsingDecl` (type alias) | `AliasDecl{Stem, Export, Name, TypeParams, Target}` |
| `UsingDecl` (value re-export) | `ReexportDecl{Stem, Export, Name, Target}` |

Export level `Export ∈ {FilePrivate, Internal, External}` is computed from `pub` and the package facade set (`MODULES.md` §6).

### 2.2 Statements

| Surface (`SURFACE_IR.md` §1.3) | Core (`CORE_IR.md` §1.3) |
|---|---|
| `LetStmt` `let mut? p (: τ)? = e` | `Let{Mut, Pat, Init}` (with `Coerce` when `: Dynamic` boxes `e`, §5.2) |
| `UseStmt` `use p̄ <- call; rest` | block result `App` / `Dispatch` with trailing `Lam` continuation (§4) |
| `AssignStmt` `lv = e` | `Assign{LValue, Value}` |
| `AssignStmt` `lv op= e` | `Assign{LValue: lv, Value: Binary{op, lv, e}}` (§3.8) |
| `ExprStmt` | `ExprStmt{X}` |

### 2.3 Expressions

| Surface (`SURFACE_IR.md` §1.3) | Core (`CORE_IR.md` §1.2) |
|---|---|
| `Paren` `(e)`, `Ascription` `(e : τ)`, `UnsafeExpr` `unsafe { … }` | **erased** — elaborates directly to inner expression (§3.1–§3.2) |
| `Literal` | `Lit{Value}` — decoded (§6.2) |
| `Ident` / `"self"` | `Var{Sym, TyArgs}` |
| `TupleLit` | `Tuple{Elems}` |
| `SliceLit` | `SliceLit{Elems, Tail}` |
| `SliceExpr` | `Slice{Recv: base(e), Lo, Hi, Inclusive}` |
| `Index` | `Index{Recv: base(e), Index}` |
| `TupleField` | `TupleField{Recv: base(e), Index}` |
| `FieldAccess` (`.` on record/struct) | `Select{Recv: base(e), Name}` |
| `FieldAccess` (`pkg::val` foreign const/var) | `Var{Sym: SymCrossPkg}` |
| `FieldAccess` (`Type::m` / `Type.m` static member value) | `Var` (associated fn) or η-expanded `Lam` (instance method, §3.7) |
| `Unary` (`-`, `!`, `*`, `&`, `&mut`) | `Unary{Op, X}` (`&` vs `&mut` recorded in carried `Ref` type) |
| `Binary` (`$` excluded) | `Binary{Op, L, R}` |
| `Binary` (`$`) and `Pipe` (`\|>`) | desugared `App` / `Dispatch` / `ForeignCall` (§3.3) |
| `Call` | `App{Fn, Args, TyArgs}` |
| `MethodCall` on prelude module (`option`, `result`, `slice`, `map`, `chan`) | `App` of `Var{SymBuiltin: "mod.fn"}` |
| `MethodCall` on `debug::print` / `debug::printf` | `App` of `Var{SymBuiltin: "debug.print" / "debug.printf"}` (§6.2) |
| `MethodCall` on sibling or imported rei module (`mod::fn`) | `App` of `Var{SymTopFn / SymCrossPkg}` |
| `MethodCall` on imported Go package (`pkg::fn`) | `ForeignCall{Path, Sel, GoName, Args, Variadic}` |
| `MethodCall` `Type::assoc(ā)` | `App` of `Var{Name: "Type_assoc", SymTopFn}` (§3.7) |
| `MethodCall` `Type::m(recv, ā)` (UFCS) or `recv.m(ā)` | `Dispatch{Recv, Method, Args, TyArgs}` (§3.7) |
| `Closure` | `Lam{Params, Body}` (with destructuring prologue when needed, §3.10) |
| `IfExpr` (condition form) | `If{Cond, Then, Else}` (§3.5) |
| `IfExpr` (`if let` form) | `Match` with 2 arms (§3.4) |
| `MatchExpr` | `Match{Scrutinee, Arms}` |
| `Constructor` (applied or niladic) | `Con{Con: ConRef, Args}` in declared field order (§3.6) |
| `Constructor` (unapplied, arity > 0) | η-expanded `Lam` wrapping `Con` (§3.6) |
| `RecordLit` | `Record{Fields}` (puns expanded, §3.9) |
| `RecordUpd` | `RecordUpd{Base, Fields}` (puns expanded, §3.9) |
| `Downcast` `as<τ>(e)` | `Downcast{Target: τ, X}` |
| `Block` | `Block{Stmts, Result}` |

### 2.4 Patterns

| Surface (`SURFACE_IR.md` §1.3) | Core (`CORE_IR.md` §1.4) |
|---|---|
| `WildcardPat` | `WildcardPat` |
| `LitPat` | `LitPat{Value}` — decoded (§6.2) |
| `BindPat` | `BindPat{Name}` |
| `ConPat` (positional or record-form) | `ConPat{Con: ConRef, Args}` — normalized to declared field order (§3.6, §3.9) |
| `RecordPat` | `RecordPat{Fields}` — puns expanded to `BindPat` (§3.9) |
| `TuplePat` | `TuplePat{Elems}` |
| `SlicePat` | `SlicePat{Elems, Rest}` |
| `OrPat` | `OrPat{Alts}` |
| `AsPat` | `AsPat{Name, Pat}` |

---

## 3. Syntactic desugaring rules

### 3.1 Grouping and type ascription

```
( e )    ⇝  e
(e : τ)  ⇝  e          (with e checked at τ; τ is carried on elaborated e)
```

### 3.2 `unsafe` blocks

```
unsafe { s̄ }  ⇝  { s̄ }
```

### 3.3 Pipelines (`|>`) and low-precedence application (`$`)

```
x |> f(ā)      ⇝  f(x, ā)
x |> r.m(ā)    ⇝  r.m(x, ā)
x |> r.m       ⇝  r.m(x)
x |> f         ⇝  f(x)
f $ x          ⇝  f(x)
```

### 3.4 `if let`

```
if let p = e { a } else els  ⇝  match e { p -> { a }, _ -> els }
if let p = e { a }           ⇝  match e { p -> { a }, _ -> () }
```

### 3.5 `if` without `else`

```
if c { a }  ⇝  if c { a } else ()
```

### 3.6 Variant constructors

Contextual `.C` and bare prelude constructors (`Some`, `None`, `Ok`, `Err`) resolve their owning ADT `D` via `Info.Cons` (`TYPING.md` §7.5):

- **Applied positional (`D::C(ē)`) or niladic (`D::C`):** `Con{Con: ConRef{Ty: D, Variant: C}, Args: ē}`.
- **Applied record-form (`D::C { f: e, … }`):** Reorders fields into the variant's declared field list, expanding punned fields `{ x }` to local `Var("x")`, producing `Con{Con: ConRef{Ty: D, Variant: C}, Args}`.
- **Unapplied constructor value (`D::C` with arity `n > 0`):** η-expands to `|__a0: τ₀, …, __a{n-1}: τ_{n-1}| Con(ConRef{D, C}, [__a0, …])`.

### 3.7 Associated functions, UFCS, and method values

- **Associated function declaration (`RecvNone` in `impl D`):** Lifts to a top-level `FnDecl` named `D_fn`; calls `D::fn(ā)` and values `D::fn` reference `Symbol{Name: "D_fn", Kind: SymTopFn}`.
- **UFCS call (`D::m(recv, ā)`):** Rewrites to `Dispatch{Recv: recv, Method: m, Args: ā, TyArgs}`.
- **Instance method as a first-class value (`D::m`):** η-expands to `|__a0: τ_self, __a1: τ₁, …| Dispatch{Recv: __a0, Method: m, Args: [__a1, …]}`.

### 3.8 Compound assignment

```
lv op= e  ⇝  Assign{LValue: lv, Value: Binary{Op: op, L: lv, R: e}}
```

### 3.9 Field punning

- In `RecordLit`, `RecordUpd`, and record-form `Constructor`: `{ f }` expands to `FieldInit{Name: "f", Value: Var("f")}`.
- In `RecordPat`: `{ f }` expands to `FieldPat{Name: "f", Pat: BindPat("f")}`.
- In record-form `ConPat`: `{ f }` expands to `BindPat("f")` at `f`'s declared position, and omitted fields become `WildcardPat` at their declared positions.

### 3.10 Destructuring closure parameters

For each closure parameter `cpᵢ` whose pattern `pᵢ` is neither `BindPat` nor `WildcardPat`, elaboration introduces a synthetic parameter `__pᵢ : τᵢ` on `Lam` and prepends `let pᵢ = __pᵢ` to the closure body's `Block`.

---

## 4. `use` continuation lowering

```
use p₁, …, pₙ <- f(ā);
rest                      ⇝   f(ā, |p₁, …, pₙ| { rest })
```

When a `Block` encounters `UseStmt` at index `i`, the suffix `Stmts[i+1:]` (inheriting the enclosing block's `HasValue` flag) becomes the body of a trailing `Closure` appended to `f`'s arguments, and the resulting `App` / `Dispatch` becomes the `Result` of the elaborated `Block`.

---

## 5. Explicit dereferences and coercions

### 5.1 Projection auto-dereference (`base`)

Whenever the receiver `e` of `Select`, `TupleField`, `Index`, or `Slice` has reference type `&τ` or `&mut τ`, elaboration wraps `e` in `Unary{Op: Deref}` layers until the base expression has non-reference type. Making dereferences explicit in core enables `CORE_IR.md` §3.4 (`KS-Assign`) to verify mutability through `&mut` vs `&` without relying on Go's unchecked pointer auto-dereferencing.

### 5.2 Explicit `Coerce` nodes

Implicit conversions become `Coerce{Typed: targetTy, X: expr}` nodes:
- Boxing a non-`Dynamic` initializer into an annotated `let x : Dynamic = e` binding (`FFI.md` §6), emitted as `any(⟦e⟧)` by code generation.

---

## 6. Resolution, decoding, and type zonking

### 6.1 Symbols (`Symbol`)

Identifiers and `::` paths resolve to `Symbol{Module, Name, Stem, Kind}` where `Kind ∈ {SymLocal, SymParam, SymTopFn, SymBuiltin, SymCrossPkg}`.

### 6.2 Literals (`Value`) and `debug::printf` segmentation

- Positive integer literals parse as unsigned 64-bit values (`ParseUint(lit, 0, 64)`); negative literal patterns (`LitPat` starting with `'-'`) negate in two's complement after magnitude range checking against `Int64`.
- Float literals parse as IEEE-754 `float64`; string and byte literals decode escapes and raw delimiters (`SYNTAX.md` §5).
- `debug::printf(fmt, v₁, …, vₙ)` splits `fmt`'s raw lexeme at `{}` holes (`{{` → `"{"`, `}}` → `"}"`) into `n + 1` decoded `LitString` segments and passes the interleaved `2n + 1` argument list `[seg₀, v₁, seg₁, …, vₙ, segₙ]` to `SymBuiltin("debug.printf")`.

### 6.3 Zonking (`zonk`)

Every solver `compiler/typing/types.Type` is forced through union-find links and converted to an immutable `rei.dev/types.Type`:
- Transparent aliases are already expanded to their target types.
- Generic instantiation slices (`Info.CallTypeArgs`) convert to `core.TypeArgs`: if every argument solved to a concrete/rigid type, `TypeArgs{Args: solved}` is recorded explicitly; if any metavariable remains unconstrained, `core.Elided` delegates call-site inference to Go (`CORE_IR.md` §2.3).

### 6.4 Imported rei shapes (`ForeignType`)

For every cross-package rei module in `Info.ReiTypeModules` (direct and transitive), elaboration records `core.Import{Path: GoImportPath, Alias: GoPkgName}` and populates `Module.Foreign` with each imported ADT/record's `ForeignType{Name, IsSum, Derives, Variants}` so `codegen` translates construction and pattern matching without re-reading dependency sources.
