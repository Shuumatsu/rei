import "rei.bootstrap/sexpr"
import "rei.bootstrap/types"
import "strconv"

fn encode_export(e: model::ExportLevel) -> sexpr::Sexpr {
    match e {
        .External -> sexpr::atom("external"),
        .Internal -> sexpr::atom("internal"),
        .FilePrivate -> sexpr::atom("file")
    }
}

fn decode_export(s: String) -> model::ExportLevel {
    if s == "external" {
        .External
    } else if s == "internal" {
        .Internal
    } else {
        .FilePrivate
    }
}

fn encode_recv(r: model::Receiver) -> sexpr::Sexpr {
    match r {
        .RecvRef -> sexpr::atom("ref"),
        .RecvRefMut -> sexpr::atom("refmut"),
        .RecvValue -> sexpr::atom("val")
    }
}

fn decode_recv(s: String) -> model::Receiver {
    if s == "ref" {
        .RecvRef
    } else if s == "refmut" {
        .RecvRefMut
    } else {
        .RecvValue
    }
}

fn encode_type_params(tps: Slice<model::TypeParam>) -> sexpr::Sexpr {
    sexpr::list(slice::map(tps, |tp| {
        let bs = slice::map(tp.bounds, |b| types::encode(b));
        sexpr::list([sexpr::atom(tp.name), sexpr::list(bs)])
    }))
}

fn decode_type_params(s: sexpr::Sexpr) -> Result<Slice<model::TypeParam>, String> {
    use items <- result::try(sexpr::as_list(s));
    sexpr::map_result(items, |it| {
        use el <- result::try(sexpr::as_list(it));
        use name <- result::try(sexpr::atom_at(el, 0));
        use b_items <- result::try(sexpr::list_at(el, 1));
        use bounds <- result::try(sexpr::map_result(b_items, |b| types::decode(b)));
        Ok(model::TypeParam { name, bounds })
    })
}

fn encode_params(ps: Slice<model::Param>) -> sexpr::Sexpr {
    sexpr::list(slice::map(ps, |p| sexpr::list([sexpr::atom(p.name), types::encode(p.ty)])))
}

fn decode_params(s: sexpr::Sexpr) -> Result<Slice<model::Param>, String> {
    use items <- result::try(sexpr::as_list(s));
    sexpr::map_result(items, |it| {
        use el <- result::try(sexpr::as_list(it));
        use name <- result::try(sexpr::atom_at(el, 0));
        use tf <- result::try(sexpr::at(el, 1));
        use ty <- result::try(types::decode(tf));
        Ok(model::Param { name, ty })
    })
}

fn encode_fields(fs: Slice<model::Field>) -> sexpr::Sexpr {
    sexpr::list(slice::map(fs, |f| sexpr::list([sexpr::str(f.name), types::encode(f.ty)])))
}

fn decode_fields(s: sexpr::Sexpr) -> Result<Slice<model::Field>, String> {
    use items <- result::try(sexpr::as_list(s));
    sexpr::map_result(items, |it| {
        use el <- result::try(sexpr::as_list(it));
        use name <- result::try(sexpr::str_at(el, 0));
        use tf <- result::try(sexpr::at(el, 1));
        use ty <- result::try(types::decode(tf));
        Ok(model::Field { name, ty })
    })
}

fn encode_variant(v: model::Variant) -> sexpr::Sexpr {
    sexpr::list([
        sexpr::atom("variant"),
        sexpr::atom(v.name),
        sexpr::bool_flag(v.is_record),
        encode_fields(v.fields)
    ])
}

fn decode_variant(s: sexpr::Sexpr) -> Result<model::Variant, String> {
    use items <- result::try(sexpr::as_list(s));
    use name <- result::try(sexpr::atom_at(items, 1));
    use is_record <- result::try(sexpr::bool_at(items, 2));
    use ff <- result::try(sexpr::at(items, 3));
    use fields <- result::try(decode_fields(ff));
    Ok(model::Variant { name, is_record, fields })
}

fn encode_foreign_type(ft: model::ForeignType) -> sexpr::Sexpr {
    let drvs = sexpr::list(slice::map(ft.derives, |d| sexpr::atom(d)));
    let vars = sexpr::list(slice::map(ft.variants, |v| encode_variant(v)));
    sexpr::list([sexpr::atom("foreign-type"), sexpr::str(ft.name), sexpr::bool_flag(ft.is_sum), sexpr::bool_flag(ft.is_interface), drvs, vars])
}

fn decode_foreign_type(items: Slice<sexpr::Sexpr>) -> Result<model::ForeignType, String> {
    use name <- result::try(sexpr::str_at(items, 1));
    use is_sum <- result::try(sexpr::bool_at(items, 2));
    use is_interface <- result::try(sexpr::bool_at(items, 3));
    use drv_items <- result::try(sexpr::list_at(items, 4));
    use derives <- result::try(sexpr::map_result(drv_items, |d| sexpr::as_atom(d)));
    use var_items <- result::try(sexpr::list_at(items, 5));
    use variants <- result::try(sexpr::map_result(var_items, |v| decode_variant(v)));
    Ok(model::ForeignType { name, is_sum, is_interface, derives, variants })
}

fn encode_symbol(sym: model::Symbol) -> sexpr::Sexpr {
    let k = match sym.kind {
        .SymLocal -> "local",
        .SymParam -> "param",
        .SymTopFn -> "topfn",
        .SymCtor -> "ctor",
        .SymBuiltin -> "builtin",
        .SymCrossPkg -> "crosspkg",
        .SymForeign -> "foreign",
        .SymUnknown -> "unknown"
    };
    sexpr::list([sexpr::atom("sym"), sexpr::atom(k), sexpr::str(sym.module), sexpr::str(sym.stem), sexpr::str(sym.name)])
}

