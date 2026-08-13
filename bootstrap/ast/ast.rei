// Package ast is the rei-authored surface syntax model used by the
// self-bootstrap parser. It is semantically equivalent to syntax/ast while
// using ADTs and Option instead of Go interfaces, nils, and presence flags.
// It is the fidelity layer (SYNTAX.md); elaboration lowers it to the typed
// core calculus in package core (docs/compiler/IR.md).

pub type Pos = { offset: Int, line: Int, col: Int }
pub type Span = { start: Pos, end: Pos }

pub type TokenKind =
    | Illegal | Eof | Newline
    | Ident | UpperIdent | IntLit | FloatLit | StringLit | ByteLit
    | Pub | Fn | TypeKw | Interface | Impl | Derive | Where | Let | Mut
    | Use | Using | Match | If | Else | Import | As | SelfKw | True | False | Unsafe
    | Union | While | For | In | Break | Continue | Return | Loop | Trait | Mod | Test
    | LParen | RParen | LBrace | RBrace | LBracket | RBracket
    | Comma | Dot | Colon | Semi | At
    | Plus | Minus | Star | Slash | Percent | Bang | Amp | Caret | Pipe | Lt | Gt | Assign | Dollar
    | Arrow | LeftArrow | PipeGt | DotDot | DotDotEq
    | EqEq | NotEq | LessEq | GreaterEq | AndAnd | OrOr | ShiftLeft | ShiftRight
    | PlusEq | MinusEq | StarEq | SlashEq | PercentEq | AmpEq | PipeEq | CaretEq
    | ShiftLeftEq | ShiftRightEq | ColonColon derive(Eq)

pub type Token = { kind: TokenKind, lit: String, span: Span }
pub using TokenStream = Slice<Token>

// Receiver classifies a method's `self` parameter. A method with no receiver is
// an associated function (called on the type, not a value); it is modeled by
// `Option<Receiver>` being `None` on an impl `Method`. An interface `MethodSig`
// always has a receiver.
pub type Receiver = RecvValue | RecvRef | RecvRefMut

pub type Module = { span: Span, imports: Slice<ImportDecl>, decls: Slice<Decl> }
pub type ImportDecl = { span: Span, path: String, alias: Option<String> }

pub type Decl = { span: Span, kind: DeclKind }
pub type DeclKind =
    | FnDecl {
            is_pub: Bool,
            name: String,
            params: Slice<Param>,
            result: TypeExpr,
            bounds: Slice<Bound>,
            body: Block
        }
    | TypeDecl {
            is_pub: Bool,
            name: String,
            params: Slice<String>,
            bounds: Slice<Bound>,
            body: TypeBody,
            derives: Slice<String>
        }
    | UsingDecl {
            is_pub: Bool,
            name: String,
            target: UsingTarget
        }
    | InterfaceDecl {
            is_pub: Bool,
            name: String,
            params: Slice<String>,
            embeds: Slice<TypeExpr>,
            methods: Slice<MethodSig>
        }
    | ImplDecl { ty: TypeName, methods: Slice<Method> }

// UsingTarget is the right-hand side of a `using` declaration: a transparent
// type alias `using X<ā> = T` (type params belong to the alias — a value
// re-export takes none, so they live here, not on UsingDecl) or a value
// re-export `using name = pkg::item` in package.rei (MODULES.md §6.2).
pub type UsingTarget =
    | AliasTarget { params: Slice<String>, ty: TypeExpr }
    | ValueTarget(Expr)

pub type Param = { span: Span, name: String, ty: TypeExpr }
pub type Bound = { span: Span, tyvar: String, constraints: Slice<TypeExpr> }
pub type MethodSig = {
    span: Span,
    name: String,
    recv: Receiver,
    params: Slice<Param>,
    result: TypeExpr
}
pub type Method = {
    span: Span,
    is_pub: Bool,
    name: String,
    recv: Option<Receiver>,
    params: Slice<Param>,
    result: TypeExpr,
    body: Block
}

pub type TypeBody = { span: Span, kind: TypeBodyKind }
pub type TypeBodyKind =
    | SumBody(Slice<Variant>)
    | RecordBody(Slice<Field>)
    | AliasBody(TypeExpr)

