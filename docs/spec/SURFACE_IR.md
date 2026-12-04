# rei — the surface IR

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **surface IR** (`rei.dev/surface`): the positioned abstract syntax of a rei source file as written. It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

rei separates syntactic representation from semantic calculus across two intermediate representations:

```
source ──parse──▶ surface IR ──elaborate(⇝)──▶ core IR ──translate(⟦·⟧)──▶ Go
                  SURFACE_IR.md                CORE_IR.md
```

| Property | Surface IR (`rei.dev/surface`) | Core IR (`rei.dev/core`) |
|---|---|---|
| **Role** | **Syntactic fidelity** — what the author wrote | **Semantic uniformity** — resolved meaning |
| **Sugar** | Preserved (`\|>`, `$`, `use`, `if let`, `op=`, puns, `.C`) | Eliminated (`CORE_IR.md` §1.5) |
| **Types** | Unresolved syntactic type expressions (§1.2) | Solved immutable types (`rei.dev/types`, `CORE_IR.md` §2) |
| **Positions** | Byte-offset spans `[Start, End)` on every node (§2.1) | Position-free |
| **Consumers** | `typecheck`, `elaborate`, `reilsp` (hover, symbols, semantic tokens) | `core.Lint`, `codegen` |

---

## 1. Node inventory

Every node in `rei.dev/surface` corresponds to a grammar production of `SYNTAX.md` §9.

### 1.1 Module and declarations

| Node | Fields | Production (`SYNTAX.md` §9.1) |
|---|---|---|
| `Module` | `Imports []*Import`, `Decls []Decl` | `Module` |
| `Import` | `Path string`, `Alias string` | `Import` (`Path` retains literal quotes; `Alias == ""` when omitted) |
| `FnDecl` | `Doc`, `Pub`, `Name`, `Params []*Param`, `Result Type`, `Where []*Bound`, `Body *Block` | `FnDecl` |
| `TypeDecl` | `Doc`, `Pub`, `Name`, `Params []string`, `Where []*Bound`, `Body TypeBody`, `Derives []string` | `TypeDecl` |
| `UsingDecl` | `Doc`, `Pub`, `Name`, `Params []string`, `Type Type`, `Value Expr` | `UsingDecl` (type alias when `Type != nil`; value re-export when `Value != nil`) |
| `InterfaceDecl` | `Doc`, `Pub`, `Name`, `Params []string`, `Embeds []Type`, `Methods []*MethodSig` | `InterfaceDecl` |
| `ImplDecl` | `Doc`, `Type *TypeName`, `Params []string`, `Methods []*Method` | `ImplDecl` |

Supporting signature structures: `TypeName{Module, Name}`, `Bound{Var, Constraints []Type}`, `Param{Name, Type}`, `Field{Name, Type}`, `MethodSig{Name, Recv, Params, Result}`, `Method{Pub, Name, Recv, Params, Result, Body}`, and `Receiver ∈ {RecvNone, RecvValue, RecvRef, RecvRefMut}`.

`TypeBody` has three variants:
- `SumBody{Variants []*Variant}` with `Variant{Name, Fields []*Field, IsRecord bool}`
- `RecordBody{Fields []*Field}`
- `AliasBody{Type Type}` (the nominal `type Name = Type` production)

### 1.2 Syntactic type expressions

Types in the surface IR are unresolved syntax (`SYNTAX.md` §9.2):

| Node | Fields | Meaning prior to resolution |
|---|---|---|
| `NamedType` | `Module string`, `Name string`, `Args []Type` | `Name<Args>` or `mod::Name<Args>` (qualification and alias expansion pending) |
| `VarType` | `Name string` | Type variable `a` |
| `RefType` | `Mut bool`, `Elem Type` | `&T` or `&mut T` |
| `FnType` | `Params []Type`, `Result Type` | `fn(T₁, …) -> R` |
| `TupleType` | `Elems []Type` | `(T₁, …)` (`len(Elems) ≥ 1`; parenthesized `(T)` unwraps directly to `T`) |

### 1.3 Statements, blocks, patterns, and expressions

`Block{Stmts []Stmt, HasValue bool}` implements both `Stmt` and `Expr`. `HasValue` is `true` iff the block ends with an `ExprStmt` without a trailing `;`.

