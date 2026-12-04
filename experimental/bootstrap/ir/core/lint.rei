import "rei.bootstrap/types"

type Binding = { name: String, mut_: Bool }

type Env = {
    variants: Slice<(String, String)>,
    bindings: Slice<Binding>
}

fn add_variant(vs: Slice<(String, String)>, ty: String, variant: String) -> Slice<(String, String)> {
    slice::append(vs, (ty, variant))
}

fn variant_exists(env: Env, cr: model::ConRef) -> Bool {
    slice::len(slice::filter(env.variants, |pair| pair.0 == cr.ty && pair.1 == cr.variant)) > 0
}

fn variant_count(env: Env, cr: model::ConRef) -> Int {
    slice::len(slice::filter(env.variants, |pair| pair.0 == cr.ty))
}

fn bind_local(env: Env, name: String, mut_: Bool) -> Env {
    { ..env, bindings: slice::append(env.bindings, Binding { name, mut_ }) }
}

fn bind_params(env: Env, ps: Slice<model::Param>) -> Env {
    slice::fold(ps, env, |acc, p| bind_local(acc, p.name, false))
}

fn bind_pattern(env: Env, p: model::Pattern, mut_: Bool) -> Env {
    match p.kind {
        .WildcardPat -> env,
        .LitPat(_) -> env,
        .BindPat(name) -> bind_local(env, name, mut_),
        .ConPat { con, args } -> slice::fold(args, env, |acc, sub| bind_pattern(acc, sub, mut_)),
        .RecordPat(fs) -> slice::fold(fs, env, |acc, f| bind_pattern(acc, f.pat, mut_)),
        .TuplePat(es) -> slice::fold(es, env, |acc, sub| bind_pattern(acc, sub, mut_)),
        .SlicePat { elems, rest } -> {
            let after_elems = slice::fold(elems, env, |acc, sub| bind_pattern(acc, sub, mut_));
            match rest {
                .Some(name) -> if name != "" { bind_local(after_elems, name, mut_) } else { after_elems },
                .None -> after_elems
            }
        },
        .OrPat(alts) -> if slice::len(alts) == 0 { env } else { bind_pattern(env, alts[0], mut_) },
        .AsPat { name, pat } -> bind_pattern(bind_local(env, name, mut_), pat, mut_)
    }
}

fn lookup_mut(bindings: Slice<Binding>, name: String, idx: Int) -> Bool {
    if idx < 0 {
        false
    } else if bindings[idx].name == name {
        bindings[idx].mut_
    } else {
        lookup_mut(bindings, name, idx - 1)
    }
}

fn is_lvalue(e: model::Expr) -> Bool {
    match e.kind {
        .Var { sym, ty_args } -> sym.kind == model::SymbolKind::SymLocal || sym.kind == model::SymbolKind::SymParam,
        .Select { recv, name, go_name } -> is_lvalue(recv),
        .Index { recv, index } -> is_lvalue(recv),
        .TupleField { recv, index } -> is_lvalue(recv),
        .Unary { op, x } -> op == model::UnOp::Deref && is_lvalue(x),
        _ -> false
    }
}

fn is_mut_ref(t: types::Type) -> Bool {
    match t {
        .Ref { mut_, elem } -> mut_,
        _ -> false
    }
}

fn is_mutable_place(env: Env, e: model::Expr) -> Bool {
    match e.kind {
        .Var { sym, ty_args } -> (sym.kind == model::SymbolKind::SymLocal || sym.kind == model::SymbolKind::SymParam)
            && lookup_mut(env.bindings, sym.name, slice::len(env.bindings) - 1),
        .Select { recv, name, go_name } -> is_mutable_place(env, recv),
        .Index { recv, index } -> is_mutable_place(env, recv),
        .TupleField { recv, index } -> is_mutable_place(env, recv),
        .SliceRange { recv, lo, hi, inclusive } -> is_mutable_place(env, recv),
        .Unary { op, x } -> op == model::UnOp::Deref && is_lvalue(x) && is_mut_ref(x.ty),
        _ -> false
    }
}

fn is_irrefutable(env: Env, p: model::Pattern) -> Bool {
    match p.kind {
        .WildcardPat -> true,
        .BindPat(_) -> true,
        .AsPat { name, pat } -> is_irrefutable(env, pat),
        .TuplePat(es) -> slice::len(slice::filter(es, |sub| !is_irrefutable(env, sub))) == 0,
        .RecordPat(fs) -> slice::len(slice::filter(fs, |f| !is_irrefutable(env, f.pat))) == 0,
        .ConPat { con, args } -> variant_count(env, con) == 1
            && slice::len(slice::filter(args, |sub| !is_irrefutable(env, sub))) == 0,
        _ -> false
    }
}

