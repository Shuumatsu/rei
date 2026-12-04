import "go/ast"
import "go/token"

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

pub fn paren(x: ast::Expr) -> ast::Expr {
    &ast::ParenExpr { lparen: token::noPos, x: Some(x), rparen: token::noPos }
}

pub fn binary(op: token::Token, x: ast::Expr, y: ast::Expr) -> ast::Expr {
    &ast::BinaryExpr { x: Some(x), opPos: token::noPos, op, y: Some(y) }
}

pub fn unary(op: token::Token, x: ast::Expr) -> ast::Expr {
    &ast::UnaryExpr { opPos: token::noPos, op, x: Some(x) }
}

pub fn star(x: ast::Expr) -> ast::Expr {
    &ast::StarExpr { star: token::noPos, x: Some(x) }
}

pub fn sel(x: ast::Expr, name: String) -> ast::Expr {
    &ast::SelectorExpr { x: Some(x), sel: Some(ident(name)) }
}

pub fn index(x: ast::Expr, i: ast::Expr) -> ast::Expr {
    &ast::IndexExpr { x: Some(x), lbrack: token::noPos, index: Some(i), rbrack: token::noPos }
}

pub fn index_list(x: ast::Expr, indices: Slice<ast::Expr>) -> ast::Expr {
    &ast::IndexListExpr { x: Some(x), lbrack: token::noPos, indices, rbrack: token::noPos }
}

pub fn instantiate(base: ast::Expr, args: Slice<ast::Expr>) -> ast::Expr {
    let n = slice::len(args);
    if n == 0 {
        base
    } else if n == 1 {
        index(base, args[0])
    } else {
        index_list(base, args)
    }
}

pub fn call(fn_: ast::Expr, args: Slice<ast::Expr>) -> ast::Expr {
    &ast::CallExpr { fun: Some(fn_), lparen: token::noPos, args, ellipsis: token::noPos, rparen: token::noPos }
}

fn non_zero_pos() -> token::Pos {
    let fset = match token::newFileSet() {
        .Some(f) -> f,
        .None -> debug::abort("token.NewFileSet returned nil")
    };
    let file = match fset.addFile("gen.go", -1, 4) {
        .Some(fl) -> fl,
        .None -> debug::abort("fset.AddFile returned nil")
    };
    file.pos(1)
}

pub fn call_ellipsis(fn_: ast::Expr, args: Slice<ast::Expr>) -> ast::Expr {
    &ast::CallExpr { fun: Some(fn_), lparen: token::noPos, args, ellipsis: non_zero_pos(), rparen: token::noPos }
}

pub fn slice_expr_00(x: ast::Expr) -> ast::Expr {
    &ast::SliceExpr { x: Some(x), lbrack: token::noPos, slice3: false, rbrack: token::noPos }
}

pub fn slice_expr_10(x: ast::Expr, lo: ast::Expr) -> ast::Expr {
    &ast::SliceExpr { x: Some(x), lbrack: token::noPos, low: Some(lo), slice3: false, rbrack: token::noPos }
}

pub fn slice_expr_01(x: ast::Expr, hi: ast::Expr) -> ast::Expr {
    &ast::SliceExpr { x: Some(x), lbrack: token::noPos, high: Some(hi), slice3: false, rbrack: token::noPos }
}

pub fn slice_expr_11(x: ast::Expr, lo: ast::Expr, hi: ast::Expr) -> ast::Expr {
    &ast::SliceExpr { x: Some(x), lbrack: token::noPos, low: Some(lo), high: Some(hi), slice3: false, rbrack: token::noPos }
}

pub fn field_of(ty: ast::Expr) -> Option<&ast::Field> {
    Some(&ast::Field { doc: None, names: slice::empty(), type_: Some(ty), tag: None, comment: None })
}

pub fn field_list(fields: Slice<Option<&ast::Field>>) -> &ast::FieldList {
    &ast::FieldList { opening: token::noPos, list: fields, closing: token::noPos }
}

pub fn named_field(name: String, ty: ast::Expr) -> Option<&ast::Field> {
    Some(&ast::Field { doc: None, names: [Some(ident(name))], type_: Some(ty), tag: None, comment: None })
}