fn decode_symbol(s: sexpr::Sexpr) -> Result<model::Symbol, String> {
    use items <- result::try(sexpr::as_list(s));
    use ks <- result::try(sexpr::atom_at(items, 1));
    use module <- result::try(sexpr::str_at(items, 2));
    use stem <- result::try(sexpr::str_at(items, 3));
    use name <- result::try(sexpr::str_at(items, 4));
    let kind = if ks == "local" {
        model::SymbolKind::SymLocal
    } else if ks == "param" {
        model::SymbolKind::SymParam
    } else if ks == "topfn" {
        model::SymbolKind::SymTopFn
    } else if ks == "ctor" {
        model::SymbolKind::SymCtor
    } else if ks == "builtin" {
        model::SymbolKind::SymBuiltin
    } else if ks == "crosspkg" {
        model::SymbolKind::SymCrossPkg
    } else if ks == "foreign" {
        model::SymbolKind::SymForeign
    } else {
        model::SymbolKind::SymUnknown
    };
    Ok(model::Symbol { module, stem, name, kind })
}

fn encode_con_ref(cr: model::ConRef) -> sexpr::Sexpr {
    sexpr::list([sexpr::atom("conref"), sexpr::str(cr.module), sexpr::str(cr.ty), sexpr::str(cr.variant)])
}

fn decode_con_ref(s: sexpr::Sexpr) -> Result<model::ConRef, String> {
    use items <- result::try(sexpr::as_list(s));
    use module <- result::try(sexpr::str_at(items, 1));
    use ty <- result::try(sexpr::str_at(items, 2));
    use variant <- result::try(sexpr::str_at(items, 3));
    Ok(model::ConRef { module, ty, variant })
}

fn encode_type_args(ta: model::TypeArgs) -> sexpr::Sexpr {
    match ta {
        .Elided -> sexpr::atom("elided"),
        .Explicit(args) -> sexpr::list(slice::map(args, |a| types::encode(a)))
    }
}

fn decode_type_args(s: sexpr::Sexpr) -> Result<model::TypeArgs, String> {
    match s {
        .Atom(t) -> if t == "elided" {
            Ok(model::TypeArgs::Elided)
        } else {
            Err(string::concat("invalid type_args atom: ", t))
        },
        .List(items) -> {
            use args <- result::try(sexpr::map_result(items, |it| types::decode(it)));
            Ok(model::TypeArgs::Explicit(args))
        }
    }
}

fn encode_value(v: model::Value) -> sexpr::Sexpr {
    match v {
        .VInt(n) -> sexpr::list([sexpr::atom("int"), sexpr::atom(strconv::formatUint(n, 10))]),
        .VFloat(f) -> sexpr::list([sexpr::atom("float"), sexpr::atom(strconv::formatFloat(f, 'g', -1, 64))]),
        .VString(s) -> sexpr::list([sexpr::atom("str"), sexpr::str(s)]),
        .VByte(b) -> sexpr::list([sexpr::atom("byte"), sexpr::int(string::byte_to_int(b))]),
        .VBool(b) -> sexpr::list([sexpr::atom("bool"), sexpr::bool_flag(b)]),
        .VUnit -> sexpr::list([sexpr::atom("unit")])
    }
}

fn decode_value(s: sexpr::Sexpr) -> Result<model::Value, String> {
    use items <- result::try(sexpr::as_list(s));
    use k <- result::try(sexpr::head(items));
    if k == "int" {
        use raw <- result::try(sexpr::atom_at(items, 1));
        let (n, err) = strconv::parseUint(raw, 10, 64);
        match err {
            .Some(_) -> Err(string::concat("invalid uint64: ", raw)),
            .None -> Ok(model::Value::VInt(n))
        }
    } else if k == "float" {
        use raw <- result::try(sexpr::atom_at(items, 1));
        let (f, err) = strconv::parseFloat(raw, 64);
        match err {
            .Some(_) -> Err(string::concat("invalid float64: ", raw)),
            .None -> Ok(model::Value::VFloat(f))
        }
    } else if k == "str" {
        use st <- result::try(sexpr::str_at(items, 1));
        Ok(model::Value::VString(st))
    } else if k == "byte" {
        use n <- result::try(sexpr::int_at(items, 1));
        Ok(model::Value::VByte(string::int_to_byte(n)))
    } else if k == "bool" {
        use b <- result::try(sexpr::bool_at(items, 1));
        Ok(model::Value::VBool(b))
    } else if k == "unit" {
        Ok(model::Value::VUnit)
    } else {
        Err(string::concat("unknown core value kind: ", k))
    }
}

fn bin_op_str(op: model::BinOp) -> String {
    match op {
        .Add -> "+", .Sub -> "-", .Mul -> "*", .Quo -> "/", .Rem -> "%",
        .Eq -> "==", .Ne -> "!=", .Lt -> "<", .Le -> "<=", .Gt -> ">", .Ge -> ">=",
        .And -> "&&", .Or -> "||",
        .BitAnd -> "&", .BitOr -> "|", .BitXor -> "^", .Shl -> "<<", .Shr -> ">>"
    }
}

