import "strconv"

fn form(head: String, parts: Slice<String>) -> String {
    let non_empty = slice::filter(parts, |p| p != "");
    if slice::len(non_empty) == 0 {
        string::concat("(", string::concat(head, ")"))
    } else {
        string::concat("(", string::concat(head, string::concat(" ", string::concat(string::join(non_empty, " "), ")"))))
    }
}

fn pub_str(is_pub: Bool) -> String {
    if is_pub { " pub" } else { "" }
}

fn import_str(im: ast::Import) -> String {
    match im.alias {
        .Some(alias) -> string::concat("(import ", string::concat(im.path, string::concat(" as ", string::concat(alias, ")")))),
        .None -> string::concat("(import ", string::concat(im.path, ")"))
    }
}

fn recv_str(r: ast::Receiver) -> String {
    match r {
        .RecvValue -> "self",
        .RecvRef -> "&self",
        .RecvRefMut -> "&mut-self",
        .RecvNone -> "no-self"
    }
}

fn type_name_str(tn: ast::TypeName) -> String {
    match tn.module {
        .Some(m) -> string::concat(m, string::concat("::", tn.name)),
        .None -> tn.name
    }
}

fn type_str(t: ast::TypeExpr) -> String {
    match t.kind {
        .NamedType { module, name, args } -> {
            let qname = match module {
                .Some(m) -> string::concat(m, string::concat("::", name)),
                .None -> name
            };
            if slice::len(args) == 0 {
                qname
            } else {
                let ps = slice::map(args, |a| type_str(a));
                string::concat("(", string::concat(qname, string::concat(" ", string::concat(string::join(ps, " "), ")"))))
            }
        },
        .VarType(name) -> name,
        .RefType { mut_, elem } -> if mut_ {
            string::concat("(&mut ", string::concat(type_str(elem), ")"))
        } else {
            string::concat("(& ", string::concat(type_str(elem), ")"))
        },
        .FnType { params, result } -> {
            let ps = slice::map(params, |p| type_str(p));
            string::concat("(fn-type (", string::concat(string::join(ps, " "), string::concat(") ", string::concat(type_str(result), ")"))))
        },
        .TupleType(elems) -> {
            let es = slice::map(elems, |e| type_str(e));
            string::concat("(tuple-type ", string::concat(string::join(es, " "), ")"))
        }
    }
}

fn params_str(ps: Slice<ast::Param>) -> String {
    let parts = slice::map(ps, |p| string::concat("(", string::concat(p.name, string::concat(" ", string::concat(type_str(p.ty), ")")))));
    form("params", parts)
}

fn result_str(t: ast::TypeExpr) -> String {
    string::concat("(result ", string::concat(type_str(t), ")"))
}

fn where_str(bs: Slice<ast::Bound>) -> String {
    if slice::len(bs) == 0 {
        ""
    } else {
        let parts = slice::map(bs, |b| {
            let cs = slice::map(b.constraints, |c| type_str(c));
            string::concat("(", string::concat(b.var, string::concat(" ", string::concat(string::join(cs, "+"), ")"))))
        });
        string::concat(" (where ", string::concat(string::join(parts, " "), ")"))
    }
}

fn fields_str(fs: Slice<ast::Field>) -> String {
    let parts = slice::map(fs, |f| string::concat("(", string::concat(f.name, string::concat(" ", string::concat(type_str(f.ty), ")")))));
    string::join(parts, " ")
}

fn variant_str(v: ast::Variant) -> String {
    if slice::len(v.fields) == 0 {
        if v.is_record {
            string::concat("(variant ", string::concat(v.name, " (record ))"))
        } else {
            string::concat("(variant ", string::concat(v.name, ")"))
        }
    } else if v.is_record {
        string::concat("(variant ", string::concat(v.name, string::concat(" (record ", string::concat(fields_str(v.fields), "))"))))
    } else {
        let ts = slice::map(v.fields, |f| type_str(f.ty));
        string::concat("(variant ", string::concat(v.name, string::concat(" ", string::concat(string::join(ts, " "), ")"))))
    }
}

fn type_body_str(b: ast::TypeBody) -> String {
    match b.kind {
        .SumBody(vs) -> {
            let parts = slice::map(vs, |v| variant_str(v));
            string::concat("(sum ", string::concat(string::join(parts, " "), ")"))
        },
        .RecordBody(fs) -> string::concat("(record ", string::concat(fields_str(fs), ")")),
        .AliasBody(ty) -> string::concat("(alias ", string::concat(type_str(ty), ")"))
    }
}