pub fn func_type(tparams: Option<&ast::FieldList>, params: &ast::FieldList, results: Option<&ast::FieldList>) -> &ast::FuncType {
    &ast::FuncType { func: token::noPos, typeParams: tparams, params: Some(params), results }
}

pub fn func_lit(ft: &ast::FuncType, body: Slice<ast::Stmt>) -> ast::Expr {
    &ast::FuncLit { type_: Some(ft), body: Some(block(body)) }
}

pub fn composite(ty: ast::Expr, elems: Slice<ast::Expr>) -> ast::Expr {
    &ast::CompositeLit { type_: Some(ty), lbrace: token::noPos, elts: elems, rbrace: token::noPos, incomplete: false }
}

pub fn kv(key: String, value: ast::Expr) -> ast::Expr {
    &ast::KeyValueExpr { key: Some(name_expr(key)), colon: token::noPos, value: Some(value) }
}

pub fn ty_slice(elem: ast::Expr) -> ast::Expr {
    &ast::ArrayType { lbrack: token::noPos, elt: Some(elem) }
}

pub fn ty_map(key: ast::Expr, val: ast::Expr) -> ast::Expr {
    &ast::MapType { map: token::noPos, key: Some(key), value: Some(val) }
}

pub fn ty_chan(elem: ast::Expr) -> ast::Expr {
    &ast::ChanType { begin: token::noPos, arrow: token::noPos, dir: ast::sEND | ast::rECV, value: Some(elem) }
}

pub fn ty_unit() -> ast::Expr {
    name_expr("struct{}")
}

pub fn unit_lit() -> ast::Expr {
    composite(ty_unit(), slice::empty())
}

pub fn ret(results: Slice<ast::Expr>) -> ast::Stmt {
    &ast::ReturnStmt { return_: token::noPos, results }
}

pub fn block(stmts: Slice<ast::Stmt>) -> &ast::BlockStmt {
    &ast::BlockStmt { lbrace: token::noPos, list: stmts, rbrace: token::noPos }
}

pub fn expr_stmt(e: ast::Expr) -> ast::Stmt {
    &ast::ExprStmt { x: Some(e) }
}

pub fn define(names: Slice<ast::Expr>, values: Slice<ast::Expr>) -> ast::Stmt {
    &ast::AssignStmt { lhs: names, tokPos: token::noPos, tok: token::dEFINE, rhs: values }
}

pub fn assign(lhs: ast::Expr, value: ast::Expr) -> ast::Stmt {
    &ast::AssignStmt { lhs: [lhs], tokPos: token::noPos, tok: token::aSSIGN, rhs: [value] }
}

pub fn assign_all(lhs: Slice<ast::Expr>, values: Slice<ast::Expr>) -> ast::Stmt {
    &ast::AssignStmt { lhs, tokPos: token::noPos, tok: token::aSSIGN, rhs: values }
}

pub fn continue_stmt() -> ast::Stmt {
    &ast::BranchStmt { tokPos: token::noPos, tok: token::cONTINUE }
}

pub fn for_loop(body: Slice<ast::Stmt>) -> ast::Stmt {
    &ast::ForStmt { for_: token::noPos, body: Some(block(body)) }
}

pub fn ends_in_jump(stmts: Slice<ast::Stmt>) -> Bool {
    let n = slice::len(stmts);
    if n == 0 {
        false
    } else {
        let last: Dynamic = stmts[n - 1];
        match (as<&ast::BranchStmt>(last), as<&ast::ReturnStmt>(last), as<&ast::BlockStmt>(last)) {
            (.Some(_), _, _) -> true,
            (_, .Some(_), _) -> true,
            (_, _, .Some(nested)) -> ends_in_jump(nested.list),
            _ -> false
        }
    }
}

pub fn blank(rhs: ast::Expr) -> ast::Stmt {
    assign(name_expr("_"), rhs)
}

pub fn var_decl_init(name: String, ty: ast::Expr, val: ast::Expr) -> ast::Stmt {
    let spec = &ast::ValueSpec { doc: None, names: [Some(ident(name))], type_: Some(ty), values: [val], comment: None };
    &ast::DeclStmt { decl: Some(&ast::GenDecl { doc: None, tokPos: token::noPos, tok: token::vAR, lparen: token::noPos, specs: [spec], rparen: token::noPos }) }
}