fn decode_bin_op(s: String) -> Result<model::BinOp, String> {
    if s == "+" { Ok(model::BinOp::Add) }
    else if s == "-" { Ok(model::BinOp::Sub) }
    else if s == "*" { Ok(model::BinOp::Mul) }
    else if s == "/" { Ok(model::BinOp::Quo) }
    else if s == "%" { Ok(model::BinOp::Rem) }
    else if s == "==" { Ok(model::BinOp::Eq) }
    else if s == "!=" { Ok(model::BinOp::Ne) }
    else if s == "<" { Ok(model::BinOp::Lt) }
    else if s == "<=" { Ok(model::BinOp::Le) }
    else if s == ">" { Ok(model::BinOp::Gt) }
    else if s == ">=" { Ok(model::BinOp::Ge) }
    else if s == "&&" { Ok(model::BinOp::And) }
    else if s == "||" { Ok(model::BinOp::Or) }
    else if s == "&" { Ok(model::BinOp::BitAnd) }
    else if s == "|" { Ok(model::BinOp::BitOr) }
    else if s == "^" { Ok(model::BinOp::BitXor) }
    else if s == "<<" { Ok(model::BinOp::Shl) }
    else if s == ">>" { Ok(model::BinOp::Shr) }
    else { Err(string::concat("unknown core binop: ", s)) }
}

fn un_op_str(op: model::UnOp) -> String {
    match op {
        .Neg -> "-", .Not -> "!", .Deref -> "*", .Ref -> "&"
    }
}

fn decode_un_op(s: String) -> Result<model::UnOp, String> {
    if s == "-" { Ok(model::UnOp::Neg) }
    else if s == "!" { Ok(model::UnOp::Not) }
    else if s == "*" { Ok(model::UnOp::Deref) }
    else if s == "&" { Ok(model::UnOp::Ref) }
    else { Err(string::concat("unknown core unop: ", s)) }
}

fn encode_opt_expr(e: Option<model::Expr>) -> sexpr::Sexpr {
    match e {
        .Some(x) -> encode_expr(x),
        .None -> sexpr::atom("#f")
    }
}

fn decode_opt_expr(s: sexpr::Sexpr) -> Result<Option<model::Expr>, String> {
    match s {
        .Atom(t) -> if t == "#f" { Ok(None) } else { Err(string::concat("expected #f or expr, got ", t)) },
        .List(_) -> {
            use e <- result::try(decode_expr(s));
            Ok(Some(e))
        }
    }
}

fn encode_pat(p: model::Pattern) -> sexpr::Sexpr {
    let ty = types::encode(p.ty);
    match p.kind {
        .WildcardPat -> sexpr::list([sexpr::atom("pwild"), ty]),
        .LitPat(v) -> sexpr::list([sexpr::atom("plit"), ty, encode_value(v)]),
        .BindPat(name) -> sexpr::list([sexpr::atom("pbind"), ty, sexpr::str(name)]),
        .ConPat { con, args } -> sexpr::list([
            sexpr::atom("pcon"),
            ty,
            encode_con_ref(con),
            sexpr::list(slice::map(args, |a| encode_pat(a)))
        ]),
        .RecordPat(fs) -> {
            let enc = slice::map(fs, |f| sexpr::list([sexpr::str(f.name), encode_pat(f.pat)]));
            sexpr::list([sexpr::atom("precord"), ty, sexpr::list(enc)])
        },
        .TuplePat(es) -> sexpr::list([
            sexpr::atom("ptuple"),
            ty,
            sexpr::list(slice::map(es, |e| encode_pat(e)))
        ]),
        .SlicePat { elems, rest } -> {
            let (hr, rname) = match rest {
                .Some(r) -> (true, r),
                .None -> (false, "")
            };
            sexpr::list([
                sexpr::atom("pslice"),
                ty,
                sexpr::list(slice::map(elems, |e| encode_pat(e))),
                sexpr::bool_flag(hr),
                sexpr::str(rname)
            ])
        },
        .OrPat(alts) -> sexpr::list([
            sexpr::atom("por"),
            ty,
            sexpr::list(slice::map(alts, |a| encode_pat(a)))
        ]),
        .AsPat { name, pat } -> sexpr::list([
            sexpr::atom("pas"),
            ty,
            sexpr::str(name),
            encode_pat(pat)
        ])
    }
}

fn decode_pat(s: sexpr::Sexpr) -> Result<model::Pattern, String> {
    use items <- result::try(sexpr::as_list(s));
    use tag <- result::try(sexpr::head(items));
    use tf <- result::try(sexpr::at(items, 1));
    use ty <- result::try(types::decode(tf));
    if tag == "pwild" {
        Ok(model::Pattern { ty, kind: model::PatternKind::WildcardPat })
    } else if tag == "plit" {
        use vf <- result::try(sexpr::at(items, 2));
        use v <- result::try(decode_value(vf));
        Ok(model::Pattern { ty, kind: model::PatternKind::LitPat(v) })
    } else if tag == "pbind" {
        use name <- result::try(sexpr::str_at(items, 2));
        Ok(model::Pattern { ty, kind: model::PatternKind::BindPat(name) })
    } else if tag == "pcon" {
        use cf <- result::try(sexpr::at(items, 2));
        use con <- result::try(decode_con_ref(cf));
        use af <- result::try(sexpr::list_at(items, 3));
        use args <- result::try(sexpr::map_result(af, |it| decode_pat(it)));
        Ok(model::Pattern { ty, kind: model::PatternKind::ConPat { con, args } })
    } else if tag == "precord" {
        use fl <- result::try(sexpr::list_at(items, 2));
        use fs <- result::try(sexpr::map_result(fl, |it| {
            use el <- result::try(sexpr::as_list(it));
            use name <- result::try(sexpr::str_at(el, 0));
            use pf <- result::try(sexpr::at(el, 1));
            use pat <- result::try(decode_pat(pf));
            Ok(model::FieldPat { name, pat })
        }));
        Ok(model::Pattern { ty, kind: model::PatternKind::RecordPat(fs) })
    } else if tag == "ptuple" {
        use el <- result::try(sexpr::list_at(items, 2));
        use elems <- result::try(sexpr::map_result(el, |it| decode_pat(it)));
        Ok(model::Pattern { ty, kind: model::PatternKind::TuplePat(elems) })
    } else if tag == "pslice" {
        use el <- result::try(sexpr::list_at(items, 2));
        use elems <- result::try(sexpr::map_result(el, |it| decode_pat(it)));
        use hr <- result::try(sexpr::bool_at(items, 3));
        use rname <- result::try(sexpr::str_at(items, 4));
        let rest = if hr { Some(rname) } else { None };
        Ok(model::Pattern { ty, kind: model::PatternKind::SlicePat { elems, rest } })
    } else if tag == "por" {
        use al <- result::try(sexpr::list_at(items, 2));
        use alts <- result::try(sexpr::map_result(al, |it| decode_pat(it)));
        Ok(model::Pattern { ty, kind: model::PatternKind::OrPat(alts) })
    } else if tag == "pas" {
        use name <- result::try(sexpr::str_at(items, 2));
        use pf <- result::try(sexpr::at(items, 3));
        use pat <- result::try(decode_pat(pf));
        Ok(model::Pattern { ty, kind: model::PatternKind::AsPat { name, pat } })
    } else {
        Err(string::concat("unknown core pattern: ", tag))
    }
}