fn con_path_str(c: ast::ConPath) -> String {
    if c.leading {
        string::concat(".", c.name)
    } else {
        match c.ty {
            .Some(tn) -> string::concat(type_name_str(tn), string::concat("::", c.name)),
            .None -> c.name
        }
    }
}

fn field_pats_str(fps: Slice<ast::FieldPat>) -> String {
    let parts = slice::map(fps, |fp| match fp.pat {
        .None -> string::concat("(", string::concat(fp.name, ")")),
        .Some(p) -> string::concat("(", string::concat(fp.name, string::concat(" ", string::concat(pat_str(p), ")"))))
    });
    string::join(parts, " ")
}

fn pat_str(p: ast::Pattern) -> String {
    match p.kind {
        .WildcardPat -> "_",
        .LitPat { kind, lit } -> string::concat("(plit ", string::concat(lit, ")")),
        .BindPat(name) -> string::concat("(bind ", string::concat(name, ")")),
        .ConPat { con, args, fields, is_record } -> if is_record {
            string::concat("(pcon-record ", string::concat(con_path_str(con), string::concat(" ", string::concat(field_pats_str(fields), ")"))))
        } else {
            let ps = slice::map(args, |a| pat_str(a));
            if slice::len(ps) == 0 {
                string::concat("(pcon ", string::concat(con_path_str(con), ")"))
            } else {
                string::concat("(pcon ", string::concat(con_path_str(con), string::concat(" ", string::concat(string::join(ps, " "), ")"))))
            }
        },
        .RecordPat(fps) -> string::concat("(precord ", string::concat(field_pats_str(fps), ")")),
        .TuplePat(elems) -> {
            let ps = slice::map(elems, |e| pat_str(e));
            string::concat("(ptuple ", string::concat(string::join(ps, " "), ")"))
        },
        .SlicePat { elems, has_rest, rest } -> {
            let ps = slice::map(elems, |e| pat_str(e));
            let rest_part = if has_rest {
                if rest != "" {
                    [string::concat("(.. ", string::concat(rest, ")"))]
                } else {
                    [".."]
                }
            } else {
                slice::empty()
            };
            form("pslice", slice::concat(ps, rest_part))
        },
        .OrPat(alts) -> {
            let ps = slice::map(alts, |a| pat_str(a));
            string::concat("(por ", string::concat(string::join(ps, " "), ")"))
        },
        .AsPat { name, pat } -> string::concat("(as ", string::concat(name, string::concat(" ", string::concat(pat_str(pat), ")"))))
    }
}

fn field_inits_str(fs: Slice<ast::FieldInit>) -> String {
    let parts = slice::map(fs, |f| match f.value {
        .None -> string::concat("(", string::concat(f.name, ")")),
        .Some(v) -> string::concat("(", string::concat(f.name, string::concat(" ", string::concat(expr_str(v), ")"))))
    });
    string::join(parts, " ")
}

fn exprs_str(es: Slice<ast::Expr>) -> String {
    let parts = slice::map(es, |e| expr_str(e));
    string::join(parts, " ")
}

fn block_str(b: ast::Block) -> String {
    let parts = slice::map(b.stmts, |s| stmt_str(s));
    let inner = string::join(parts, " ");
    let n = slice::len(b.stmts);
    let ends_with_expr = if n > 0 {
        match b.stmts[n - 1].kind {
            .ExprStmt(_) -> true,
            _ -> false
        }
    } else {
        false
    };
    if n > 0 && !b.has_value && ends_with_expr {
        string::concat("(block ", string::concat(inner, " (unit))"))
    } else {
        string::concat("(block ", string::concat(inner, ")"))
    }
}

fn stmt_str(s: ast::Stmt) -> String {
    match s.kind {
        .LetStmt { mut_, pat, ty, init } -> {
            let m = if mut_ { " mut" } else { "" };
            let t = match ty {
                .Some(te) -> string::concat(" :", type_str(te)),
                .None -> ""
            };
            string::concat("(let", string::concat(m, string::concat(" ", string::concat(pat_str(pat), string::concat(t, string::concat(" ", string::concat(expr_str(init), ")")))))))
        },
        .UseStmt { pats, call } -> {
            let ps = slice::map(pats, |p| pat_str(p));
            string::concat("(use (", string::concat(string::join(ps, " "), string::concat(") ", string::concat(expr_str(call), ")"))))
        },
        .AssignStmt { lvalue, op, value } -> string::concat("(assign ", string::concat(operators::assign_op_str(op), string::concat(" ", string::concat(expr_str(lvalue), string::concat(" ", string::concat(expr_str(value), ")")))))),
        .BlockStmt(b) -> block_str(b),
        .ExprStmt(x) -> expr_str(x)
    }
}

