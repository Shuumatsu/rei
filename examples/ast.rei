// The rei surface AST — written in rei itself.
//
// This mirrors the compiler's own syntax tree (internal/ast/ast.go): the full set
// of nodes a parsed rei program is made of. It is *definitions only* — nothing here
// parses, type-checks, or prints. It is the shape, not the machinery.
//
// Run it:  go run ./cmd/rei run examples/ast.rei   (the demo at the bottom)
//
// ---------------------------------------------------------------------------
// How the Go AST maps onto rei
// ---------------------------------------------------------------------------
//
// Go models each syntactic category as an *interface* (`Node`, `Decl`, `Type`,
// `Stmt`, `Pattern`, `Expr`, `TypeBody`) implemented by many structs. rei has no
// implementation inheritance, so each such category becomes a *sum type* (ADT)
// whose variants are the former structs. This is the natural, closed-world
// functional encoding: an `Expr` simply *is* one of finitely many shapes, and a
// `match` over it is checked for exhaustiveness.
//
// VARIANT PAYLOADS. A variant carries its payload in one of two shapes:
//   • positional — `Ident(String)`, `Binary(...)`: fields by order, no labels;
//   • record     — `Binary { op: TokKind, left: Expr, right: Expr }`: named fields.
// A Go struct has named fields, so the multi-field variants here use the **record**
// form — it mirrors the struct and reads at the use site (`.Binary { left, right }`).
// One-field variants stay positional (the variant name already says what it holds);
// niladic variants take no payload at all.
//
//     pub type Expr     = { span: Span, kind: ExprKind }       // a located node
//     pub type ExprKind = Ident(String) | Binary { op, left, right } | …   // the shape
//
// SPANS. In Go every node embeds a `span{Start, End token.Pos}` for free via
// struct embedding. rei has no struct embedding for data, so a node carries its
// span explicitly. Rather than repeat a `span` field across ~40 variants, the
// sum-typed categories use the "annotated tree" idiom — a node is its *location*
// plus its *shape* (the `{ span, kind }` wrapper above). Plain (non-sum) nodes
// carry a `span` field directly. The payoff is a *uniform* `n.span` on every node
// — cleaner than Go's `n.Span()` method. (Per-node encoding divergences are flagged
// inline as `FRICTION:`.)
//
// Go's `Node` interface (the Span() contract shared by every node) has no rei
// counterpart: it dissolves into that uniform `span` field. The other six
// interfaces each become a `{ span, kind }` wrapper sum.
//
// NIL. Go uses nil pointers / "" / `HasX bool` to mean "absent". rei has no nil,
// so optional fields are `Option<T>` and "no elements" is an empty `List<T>`.
//
// NAMING. Fields that would collide with a rei keyword are renamed: `pub`→`is_pub`,
// `where`→`bounds`, `mut`→`mutable`, `else`→`else_`, `type`→`ty`, and Go's `Fn`→`callee`.
//
// NOTES (rei specifics):
//   • `type X = T` introduces a *nominal* newtype; a transparent synonym is `using
//     X = T`. Positions are a record (like token.Pos), so neither is needed here.
//   • Multi-line sums put a leading `|` before every variant — a clean style. `rei
//     fmt` keeps comments but renders each sum body on one line, so a comment *inside*
//     a sum body is moved after it; this file keeps its inline variant comments by
//     not being run through `rei fmt`.

// ---------------------------------------------------------------------------
// Source positions
// ---------------------------------------------------------------------------

// Pos is a byte offset with its line/column (mirrors token.Pos). It is a record,
// not a `type Pos = Int` alias: rei aliases are nominal newtypes (see header).
pub type Pos = { offset: Int, line: Int, col: Int }

// Span is the half-open source range a node covers. Every node carries one.
pub type Span = { start: Pos, end: Pos }

// ---------------------------------------------------------------------------
// Tokens carried by nodes
// ---------------------------------------------------------------------------

