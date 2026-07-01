// goast.rei — smart constructors over the real go/ast (built via the rei↔Go FFI).
// Every node sets token::noPos for positions; go/format lays out the result.
// Builders return the foreign interface type (ast::Expr / ast::Stmt / ast::Decl)
// so callers compose them directly (a concrete node satisfies the interface).
import "go/ast"
import "go/token"

// --- expressions ------------------------------------------------------------

pub fn ident(name: String) -> &ast::Ident {
    &ast::Ident { namePos: token::noPos, name, obj: None }
}
pub fn name_expr(name: String) -> ast::Expr { ident(name) }

pub fn int_lit(v: String) -> ast::Expr {
    &ast::BasicLit { valuePos: token::noPos, kind: token::iNT, value: v }
}
pub fn float_lit(v: String) -> ast::Expr {
    &ast::BasicLit { valuePos: token::noPos, kind: token::fLOAT, value: v }
}
pub fn string_lit(quoted: String) -> ast::Expr {
    &ast::BasicLit { valuePos: token::noPos, kind: token::sTRING, value: quoted }
}
pub fn binary(op: token::Token, x: ast::Expr, y: ast::Expr) -> ast::Expr {
    &ast::BinaryExpr { x, opPos: token::noPos, op, y }
}
pub fn unary(op: token::Token, x: ast::Expr) -> ast::Expr {
    &ast::UnaryExpr { opPos: token::noPos, op, x }
}
pub fn star(x: ast::Expr) -> ast::Expr {
    &ast::StarExpr { star: token::noPos, x }
}
pub fn sel(x: ast::Expr, name: String) -> ast::Expr {
    &ast::SelectorExpr { x, sel: Some(ident(name)) }
}
pub fn index(x: ast::Expr, i: ast::Expr) -> ast::Expr {
    &ast::IndexExpr { x, lbrack: token::noPos, index: i, rbrack: token::noPos }
}
pub fn call(fn_: ast::Expr, args: Slice<ast::Expr>) -> ast::Expr {
    &ast::CallExpr { fun: fn_, lparen: token::noPos, args, ellipsis: token::noPos, rparen: token::noPos }
}
// func_lit is `func() result { body }` — used to give a block/if/match an
// expression form (an immediately-invoked literal, DYNAMICS.md §4).
pub fn func_lit(result: ast::Expr, body: Slice<ast::Stmt>) -> ast::Expr {
    let ft = &ast::FuncType {
        func: token::noPos,
        typeParams: None,
        params: Some(field_list(([] : Slice<Option<&ast::Field>>))),
        results: Some(field_list([field_of(result)])),
    };
    let lit = &ast::FuncLit { type_: Some(ft), body: Some(block(body)) };
    lit
}

// composite is a positional composite literal `T{ a, b }` (constructors, tuples).
pub fn composite(ty: ast::Expr, elems: Slice<ast::Expr>) -> ast::Expr {
    &ast::CompositeLit { type_: ty, lbrace: token::noPos, elts: elems, rbrace: token::noPos, incomplete: false }
}
// composite_kv is a keyed composite literal `T{ K: a, L: b }` (records).
pub fn kv(key: String, value: ast::Expr) -> ast::Expr {
    &ast::KeyValueExpr { key: name_expr(key), colon: token::noPos, value }
}
pub fn composite_kv(ty: ast::Expr, kvs: Slice<ast::Expr>) -> ast::Expr {
    &ast::CompositeLit { type_: ty, lbrace: token::noPos, elts: kvs, rbrace: token::noPos, incomplete: false }
}

// --- Go types (also ast::Expr) ----------------------------------------------

// ty_slice is `[]elem` — an ArrayType with Len omitted (Go zero-values it to nil,
// which is what distinguishes a slice from an array).
pub fn ty_slice(elem: ast::Expr) -> ast::Expr {
    &ast::ArrayType { lbrack: token::noPos, elt: elem }
}
pub fn ty_map(key: ast::Expr, val: ast::Expr) -> ast::Expr {
    &ast::MapType { map: token::noPos, key, value: val }
}
pub fn ty_unit() -> ast::Expr {
    &ast::StructType { struct: token::noPos, fields: Some(field_list(([] : Slice<Option<&ast::Field>>))), incomplete: false }
}

// --- statements -------------------------------------------------------------