pub fn var_decl_zero(name: String, ty: ast::Expr) -> ast::Stmt {
    let spec = &ast::ValueSpec { doc: None, names: [Some(ident(name))], type_: Some(ty), values: slice::empty(), comment: None };
    &ast::DeclStmt { decl: Some(&ast::GenDecl { doc: None, tokPos: token::noPos, tok: token::vAR, lparen: token::noPos, specs: [spec], rparen: token::noPos }) }
}

pub fn if_then(cond: ast::Expr, body: &ast::BlockStmt) -> ast::Stmt {
    &ast::IfStmt { if_: token::noPos, cond: Some(cond), body: Some(body) }
}

pub fn if_init_then(init: ast::Stmt, cond: ast::Expr, body: &ast::BlockStmt) -> ast::Stmt {
    &ast::IfStmt { if_: token::noPos, init: Some(init), cond: Some(cond), body: Some(body) }
}

pub fn if_else(cond: ast::Expr, body: &ast::BlockStmt, else_: ast::Stmt) -> ast::Stmt {
    &ast::IfStmt { if_: token::noPos, cond: Some(cond), body: Some(body), else_: Some(else_) }
}

pub fn type_assert(x: ast::Expr, ty: ast::Expr) -> ast::Expr {
    &ast::TypeAssertExpr { x: Some(x), lparen: token::noPos, type_: Some(ty), rparen: token::noPos }
}

pub fn type_switch(bind: String, scrut: ast::Expr, cases: Slice<ast::Stmt>) -> ast::Stmt {
    let assertion = &ast::TypeAssertExpr { x: Some(scrut), lparen: token::noPos, rparen: token::noPos };
    let guard = if bind == "" {
        expr_stmt(assertion)
    } else {
        define([name_expr(bind)], [assertion])
    };
    &ast::TypeSwitchStmt { switch: token::noPos, assign: Some(guard), body: Some(block(cases)) }
}

pub fn value_switch(scrut: ast::Expr, cases: Slice<ast::Stmt>) -> ast::Stmt {
    &ast::SwitchStmt { switch: token::noPos, tag: Some(scrut), body: Some(block(cases)) }
}

pub fn case_clause(types: Slice<ast::Expr>, body: Slice<ast::Stmt>) -> ast::Stmt {
    &ast::CaseClause { case: token::noPos, list: types, colon: token::noPos, body }
}

pub fn default_case(body: Slice<ast::Stmt>) -> ast::Stmt {
    &ast::CaseClause { case: token::noPos, colon: token::noPos, body }
}

pub fn func_decl(
    recv: Option<&ast::FieldList>,
    name: String,
    tparams: Option<&ast::FieldList>,
    params: &ast::FieldList,
    results: Option<&ast::FieldList>,
    body: &ast::BlockStmt
) -> ast::Decl {
    &ast::FuncDecl {
        doc: None,
        recv,
        name: Some(ident(name)),
        type_: Some(func_type(tparams, params, results)),
        body: Some(body)
    }
}

pub fn type_decl(name: String, tparams: Option<&ast::FieldList>, is_alias: Bool, ty: ast::Expr) -> ast::Decl {
    let assign_pos = if is_alias { non_zero_pos() } else { token::noPos };
    let spec = &ast::TypeSpec { doc: None, name: Some(ident(name)), typeParams: tparams, assign: assign_pos, type_: Some(ty), comment: None };
    &ast::GenDecl { doc: None, tokPos: token::noPos, tok: token::tYPE, lparen: token::noPos, specs: [spec], rparen: token::noPos }
}

pub fn top_var_decl(name: String, val: ast::Expr) -> ast::Decl {
    let spec = &ast::ValueSpec { doc: None, names: [Some(ident(name))], values: [val], comment: None };
    &ast::GenDecl { doc: None, tokPos: token::noPos, tok: token::vAR, lparen: token::noPos, specs: [spec], rparen: token::noPos }
}

pub fn struct_type(fields: Slice<Option<&ast::Field>>) -> ast::Expr {
    &ast::StructType { struct: token::noPos, fields: Some(field_list(fields)), incomplete: false }
}

pub fn iface_type(methods: Slice<Option<&ast::Field>>) -> ast::Expr {
    &ast::InterfaceType { interface_: token::noPos, methods: Some(field_list(methods)), incomplete: false }
}