// TokKind names the operator and literal kinds the AST stores verbatim (Binary /
// Unary / AssignStmt operators and Literal / LitPat kinds). It mostly mirrors the
// compiler's token.Kind, but cleans up the literal kinds: explicit `BoolLit` and
// `UnitLit` rather than Go's convention of reusing token.TRUE/FALSE and token.LPAREN.
pub type TokKind =
  // arithmetic
  | Plus | Minus | Star | Slash | Percent
  // comparison
  | EqEq | Ne | Lt | Gt | Le | Ge
  // logical: && || are infix; ! is the unary prefix used by Unary
  | AndAnd | OrOr | Bang
  // bitwise: & | ^ << >>   (the `Pipe` here is `|`, distinct from the |> Pipe expr)
  | Amp | Pipe | Caret | Shl | Shr
  // assignment (AssignStmt.op; Assign is plain `=`)
  | Assign | PlusEq | MinusEq | StarEq | SlashEq | PercentEq
  | AmpEq | PipeEq | CaretEq | ShlEq | ShrEq
  // literal kinds (Literal.kind / LitPat.kind)
  | IntLit | FloatLit | StringLit | ByteLit | BoolLit | UnitLit

// Receiver classifies a method's `self` parameter (Go's ast.Receiver enum).
pub type Receiver = RecvNone | RecvValue | RecvRef | RecvRefMut

// ---------------------------------------------------------------------------
// Module and declarations (GRAMMAR.md §9.1)
// ---------------------------------------------------------------------------

// Module is a whole source file: imports followed by declarations.
pub type Module = { span: Span, imports: List<Import>, decls: List<Decl> }

// Import is `import "path" (as alias)?`. `path` keeps the quotes; `alias` is None
// when there is no `as` clause (Go's `Alias string` "" sentinel).
pub type Import = { span: Span, path: String, alias: Option<String> }

// Decl is a top-level declaration: a located DeclKind.
pub type Decl = { span: Span, kind: DeclKind }
pub type DeclKind =
  // `where` → `bounds`, `pub` → `is_pub` (both rei keywords as field names).
  | FnDecl { is_pub: Bool, name: String, params: List<Param>, result: Type, bounds: List<Bound>, body: Block }
  | TypeDecl { is_pub: Bool, name: String, params: List<String>, bounds: List<Bound>, body: TypeBody, derives: List<String> }
  | InterfaceDecl { is_pub: Bool, name: String, params: List<String>, embeds: List<Type>, methods: List<MethodSig> }
  // satisfaction is structural, so there is no `impl I for T` — just methods on a type.
  | ImplDecl { ty: TypeName, methods: List<Method> }

// Param is an annotated parameter `name: Type`.
pub type Param = { span: Span, name: String, ty: Type }

// Bound is one `where` entry `v: C1 + C2 + …`; each constraint is a NamedType.
pub type Bound = { span: Span, tyvar: String, constraints: List<Type> }

// MethodSig is a method signature inside an interface.
pub type MethodSig = { span: Span, name: String, recv: Receiver,
                       params: List<Param>, result: Type }

// Method is a method definition inside an `impl` block. A method takes no `where`
// clause of its own (Go's rule), so there are no bounds here.
pub type Method = { span: Span, is_pub: Bool, name: String, recv: Receiver,
                    params: List<Param>, result: Type, body: Block }

// ---------------------------------------------------------------------------
// Type bodies — the right-hand side of a `type` declaration
// ---------------------------------------------------------------------------

pub type TypeBody = { span: Span, kind: TypeBodyKind }
pub type TypeBodyKind =
  | SumBody(List<Variant>)    // C1(...) | C2 | C3 { … } | …
  | RecordBody(List<Field>)   // { f1: T1, … }
  | AliasBody(Type)           // type Name = Type

// Variant is one ADT constructor. `is_record` is true when the payload was written
// in record form `C { f: T, … }` (so each Field is labelled); it is false for a
// positional `C(T, …)` (the Fields carry types, names empty) or a niladic `C`.
pub type Variant = { span: Span, name: String, fields: List<Field>, is_record: Bool }

// Field is a record field or a variant field; `name` is "" for a positional
// variant field (which has only a type).
pub type Field = { span: Span, name: String, ty: Type }

// ---------------------------------------------------------------------------
// Types (GRAMMAR.md §9.2)
// ---------------------------------------------------------------------------

pub type Type = { span: Span, kind: TypeKind }
pub type TypeKind =
  | NamedType { module: Option<String>, name: String, args: List<Type> }  // Mod.Name<args>
  | VarType(String)                          // a lowerIdent type var
  | RefType { mutable: Bool, elem: Type }    // &T / &mut T
  | FnType { params: List<Type>, result: Type }   // fn(T,…) -> R
  | TupleType(List<Type>)                    // (T1, T2, …); a 1-tuple is (T,)