fn encode_field_inits(fs: Slice<model::FieldInit>) -> sexpr::Sexpr {
    sexpr::list(slice::map(fs, |f| {
        let u = match f.unopt {
            .UnoptPtr -> "ptr",
            .UnoptPtrSlice -> "ptrslice",
            .UnoptVal -> "val",
            .UnoptNone -> "none"
        };
        sexpr::list([sexpr::str(f.name), sexpr::str(f.go_name), sexpr::atom(u), encode_expr(f.value)])
    }))
}

fn decode_field_inits(s: sexpr::Sexpr) -> Result<Slice<model::FieldInit>, String> {
    use items <- result::try(sexpr::as_list(s));
    sexpr::map_result(items, |it| {
        use el <- result::try(sexpr::as_list(it));
        use name <- result::try(sexpr::str_at(el, 0));
        use go_name <- result::try(sexpr::str_at(el, 1));
        use us <- result::try(sexpr::atom_at(el, 2));
        use vf <- result::try(sexpr::at(el, 3));
        use value <- result::try(decode_expr(vf));
        let unopt = if us == "ptr" {
            model::FieldUnopt::UnoptPtr
        } else if us == "ptrslice" {
            model::FieldUnopt::UnoptPtrSlice
        } else if us == "val" {
            model::FieldUnopt::UnoptVal
        } else {
            model::FieldUnopt::UnoptNone
        };
        Ok(model::FieldInit { name, go_name, unopt, value })
    })
}

fn encode_stmt(s: model::Stmt) -> sexpr::Sexpr {
    match s {
        .Let { mut_, pat, init } -> sexpr::list([sexpr::atom("let"), sexpr::bool_flag(mut_), encode_pat(pat), encode_expr(init)]),
        .Assign { lvalue, value } -> sexpr::list([sexpr::atom("assign"), encode_expr(lvalue), encode_expr(value)]),
        .ExprStmt(x) -> sexpr::list([sexpr::atom("expr-stmt"), encode_expr(x)])
    }
}

fn decode_stmt(s: sexpr::Sexpr) -> Result<model::Stmt, String> {
    use items <- result::try(sexpr::as_list(s));
    use tag <- result::try(sexpr::head(items));
    if tag == "let" {
        use mut_ <- result::try(sexpr::bool_at(items, 1));
        use pf <- result::try(sexpr::at(items, 2));
        use pat <- result::try(decode_pat(pf));
        use inf <- result::try(sexpr::at(items, 3));
        use init <- result::try(decode_expr(inf));
        Ok(model::Stmt::Let { mut_, pat, init })
    } else if tag == "assign" {
        use lf <- result::try(sexpr::at(items, 1));
        use lvalue <- result::try(decode_expr(lf));
        use vf <- result::try(sexpr::at(items, 2));
        use value <- result::try(decode_expr(vf));
        Ok(model::Stmt::Assign { lvalue, value })
    } else if tag == "expr-stmt" {
        use xf <- result::try(sexpr::at(items, 1));
        use x <- result::try(decode_expr(xf));
        Ok(model::Stmt::ExprStmt(x))
    } else {
        Err(string::concat("unknown core stmt: ", tag))
    }
}

fn encode_block(b: model::Block) -> sexpr::Sexpr {
    let stmts = sexpr::list(slice::map(b.stmts, |s| encode_stmt(s)));
    sexpr::list([sexpr::atom("block"), types::encode(b.ty), stmts, encode_opt_expr(b.result)])
}

fn decode_block(s: sexpr::Sexpr) -> Result<model::Block, String> {
    use items <- result::try(sexpr::as_list(s));
    use tf <- result::try(sexpr::at(items, 1));
    use ty <- result::try(types::decode(tf));
    use sl <- result::try(sexpr::list_at(items, 2));
    use stmts <- result::try(sexpr::map_result(sl, |it| decode_stmt(it)));
    use rf <- result::try(sexpr::at(items, 3));
    use result <- result::try(decode_opt_expr(rf));
    Ok(model::Block { ty, stmts, result })
}

fn encode_exprs(es: Slice<model::Expr>) -> sexpr::Sexpr {
    sexpr::list(slice::map(es, |e| encode_expr(e)))
}

fn decode_exprs(s: sexpr::Sexpr) -> Result<Slice<model::Expr>, String> {
    use items <- result::try(sexpr::as_list(s));
    sexpr::map_result(items, |it| decode_expr(it))
}

