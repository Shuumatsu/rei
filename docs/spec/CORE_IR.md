# rei — the core IR

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **core IR** (`rei.dev/core` over `rei.dev/types`) in **rei v1**: its abstract syntax, solved type language, decidable well-formedness judgments (`✓`), and totality invariants.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs. `docs/compiler/IR.md` is the companion compiler design reference.

```
surface IR ──elaborate(⇝)──▶ core IR ──translate(⟦·⟧)──▶ Go source ──go build──▶ binary
           ELABORATION.md            CODEGEN.md
```

Every expression and pattern in `rei.dev/core` embeds its solved `rei.dev/types.Type`. Core well-formedness (`§3`) therefore verifies a fully annotated calculus structurally without type inference or unification.

---

## 1. Abstract syntax

### 1.1 Module and declarations (`ir/core/decl.go`)

```
Module        ::= module(Path, Imports, Decls, Foreign)
Import        ::= import(Path, Alias)
ForeignType   ::= foreigntype(Name, IsSum, Derives, Variants)

Decl          ::= FnDecl       (Stem, Export, Name, TypeParams, Params, Result, Body)
                | TypeDecl     (Stem, Export, Name, TypeParams, Body, Derives)
                | InterfaceDecl(Stem, Export, Name, TypeParams, Embeds, Methods)
                | ImplDecl     (Stem, Type, Methods)
                | AliasDecl    (Stem, Export, Name, TypeParams, Target)
                | ReexportDecl (Stem, Export, Name, Target)

TypeBody      ::= SumBody(Variants) | RecordBody(Fields) | NewtypeBody(Type)
Variant       ::= variant(Name, Fields, IsRecord)
Field         ::= field(Name, Ty)
Param         ::= param(Name, Ty)
TypeParam     ::= typaram(Name, Bounds)
Method        ::= method(Export, Name, Recv, RecvType, TypeParams, Params, Result, Body)
MethodSig     ::= methodsig(Name, Recv, Params, Result)

Recv          ::= RecvValue | RecvRef | RecvRefMut
Export        ::= FilePrivate | Internal | External
```

`Stem` records the declaring `.rei` file stem within a multi-file package (`MODULES.md` §4, §9). Associated functions (`RecvNone` in surface syntax) elaborate to standalone `FnDecl` nodes (`ELABORATION.md` §3.7), leaving `Recv` strictly over the three instance receiver kinds.

### 1.2 Expressions (`ir/core/expr.go`)

Every `Expr` carries `Typed{T types.Type}`, read via `Ty() types.Type`. Fields appear in canonical protocol order:

```
Expr          ::= Var        (Sym, TyArgs)
                | Lit        (Value)
                | Tuple      (Elems)
                | SliceLit   (Elems, Tail?)
                | Slice      (Recv, Lo?, Hi?, Inclusive)
                | Unary      (Op, X)                         Op ∈ {Neg, Not, Deref, Ref}
                | Binary     (Op, L, R)                      Op ∈ {Add..Shr}
                | App        (Fn, Args, TyArgs)
                | Dispatch   (Recv, Method, Args, TyArgs)
                | Index      (Recv, Index)
                | Select     (Recv, Name)
                | TupleField (Recv, Index)
                | Lam        (Params, Body)
                | Match      (Scrutinee, Arms)
                | If         (Cond, Then, Else)
                | Con        (Con, Args)
                | Record     (Fields)
                | RecordUpd  (Base, Fields)
                | Downcast   (Target, X)
                | Coerce     (X)
                | ForeignCall(Path, Sel, GoName, Args, Variadic)
                | Block      (Stmts, Result?)

MatchArm      ::= arm(Pat, Guard?, Body)
FieldInit     ::= fieldinit(Name, Value)
Symbol        ::= symbol(Module, Name, Stem, Kind)
SymbolKind    ::= SymLocal | SymParam | SymTopFn | SymCtor | SymBuiltin | SymCrossPkg
ConRef        ::= conref(Module, Ty, Variant)
```

### 1.3 Statements (`ir/core/stmt.go`)

```
Stmt          ::= Let     (Mut, Pat, Init)
                | Assign  (LValue, Value)
                | ExprStmt(X)

LValue        ::= Var(SymLocal | SymParam)
                | Select(LValue, Name)
                | Index(LValue, Expr)
                | TupleField(LValue, Index)
                | Unary(Deref, LValue)
```

### 1.4 Patterns (`ir/core/pattern.go`)

Every `Pattern` carries `Typed{T types.Type}`:

```
Pattern       ::= WildcardPat
                | LitPat   (Value)
                | BindPat  (Name)
                | ConPat   (Con, Args)
                | RecordPat(Fields)
                | TuplePat (Elems)
                | SlicePat (Elems, Rest?)
                | OrPat    (Alts)
                | AsPat    (Name, Pat)

FieldPat      ::= fieldpat(Name, Pat)
```

### 1.5 Structural eliminations

The inventory of §1.1–§1.4 excludes surface-only forms by construction:
- Grouping `(e)`, type ascription `(e : τ)`, and `unsafe { … }` have zero core nodes.
- Sugar operators `|>`, `$`, `op=`, `use`, `if let`, and field puns are eliminated prior to core construction.
- Record-form constructor literals and constructor patterns normalize to positional `Args` ordered by the variant's declared `Fields`, while `Variant.IsRecord` records whether Go struct emission uses named fields (`CODEGEN.md` §3).

### 1.6 Decoded literal values (`Value`)

```
LitKind ::= LitInt | LitFloat | LitString | LitByte | LitBool | LitUnit
Value   ::= value(Kind, Int uint64, Float float64, Str string, Bool bool)
```