pub type Variant = {
    span: Span,
    name: String,
    fields: Slice<Field>,
    is_record: Bool
}
pub type Field = { span: Span, name: String, ty: TypeExpr }

pub type TypeExpr = { span: Span, kind: TypeKind }
pub type TypeKind =
    | NamedType { module: Option<String>, name: String, args: Slice<TypeExpr> }
    | VarType(String)
    | RefType { mutable: Bool, elem: TypeExpr }
    | FnType { params: Slice<TypeExpr>, result: TypeExpr }
    | TupleType(Slice<TypeExpr>)

pub type TypeName = { span: Span, module: Option<String>, name: String }

pub type Block = { span: Span, stmts: Slice<Stmt> }
pub type Stmt = { span: Span, kind: StmtKind }
pub type StmtKind =
    | BlockStmt(Block)
    | LetStmt {
            mutable: Bool,
            pat: Pattern,
            ty: Option<TypeExpr>,
            init: Expr
        }
    | UseStmt { pats: Slice<Pattern>, call: Expr }
    | AssignStmt { lvalue: Expr, op: TokenKind, value: Expr }
    | ExprStmt(Expr)

pub type Pattern = { span: Span, kind: PatternKind }
pub type PatternKind =
    | WildcardPat
    | LitPat { kind: TokenKind, lit: String }
    | BindPat(String)
    | ConPat {
            con: ConPath,
            args: Slice<Pattern>,
            fields: Slice<FieldPat>
        }
    | RecordPat(Slice<FieldPat>)
    | TuplePat(Slice<Pattern>)
    | ListPat { elems: Slice<Pattern>, rest: Option<String> }
    | OrPat(Slice<Pattern>)
    | AsPat { name: String, pat: Pattern }

pub type ConPath = {
    span: Span,
    ty: Option<TypeName>,
    name: String,
    leading: Bool
}
pub type FieldPat = { span: Span, name: String, pat: Option<Pattern> }

pub type Expr = { span: Span, kind: ExprKind }
pub type ExprKind =
    | IdentExpr(String)
    | LiteralExpr { kind: TokenKind, lit: String }
    | ParenExpr(Expr)
    | AscriptionExpr { x: Expr, ty: TypeExpr }
    | DowncastExpr { ty: TypeExpr, x: Expr }
    | TupleExpr(Slice<Expr>)
    | ListExpr { elems: Slice<Expr>, tail: Option<Expr> }
    | UnaryExpr { op: TokenKind, mutable: Bool, x: Expr }
    | BinaryExpr { op: TokenKind, left: Expr, right: Expr }
    | PipeExpr { left: Expr, right: Expr }
    | CallExpr { callee: Expr, args: Slice<Expr> }
    | IndexExpr { recv: Expr, index: Expr }
    | FieldExpr { recv: Expr, name: String, path: Bool }
    | TupleFieldExpr { recv: Expr, index: Int }
    | MethodCallExpr { recv: Expr, name: String, args: Slice<Expr>, path: Bool }
    | ClosureExpr {
            params: Slice<ClosureParam>,
            result: Option<TypeExpr>,
            body: Expr
        }
    | MatchExpr { scrutinee: Expr, arms: Slice<MatchArm> }
    | IfExpr { head: IfHead, then_: Block, else_: Option<Expr> }
    | UnsafeExpr(Block)
    | ConstructorExpr {
            con: ConPath,
            args: Slice<Expr>,
            fields: Slice<FieldInit>,
            has_parens: Bool
        }
    | RecordExpr { ty: TypeName, fields: Slice<FieldInit> }
    | RecordUpdateExpr { base: Expr, fields: Slice<FieldInit> }
    | BlockExpr(Block)

pub type IfHead = IfCond(Expr) | IfLet { pat: Pattern, expr: Expr }
pub type MatchArm = {
    span: Span,
    pat: Pattern,
    guard: Option<Expr>,
    body: Expr
}
pub type ClosureParam = {
    span: Span,
    pat: Pattern,
    ty: Option<TypeExpr>
}
pub type FieldInit = {
    span: Span,
    name: String,
    value: Option<Expr>
}