fn encode_expr(e: model::Expr) -> sexpr::Sexpr {
    let ty = types::encode(e.ty);
    match e.kind {
        .Var { sym, ty_args } -> sexpr::list([sexpr::atom("var-expr"), ty, encode_symbol(sym), encode_type_args(ty_args)]),
        .Lit(v) -> sexpr::list([sexpr::atom("lit"), ty, encode_value(v)]),
        .Tuple(es) -> sexpr::list([sexpr::atom("tuple"), ty, encode_exprs(es)]),
        .SliceLit { elems, tail } -> sexpr::list([sexpr::atom("slice-lit"), ty, encode_exprs(elems), encode_opt_expr(tail)]),
        .SliceRange { recv, lo, hi, inclusive } -> sexpr::list([
            sexpr::atom("slice-range"), ty, encode_expr(recv), encode_opt_expr(lo), encode_opt_expr(hi), sexpr::bool_flag(inclusive)
        ]),
        .Unary { op, x } -> sexpr::list([sexpr::atom("unary"), ty, sexpr::atom(un_op_str(op)), encode_expr(x)]),
        .Binary { op, left, right } -> sexpr::list([sexpr::atom("binary"), ty, sexpr::atom(bin_op_str(op)), encode_expr(left), encode_expr(right)]),
        .App { callee, args, ty_args } -> sexpr::list([sexpr::atom("app"), ty, encode_expr(callee), encode_exprs(args), encode_type_args(ty_args)]),
        .Dispatch { recv, method, args, ty_args } -> sexpr::list([
            sexpr::atom("dispatch"), ty, encode_expr(recv), sexpr::str(method), encode_exprs(args), encode_type_args(ty_args)
        ]),
        .Index { recv, index } -> sexpr::list([sexpr::atom("index"), ty, encode_expr(recv), encode_expr(index)]),
        .Select { recv, name, go_name } -> sexpr::list([sexpr::atom("select"), ty, encode_expr(recv), sexpr::str(name), sexpr::str(go_name)]),
        .TupleField { recv, index } -> sexpr::list([sexpr::atom("tfield"), ty, encode_expr(recv), sexpr::int(index)]),
        .Lam { params, body } -> sexpr::list([sexpr::atom("lam"), ty, encode_params(params), encode_expr(body)]),
        .Match { scrutinee, arms } -> {
            let enc_arms = sexpr::list(slice::map(arms, |a| sexpr::list([
                sexpr::atom("arm"), encode_pat(a.pat), encode_opt_expr(a.guard), encode_expr(a.body)
            ])));
            sexpr::list([sexpr::atom("match"), ty, encode_expr(scrutinee), enc_arms])
        },
        .If { cond, then_, else_ } -> sexpr::list([sexpr::atom("if"), ty, encode_expr(cond), encode_expr(then_), encode_expr(else_)]),
        .Con { con, args } -> sexpr::list([sexpr::atom("con-expr"), ty, encode_con_ref(con), encode_exprs(args)]),
        .Record(fs) -> sexpr::list([sexpr::atom("record-expr"), ty, encode_field_inits(fs)]),
        .RecordUpd { base, fields } -> sexpr::list([sexpr::atom("record-upd"), ty, encode_expr(base), encode_field_inits(fields)]),
        .Downcast { target, x } -> sexpr::list([sexpr::atom("downcast"), ty, types::encode(target), encode_expr(x)]),
        .Coerce(x) -> sexpr::list([sexpr::atom("coerce"), ty, encode_expr(x)]),
        .ForeignCall { path, sel, recv, go_name, args, variadic } -> sexpr::list([
            sexpr::atom("foreign-call"), ty, sexpr::str(path), sexpr::str(sel),
            encode_opt_expr(recv), sexpr::str(go_name), encode_exprs(args), sexpr::bool_flag(variadic)
        ]),
        .BlockExpr(b) -> encode_block(b)
    }
}