fn lint_pat(env: Env, p: model::Pattern) -> Slice<String> {
    match p.kind {
        .WildcardPat | .LitPat(_) | .BindPat(_) -> slice::empty(),
        .ConPat { con, args } -> {
            let own = if variant_exists(env, con) {
                slice::empty()
            } else {
                [string::concat("unknown variant in pattern: ", string::concat(con.ty, string::concat(".", con.variant)))]
            };
            slice::fold(args, own, |acc, sub| slice::concat(acc, lint_pat(env, sub)))
        },
        .RecordPat(fs) -> slice::fold(fs, slice::empty(), |acc, f| slice::concat(acc, lint_pat(env, f.pat))),
        .TuplePat(es) -> slice::fold(es, slice::empty(), |acc, sub| slice::concat(acc, lint_pat(env, sub))),
        .SlicePat { elems, rest } -> slice::fold(elems, slice::empty(), |acc, sub| slice::concat(acc, lint_pat(env, sub))),
        .OrPat(alts) -> slice::fold(alts, slice::empty(), |acc, sub| slice::concat(acc, lint_pat(env, sub))),
        .AsPat { name, pat } -> lint_pat(env, pat)
    }
}

fn lint_block(env: Env, b: model::Block) -> Slice<String> {
    let (final_env, errs) = slice::fold(b.stmts, (env, (slice::empty() : Slice<String>)), |(cur, acc), s| {
        match s {
            .Let { mut_, pat, init } -> {
                let e1 = lint_expr(cur, init);
                let e2 = lint_pat(cur, pat);
                let e3 = if is_irrefutable(cur, pat) { slice::empty() } else { ["Let: refutable pattern in binding position"] };
                let e4 = match pat.kind {
                    .BindPat(_) -> slice::empty(),
                    _ -> if mut_ { ["Let: mut on a non-binder pattern"] } else { slice::empty() }
                };
                let next_env = bind_pattern(cur, pat, mut_);
                (next_env, slice::concat(acc, slice::concat(e1, slice::concat(e2, slice::concat(e3, e4)))))
            },
            .Assign { lvalue, value } -> {
                let e0 = if !is_lvalue(lvalue) {
                    ["Assign: target is not an l-value"]
                } else if !is_mutable_place(cur, lvalue) {
                    ["Assign: target is not a mutable place"]
                } else {
                    slice::empty()
                };
                let e1 = lint_expr(cur, lvalue);
                let e2 = lint_expr(cur, value);
                (cur, slice::concat(acc, slice::concat(e0, slice::concat(e1, e2))))
            },
            .ExprStmt(x) -> (cur, slice::concat(acc, lint_expr(cur, x)))
        }
    });
    match b.result {
        .Some(res) -> slice::concat(errs, lint_expr(final_env, res)),
        .None -> errs
    }
}

fn lint_exprs(env: Env, es: Slice<model::Expr>) -> Slice<String> {
    slice::fold(es, slice::empty(), |acc, e| slice::concat(acc, lint_expr(env, e)))
}

