import "ast"

fn pos(n: Int) -> ast.Pos {
    ast.Pos { offset: n, line: 1, col: n + 1 }
}

fn span(start: Int, end: Int) -> ast.Span {
    ast.Span { start: pos(start), end: pos(end) }
}

fn ok(cond: Bool, msg: String) -> String {
    if cond { "" } else { msg }
}

fn first_failure(a: String, b: String) -> String {
    if a != "" { a } else { b }
}

fn named(name: String) -> ast.TypeExpr {
    ast.TypeExpr { span: span(0, 1), kind: ast.TypeKind.NamedType { module: None, name, args: ([] : List<ast.TypeExpr>) } }
}

fn lit(kind: ast.TokenKind, value: String) -> ast.Expr {
    ast.Expr { span: span(0, 1), kind: ast.ExprKind.LiteralExpr { kind, lit: value } }
}

fn ident(name: String) -> ast.Expr {
    ast.Expr { span: span(0, 1), kind: ast.ExprKind.IdentExpr(name) }
}

fn empty_block() -> ast.Block {
    ast.Block { span: span(0, 0), stmts: ([] : List<ast.Stmt>) }
}

fn test_token_kind_eq() -> String {
    ok(ast.TokenKind.Ident == ast.TokenKind.Ident && ast.TokenKind.Ident != ast.TokenKind.Eof && ast.TokenKind.ShiftRightEq == ast.TokenKind.ShiftRightEq, "TokenKind Eq derive should distinguish variants")
}

fn test_decl_records_and_variants() -> String {
    let int_ty = named("Int")
    let param = ast.Param { span: span(3, 9), name: "value", ty: int_ty }
    let decl = ast.Decl { span: span(0, 12), kind: ast.DeclKind.FnDecl { is_pub: true, name: "identity", params: [param], result: int_ty, bounds: ([] : List<ast.Bound>), body: empty_block() } }
    match decl.kind {
        .FnDecl { is_pub, name, params, result } -> ok(is_pub && name == "identity" && list.len(params) == 1 && params[0].name == "value" && match result.kind { .NamedType { name } -> name == "Int", _ -> false }, "FnDecl should preserve public flag, params, and result type")
        _ -> "DeclKind should be FnDecl"
    }
}

fn test_optional_fields_and_type_args() -> String {
    let int_ty = named("Int")
    let box_ty = ast.TypeExpr { span: span(0, 8), kind: ast.TypeKind.NamedType { module: Some("pkg"), name: "Box", args: [int_ty] } }
    match box_ty.kind {
        .NamedType { module, name, args } -> ok(match module { .Some(m) -> m == "pkg", .None -> false } && name == "Box" && list.len(args) == 1 && match args[0].kind { .NamedType { name } -> name == "Int", _ -> false }, "NamedType should preserve optional module and type arguments")
        _ -> "TypeKind should be NamedType"
    }
}

fn test_expression_and_pattern_shapes() -> String {
    let expr = ast.Expr { span: span(0, 5), kind: ast.ExprKind.BinaryExpr { op: ast.TokenKind.Plus, left: lit(ast.TokenKind.IntLit, "1"), right: ident("n") } }
    let pat = ast.Pattern { span: span(0, 1), kind: ast.PatternKind.ListPat { elems: [ast.Pattern { span: span(0, 1), kind: ast.PatternKind.BindPat("head") }], rest: Some("tail") } }
    let expr_ok = match expr.kind { .BinaryExpr { op, left, right } -> op == ast.TokenKind.Plus && match left.kind { .LiteralExpr { lit } -> lit == "1", _ -> false } && match right.kind { .IdentExpr(name) -> name == "n", _ -> false }, _ -> false }
    let pat_ok = match pat.kind { .ListPat { elems, rest } -> list.len(elems) == 1 && match elems[0].kind { .BindPat(name) -> name == "head", _ -> false } && match rest { .Some(name) -> name == "tail", .None -> false }, _ -> false }
    ok(expr_ok && pat_ok, "ExprKind and PatternKind should preserve nested shapes")
}

pub fn run_all() -> String {
    let a = test_token_kind_eq()
    let b = first_failure(a, test_decl_records_and_variants())
    let c = first_failure(b, test_optional_fields_and_type_args())
    first_failure(c, test_expression_and_pattern_shapes())
}
