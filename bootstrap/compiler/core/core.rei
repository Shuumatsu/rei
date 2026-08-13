// Package core is the rei-authored typed core calculus: the desugared, fully
// resolved intermediate representation that elaboration emits from the surface AST
// (package ast) and that code generation lowers to Go —
// `surface ──elaborate(⇝)──▶ core ──translate(⟦·⟧)──▶ Go`. Core is specified
// normatively by docs/spec/CORE.md; this package must conform to it (CORE.md §5
// makes the two implementations comparable). Rationale: docs/design/IR.md.
//
// Core speaks the smallest language it can. Every sugar of the surface grammar is
// gone — no `|>`, `$`, `if let`, `use`, `unsafe`, ascription, parentheses, field
// punning, contextual `.C`, compound assignment, or the `::`/`.` distinction — and
// every type-directed choice (name resolution, auto-ref, static-vs-dynamic
// dispatch, operator capability resolution) is materialized as structure rather
// than recorded in a side-table. Each expression carries its solved semantic
// `Type` from package types; there is no second, syntactic type representation.
//
// Core nodes carry no source span: diagnostics are emitted during elaboration
// against the surface tree, which keeps the positions (DYNAMICS.md §7).

import "rei.bootstrap/compiler/types" as types

// --- resolved names ------------------------------------------------------------

// Symbol is a resolved value reference. The kind tells code generation how to emit
// it: a renamed local/parameter, a (possibly package-qualified) top-level
// function, a constructor used as a first-class function value, or a builtin.
pub type Symbol = { module: Option<String>, name: String, kind: SymbolKind }
pub type SymbolKind = SymLocal | SymParam | SymTopFn | SymCtor | SymBuiltin

// ConRef resolves a constructor to its owning ADT and variant, so code generation
// can emit the right struct and type-switch case (DYNAMICS.md §3). The surface
// forms — qualified `T::C`, contextual `.C`, bare `C` — have all collapsed to this.
pub type ConRef = { module: Option<String>, ty: String, variant: String }

// --- operators and literal kinds (the core subset) -----------------------------

// LitKind classifies a literal. No token kinds leak into core; this is exactly the
// set of literal forms that survive elaboration.
pub type LitKind = IntLit | FloatLit | StringLit | ByteLit | BoolLit | UnitLit

// BinOp is the set of binary operators that survive into core: only those Go has
// natively on the operand type. `|>` and `$` are gone (both are application), and
// `==`/`<` on a type with a derived capability became a method Dispatch — not a
// BinOp — during elaboration.
pub type BinOp =
    | Add | Sub | Mul | Div | Rem
    | Eq | Ne | Lt | Gt | Le | Ge
    | BitAnd | BitOr | BitXor | Shl | Shr
    | And | Or

// UnOp is the set of prefix operators that survive. `&` and `&mut` collapse to one
// Ref: the read/write distinction was checked statically and both lower to a Go
// `&` (DYNAMICS.md §2, §4).
pub type UnOp = Neg | Not | Deref | Ref

// --- expressions ---------------------------------------------------------------

// Param is a binding introduced by a function, method, or closure. Parameters are
// simple typed names in core; any surface pattern parameter was lowered into the
// body during elaboration.
pub type Param = { name: String, ty: types::Type }

// Expr is a core expression; `ty` is its solved type.
pub type Expr = { ty: types::Type, kind: ExprKind }
pub type ExprKind =
    | Var(Symbol)
    | Lit { kind: LitKind, lit: String }
    | Tuple(Slice<Expr>)
    | ListExpr { elems: Slice<Expr>, tail: Option<Expr> }
    | Unary { op: UnOp, x: Expr }
    | Binary { op: BinOp, left: Expr, right: Expr }
    | App { callee: Expr, args: Slice<Expr>, ty_args: Slice<types::Type> }       // the one call node: absorbs calls, pipes, `$`, `use`, static method calls
    | Dispatch { recv: Expr, method: String, args: Slice<Expr>, ty_args: Slice<types::Type> }   // dynamic interface/ADT method dispatch
    | Index { recv: Expr, index: Expr }
    | FieldExpr { recv: Expr, name: String }                                   // value projection only (the `::`/`.` distinction is gone)
    | TupleField { recv: Expr, index: Int }
    | Lam { params: Slice<Param>, body: Expr }                                  // closures; both surface forms unified
    | Match { scrutinee: Expr, arms: Slice<MatchArm> }
    | If { cond: Expr, then_: Expr, else_: Expr }                              // condition form only; a missing else became a Unit branch
    | Con { con: ConRef, args: Slice<Expr> }                                    // constructor application; args in declared field order
    | Record { fields: Slice<FieldInit> }                                       // the record type is the node's `ty`
    | RecordUpdate { base: Expr, fields: Slice<FieldInit> }
    | Downcast { target: types::Type, x: Expr }                                // as<T> — a genuine runtime operation
    | Coerce { x: Expr, target: types::Type }                                  // Dynamic-box / FFI nil-wrap, made explicit (DYNAMICS.md §6)
    | BlockExpr(Block)