// TypeName is a possibly module-qualified type/constructor name (no args).
pub type TypeName = { span: Span, module: Option<String>, name: String }

// ---------------------------------------------------------------------------
// Statements and blocks (GRAMMAR.md §9.3)
// ---------------------------------------------------------------------------

// Block is `{ stmts }`. In Go it implements *both* isStmt and isExpr; a rei value
// cannot inhabit two closed sums at once, so Block is its own record and is wrapped
// by a variant in each — StmtKind.SBlock and ExprKind.EBlock below.
pub type Block = { span: Span, stmts: List<Stmt> }

pub type Stmt = { span: Span, kind: StmtKind }
pub type StmtKind =
  | SBlock(Block)                                            // a block used as a statement
  | LetStmt { mutable: Bool, pat: Pattern, ty: Option<Type>, init: Expr }  // ty None = inferred
  | UseStmt { pats: List<Pattern>, call: Expr }              // use p,… <- call
  | AssignStmt { lvalue: Expr, op: TokKind, value: Expr }    // lvalue op= value
  | ExprStmt(Expr)

// ---------------------------------------------------------------------------
// Patterns (GRAMMAR.md §9.5)
// ---------------------------------------------------------------------------

pub type Pattern = { span: Span, kind: PatternKind }
pub type PatternKind =
  | WildcardPat                        // _
  | LitPat { kind: TokKind, lit: String }   // a literal
  | BindPat(String)                    // a binding; `_name` suppresses the lint
  // A constructor pattern: positional `.C(p…)` fills `args`, record-form `.C { f, f: p }`
  // fills `fields`; the other list is empty. Niladic `.C` leaves both empty.
  | ConPat { con: ConPath, args: List<Pattern>, fields: List<FieldPat> }
  | RecordPat(List<FieldPat>)          // record destructuring: { f, f: p, … }
  | TuplePat(List<Pattern>)            // (p1, p2, …); a 1-tuple pattern is (p,)
  // FRICTION: Go's ListPat is `Elems, HasRest bool, Rest string`. Collapsed here:
  // rest None = no `..`; Some("") = anonymous `..`; Some(name) = `..name`.
  | ListPat { elems: List<Pattern>, rest: Option<String> }
  | OrPat(List<Pattern>)               // p1 | p2
  | AsPat { name: String, pat: Pattern }   // name @ pat

// ConPath names a constructor: qualified `T.C`, contextual `.C`, or bare `C`.
// `ty` is None for the contextual/bare forms; `leading` marks a leading-dot `.C`.
pub type ConPath = { span: Span, ty: Option<TypeName>, name: String, leading: Bool }

// FieldPat is one field of a record / record-variant pattern: `name: pat`, or the
// punned `name` (pat None) which binds `name`.
pub type FieldPat = { span: Span, name: String, pat: Option<Pattern> }

// ---------------------------------------------------------------------------
// Expressions (GRAMMAR.md §9.4)
// ---------------------------------------------------------------------------

