pub type Span = { start: Int, end: Int } derive(Eq)

pub fn make_span(start: Int, end: Int) -> Span {
    Span { start, end }
}

pub type Receiver = RecvNone | RecvValue | RecvRef | RecvRefMut derive(Eq)

pub type TypeName = { span: Span, module: Option<String>, name: String }

pub type TypeExpr = { span: Span, kind: TypeKind }
pub type TypeKind =
    | NamedType { module: Option<String>, name: String, args: Slice<TypeExpr> }
    | VarType(String)
    | RefType { mut_: Bool, elem: TypeExpr }
    | FnType { params: Slice<TypeExpr>, result: TypeExpr }
    | TupleType(Slice<TypeExpr>)

pub type Param = { span: Span, name: String, ty: TypeExpr }
pub type Bound = { span: Span, var: String, constraints: Slice<TypeExpr> }
pub type Field = { span: Span, name: String, ty: TypeExpr }

pub type Variant = {
    span: Span,
    name: String,
    fields: Slice<Field>,
    is_record: Bool
}

pub type TypeBody = { span: Span, kind: TypeBodyKind }
pub type TypeBodyKind =
    | SumBody(Slice<Variant>)
    | RecordBody(Slice<Field>)
    | AliasBody(TypeExpr)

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
    recv: Receiver,
    params: Slice<Param>,
    result: TypeExpr,
    body: Block
}

pub type UsingTarget =
    | TypeAlias { params: Slice<String>, ty: TypeExpr }
    | ValueReexport(Expr)

pub type Import = { span: Span, path: String, alias: Option<String> }

pub type Decl = { span: Span, doc: String, kind: DeclKind }
pub type DeclKind =
    | FnDecl {
            is_pub: Bool,
            name: String,
            params: Slice<Param>,
            result: TypeExpr,
            where_: Slice<Bound>,
            body: Block
        }
    | TypeDecl {
            is_pub: Bool,
            name: String,
            params: Slice<String>,
            where_: Slice<Bound>,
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
    | ImplDecl {
            ty: TypeName,
            params: Slice<String>,
            methods: Slice<Method>
        }

pub type Module = {
    span: Span,
    imports: Slice<Import>,
    decls: Slice<Decl>
}

pub type ConPath = {
    span: Span,
    ty: Option<TypeName>,
    name: String,
    leading: Bool
}

pub type FieldPat = { span: Span, name: String, pat: Option<Pattern> }

pub type Pattern = { span: Span, kind: PatternKind }
pub type PatternKind =
    | WildcardPat
    | LitPat { kind: operators::LitKind, lit: String }
    | BindPat(String)
    | ConPat {
            con: ConPath,
            args: Slice<Pattern>,
            fields: Slice<FieldPat>,
            is_record: Bool
        }
    | RecordPat(Slice<FieldPat>)
    | TuplePat(Slice<Pattern>)
    | SlicePat { elems: Slice<Pattern>, has_rest: Bool, rest: String }
    | OrPat(Slice<Pattern>)
    | AsPat { name: String, pat: Pattern }

pub type FieldInit = { span: Span, name: String, value: Option<Expr> }

pub type ClosureParam = { span: Span, pat: Pattern, ty: Option<TypeExpr> }

pub type MatchArm = {
    span: Span,
    pat: Pattern,
    guard: Option<Expr>,
    body: Expr
}

pub type IfHead =
    | IfCond(Expr)
    | IfLet { pat: Pattern, expr: Expr }

pub type Block = {
    span: Span,
    stmts: Slice<Stmt>,
    has_value: Bool
}

pub type Stmt = { span: Span, kind: StmtKind }
pub type StmtKind =
    | LetStmt {
            mut_: Bool,
            pat: Pattern,
            ty: Option<TypeExpr>,
            init: Expr
        }
    | UseStmt { pats: Slice<Pattern>, call: Expr }
    | AssignStmt { lvalue: Expr, op: operators::AssignOp, value: Expr }
    | BlockStmt(Block)
    | ExprStmt(Expr)

pub type Expr = { span: Span, kind: ExprKind }
pub type ExprKind =
    | Ident(String)
    | Literal { kind: operators::LitKind, lit: String }
    | Paren(Expr)
    | Ascription { x: Expr, ty: TypeExpr }
    | Downcast { ty: TypeExpr, x: Expr }
    | TupleLit(Slice<Expr>)
    | SliceLit { elems: Slice<Expr>, tail: Option<Expr> }
    | Unary { op: operators::UnOp, mut_: Bool, x: Expr }
    | Binary { op: operators::BinOp, left: Expr, right: Expr }
    | Pipe { left: Expr, right: Expr }
    | Call { callee: Expr, args: Slice<Expr> }
    | Index { recv: Expr, index: Expr }
    | SliceExpr { recv: Expr, low: Option<Expr>, high: Option<Expr>, inclusive: Bool }
    | FieldAccess { recv: Expr, name: String, path: Bool }
    | TupleField { recv: Expr, index: Int }
    | MethodCall { recv: Expr, name: String, args: Slice<Expr>, path: Bool }
    | Closure { params: Slice<ClosureParam>, result: Option<TypeExpr>, body: Expr }
    | MatchExpr { scrutinee: Expr, arms: Slice<MatchArm> }
    | IfExpr { head: IfHead, then_: Block, else_: Option<Expr> }
    | UnsafeExpr(Block)
    | Constructor {
            con: ConPath,
            args: Slice<Expr>,
            fields: Slice<FieldInit>,
            is_record: Bool,
            has_parens: Bool
        }
    | RecordLit { ty: TypeName, fields: Slice<FieldInit> }
    | RecordUpd { base: Expr, fields: Slice<FieldInit> }
    | BlockExpr(Block)