fn decode_expr(s: sexpr::Sexpr) -> Result<model::Expr, String> {
    use items <- result::try(sexpr::as_list(s));
    use tag <- result::try(sexpr::head(items));
    if tag == "block" {
        use b <- result::try(decode_block(s));
        Ok(model::Expr { ty: b.ty, kind: model::ExprKind::BlockExpr(b) })
    } else {
        use tf <- result::try(sexpr::at(items, 1));
        use ty <- result::try(types::decode(tf));
        if tag == "var-expr" {
            use sf <- result::try(sexpr::at(items, 2));
            use sym <- result::try(decode_symbol(sf));
            use taf <- result::try(sexpr::at(items, 3));
            use ty_args <- result::try(decode_type_args(taf));
            Ok(model::Expr { ty, kind: model::ExprKind::Var { sym, ty_args } })
        } else if tag == "lit" {
            use vf <- result::try(sexpr::at(items, 2));
            use v <- result::try(decode_value(vf));
            Ok(model::Expr { ty, kind: model::ExprKind::Lit(v) })
        } else if tag == "tuple" {
            use ef <- result::try(sexpr::at(items, 2));
            use es <- result::try(decode_exprs(ef));
            Ok(model::Expr { ty, kind: model::ExprKind::Tuple(es) })
        } else if tag == "slice-lit" {
            use ef <- result::try(sexpr::at(items, 2));
            use elems <- result::try(decode_exprs(ef));
            use tlf <- result::try(sexpr::at(items, 3));
            use tail <- result::try(decode_opt_expr(tlf));
            Ok(model::Expr { ty, kind: model::ExprKind::SliceLit { elems, tail } })
        } else if tag == "slice-range" {
            use rf <- result::try(sexpr::at(items, 2));
            use recv <- result::try(decode_expr(rf));
            use lof <- result::try(sexpr::at(items, 3));
            use lo <- result::try(decode_opt_expr(lof));
            use hif <- result::try(sexpr::at(items, 4));
            use hi <- result::try(decode_opt_expr(hif));
            use inclusive <- result::try(sexpr::bool_at(items, 5));
            Ok(model::Expr { ty, kind: model::ExprKind::SliceRange { recv, lo, hi, inclusive } })
        } else if tag == "unary" {
            use ops <- result::try(sexpr::atom_at(items, 2));
            use op <- result::try(decode_un_op(ops));
            use xf <- result::try(sexpr::at(items, 3));
            use x <- result::try(decode_expr(xf));
            Ok(model::Expr { ty, kind: model::ExprKind::Unary { op, x } })
        } else if tag == "binary" {
            use ops <- result::try(sexpr::atom_at(items, 2));
            use op <- result::try(decode_bin_op(ops));
            use lf <- result::try(sexpr::at(items, 3));
            use left <- result::try(decode_expr(lf));
            use rf <- result::try(sexpr::at(items, 4));
            use right <- result::try(decode_expr(rf));
            Ok(model::Expr { ty, kind: model::ExprKind::Binary { op, left, right } })
        } else if tag == "app" {
            use cf <- result::try(sexpr::at(items, 2));
            use callee <- result::try(decode_expr(cf));
            use af <- result::try(sexpr::at(items, 3));
            use args <- result::try(decode_exprs(af));
            use taf <- result::try(sexpr::at(items, 4));
            use ty_args <- result::try(decode_type_args(taf));
            Ok(model::Expr { ty, kind: model::ExprKind::App { callee, args, ty_args } })
        } else if tag == "dispatch" {
            use rf <- result::try(sexpr::at(items, 2));
            use recv <- result::try(decode_expr(rf));
            use method <- result::try(sexpr::str_at(items, 3));
            use af <- result::try(sexpr::at(items, 4));
            use args <- result::try(decode_exprs(af));
            use taf <- result::try(sexpr::at(items, 5));
            use ty_args <- result::try(decode_type_args(taf));
            Ok(model::Expr { ty, kind: model::ExprKind::Dispatch { recv, method, args, ty_args } })
        } else if tag == "index" {
            use rf <- result::try(sexpr::at(items, 2));
            use recv <- result::try(decode_expr(rf));
            use ixf <- result::try(sexpr::at(items, 3));
            use index <- result::try(decode_expr(ixf));
            Ok(model::Expr { ty, kind: model::ExprKind::Index { recv, index } })
        } else if tag == "select" {
            use rf <- result::try(sexpr::at(items, 2));
            use recv <- result::try(decode_expr(rf));
            use name <- result::try(sexpr::str_at(items, 3));
            use go_name <- result::try(sexpr::str_at(items, 4));
            Ok(model::Expr { ty, kind: model::ExprKind::Select { recv, name, go_name } })
        } else if tag == "tfield" {
            use rf <- result::try(sexpr::at(items, 2));
            use recv <- result::try(decode_expr(rf));
            use index <- result::try(sexpr::int_at(items, 3));
            Ok(model::Expr { ty, kind: model::ExprKind::TupleField { recv, index } })
        } else if tag == "lam" {
            use pf <- result::try(sexpr::at(items, 2));
            use params <- result::try(decode_params(pf));
            use bf <- result::try(sexpr::at(items, 3));
            use body <- result::try(decode_expr(bf));
            Ok(model::Expr { ty, kind: model::ExprKind::Lam { params, body } })
        } else if tag == "match" {
            use sf <- result::try(sexpr::at(items, 2));
            use scrutinee <- result::try(decode_expr(sf));
            use al <- result::try(sexpr::list_at(items, 3));
            use arms <- result::try(sexpr::map_result(al, |it| {
                use aml <- result::try(sexpr::as_list(it));
                use pf <- result::try(sexpr::at(aml, 1));
                use pat <- result::try(decode_pat(pf));
                use gf <- result::try(sexpr::at(aml, 2));
                use guard <- result::try(decode_opt_expr(gf));
                use bf <- result::try(sexpr::at(aml, 3));
                use body <- result::try(decode_expr(bf));
                Ok(model::MatchArm { pat, guard, body })
            }));
            Ok(model::Expr { ty, kind: model::ExprKind::Match { scrutinee, arms } })
        } else if tag == "if" {
            use cf <- result::try(sexpr::at(items, 2));
            use cond <- result::try(decode_expr(cf));
            use tf2 <- result::try(sexpr::at(items, 3));
            use then_ <- result::try(decode_expr(tf2));
            use ef <- result::try(sexpr::at(items, 4));
            use else_ <- result::try(decode_expr(ef));
            Ok(model::Expr { ty, kind: model::ExprKind::If { cond, then_, else_ } })
        } else if tag == "con-expr" {
            use cf <- result::try(sexpr::at(items, 2));
            use con <- result::try(decode_con_ref(cf));
            use af <- result::try(sexpr::at(items, 3));
            use args <- result::try(decode_exprs(af));
            Ok(model::Expr { ty, kind: model::ExprKind::Con { con, args } })
        } else if tag == "record-expr" {
            use ff <- result::try(sexpr::at(items, 2));
            use fs <- result::try(decode_field_inits(ff));
            Ok(model::Expr { ty, kind: model::ExprKind::Record(fs) })
        } else if tag == "record-upd" {
            use bf <- result::try(sexpr::at(items, 2));
            use base <- result::try(decode_expr(bf));
            use ff <- result::try(sexpr::at(items, 3));
            use fields <- result::try(decode_field_inits(ff));
            Ok(model::Expr { ty, kind: model::ExprKind::RecordUpd { base, fields } })
        } else if tag == "downcast" {
            use tgf <- result::try(sexpr::at(items, 2));
            use target <- result::try(types::decode(tgf));
            use xf <- result::try(sexpr::at(items, 3));
            use x <- result::try(decode_expr(xf));
            Ok(model::Expr { ty, kind: model::ExprKind::Downcast { target, x } })
        } else if tag == "coerce" {
            use xf <- result::try(sexpr::at(items, 2));
            use x <- result::try(decode_expr(xf));
            Ok(model::Expr { ty, kind: model::ExprKind::Coerce(x) })
        } else if tag == "foreign-call" {
            use path <- result::try(sexpr::str_at(items, 2));
            use sel <- result::try(sexpr::str_at(items, 3));
            use rf <- result::try(sexpr::at(items, 4));
            use recv <- result::try(decode_opt_expr(rf));
            use go_name <- result::try(sexpr::str_at(items, 5));
            use af <- result::try(sexpr::at(items, 6));
            use args <- result::try(decode_exprs(af));
            use variadic <- result::try(sexpr::bool_at(items, 7));
            Ok(model::Expr { ty, kind: model::ExprKind::ForeignCall { path, sel, recv, go_name, args, variadic } })
        } else {
            Err(string::concat("unknown core expr: ", tag))
        }
    }
}