pub type Expr = { span: Span, kind: ExprKind }
pub type ExprKind =
  | Ident(String)                            // value reference / path segment
  | Literal { kind: TokKind, lit: String }   // int/float/string/byte/bool/unit
  | Paren(Expr)                              // ( e ) grouping
  | Ascription { x: Expr, ty: Type }         // (e : T)
  | Downcast { ty: Type, x: Expr }           // as<T>(e) -> Option<T>
  | TupleLit(List<Expr>)                     // (e1, e2, …); a 1-tuple is (e,)
  // FRICTION: Go's `HasTail bool` + `Tail Expr` collapse to one Option here.
  | ListLit { elems: List<Expr>, tail: Option<Expr> }   // [e1, …, ..tail?]
  | Unary { op: TokKind, mutable: Bool, x: Expr }   // -e !e *e &e &mut e (mutable = &mut)
  | Binary { op: TokKind, left: Expr, right: Expr }    // infix operator
  | Pipe { left: Expr, right: Expr }         // lhs |> rhs
  | Call { callee: Expr, args: List<Expr> }  // fn(args)   (`fn` is a keyword → callee)
  | Index { recv: Expr, index: Expr }        // recv[i]
  | FieldAccess { recv: Expr, name: String } // recv.name
  | TupleField { recv: Expr, index: Int }    // recv.0
  | MethodCall { recv: Expr, name: String, args: List<Expr> }   // recv.name(args)
  | Closure { params: List<ClosureParam>, result: Option<Type>, body: Expr }  // |p| e / |p| -> T { … }
  | MatchExpr { scrutinee: Expr, arms: List<MatchArm> }
  // FRICTION: Go discriminates `if` vs `if let` by which of several nil-able fields
  // is set. A sum (IfHead) states the exclusive choice directly — and is exhaustive.
  | IfExpr { head: IfHead, then: Block, else_: Option<Expr> }   // else_: None / Block / nested IfExpr
  | UnsafeExpr(Block)
  // A constructor application: positional `.C(args)` fills `args`, record-form
  // `.C { f: e }` fills `fields`; has_parens distinguishes niladic `C()` from bare `C`.
  | Constructor { con: ConPath, args: List<Expr>, fields: List<FieldInit>, has_parens: Bool }
  | RecordLit { ty: TypeName, fields: List<FieldInit> }   // T { f: e, … }
  | RecordUpd { base: Expr, fields: List<FieldInit> }     // { ..base, f: e, … }
  | EBlock(Block)                            // a block used as an expression

// IfHead is the condition of an `if` — exactly one of the two forms.
pub type IfHead =
  | IfCond(Expr)                  // if cond { … }
  | IfLet { pat: Pattern, expr: Expr }   // if let pat = expr { … }

// MatchArm is `pat (if guard)? -> body`; guard is None when absent.
pub type MatchArm = { span: Span, pat: Pattern, guard: Option<Expr>, body: Expr }

// ClosureParam is one closure parameter; ty is None when inferred.
pub type ClosureParam = { span: Span, pat: Pattern, ty: Option<Type> }

// FieldInit is one field in a record literal/update or a record-form constructor:
// `name: e`, or the punned `name` (value None).
pub type FieldInit = { span: Span, name: String, value: Option<Expr> }

// ===========================================================================
// Demo — a small functional pass over the tree, to prove the definitions above
// compose and run. Drop everything below for a definitions-only module.
// ===========================================================================

// A throwaway span for hand-built nodes.
fn span0() -> Span {
  let z = Pos { offset: 0, line: 1, col: 1 }
  Span { start: z, end: z }
}

// Smart constructors: thread the span so callers build trees concisely. These are
// the kind of "functional definition" an AST library exposes alongside its data.
// The kind is built with the record-form constructor `ExprKind.K { … }`.
fn int_lit(text: String) -> Expr {
  Expr { span: span0(), kind: ExprKind.Literal { kind: TokKind.IntLit, lit: text } }
}
fn binary(op: TokKind, left: Expr, right: Expr) -> Expr {
  Expr { span: span0(), kind: ExprKind.Binary { op, left, right } }   // field-punning
}

// size counts the nodes in an expression. It recurses through the compound forms
// the demo builds and treats everything else as a leaf — a structural fold, the
// canonical functional operation over an AST. The record-form arms bind by label
// and may omit fields they don't need (`.Binary { left, right }` ignores `op`).
fn size(e: Expr) -> Int {
  match e.kind {
    .Binary { left, right } -> 1 + size(left) + size(right)
    .Unary { x }            -> 1 + size(x)
    .Paren(x)               -> 1 + size(x)
    _                       -> 1
  }
}

fn main() -> Unit {
  // The AST of `1 + 2 * 3`.
  let e = binary(TokKind.Plus, int_lit("1"),
                 binary(TokKind.Star, int_lit("2"), int_lit("3")))
  print_int(size(e))            // 5  (two Binary + three Literal nodes)
  print_int(e.span.start.line)  // 1  (uniform `.span` works on any node)

  // An `import "std" as s` node, exercising an Option field (alias is optional).
  // path keeps the quotes, per Import's doc ("raw string literal text").
  let imp = Import { span: span0(), path: "\"std\"", alias: Some("s") }
  match imp.alias {
    .Some(a) -> print_string(a)    // s
    .None    -> print_string("-")
  }
}
