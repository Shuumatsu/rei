// Package ast is the rei-authored surface syntax model used by the
// self-bootstrap parser. It is semantically equivalent to internal/ast while
// using ADTs and Option instead of Go interfaces, nils, and presence flags.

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
    | Plus | Minus | Star | Slash | Percent | Bang | Amp | Caret | Pipe | Lt | Gt | Assign
    | Arrow | LeftArrow | PipeGt | DotDot | DotDotEq
    | EqEq | NotEq | LessEq | GreaterEq | AndAnd | OrOr | ShiftLeft | ShiftRight
    | PlusEq | MinusEq | StarEq | SlashEq | PercentEq | AmpEq | PipeEq | CaretEq
    | ShiftLeftEq | ShiftRightEq derive(Eq)

pub type Token = { kind: TokenKind, lit: String, span: Span }
pub using TokenStream = List<Token>

pub type Receiver = RecvValue | RecvRef | RecvRefMut

pub type Module = { span: Span, imports: List<ImportDecl>, decls: List<Decl> }
pub type ImportDecl = { span: Span, path: String, alias: Option<String> }

pub type Decl = { span: Span, kind: DeclKind }
pub type DeclKind =
    | FnDecl {
            is_pub: Bool,
            name: String,
            params: List<Param>,
            result: TypeExpr,
            bounds: List<Bound>,
            body: Block
        }
    | TypeDecl {
            is_pub: Bool,
            name: String,
            params: List<String>,
            bounds: List<Bound>,
            body: TypeBody,
            derives: List<String>
        }
    | UsingDecl {
            is_pub: Bool,
            name: String,
            params: List<String>,
            target: TypeExpr
        }
    | InterfaceDecl {
            is_pub: Bool,
            name: String,
            params: List<String>,
            embeds: List<TypeExpr>,
            methods: List<MethodSig>
        }
    | ImplDecl { ty: TypeName, params: List<String>, methods: List<Method> }

pub type Param = { span: Span, name: String, ty: TypeExpr }
pub type Bound = { span: Span, tyvar: String, constraints: List<TypeExpr> }
pub type MethodSig = {
    span: Span,
    name: String,
    recv: Receiver,
    params: List<Param>,
    result: TypeExpr
}
pub type Method = {
    span: Span,
    is_pub: Bool,
    name: String,
    recv: Receiver,
    params: List<Param>,
    result: TypeExpr,
    body: Block
}

pub type TypeBody = { span: Span, kind: TypeBodyKind }
pub type TypeBodyKind =
    | SumBody(List<Variant>)
    | RecordBody(List<Field>)
    | AliasBody(TypeExpr)

pub type Variant = {
    span: Span,
    name: String,
    fields: List<Field>,
    is_record: Bool
}
pub type Field = { span: Span, name: String, ty: TypeExpr }

pub type TypeExpr = { span: Span, kind: TypeKind }
pub type TypeKind =
    | NamedType { module: Option<String>, name: String, args: List<TypeExpr> }
    | VarType(String)
    | RefType { mutable: Bool, elem: TypeExpr }
    | FnType { params: List<TypeExpr>, result: TypeExpr }
    | TupleType(List<TypeExpr>)

pub type TypeName = { span: Span, module: Option<String>, name: String }

pub type Block = { span: Span, stmts: List<Stmt> }
pub type Stmt = { span: Span, kind: StmtKind }
pub type StmtKind =
    | BlockStmt(Block)
    | LetStmt {
            mutable: Bool,
            pat: Pattern,
            ty: Option<TypeExpr>,
            init: Expr
        }
    | UseStmt { pats: List<Pattern>, call: Expr }
    | AssignStmt { lvalue: Expr, op: TokenKind, value: Expr }
    | ExprStmt(Expr)

pub type Pattern = { span: Span, kind: PatternKind }
pub type PatternKind =
    | WildcardPat
    | LitPat { kind: TokenKind, lit: String }
    | BindPat(String)
    | ConPat {
            con: ConPath,
            args: List<Pattern>,
            fields: List<FieldPat>
        }
    | RecordPat(List<FieldPat>)
    | TuplePat(List<Pattern>)
    | ListPat { elems: List<Pattern>, rest: Option<String> }
    | OrPat(List<Pattern>)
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
    | TupleExpr(List<Expr>)
    | ListExpr { elems: List<Expr>, tail: Option<Expr> }
    | UnaryExpr { op: TokenKind, mutable: Bool, x: Expr }
    | BinaryExpr { op: TokenKind, left: Expr, right: Expr }
    | PipeExpr { left: Expr, right: Expr }
    | CallExpr { callee: Expr, args: List<Expr> }
    | IndexExpr { recv: Expr, index: Expr }
    | FieldExpr { recv: Expr, name: String }
    | TupleFieldExpr { recv: Expr, index: Int }
    | MethodCallExpr { recv: Expr, name: String, args: List<Expr> }
    | ClosureExpr {
            params: List<ClosureParam>,
            result: Option<TypeExpr>,
            body: Expr
        }
    | MatchExpr { scrutinee: Expr, arms: List<MatchArm> }
    | IfExpr { head: IfHead, then_: Block, else_: Option<Expr> }
    | UnsafeExpr(Block)
    | ConstructorExpr {
            con: ConPath,
            args: List<Expr>,
            fields: List<FieldInit>,
            has_parens: Bool
        }
    | RecordExpr { ty: TypeName, fields: List<FieldInit> }
    | RecordUpdateExpr { base: Expr, fields: List<FieldInit> }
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