fn encode_type_body(tb: model::TypeBody) -> sexpr::Sexpr {
    match tb {
        .SumBody(vs) -> sexpr::list([sexpr::atom("sum"), sexpr::list(slice::map(vs, |v| encode_variant(v)))]),
        .RecordBody(fs) -> sexpr::list([sexpr::atom("record"), encode_fields(fs)]),
        .NewtypeBody(t) -> sexpr::list([sexpr::atom("newtype"), types::encode(t)])
    }
}

fn decode_type_body(s: sexpr::Sexpr) -> Result<model::TypeBody, String> {
    use items <- result::try(sexpr::as_list(s));
    use tag <- result::try(sexpr::head(items));
    if tag == "sum" {
        use vl <- result::try(sexpr::list_at(items, 1));
        use vs <- result::try(sexpr::map_result(vl, |v| decode_variant(v)));
        Ok(model::TypeBody::SumBody(vs))
    } else if tag == "record" {
        use ff <- result::try(sexpr::at(items, 1));
        use fs <- result::try(decode_fields(ff));
        Ok(model::TypeBody::RecordBody(fs))
    } else if tag == "newtype" {
        use tf <- result::try(sexpr::at(items, 1));
        use ty <- result::try(types::decode(tf));
        Ok(model::TypeBody::NewtypeBody(ty))
    } else {
        Err(string::concat("unknown core type body: ", tag))
    }
}

fn encode_decl(d: model::Decl) -> sexpr::Sexpr {
    let st = sexpr::str(d.stem);
    match d.kind {
        .FnDecl { export, name, type_params, params, result, body } -> sexpr::list([
            sexpr::atom("fn"), st, encode_export(export), sexpr::atom(name),
            encode_type_params(type_params), encode_params(params), types::encode(result), encode_block(body)
        ]),
        .TypeDecl { export, name, type_params, body, derives } -> sexpr::list([
            sexpr::atom("type"), st, encode_export(export), sexpr::atom(name),
            encode_type_params(type_params), encode_type_body(body),
            sexpr::list(slice::map(derives, |dv| sexpr::atom(dv)))
        ]),
        .InterfaceDecl { export, name, type_params, embeds, methods } -> {
            let embs = sexpr::list(slice::map(embeds, |em| types::encode(em)));
            let sigs = sexpr::list(slice::map(methods, |ms| sexpr::list([
                sexpr::atom("sig"), sexpr::atom(ms.name), encode_recv(ms.recv), encode_params(ms.params), types::encode(ms.result)
            ])));
            sexpr::list([sexpr::atom("interface"), st, encode_export(export), sexpr::atom(name), encode_type_params(type_params), embs, sigs])
        },
        .ImplDecl { ty, methods } -> {
            let ms = sexpr::list(slice::map(methods, |m| sexpr::list([
                sexpr::atom("method"), encode_export(m.export), sexpr::atom(m.name), encode_recv(m.recv),
                types::encode(m.recv_type), encode_type_params(m.type_params), encode_params(m.params),
                types::encode(m.result), encode_block(m.body)
            ])));
            sexpr::list([sexpr::atom("impl"), st, sexpr::atom(ty), ms])
        },
        .AliasDecl { export, name, type_params, target } -> sexpr::list([
            sexpr::atom("alias"), st, encode_export(export), sexpr::atom(name), encode_type_params(type_params), types::encode(target)
        ]),
        .ReexportDecl { export, name, target } -> sexpr::list([
            sexpr::atom("reexport"), st, encode_export(export), sexpr::atom(name), encode_expr(target)
        ])
    }
}