fn expr_str(e: ast::Expr) -> String {
    match e.kind {
        .Ident(name) -> name,
        .Literal { kind, lit } -> match kind {
            .LitUnit -> "unit",
            .LitBool -> string::concat("(lit ", string::concat(lit, ")")),
            _ -> string::concat("(", string::concat(operators::lit_kind_str(kind), string::concat(" ", string::concat(lit, ")"))))
        },
        .Paren(x) -> string::concat("(paren ", string::concat(expr_str(x), ")")),
        .Ascription { x, ty } -> string::concat("(asc ", string::concat(expr_str(x), string::concat(" ", string::concat(type_str(ty), ")")))),
        .Downcast { ty, x } -> string::concat("(as ", string::concat(type_str(ty), string::concat(" ", string::concat(expr_str(x), ")")))),
        .TupleLit(elems) -> string::concat("(tuple ", string::concat(exprs_str(elems), ")")),
        .SliceLit { elems, tail } -> {
            let base = string::concat("(slice ", exprs_str(elems));
            match tail {
                .Some(t) -> string::concat(base, string::concat(" (.. ", string::concat(expr_str(t), "))"))),
                .None -> string::concat(base, ")")
            }
        },
        .Unary { op, mut_, x } -> {
            let op_s = if op == operators::UnOp::Ref && mut_ { "&mut" } else { operators::un_op_str(op) };
            string::concat("(unary ", string::concat(op_s, string::concat(" ", string::concat(expr_str(x), ")"))))
        },
        .Binary { op, left, right } -> string::concat("(binary ", string::concat(operators::bin_op_str(op), string::concat(" ", string::concat(expr_str(left), string::concat(" ", string::concat(expr_str(right), ")")))))),
        .Pipe { left, right } -> string::concat("(pipe ", string::concat(expr_str(left), string::concat(" ", string::concat(expr_str(right), ")")))),
        .Call { callee, args } -> form("call", [expr_str(callee), exprs_str(args)]),
        .Index { recv, index } -> string::concat("(index ", string::concat(expr_str(recv), string::concat(" ", string::concat(expr_str(index), ")")))),
        .SliceExpr { recv, low, high, inclusive } -> {
            let op = if inclusive { "..=" } else { ".." };
            let lo = match low { .Some(l) -> expr_str(l), .None -> "_" };
            let hi = match high { .Some(h) -> expr_str(h), .None -> "_" };
            form("reslice", [op, expr_str(recv), lo, hi])
        },
        .FieldAccess { recv, name, path } -> if path {
            string::concat("(path ", string::concat(expr_str(recv), string::concat(" ", string::concat(name, ")"))))
        } else {
            string::concat("(field ", string::concat(expr_str(recv), string::concat(" ", string::concat(name, ")"))))
        },
        .TupleField { recv, index } -> string::concat("(tfield ", string::concat(expr_str(recv), string::concat(" ", string::concat(strconv::itoa(index), ")")))),
        .MethodCall { recv, name, args, path } -> if path {
            form("path-call", [expr_str(recv), name, exprs_str(args)])
        } else {
            form("method", [expr_str(recv), name, exprs_str(args)])
        },
        .Closure { params, result, body } -> {
            let cps = slice::map(params, |cp| match cp.ty {
                .Some(t) -> string::concat(pat_str(cp.pat), string::concat(":", type_str(t))),
                .None -> pat_str(cp.pat)
            });
            let res = match result {
                .Some(r) -> string::concat(" (result ", string::concat(type_str(r), ")")),
                .None -> ""
            };
            string::concat("(closure (", string::concat(string::join(cps, " "), string::concat(")", string::concat(res, string::concat(" ", string::concat(expr_str(body), ")"))))))
        },
        .MatchExpr { scrutinee, arms } -> {
            let arm_strs = slice::map(arms, |a| {
                let g = match a.guard {
                    .Some(ge) -> string::concat(" (if ", string::concat(expr_str(ge), ")")),
                    .None -> ""
                };
                string::concat(" (arm ", string::concat(pat_str(a.pat), string::concat(g, string::concat(" ", string::concat(expr_str(a.body), ")")))))
            });
            string::concat("(match ", string::concat(expr_str(scrutinee), string::concat(string::join(arm_strs, ""), ")")))
        },
        .IfExpr { head, then_, else_ } -> {
            let prefix = match head {
                .IfCond(cond) -> string::concat("(if ", string::concat(expr_str(cond), string::concat(" ", block_str(then_)))),
                .IfLet { pat, expr } -> string::concat("(if-let ", string::concat(pat_str(pat), string::concat(" ", string::concat(expr_str(expr), string::concat(" ", block_str(then_))))))
            };
            let suffix = match else_ {
                .Some(el) -> string::concat(" (else ", string::concat(expr_str(el), "))")),
                .None -> ")"
            };
            string::concat(prefix, suffix)
        },
        .UnsafeExpr(b) -> string::concat("(unsafe ", string::concat(block_str(b), ")")),
        .Constructor { con, args, fields, is_record, has_parens } -> if is_record {
            string::concat("(con-record ", string::concat(con_path_str(con), string::concat(" ", string::concat(field_inits_str(fields), ")"))))
        } else if has_parens {
            form("con", [con_path_str(con), exprs_str(args)])
        } else {
            form("con", [con_path_str(con)])
        },
        .RecordLit { ty, fields } -> string::concat("(record-lit ", string::concat(type_name_str(ty), string::concat(" ", string::concat(field_inits_str(fields), ")")))),
        .RecordUpd { base, fields } -> string::concat("(record-upd ", string::concat(expr_str(base), string::concat(" ", string::concat(field_inits_str(fields), ")")))),
        .BlockExpr(b) -> block_str(b)
    }
}