pub fn ret(results: Slice<ast::Expr>) -> ast::Stmt {
    &ast::ReturnStmt { return_: token::noPos, results }
}
pub fn block(stmts: Slice<ast::Stmt>) -> &ast::BlockStmt {
    &ast::BlockStmt { lbrace: token::noPos, list: stmts, rbrace: token::noPos }
}
pub fn expr_stmt(e: ast::Expr) -> ast::Stmt {
    &ast::ExprStmt { x: e }
}
// define is `names := value` (a short var declaration).
pub fn define(names: Slice<ast::Expr>, value: ast::Expr) -> ast::Stmt {
    &ast::AssignStmt { lhs: names, tokPos: token::noPos, tok: token::dEFINE, rhs: [value] }
}
// assign is `lhs = value`.
pub fn assign(lhs: ast::Expr, value: ast::Expr) -> ast::Stmt {
    &ast::AssignStmt { lhs: [lhs], tokPos: token::noPos, tok: token::aSSIGN, rhs: [value] }
}
// if_then is `if cond { body }` (Else omitted → Go zero nil).
pub fn if_then(cond: ast::Expr, body: &ast::BlockStmt) -> ast::Stmt {
    &ast::IfStmt { if_: token::noPos, cond, body: Some(body) }
}
// if_else is `if cond { body } else <stmt>` (else is a block or another if).
pub fn if_else(cond: ast::Expr, body: &ast::BlockStmt, else_: ast::Stmt) -> ast::Stmt {
    &ast::IfStmt { if_: token::noPos, cond, body: Some(body), else_ }
}
// type_switch is `switch bind := scrut.(type) { cases }`.
pub fn type_switch(bind: String, scrut: ast::Expr, cases: Slice<ast::Stmt>) -> ast::Stmt {
    let assertion = &ast::TypeAssertExpr { x: scrut, lparen: token::noPos, rparen: token::noPos };
    let guard = &ast::AssignStmt { lhs: [name_expr(bind)], tokPos: token::noPos, tok: token::dEFINE, rhs: [assertion] };
    // Statements are `;`-terminated (GRAMMAR.md §7c), so the take-reference `&…` is
    // the block's final expression on its own line — no `let`-and-return workaround.
    &ast::TypeSwitchStmt { switch: token::noPos, assign: guard, body: Some(block(cases)) }
}
// type_case is `case ty1, ty2: body`.
pub fn type_case(types: Slice<ast::Expr>, body: Slice<ast::Stmt>) -> ast::Stmt {
    &ast::CaseClause { case: token::noPos, list: types, colon: token::noPos, body }
}
// default_case is `default: body`. List is OMITTED so Go zero-values it to nil —
// an empty (non-nil) rei slice would render the malformed `case :`.
pub fn default_case(body: Slice<ast::Stmt>) -> ast::Stmt {
    &ast::CaseClause { case: token::noPos, colon: token::noPos, body }
}

// --- field lists & declarations --------------------------------------------

pub fn field_of(ty: ast::Expr) -> Option<&ast::Field> {
    Some(&ast::Field { doc: None, names: ([] : Slice<Option<&ast::Ident>>), type_: ty, tag: None, comment: None })
}
pub fn field_list(fields: Slice<Option<&ast::Field>>) -> &ast::FieldList {
    &ast::FieldList { opening: token::noPos, list: fields, closing: token::noPos }
}
pub fn named_field(name: String, ty: ast::Expr) -> Option<&ast::Field> {
    Some(&ast::Field { doc: None, names: [Some(ident(name))], type_: ty, tag: None, comment: None })
}
// method_sig is an interface method `name()` with no result — the sealed marker.
fn marker_sig(name: String) -> Option<&ast::Field> {
    Some(&ast::Field {
        doc: None,
        names: [Some(ident(name))],
        type_: &ast::FuncType { func: token::noPos, typeParams: None, params: Some(field_list(([] : Slice<Option<&ast::Field>>))), results: None },
        tag: None,
        comment: None,
    })
}

pub fn func_decl(name: String, params: &ast::FieldList, results: &ast::FieldList, body: &ast::BlockStmt) -> ast::Decl {
    &ast::FuncDecl {
        doc: None,
        recv: None,
        name: Some(ident(name)),
        type_: Some(&ast::FuncType { func: token::noPos, typeParams: None, params: Some(params), results: Some(results) }),
        body: Some(body),
    }
}

fn type_spec(name: String, ty: ast::Expr) -> &ast::TypeSpec {
    &ast::TypeSpec { doc: None, name: Some(ident(name)), typeParams: None, assign: token::noPos, type_: ty, comment: None }
}
fn type_decl(spec: &ast::TypeSpec) -> ast::Decl {
    &ast::GenDecl { doc: None, tokPos: token::noPos, tok: token::tYPE, lparen: token::noPos, specs: [spec], rparen: token::noPos }
}
// struct_decl is `type Name struct { fields }`.
pub fn struct_decl(name: String, fields: Slice<Option<&ast::Field>>) -> ast::Decl {
    type_decl(type_spec(name, &ast::StructType { struct: token::noPos, fields: Some(field_list(fields)), incomplete: false }))
}
// iface_decl is `type Name interface { markers }` — the sealed ADT interface.
pub fn iface_decl(name: String, markers: Slice<String>) -> ast::Decl {
    let methods = slice::map(markers, |m| marker_sig(m));
    type_decl(type_spec(name, &ast::InterfaceType { interface_: token::noPos, methods: Some(field_list(methods)), incomplete: false }))
}
// marker_method is `func (Recv) name() {}` — a variant struct's sealing marker.
pub fn marker_method(recv_type: String, name: String) -> ast::Decl {
    &ast::FuncDecl {
        doc: None,
        recv: Some(field_list([field_of(name_expr(recv_type))])),
        name: Some(ident(name)),
        type_: Some(&ast::FuncType { func: token::noPos, typeParams: None, params: Some(field_list(([] : Slice<Option<&ast::Field>>))), results: None }),
        body: Some(block(([] : Slice<ast::Stmt>))),
    }
}

// file assembles a *ast.File: `package pkg` + decls. Returns a pointer, since
// go/format.Node formats an *ast.File (File's Pos/End have pointer receivers).
pub fn file(pkg: String, decls: Slice<ast::Decl>) -> &ast::File {
    &ast::File { name: Some(ident(pkg)), decls, imports: ([] : Slice<Option<&ast::ImportSpec>>) }
}
