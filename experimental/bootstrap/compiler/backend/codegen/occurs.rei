import "rei.bootstrap/core"

fn opt_expr(o: Option<core::Expr>) -> Slice<core::Expr> {
    match o {
        .Some(e) -> [e],
        .None -> slice::empty()
    }
}

pub fn stmt_exprs(s: core::Stmt) -> Slice<core::Expr> {
    match s {
        .Let { mut_, pat, init } -> [init],
        .Assign { lvalue, value } -> [lvalue, value],
        .ExprStmt(x) -> [x]
    }
}

pub fn sub_exprs(e: core::Expr) -> Slice<core::Expr> {
    match e.kind {
        .Var { sym, ty_args } -> slice::empty(),
        .Lit(_) -> slice::empty(),
        .Tuple(es) -> es,
        .SliceLit { elems, tail } -> slice::concat(elems, opt_expr(tail)),
        .SliceRange { recv, lo, hi, inclusive } -> slice::concat([recv], slice::concat(opt_expr(lo), opt_expr(hi))),
        .Unary { op, x } -> [x],
        .Binary { op, left, right } -> [left, right],
        .App { callee, args, ty_args } -> slice::concat([callee], args),
        .Dispatch { recv, method, args, ty_args } -> slice::concat([recv], args),
        .Index { recv, index } -> [recv, index],
        .Select { recv, name, go_name } -> [recv],
        .TupleField { recv, index } -> [recv],
        .Lam { params, body } -> [body],
        .Match { scrutinee, arms } -> slice::fold(arms, [scrutinee], |acc, a| slice::concat(acc, slice::append(opt_expr(a.guard), a.body))),
        .If { cond, then_, else_ } -> [cond, then_, else_],
        .Con { con, args } -> args,
        .Record(fs) -> slice::map(fs, |f| f.value),
        .RecordUpd { base, fields } -> slice::concat([base], slice::map(fields, |f| f.value)),
        .Downcast { target, x } -> [x],
        .Coerce(x) -> [x],
        .ForeignCall { path, sel, recv, go_name, args, variadic } -> slice::concat(opt_expr(recv), args),
        .BlockExpr(b) -> slice::concat(slice::fold(b.stmts, slice::empty(), |acc, s| slice::concat(acc, stmt_exprs(s))), opt_expr(b.result))
    }
}

pub fn is_local_sym(sym: core::Symbol) -> Bool {
    sym.kind == core::SymbolKind::SymLocal || sym.kind == core::SymbolKind::SymParam
}

fn any_binds(ps: Slice<core::Pattern>, name: String) -> Bool {
    slice::len(slice::filter(ps, |p| binds(p, name))) > 0
}

fn binds(p: core::Pattern, name: String) -> Bool {
    match p.kind {
        .WildcardPat | .LitPat(_) -> false,
        .BindPat(bound) -> bound == name,
        .AsPat { name: bound, pat } -> bound == name || binds(pat, name),
        .ConPat { con, args } -> any_binds(args, name),
        .TuplePat(elems) -> any_binds(elems, name),
        .RecordPat(fields) -> slice::len(slice::filter(fields, |f| binds(f.pat, name))) > 0,
        .SlicePat { elems, rest } -> any_binds(elems, name) || match rest {
            .Some(bound) -> bound == name,
            .None -> false
        },
        .OrPat(alts) -> any_binds(alts, name)
    }
}

fn any_occurs_free(name: String, es: Slice<core::Expr>) -> Bool {
    slice::len(slice::filter(es, |e| occurs_free(name, e))) > 0
}

fn stmts_occur_free(name: String, stmts: Slice<core::Stmt>, idx: Int, result: Option<core::Expr>) -> Bool {
    if idx >= slice::len(stmts) {
        any_occurs_free(name, opt_expr(result))
    } else if any_occurs_free(name, stmt_exprs(stmts[idx])) {
        true
    } else {
        let shadowed = match stmts[idx] {
            .Let { mut_, pat, init } -> binds(pat, name),
            _ -> false
        };
        if shadowed { false } else { stmts_occur_free(name, stmts, idx + 1, result) }
    }
}

pub fn occurs_free_in(name: String, stmts: Slice<core::Stmt>, result: Option<core::Expr>) -> Bool {
    stmts_occur_free(name, stmts, 0, result)
}

pub fn occurs_free_in_block(name: String, b: core::Block) -> Bool {
    occurs_free_in(name, b.stmts, b.result)
}

pub fn occurs_free(name: String, e: core::Expr) -> Bool {
    match e.kind {
        .Var { sym, ty_args } -> is_local_sym(sym) && sym.name == name,
        .Lam { params, body } -> slice::len(slice::filter(params, |p| p.name == name)) == 0 && occurs_free(name, body),
        .Match { scrutinee, arms } -> occurs_free(name, scrutinee) || slice::len(slice::filter(arms, |a| {
            !binds(a.pat, name) && any_occurs_free(name, slice::append(opt_expr(a.guard), a.body))
        })) > 0,
        .BlockExpr(b) -> occurs_free_in_block(name, b),
        _ -> any_occurs_free(name, sub_exprs(e))
    }
}