- **Statements (`Stmt`):** `LetStmt{Mut, Pat, Type, Init}`, `UseStmt{Pats, Call}`, `AssignStmt{LValue, Op, Value}`, `ExprStmt{X}`, `Block`.
- **Patterns (`Pattern`):** `WildcardPat`, `LitPat{Kind, Lit}`, `BindPat{Name}`, `ConPat{Con ConPath, Args []Pattern, Fields []*FieldPat}`, `RecordPat{Fields []*FieldPat}`, `TuplePat{Elems}`, `SlicePat{Elems, HasRest, Rest}`, `OrPat{Alts}`, `AsPat{Name, Pat}`, with `ConPath{Type *TypeName, Name, Leading}` and `FieldPat{Name, Pat}`.
- **Expressions (`Expr`):** `Ident{Name}`, `Literal{Kind, Lit}`, `Paren{X}`, `Ascription{X, Type}`, `Downcast{Type, X}`, `TupleLit{Elems}`, `SliceLit{Elems, HasTail, Tail}`, `Unary{Op, Mut, X}`, `Binary{Op, Left, Right}`, `Pipe{Left, Right}`, `Call{Fn, Args}`, `Index{Recv, Index}`, `SliceExpr{Recv, Low, High, Inclusive}`, `FieldAccess{Recv, Name, Path}`, `TupleField{Recv, Index}`, `MethodCall{Recv, Name, Args, Path}`, `Closure{Params []*ClosureParam, Result, Body}`, `MatchExpr{Scrutinee, Arms []*MatchArm}`, `IfExpr{Cond, LetPat, LetExpr, Then, Else}`, `UnsafeExpr{Body}`, `Constructor{Con, Args, Fields, HasParens}`, `RecordLit{Type, Fields}`, `RecordUpd{Base, Fields}`, `Block`.

### 1.4 Relation to `TYPING.md` §2

`TYPING.md` §2 states its inference rules over an idealized projection of this tree in which layout wrappers (`Paren`, `UnsafeExpr`), doc comments, and redundant spelling flags (`Path`, `HasParens`, punning) are elided.

---

## 2. Node metadata and fidelity invariants

### 2.1 Half-open byte spans

Every `Node` implements `Span() (start, end int)`, reporting its half-open byte range `[start, end)` in the UTF-8 source buffer. Parent extents enclose child extents, and sequential children appear in non-decreasing byte order. Because `rei.dev/core` carries zero source positions, all compiler and LSP diagnostics anchor directly to `rei.dev/surface` spans.

### 2.2 Doc comments

Each top-level declaration carries `Doc string`: the newline-joined text of its attached `///` comment block with the `///` prefix (and one optional leading space) stripped (`SYNTAX.md` §2), or `""` when absent.

### 2.3 Syntactic fidelity fields

Distinctions admitted by `SYNTAX.md` §9 that erase during elaboration are preserved explicitly on surface nodes:

- **Transparent expression wrappers:** `Paren` `(e)`, `Ascription` `(e : τ)`, and `UnsafeExpr` `unsafe { … }` remain distinct nodes.
- **Namespace operator (`Path bool`):** `FieldAccess` and `MethodCall` record `Path = true` when written with `::` (`pkg::fn`, `Type::method`) and `Path = false` when written with `.` (`val.field`, `val.method()`).
- **Constructor spelling:** `ConPath` records `Type` (present for `T::C` and `mod::T::C`), `Leading` (`true` for contextual `.C`), or neither (bare `C`). `Constructor` records `HasParens` (`C()` vs `C`), positional `Args`, or record-form `Fields`.
- **Delimiter and modifier flags:** `Block.HasValue` (trailing value vs `;`-terminated `Unit`), `SliceLit.HasTail`, `SlicePat.HasRest`, `SliceExpr.Inclusive` (`..=` vs `..`), `RefType.Mut`, `Unary.Mut` (`&mut` vs `&`), and `LetStmt.Mut`.
- **Field punning:** `FieldInit{Name: "x", Value: nil}` and `FieldPat{Name: "x", Pat: nil}` represent shorthand `{ x }`, distinct from explicit `{ x: x }`.

### 2.4 Undecoded literal lexemes and canonical operators

`Literal`, `LitPat`, and `Import.Path` store the raw source lexeme together with one of the six canonical `LitKind` values (`LitInt`, `LitFloat`, `LitString`, `LitByte`, `LitBool`, `LitUnit`). Negative literal patterns (`-42`) store `"-"` prefixed to the numeric lexeme. Escape decoding, raw-string delimiter stripping, format-hole splitting (`PRELUDE.md` §4.6), and numeric range validation occur downstream (`ELABORATION.md` §6.2).

Operators (`BinOp`, `UnOp`, `AssignOp`) and precedence/associativity metadata (`BinOpInfo`) are defined on `rei.dev/surface` independently of lexer token encodings.

---

## 3. Program identity

`parse` erases exclusively **layout**: whitespace, line breaks, non-doc comments, optional trailing commas, optional semicolons after declarations, and parenthesized type/pattern grouping `(T)` / `(p)`. Any two valid `.rei` files that differ in more than layout produce structurally distinct `surface.Module` trees.