`Lit` and `LitPat` store decoded semantic values (`ELABORATION.md` §6.2) with zero raw source text.

---

## 2. The solved type language (`rei.dev/types`)

### 2.1 Representation

```
Type ::= Con  { Name string, Args []Type }
       | Var  { Name string }
       | Fn   { Params []Type, Result Type }
       | Ref  { Mut bool, Elem Type }
       | Tuple{ Elems []Type }
```

Base scalar singletons (`Int`, `Int8`, `Int16`, `Int32`, `Int64`, `Uint`, `Uint8`, `Uint16`, `Uint32`, `Uint64`, `Byte`, `Float`, `Float32`, `String`, `Bool`, `Unit`, `Dynamic`) are nullary `*Con` values (`PRELUDE.md` §1.1).

### 2.2 Properties of `rei.dev/types`

1. **Solver-free value equality:** `rei.dev/types` contains zero metavariable or union-find nodes. `types.Equal(a, b)` decides type equality by pure structural recursion; `Var` compares by `Name`.
2. **Retained mutability:** `Ref.Mut`, `Let.Mut`, and `Recv ∈ {RecvValue, RecvRef, RecvRefMut}` remain present in core:
   - `core.Lint` (§3.4) enforces mutability soundness over `Ref.Mut` and `Let.Mut` before Go pointer erasure.
   - `CODEGEN.md` §3 selects pointer receivers (`*D`) vs. value receivers (`D`) from `Recv`.
3. **Declaration-scoped quantification:** Polymorphic quantification lives exclusively on `TypeParams` of declarations; call-site instantiation lives explicitly in `TypeArgs` (§2.3).
4. **Expanded aliases:** Every reference to a `using` alias in core types is already expanded to its target; `AliasDecl` remains in `Decls` solely to emit the corresponding Go `type X = T` declaration.

### 2.3 Explicit type arguments (`TypeArgs`)

```
TypeArgs ::= { Args: nil, Elided: false }      (non-generic reference)
           | { Args: [τ₁,…,τₙ], Elided: false } (explicit solved instantiation)
           | { Args: nil, Elided: true }       (core.Elided — delegated to Go call-site inference)
```

---

## 3. Well-formedness and `core.Lint` (`Σ; Ξ; Γ ⊢ M ✓`)

### 3.1 Core invariants

A `core.Module` is well-formed when five invariants hold:

1. **Total typing:** Every callable parameter/result/receiver, type field, alias target, expression `Ty()`, pattern `Ty()`, lambda parameter `Ty`, and `Downcast.Target` is non-nil and well-formed (`TYPING.md` §4).
2. **Resolved symbols and variants:** Every `Var` has `Sym.Kind != SymUnknown`, and every `Con` and `ConPat` references a known variant in `LintEnv` (`VariantExists`).
3. **Irrefutable `Let` bindings:** Every `Let.Pat` is irrefutable (§3.3), and `Let.Mut == true` requires `Let.Pat` to be `*BindPat`.
4. **Place and mutability soundness:**
   - Every `Assign.LValue` satisfies the syntactic `LValue` grammar (§1.3) and `mutable(LValue)` in lexical scope `Γ`.
   - Every `Unary{Op: Ref}` whose `Ty()` is `&mut τ` satisfies `mutable(X)` in `Γ`.
5. **Lexical scope discipline:** Function, method, and lambda parameters (including `self`) and `match` arm binders enter `Γ` as immutable (`mut = false`). A `&mut self` method mutates receiver fields through explicit `*self` dereference (`Unary{Op: Deref}` over `self : &mut D`), which `mutable` accepts because `self`'s type is `Ref{Mut: true}`.

### 3.2 Place mutability over core (`ir/core/place.go`)

```
mutable(Var(x))             ⟺  x ∈ {SymLocal, SymParam} ∧ Γ(x).mut == true
mutable(Select(lv, _))      ⟺  mutable(lv)
mutable(Index(lv, _))       ⟺  mutable(lv)
mutable(TupleField(lv, _))  ⟺  mutable(lv)
mutable(Unary(Deref, x))    ⟺  isLValue(x) ∧ x.Ty() = Ref{Mut: true, …}
```

Because elaboration (`ELABORATION.md` §5.1) inserts explicit `Unary{Op: Deref}` nodes on projections through references, `mutable` decides reference-backed writes locally without consulting surface auto-deref rules.

### 3.3 Irrefutable patterns (`ir/core/place.go`)

A core pattern `p` is **irrefutable** iff:
- `p` is `WildcardPat` or `BindPat`;
- `p` is `AsPat` and `p.Pat` is irrefutable;
- `p` is `TuplePat` and every element in `p.Elems` is irrefutable;
- `p` is `RecordPat` and every field sub-pattern in `p.Fields` is irrefutable;
- `p` is `ConPat`, the owning ADT has `VariantCount(p.Con) == 1`, and every argument in `p.Args` is irrefutable.

`LitPat`, `SlicePat`, `OrPat`, and multi-variant `ConPat` are refutable and appear exclusively in `Match` arms.

### 3.4 Decidability

Every check in §3.1–§3.3 is a linear structural traversal over solved `rei.dev/types` values and lexical scope maps, requiring zero constraint solving or unification.

---

## 4. Totality across the compilation pipeline

1. **Elaboration totality:** Every surface package accepted by `TYPING.md` elaborates to a well-formed `core.Module`.
2. **Translation totality:** `codegen.Translate` (`CODEGEN.md`) is a total function over well-formed `core.Module` values: every closed `Decl`, `Stmt`, `Expr`, `Pattern`, and `types.Type` case has a valid Go 1.27 translation.
