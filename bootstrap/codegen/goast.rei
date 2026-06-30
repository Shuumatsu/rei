// goast.rei — the Go output model.
//
// A small, faithful subset of Go's syntax, expressed as rei ADTs. Lowering
// (lower.rei) builds values of these types from the rei core IR; printing
// (print.rei) renders them to a Doc. Keeping the Go model explicit — rather
// than splicing strings — is what lets the two halves be tested in isolation
// and keeps the translation rules (DYNAMICS.md §2–§4) readable as data.

// --- types ------------------------------------------------------------------

pub type GoType =
    | GoTyName(String, Slice<GoType>)   // Name, or Name[arg, ...] when args are present
    | GoTySlice(GoType)                // []elem
    | GoTyMap(GoType, GoType)          // map[key]val
    | GoTyPtr(GoType)                  // *elem
    | GoTyFunc(Slice<GoType>, GoType)   // func(params...) result

// --- expressions ------------------------------------------------------------

pub type GoExpr =
    | GoId(String)                          // an identifier
    | GoLit(String)                         // a pre-rendered literal: 5, "hi", true, 'a'
    | GoCall(GoExpr, Slice<GoExpr>)          // fn(args...)
    | GoSel(GoExpr, String)                 // recv.Name  (field or method)
    | GoIndex(GoExpr, GoExpr)               // recv[index]
    | GoInst(GoExpr, Slice<GoType>)          // generic instantiation: fn[T, U]
    | GoAssert(GoExpr, GoType)              // recv.(Type)
    | GoUnary(String, GoExpr)               // op operand   (-, !, *, &)
    | GoBinary(String, GoExpr, GoExpr)      // left op right
    | GoParen(GoExpr)                        // (inner)
    | GoCompositePos(GoType, Slice<GoExpr>)  // Type{a, b}            positional
    | GoCompositeKeyed(GoType, Slice<GoKV>)  // Type{K: a, L: b}      keyed
    | GoFuncLit(Slice<GoParam>, GoType, Slice<GoStmt>)   // func(params) result { body }

pub type GoKV = { key: String, value: GoExpr }

// --- statements -------------------------------------------------------------

pub type GoStmt =
    | GoReturn(Option<GoExpr>)              // return e  /  return
    | GoExprStmt(GoExpr)                    // e;        (effect, value discarded)
    | GoDefine(Slice<String>, GoExpr)        // a, b := e
    | GoAssign(GoExpr, String, GoExpr)      // lhs op rhs   (op is "=", "+=", ...)
    | GoIf(GoExpr, Slice<GoStmt>, Slice<GoStmt>)            // if cond { then } else { else }
    | GoTypeSwitch(String, GoExpr, Slice<GoCase>)         // switch bind := e.(type) { ... }
    | GoSwitch(Option<GoExpr>, Slice<GoValCase>)          // switch e? { case vs: ... }
    | GoBlock(Slice<GoStmt>)                 // a nested { ... } block

// A type-switch case: empty `types` is the `default` arm.
pub type GoCase = { types: Slice<GoType>, body: Slice<GoStmt> }
// A value-switch case: empty `values` is the `default` arm.
pub type GoValCase = { values: Slice<GoExpr>, body: Slice<GoStmt> }

// --- declarations -----------------------------------------------------------

pub type GoTypeParam = { name: String, constraint: GoType }
pub type GoParam = { name: String, ty: GoType }
pub type GoField = { name: String, ty: GoType }
// A method/interface signature. `result` is None for a void method (the sealed
// marker `isD()` returns nothing).
pub type GoMethodSig = { name: String, params: Slice<GoType>, result: Option<GoType> }

pub type GoDecl =
    | GoFuncDecl {
            name: String,
            type_params: Slice<GoTypeParam>,
            params: Slice<GoParam>,
            result: GoType,
            body: Slice<GoStmt>
        }
    | GoMethodDecl {
            recv: GoParam,
            recv_type_params: Slice<String>,
            name: String,
            params: Slice<GoParam>,
            result: Option<GoType>,
            body: Slice<GoStmt>
        }
    | GoStructDecl { name: String, type_params: Slice<GoTypeParam>, fields: Slice<GoField> }
    | GoInterfaceDecl {
            name: String,
            type_params: Slice<GoTypeParam>,
            embeds: Slice<GoType>,
            methods: Slice<GoMethodSig>
        }
    | GoAliasDecl { name: String, type_params: Slice<GoTypeParam>, target: GoType }

