import "rei.bootstrap/types"

pub type ExportLevel = FilePrivate | Internal | External derive(Eq)

pub type Receiver = RecvValue | RecvRef | RecvRefMut derive(Eq)

pub type SymbolKind =
    | SymUnknown
    | SymLocal
    | SymParam
    | SymTopFn
    | SymCtor
    | SymBuiltin
    | SymCrossPkg
    | SymForeign derive(Eq)

pub type Symbol = {
    module: String,
    stem: String,
    name: String,
    kind: SymbolKind
} derive(Eq)

pub type ConRef = {
    module: String,
    ty: String,
    variant: String
} derive(Eq)

pub type Value =
    | VInt(Uint64)
    | VFloat(Float)
    | VString(String)
    | VByte(Byte)
    | VBool(Bool)
    | VUnit derive(Eq)

pub type BinOp =
    | Add | Sub | Mul | Quo | Rem
    | Eq | Ne | Lt | Le | Gt | Ge
    | And | Or
    | BitAnd | BitOr | BitXor | Shl | Shr derive(Eq)

pub type UnOp = Neg | Not | Deref | Ref derive(Eq)

pub type TypeArgs =
    | Explicit(Slice<types::Type>)
    | Elided derive(Eq)

pub type TypeParam = {
    name: String,
    bounds: Slice<types::Type>
} derive(Eq)

pub type Param = {
    name: String,
    ty: types::Type
} derive(Eq)

pub type Field = {
    name: String,
    ty: types::Type
} derive(Eq)

pub type FieldUnopt = UnoptNone | UnoptPtr | UnoptPtrSlice | UnoptVal derive(Eq)

pub type FieldInit = {
    name: String,
    go_name: String,
    unopt: FieldUnopt,
    value: Expr
}

pub type FieldPat = {
    name: String,
    pat: Pattern
}

pub type Pattern = {
    ty: types::Type,
    kind: PatternKind
}

pub type PatternKind =
    | WildcardPat
    | LitPat(Value)
    | BindPat(String)
    | ConPat { con: ConRef, args: Slice<Pattern> }
    | RecordPat(Slice<FieldPat>)
    | TuplePat(Slice<Pattern>)
    | SlicePat { elems: Slice<Pattern>, rest: Option<String> }
    | OrPat(Slice<Pattern>)
    | AsPat { name: String, pat: Pattern }

pub type MatchArm = {
    pat: Pattern,
    guard: Option<Expr>,
    body: Expr
}

pub type Stmt =
    | Let { mut_: Bool, pat: Pattern, init: Expr }
    | Assign { lvalue: Expr, value: Expr }
    | ExprStmt(Expr)

pub type Block = {
    ty: types::Type,
    stmts: Slice<Stmt>,
    result: Option<Expr>
}

pub type Expr = {
    ty: types::Type,
    kind: ExprKind
}

pub type ExprKind =
    | Var { sym: Symbol, ty_args: TypeArgs }
    | Lit(Value)
    | Tuple(Slice<Expr>)
    | SliceLit { elems: Slice<Expr>, tail: Option<Expr> }
    | SliceRange { recv: Expr, lo: Option<Expr>, hi: Option<Expr>, inclusive: Bool }
    | Unary { op: UnOp, x: Expr }
    | Binary { op: BinOp, left: Expr, right: Expr }
    | App { callee: Expr, args: Slice<Expr>, ty_args: TypeArgs }
    | Dispatch { recv: Expr, method: String, args: Slice<Expr>, ty_args: TypeArgs }
    | Index { recv: Expr, index: Expr }
    | Select { recv: Expr, name: String, go_name: String }
    | TupleField { recv: Expr, index: Int }
    | Lam { params: Slice<Param>, body: Expr }
    | Match { scrutinee: Expr, arms: Slice<MatchArm> }
    | If { cond: Expr, then_: Expr, else_: Expr }
    | Con { con: ConRef, args: Slice<Expr> }
    | Record(Slice<FieldInit>)
    | RecordUpd { base: Expr, fields: Slice<FieldInit> }
    | Downcast { target: types::Type, x: Expr }
    | Coerce(Expr)
    | ForeignCall {
            path: String,
            sel: String,
            recv: Option<Expr>,
            go_name: String,
            args: Slice<Expr>,
            variadic: Bool
        }
    | BlockExpr(Block)

pub type Variant = {
    name: String,
    is_record: Bool,
    fields: Slice<Field>
} derive(Eq)

pub type TypeBody =
    | SumBody(Slice<Variant>)
    | RecordBody(Slice<Field>)
    | NewtypeBody(types::Type) derive(Eq)

pub type MethodSig = {
    name: String,
    recv: Receiver,
    params: Slice<Param>,
    result: types::Type
} derive(Eq)

pub type Method = {
    export: ExportLevel,
    name: String,
    recv: Receiver,
    recv_type: types::Type,
    type_params: Slice<TypeParam>,
    params: Slice<Param>,
    result: types::Type,
    body: Block
}

pub type Decl = {
    stem: String,
    kind: DeclKind
}

pub type DeclKind =
    | FnDecl {
            export: ExportLevel,
            name: String,
            type_params: Slice<TypeParam>,
            params: Slice<Param>,
            result: types::Type,
            body: Block
        }
    | TypeDecl {
            export: ExportLevel,
            name: String,
            type_params: Slice<TypeParam>,
            body: TypeBody,
            derives: Slice<String>
        }
    | InterfaceDecl {
            export: ExportLevel,
            name: String,
            type_params: Slice<TypeParam>,
            embeds: Slice<types::Type>,
            methods: Slice<MethodSig>
        }
    | ImplDecl {
            ty: String,
            methods: Slice<Method>
        }
    | AliasDecl {
            export: ExportLevel,
            name: String,
            type_params: Slice<TypeParam>,
            target: types::Type
        }
    | ReexportDecl {
            export: ExportLevel,
            name: String,
            target: Expr
        }

pub type Import = {
    path: String,
    alias: String
} derive(Eq)

pub type ForeignType = {
    name: String,
    is_sum: Bool,
    is_interface: Bool,
    derives: Slice<String>,
    variants: Slice<Variant>
} derive(Eq)

pub type Module = {
    path: String,
    imports: Slice<Import>,
    foreign: Slice<ForeignType>,
    decls: Slice<Decl>
}