fn decode_decl(items: Slice<sexpr::Sexpr>) -> Result<model::Decl, String> {
    use tag <- result::try(sexpr::head(items));
    use stem <- result::try(sexpr::str_at(items, 1));
    if tag == "fn" {
        use exp <- result::try(sexpr::atom_at(items, 2));
        use name <- result::try(sexpr::atom_at(items, 3));
        use tpsf <- result::try(sexpr::at(items, 4));
        use type_params <- result::try(decode_type_params(tpsf));
        use psf <- result::try(sexpr::at(items, 5));
        use params <- result::try(decode_params(psf));
        use rf <- result::try(sexpr::at(items, 6));
        use result <- result::try(types::decode(rf));
        use bf <- result::try(sexpr::at(items, 7));
        use body <- result::try(decode_block(bf));
        Ok(model::Decl { stem, kind: model::DeclKind::FnDecl { export: decode_export(exp), name, type_params, params, result, body } })
    } else if tag == "type" {
        use exp <- result::try(sexpr::atom_at(items, 2));
        use name <- result::try(sexpr::atom_at(items, 3));
        use tpsf <- result::try(sexpr::at(items, 4));
        use type_params <- result::try(decode_type_params(tpsf));
        use tbf <- result::try(sexpr::at(items, 5));
        use body <- result::try(decode_type_body(tbf));
        use drvl <- result::try(sexpr::list_at(items, 6));
        use derives <- result::try(sexpr::map_result(drvl, |d| sexpr::as_atom(d)));
        Ok(model::Decl { stem, kind: model::DeclKind::TypeDecl { export: decode_export(exp), name, type_params, body, derives } })
    } else if tag == "interface" {
        use exp <- result::try(sexpr::atom_at(items, 2));
        use name <- result::try(sexpr::atom_at(items, 3));
        use tpsf <- result::try(sexpr::at(items, 4));
        use type_params <- result::try(decode_type_params(tpsf));
        use embl <- result::try(sexpr::list_at(items, 5));
        use embeds <- result::try(sexpr::map_result(embl, |em| types::decode(em)));
        use sigl <- result::try(sexpr::list_at(items, 6));
        use methods <- result::try(sexpr::map_result(sigl, |it| {
            use ml <- result::try(sexpr::as_list(it));
            use mname <- result::try(sexpr::atom_at(ml, 1));
            use rstr <- result::try(sexpr::atom_at(ml, 2));
            use pf <- result::try(sexpr::at(ml, 3));
            use ps <- result::try(decode_params(pf));
            use rf <- result::try(sexpr::at(ml, 4));
            use res <- result::try(types::decode(rf));
            Ok(model::MethodSig { name: mname, recv: decode_recv(rstr), params: ps, result: res })
        }));
        Ok(model::Decl { stem, kind: model::DeclKind::InterfaceDecl { export: decode_export(exp), name, type_params, embeds, methods } })
    } else if tag == "impl" {
        use ty <- result::try(sexpr::atom_at(items, 2));
        use ml_list <- result::try(sexpr::list_at(items, 3));
        use methods <- result::try(sexpr::map_result(ml_list, |it| {
            use ml <- result::try(sexpr::as_list(it));
            use exp <- result::try(sexpr::atom_at(ml, 1));
            use mname <- result::try(sexpr::atom_at(ml, 2));
            use rstr <- result::try(sexpr::atom_at(ml, 3));
            use rtf <- result::try(sexpr::at(ml, 4));
            use recv_type <- result::try(types::decode(rtf));
            use tpsf <- result::try(sexpr::at(ml, 5));
            use type_params <- result::try(decode_type_params(tpsf));
            use psf <- result::try(sexpr::at(ml, 6));
            use params <- result::try(decode_params(psf));
            use rf <- result::try(sexpr::at(ml, 7));
            use result <- result::try(types::decode(rf));
            use bf <- result::try(sexpr::at(ml, 8));
            use body <- result::try(decode_block(bf));
            Ok(model::Method { export: decode_export(exp), name: mname, recv: decode_recv(rstr), recv_type, type_params, params, result, body })
        }));
        Ok(model::Decl { stem, kind: model::DeclKind::ImplDecl { ty, methods } })
    } else if tag == "alias" {
        use exp <- result::try(sexpr::atom_at(items, 2));
        use name <- result::try(sexpr::atom_at(items, 3));
        use tpsf <- result::try(sexpr::at(items, 4));
        use type_params <- result::try(decode_type_params(tpsf));
        use tf <- result::try(sexpr::at(items, 5));
        use target <- result::try(types::decode(tf));
        Ok(model::Decl { stem, kind: model::DeclKind::AliasDecl { export: decode_export(exp), name, type_params, target } })
    } else if tag == "reexport" {
        use exp <- result::try(sexpr::atom_at(items, 2));
        use name <- result::try(sexpr::atom_at(items, 3));
        use tf <- result::try(sexpr::at(items, 4));
        use target <- result::try(decode_expr(tf));
        Ok(model::Decl { stem, kind: model::DeclKind::ReexportDecl { export: decode_export(exp), name, target } })
    } else {
        Err(string::concat("unknown core decl: ", tag))
    }
}

pub fn emit(m: model::Module) -> String {
    let header = [sexpr::list([sexpr::atom("core-module"), sexpr::str(m.path)])];
    let imps = slice::map(m.imports, |im| sexpr::list([sexpr::atom("import"), sexpr::str(im.path), sexpr::str(im.alias)]));
    let fts = slice::map(m.foreign, |ft| encode_foreign_type(ft));
    let dcls = slice::map(m.decls, |d| encode_decl(d));
    let all = slice::fold([imps, fts, dcls], header, |acc, group| slice::concat(acc, group));
    sexpr::render_lines(all)
}

pub fn load(text: String) -> Result<model::Module, String> {
    use forms <- result::try(result::map_err(sexpr::parse_forms(text), |e| e.message));
    let empty = model::Module {
        path: "",
        imports: slice::empty(),
        foreign: slice::empty(),
        decls: slice::empty()
    };
    slice::fold(forms, Ok(empty), |acc_res, form| {
        use m <- result::try(acc_res);
        use items <- result::try(sexpr::as_list(form));
        use tag <- result::try(sexpr::head(items));
        if tag == "core-module" {
            use p <- result::try(sexpr::str_at(items, 1));
            Ok({ ..m, path: p })
        } else if tag == "import" {
            use path <- result::try(sexpr::str_at(items, 1));
            use alias <- result::try(sexpr::str_at(items, 2));
            Ok({ ..m, imports: slice::append(m.imports, model::Import { path, alias }) })
        } else if tag == "foreign-type" {
            use ft <- result::try(decode_foreign_type(items));
            Ok({ ..m, foreign: slice::append(m.foreign, ft) })
        } else {
            use d <- result::try(decode_decl(items));
            Ok({ ..m, decls: slice::append(m.decls, d) })
        }
    })
}