pub type GoFile = { pkg: String, imports: Slice<String>, decls: Slice<GoDecl> }

// --- smart constructors (keep lower.rei declarative) ------------------------

pub fn ty_name(name: String) -> GoType { .GoTyName(name, ([] : Slice<GoType>)) }
pub fn ty_app(name: String, args: Slice<GoType>) -> GoType { .GoTyName(name, args) }
pub fn ty_slice(elem: GoType) -> GoType { .GoTySlice(elem) }
pub fn ty_map(key: GoType, val: GoType) -> GoType { .GoTyMap(key, val) }
pub fn ty_ptr(elem: GoType) -> GoType { .GoTyPtr(elem) }
pub fn ty_func(params: Slice<GoType>, result: GoType) -> GoType { .GoTyFunc(params, result) }
pub fn ty_any() -> GoType { ty_name("any") }
pub fn ty_unit() -> GoType { ty_name("struct{}") }

pub fn id(name: String) -> GoExpr { .GoId(name) }
pub fn lit(text: String) -> GoExpr { .GoLit(text) }
pub fn call(fn_: GoExpr, args: Slice<GoExpr>) -> GoExpr { .GoCall(fn_, args) }
pub fn sel(recv: GoExpr, name: String) -> GoExpr { .GoSel(recv, name) }
pub fn index(recv: GoExpr, idx: GoExpr) -> GoExpr { .GoIndex(recv, idx) }
pub fn inst(recv: GoExpr, args: Slice<GoType>) -> GoExpr {
    if slice::len(args) == 0 { recv } else { .GoInst(recv, args) }
}
pub fn assert_(recv: GoExpr, ty: GoType) -> GoExpr { .GoAssert(recv, ty) }
pub fn unary(op: String, operand: GoExpr) -> GoExpr { .GoUnary(op, operand) }
pub fn binary(op: String, left: GoExpr, right: GoExpr) -> GoExpr { .GoBinary(op, left, right) }
pub fn paren(inner: GoExpr) -> GoExpr { .GoParen(inner) }
pub fn comp_pos(ty: GoType, elems: Slice<GoExpr>) -> GoExpr { .GoCompositePos(ty, elems) }
pub fn comp_keyed(ty: GoType, kvs: Slice<GoKV>) -> GoExpr { .GoCompositeKeyed(ty, kvs) }
pub fn kv(key: String, value: GoExpr) -> GoKV { GoKV { key, value } }
pub fn func_lit(params: Slice<GoParam>, result: GoType, body: Slice<GoStmt>) -> GoExpr {
    .GoFuncLit(params, result, body)
}

pub fn ret(e: GoExpr) -> GoStmt { .GoReturn(Some(e)) }
pub fn ret_void() -> GoStmt { .GoReturn(None) }
pub fn expr_stmt(e: GoExpr) -> GoStmt { .GoExprStmt(e) }
pub fn define(names: Slice<String>, e: GoExpr) -> GoStmt { .GoDefine(names, e) }
pub fn assign(lhs: GoExpr, op: String, rhs: GoExpr) -> GoStmt { .GoAssign(lhs, op, rhs) }
pub fn if_stmt(cond: GoExpr, then_: Slice<GoStmt>, else_: Slice<GoStmt>) -> GoStmt {
    .GoIf(cond, then_, else_)
}
pub fn param(name: String, ty: GoType) -> GoParam { GoParam { name, ty } }
pub fn field(name: String, ty: GoType) -> GoField { GoField { name, ty } }
pub fn type_param(name: String, constraint: GoType) -> GoTypeParam {
    GoTypeParam { name, constraint }
}
pub fn method_sig(name: String, params: Slice<GoType>, result: Option<GoType>) -> GoMethodSig {
    GoMethodSig { name, params, result }
}