fn tparams_str(ps: Slice<String>) -> String {
    if slice::len(ps) == 0 {
        ""
    } else {
        string::concat(" (tparams ", string::concat(string::join(ps, " "), ")"))
    }
}

fn decl_str(d: ast::Decl) -> String {
    match d.kind {
        .FnDecl { is_pub, name, params, result, where_, body } -> string::join([
            "(fn", pub_str(is_pub), " ", name, " ", params_str(params), " ",
            result_str(result), where_str(where_), " ", block_str(body), ")"
        ], ""),
        .TypeDecl { is_pub, name, params, where_, body, derives } -> {
            let drv = if slice::len(derives) == 0 {
                ""
            } else {
                string::concat(" (derive ", string::concat(string::join(derives, " "), ")"))
            };
            string::join([
                "(type", pub_str(is_pub), " ", name, tparams_str(params),
                where_str(where_), " ", type_body_str(body), drv, ")"
            ], "")
        },
        .UsingDecl { is_pub, name, target } -> match target {
            .ValueReexport(val) -> string::join(["(using", pub_str(is_pub), " ", name, " ", expr_str(val), ")"], ""),
            .TypeAlias { params, ty } -> string::join(["(using", pub_str(is_pub), " ", name, tparams_str(params), " ", type_str(ty), ")"], "")
        },
        .InterfaceDecl { is_pub, name, params, embeds, methods } -> {
            let emb = if slice::len(embeds) == 0 {
                ""
            } else {
                let es = slice::map(embeds, |e| type_str(e));
                string::concat(" (embeds ", string::concat(string::join(es, " "), ")"))
            };
            let sigs = slice::map(methods, |ms| string::join([
                " (sig ", ms.name, " ", recv_str(ms.recv), " ", params_str(ms.params), " ", result_str(ms.result), ")"
            ], ""));
            string::join([
                "(interface", pub_str(is_pub), " ", name, tparams_str(params), emb, string::join(sigs, ""), ")"
            ], "")
        },
        .ImplDecl { ty, params, methods } -> {
            let ms = slice::map(methods, |m| string::join([
                " (method", pub_str(m.is_pub), " ", m.name, " ", recv_str(m.recv), " ",
                params_str(m.params), " ", result_str(m.result), " ", block_str(m.body), ")"
            ], ""));
            string::join([
                "(impl ", type_name_str(ty), tparams_str(params), string::join(ms, ""), ")"
            ], "")
        }
    }
}

pub fn print_module(m: ast::Module) -> String {
    let imps = slice::map(m.imports, |im| string::concat(import_str(im), "\n"));
    let dcls = slice::map(m.decls, |d| string::concat(decl_str(d), "\n"));
    string::join(slice::concat(imps, dcls), "")
}