fn lint_expr(env: Env, e: model::Expr) -> Slice<String> {
    match e.kind {
        .Var { sym, ty_args } -> if sym.kind == model::SymbolKind::SymUnknown {
            [string::concat("Var ", string::concat(sym.name, ": unresolved symbol kind"))]
        } else {
            slice::empty()
        },
        .Lit(_) -> slice::empty(),
        .Tuple(es) -> lint_exprs(env, es),
        .SliceLit { elems, tail } -> match tail {
            .Some(t) -> slice::concat(lint_exprs(env, elems), lint_expr(env, t)),
            .None -> lint_exprs(env, elems)
        },
        .SliceRange { recv, lo, hi, inclusive } -> {
            let e0 = lint_expr(env, recv);
            let e1 = match lo { .Some(l) -> lint_expr(env, l), .None -> slice::empty() };
            let e2 = match hi { .Some(h) -> lint_expr(env, h), .None -> slice::empty() };
            slice::concat(e0, slice::concat(e1, e2))
        },
        .Unary { op, x } -> {
            let own = if op == model::UnOp::Ref && is_mut_ref(e.ty) && !is_mutable_place(env, x) {
                ["&mut: operand is not a mutable place"]
            } else {
                slice::empty()
            };
            slice::concat(own, lint_expr(env, x))
        },
        .Binary { op, left, right } -> slice::concat(lint_expr(env, left), lint_expr(env, right)),
        .App { callee, args, ty_args } -> slice::concat(lint_expr(env, callee), lint_exprs(env, args)),
        .Dispatch { recv, method, args, ty_args } -> slice::concat(lint_expr(env, recv), lint_exprs(env, args)),
        .Index { recv, index } -> slice::concat(lint_expr(env, recv), lint_expr(env, index)),
        .Select { recv, name, go_name } -> lint_expr(env, recv),
        .TupleField { recv, index } -> lint_expr(env, recv),
        .Lam { params, body } -> lint_expr(bind_params(env, params), body),
        .Match { scrutinee, arms } -> {
            let s_errs = lint_expr(env, scrutinee);
            let a_errs = slice::fold(arms, slice::empty(), |acc, arm| {
                let p_errs = lint_pat(env, arm.pat);
                let arm_env = bind_pattern(env, arm.pat, false);
                let g_errs = match arm.guard {
                    .Some(g) -> lint_expr(arm_env, g),
                    .None -> slice::empty()
                };
                let b_errs = lint_expr(arm_env, arm.body);
                slice::concat(acc, slice::concat(p_errs, slice::concat(g_errs, b_errs)))
            });
            slice::concat(s_errs, a_errs)
        },
        .If { cond, then_, else_ } -> slice::concat(lint_expr(env, cond), slice::concat(lint_expr(env, then_), lint_expr(env, else_))),
        .Con { con, args } -> {
            let own = if variant_exists(env, con) {
                slice::empty()
            } else {
                [string::concat("Con ", string::concat(con.ty, string::concat(".", string::concat(con.variant, ": unknown variant"))))]
            };
            slice::concat(own, lint_exprs(env, args))
        },
        .Record(fs) -> slice::fold(fs, slice::empty(), |acc, f| slice::concat(acc, lint_expr(env, f.value))),
        .RecordUpd { base, fields } -> slice::fold(fields, lint_expr(env, base), |acc, f| slice::concat(acc, lint_expr(env, f.value))),
        .Downcast { target, x } -> lint_expr(env, x),
        .Coerce(x) -> lint_expr(env, x),
        .ForeignCall { path, sel, recv, go_name, args, variadic } -> {
            let r_errs = match recv { .Some(r) -> lint_expr(env, r), .None -> slice::empty() };
            slice::concat(r_errs, lint_exprs(env, args))
        },
        .BlockExpr(b) -> lint_block(env, b)
    }
}

fn build_env(m: model::Module) -> Env {
    let prelude = [
        ("Option", "Some"), ("Option", "None"),
        ("Result", "Ok"), ("Result", "Err")
    ];
    let with_decls = slice::fold(m.decls, prelude, |acc, d| match d.kind {
        .TypeDecl { export, name, type_params, body, derives } -> match body {
            .SumBody(vs) -> slice::fold(vs, acc, |a2, v| {
                let a3 = add_variant(a2, name, v.name);
                if d.stem != "" {
                    add_variant(a3, string::join([d.stem, ".", name], ""), v.name)
                } else {
                    a3
                }
            }),
            _ -> acc
        },
        _ -> acc
    });
    let with_foreign = slice::fold(m.foreign, with_decls, |acc, ft| {
        slice::fold(ft.variants, acc, |a2, v| add_variant(a2, ft.name, v.name))
    });
    Env { variants: with_foreign, bindings: slice::empty() }
}

pub fn lint(m: model::Module) -> Slice<String> {
    let env = build_env(m);
    slice::fold(m.decls, slice::empty(), |acc, d| {
        let errs = match d.kind {
            .FnDecl { export, name, type_params, params, result, body } -> lint_block(bind_params(env, params), body),
            .ImplDecl { ty, methods } -> slice::fold(methods, slice::empty(), |m_acc, meth| {
                let m_env = bind_local(bind_params(env, meth.params), "self", false);
                slice::concat(m_acc, lint_block(m_env, meth.body))
            }),
            .ReexportDecl { export, name, target } -> lint_expr(env, target),
            _ -> slice::empty()
        };
        slice::concat(acc, errs)
    })
}