pub type MatchArm = { pat: Pattern, guard: Option<Expr>, body: Expr }
pub type FieldInit = { name: String, value: Expr }   // punned fields expanded: value is always present

// --- statements and blocks -----------------------------------------------------

pub type Block = { stmts: Slice<Stmt> }
pub type Stmt =
    | LetStmt { pat: Pattern, init: Expr }
    | AssignStmt { lvalue: Expr, value: Expr }   // op is always `=`; compound assignment was expanded
    | ExprStmt(Expr)

// --- patterns ------------------------------------------------------------------

// Pattern is a core pattern; `ty` is the type of the value it matches. Patterns are
// resolved (every ConPat names its variant) and normalized (punned fields expanded,
// record-form constructor payloads reordered to declared field order).
pub type Pattern = { ty: types::Type, kind: PatternKind }
pub type PatternKind =
    | WildcardPat
    | LitPat { kind: LitKind, lit: String }
    | BindPat(String)
    | ConPat { con: ConRef, args: Slice<Pattern> }
    | RecordPat(Slice<FieldPat>)
    | TuplePat(Slice<Pattern>)
    | ListPat { elems: Slice<Pattern>, rest: Option<String> }
    | OrPat(Slice<Pattern>)
    | AsPat { name: String, pat: Pattern }
pub type FieldPat = { name: String, pat: Pattern }

// --- declarations --------------------------------------------------------------

// TypeParam is one of a declaration's own type variables together with its declared
// capability/interface bounds (empty for an unbounded variable). It replaces the
// surface tree's separate `where` clause.
pub type TypeParam = { name: String, bounds: Slice<types::Constraint> }

pub type Receiver = RecvValue | RecvRef | RecvRefMut

pub type Module = { imports: Slice<Import>, decls: Slice<Decl> }
pub type Import = { path: String, alias: String }

pub type Decl =
    | FnDecl {
            is_pub: Bool,
            name: String,
            type_params: Slice<TypeParam>,
            params: Slice<Param>,
            result: types::Type,
            body: Block
        }
    | TypeDecl {
            is_pub: Bool,
            name: String,
            type_params: Slice<TypeParam>,
            body: TypeBody,
            derives: Slice<String>
        }
    | InterfaceDecl {
            is_pub: Bool,
            name: String,
            type_params: Slice<TypeParam>,
            embeds: Slice<types::Type>,
            methods: Slice<MethodSig>
        }
    | ImplDecl {
            ty: String,
            type_params: Slice<TypeParam>,
            methods: Slice<Method>
        }

// A transparent `using` alias has no core declaration — it was expanded during
// elaboration. A nominal `type X = T` keeps the AliasBody below.
pub type TypeBody =
    | SumBody(Slice<Variant>)
    | RecordBody(Slice<Field>)
    | AliasBody(types::Type)

pub type Variant = { name: String, fields: Slice<Field>, is_record: Bool }
pub type Field = { name: String, ty: types::Type }

pub type MethodSig = {
    name: String,
    recv: Receiver,
    params: Slice<Param>,
    result: types::Type
}

// recv is None for an associated function (no receiver). method_params are the
// method's own type variables — always unbounded; a generic method lowers to a
// free function (DYNAMICS.md §3).
pub type Method = {
    is_pub: Bool,
    name: String,
    recv: Option<Receiver>,
    method_params: Slice<String>,
    params: Slice<Param>,
    result: types::Type,
    body: Block
}
