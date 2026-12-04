import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/syntax/strlit"
import "rei.bootstrap/compiler/typing/solver" as stypes
import "rei.bootstrap/compiler/typing/typecheck"
import "rei.bootstrap/core"
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "rei.bootstrap/types"
import "strconv"
import "strings"

type Lifter = {
    chk: typecheck::Checker,
    stem: String,
    external: Slice<(String, String)>,
    extra: Slice<core::Decl>,
    foreign_imports: Slice<core::Import>,
    errors: Slice<String>
}

fn fail(l: &mut Lifter, msg: String) -> Unit {
    if slice::len(l.errors) == 0 {
        l.errors = [string::concat("lift: ", msg)];
    };
}

fn unit_expr() -> core::Expr {
    core::Expr { ty: types::t_unit(), kind: core::ExprKind::Lit(core::Value::VUnit) }
}

fn string_lit(s: String) -> core::Expr {
    core::Expr { ty: types::t_string(), kind: core::ExprKind::Lit(core::Value::VString(s)) }
}

fn is_dynamic(t: types::Type) -> Bool {
    match t {
        .Con { name, args: _ } -> name == "Dynamic",
        _ -> false
    }
}

fn zonk(l: &mut Lifter, t: stypes::Type) -> types::Type {
    match stypes::solved(&l.chk.solver, t) {
        .Some(st) -> st,
        .None -> {
            fail(l, string::concat("unsolved type ", stypes::show(&l.chk.solver, t)));
            types::t_unit()
        }
    }
}

fn zonk_all(l: &mut Lifter, ts: Slice<stypes::Type>) -> Slice<types::Type> {
    slice::map(ts, |t| zonk(l, t))
}

fn ty_args(l: &mut Lifter, opt_ts: Option<Slice<stypes::Type>>) -> core::TypeArgs {
    match opt_ts {
        .None -> core::TypeArgs::Explicit(slice::empty()),
        .Some(ts) -> if slice::len(ts) == 0 {
            core::TypeArgs::Explicit(slice::empty())
        } else {
            match stypes::solved_all(&l.chk.solver, ts) {
                .Some(args) -> core::TypeArgs::Explicit(args),
                .None -> core::TypeArgs::Elided
            }
        }
    }
}

fn type_of(l: &mut Lifter, sp: surface::Span) -> types::Type {
    match typecheck::lookup_span_pair(l.chk.info.expr_types, sp) {
        .Some(t) -> zonk(l, t),
        .None -> {
            fail(l, "no recorded type for expression");
            types::t_unit()
        }
    }
}

fn export_of(l: &Lifter, name: String, is_pub: Bool) -> core::ExportLevel {
    let in_ext = slice::len(slice::filter(l.external, |p| p.0 == l.stem && p.1 == name)) > 0;
    if in_ext {
        core::ExportLevel::External
    } else if is_pub {
        core::ExportLevel::Internal
    } else {
        core::ExportLevel::FilePrivate
    }
}

fn method_export(is_pub: Bool) -> core::ExportLevel {
    if is_pub { core::ExportLevel::External } else { core::ExportLevel::Internal }
}

fn assoc_fn_name(owner: String, fn_name: String) -> String {
    string::join([owner, "_", fn_name], "")
}

fn lift_recv(r: surface::Receiver) -> core::Receiver {
    match r {
        .RecvRef -> core::Receiver::RecvRef,
        .RecvRefMut -> core::Receiver::RecvRefMut,
        _ -> core::Receiver::RecvValue
    }
}

fn lift_bin_op(op: surface::BinOp) -> Option<core::BinOp> {
    match op {
        .Add -> Some(core::BinOp::Add),
        .Sub -> Some(core::BinOp::Sub),
        .Mul -> Some(core::BinOp::Mul),
        .Quo -> Some(core::BinOp::Quo),
        .Rem -> Some(core::BinOp::Rem),
        .Eq -> Some(core::BinOp::Eq),
        .Ne -> Some(core::BinOp::Ne),
        .Lt -> Some(core::BinOp::Lt),
        .Le -> Some(core::BinOp::Le),
        .Gt -> Some(core::BinOp::Gt),
        .Ge -> Some(core::BinOp::Ge),
        .And -> Some(core::BinOp::And),
        .Or -> Some(core::BinOp::Or),
        .BitAnd -> Some(core::BinOp::BitAnd),
        .BitOr -> Some(core::BinOp::BitOr),
        .BitXor -> Some(core::BinOp::BitXor),
        .Shl -> Some(core::BinOp::Shl),
        .Shr -> Some(core::BinOp::Shr),
        _ -> None
    }
}

fn lift_un_op(op: surface::UnOp) -> core::UnOp {
    match op {
        .Neg -> core::UnOp::Neg,
        .Not -> core::UnOp::Not,
        .Deref -> core::UnOp::Deref,
        .Ref -> core::UnOp::Ref
    }
}

fn decode_lit(l: &mut Lifter, k: surface::LitKind, lit: String) -> core::Value {
    match k {
        .LitInt -> {
            let (v, err) = strconv::parseUint(lit, 0, 64);
            match err {
                .Some(_) -> {
                    fail(l, string::join(["integer literal ", lit, " is out of range"], ""));
                    core::Value::VInt(0)
                },
                .None -> core::Value::VInt(v)
            }
        },
        .LitFloat -> {
            let (v, err) = strconv::parseFloat(lit, 64);
            match err {
                .Some(_) -> {
                    fail(l, string::join(["floating-point literal ", lit, " is out of range"], ""));
                    core::Value::VFloat(0.0)
                },
                .None -> core::Value::VFloat(v)
            }
        },
        .LitString -> core::Value::VString(strlit::decode(lit)),
        .LitByte -> match strlit::decode_byte(lit) {
            .Some(b) -> core::Value::VByte(b),
            .None -> {
                fail(l, string::join(["byte literal ", lit, " does not denote a single byte"], ""));
                core::Value::VByte('0')
            }
        },
        .LitBool -> core::Value::VBool(lit == "true"),
        .LitUnit -> core::Value::VUnit
    }
}

fn symbol_of(l: &Lifter, sp: surface::Span, name: String) -> core::Symbol {
    let kind = match typecheck::lookup_span_pair(l.chk.info.idents, sp) {
        .Some(ik) -> match ik {
            .IdentLocal -> core::SymbolKind::SymLocal,
            .IdentParam -> core::SymbolKind::SymParam,
            .IdentFunc -> core::SymbolKind::SymTopFn,
            .IdentBuiltin -> core::SymbolKind::SymBuiltin,
            .IdentUnknown -> core::SymbolKind::SymUnknown
        },
        .None -> core::SymbolKind::SymUnknown
    };
    let stem = if kind == core::SymbolKind::SymTopFn { l.stem } else { "" };
    core::Symbol { module: "", stem, name, kind }
}

fn deref_loop(x: core::Expr) -> core::Expr {
    match x.ty {
        .Ref { mut_: _, elem } -> deref_loop(core::Expr {
            ty: elem,
            kind: core::ExprKind::Unary { op: core::UnOp::Deref, x }
        }),
        _ -> x
    }
}

fn base_expr(l: &mut Lifter, e: surface::Expr) -> core::Expr {
    deref_loop(lift_expr(l, e))
}

fn record_field_type(l: &mut Lifter, rec_ty: types::Type, field: String) -> types::Type {
    match rec_ty {
        .Con { name, args: _ } -> match typecheck::lookup_pair(l.chk.records, name) {
            .Some(def) -> match typecheck::find_field(&def, field) {
                .Some(f) -> zonk(l, f.ty),
                .None -> types::t_unit()
            },
            .None -> match typecheck::lookup_pair(l.chk.foreign_types, name) {
                .Some(ft) -> if ft.is_struct {
                    match ffi::lookup_field(&ft, field) {
                        .Some(ff) -> zonk(l, ff.ty),
                        .None -> types::t_unit()
                    }
                } else {
                    types::t_unit()
                },
                .None -> types::t_unit()
            }
        },
        _ -> types::t_unit()
    }
}

fn variant_def(l: &Lifter, cr: typecheck::ConRef) -> Option<typecheck::VariantDef> {
    match typecheck::lookup_pair(l.chk.adts, cr.adt) {
        .Some(adt) -> typecheck::find_variant(&adt, cr.variant),
        .None -> None
    }
}

fn lift_pattern(l: &mut Lifter, p: surface::Pattern, t: types::Type) -> core::Pattern {
    match p.kind {
        .BindPat(name) -> core::Pattern { ty: t, kind: core::PatternKind::BindPat(name) },
        .WildcardPat -> core::Pattern { ty: t, kind: core::PatternKind::WildcardPat },
        .LitPat { kind, lit } -> core::Pattern { ty: t, kind: core::PatternKind::LitPat(decode_lit(l, kind, lit)) },
        .OrPat(alts) -> core::Pattern {
            ty: t,
            kind: core::PatternKind::OrPat(slice::map(alts, |a| lift_pattern(l, a, t)))
        },
        .AsPat { name, pat } -> core::Pattern {
            ty: t,
            kind: core::PatternKind::AsPat { name, pat: lift_pattern(l, pat, t) }
        },
        .TuplePat(elems) -> {
            let ets = match t {
                .Tuple(ts) -> ts,
                _ -> slice::empty()
            };
            let (_, subs) = slice::fold(elems, (0, (slice::empty() : Slice<core::Pattern>)), |(i, acc), sub| {
                let et = if i < slice::len(ets) { ets[i] } else { types::t_unit() };
                (i + 1, slice::append(acc, lift_pattern(l, sub, et)))
            });
            core::Pattern { ty: t, kind: core::PatternKind::TuplePat(subs) }
        },
        .SlicePat { elems, has_rest, rest } -> {
            let elem_t = match t {
                .Con { name, args } -> if name == "Slice" && slice::len(args) == 1 { args[0] } else { types::t_unit() },
                _ -> types::t_unit()
            };
            let subs = slice::map(elems, |sub| lift_pattern(l, sub, elem_t));
            let r_opt = if has_rest { Some(rest) } else { None };
            core::Pattern { ty: t, kind: core::PatternKind::SlicePat { elems: subs, rest: r_opt } }
        },
        .RecordPat(fields) -> {
            let fps = slice::map(fields, |fp| {
                let ft = record_field_type(l, t, fp.name);
                let sub = match fp.pat {
                    .None -> core::Pattern { ty: ft, kind: core::PatternKind::BindPat(fp.name) },
                    .Some(sp) -> lift_pattern(l, sp, ft)
                };
                core::FieldPat { name: fp.name, pat: sub }
            });
            core::Pattern { ty: t, kind: core::PatternKind::RecordPat(fps) }
        },
        .ConPat { con, args, fields, is_record } -> match typecheck::lookup_span_pair(l.chk.info.cons, p.span) {
            .None -> {
                fail(l, string::concat("unresolved constructor pattern ", con.name));
                core::Pattern { ty: t, kind: core::PatternKind::WildcardPat }
            },
            .Some(ref) -> {
                let ccr = core::ConRef { module: "", ty: ref.adt, variant: ref.variant };
                if is_record {
                    match variant_def(l, ref) {
                        .None -> {
                            fail(l, string::join(["no variant def for ", ref.adt, ".", ref.variant], ""));
                            core::Pattern { ty: t, kind: core::PatternKind::ConPat { con: ccr, args: slice::empty() } }
                        },
                        .Some(vd) -> {
                            let (_, cargs) = slice::fold(vd.field_names, (0, (slice::empty() : Slice<core::Pattern>)), |(i, acc), fname| {
                                let ft = if i < slice::len(vd.fields) { zonk(l, vd.fields[i]) } else { types::t_unit() };
                                let matched = slice::filter(fields, |fp| fp.name == fname);
                                let cp = if slice::len(matched) == 0 {
                                    core::Pattern { ty: ft, kind: core::PatternKind::WildcardPat }
                                } else {
                                    match matched[0].pat {
                                        .None -> core::Pattern { ty: ft, kind: core::PatternKind::BindPat(fname) },
                                        .Some(sp) -> lift_pattern(l, sp, ft)
                                    }
                                };
                                (i + 1, slice::append(acc, cp))
                            });
                            core::Pattern { ty: t, kind: core::PatternKind::ConPat { con: ccr, args: cargs } }
                        }
                    }
                } else {
                    let fts = match variant_def(l, ref) {
                        .Some(vd) -> zonk_all(l, vd.fields),
                        .None -> slice::empty()
                    };
                    let (_, cargs) = slice::fold(args, (0, (slice::empty() : Slice<core::Pattern>)), |(i, acc), sub| {
                        let ft = if i < slice::len(fts) { fts[i] } else { types::t_unit() };
                        (i + 1, slice::append(acc, lift_pattern(l, sub, ft)))
                    });
                    core::Pattern { ty: t, kind: core::PatternKind::ConPat { con: ccr, args: cargs } }
                }
            }
        }
    }
}

fn is_bare_local_owner(l: &Lifter, recv: surface::Expr) -> Option<String> {
    match recv.kind {
        .Constructor { con, args, fields, is_record, has_parens: _ } -> {
            let no_ty = match con.ty { .None -> true, .Some(_) -> false };
            if no_ty && !con.leading && slice::len(args) == 0 && slice::len(fields) == 0 && !is_record {
                let is_adt = match typecheck::lookup_pair(l.chk.adts, con.name) { .Some(_) -> true, .None -> false };
                let is_rec = match typecheck::lookup_pair(l.chk.records, con.name) { .Some(_) -> true, .None -> false };
                if is_adt || is_rec { Some(con.name) } else { None }
            } else {
                None
            }
        },
        _ -> None
    }
}

fn method_value(l: &mut Lifter, sp: surface::Span, recv: surface::Expr, name: String) -> Option<core::Expr> {
    match is_bare_local_owner(l, recv) {
        .None -> None,
        .Some(owner) -> match typecheck::lookup_method(&l.chk, owner, name) {
            .None -> None,
            .Some(mi) -> {
                let et = type_of(l, sp);
                match et {
                    .Fn { params: fparams, result: fres } -> if mi.recv == surface::Receiver::RecvNone {
                        Some(core::Expr {
                            ty: et,
                            kind: core::ExprKind::Var {
                                sym: core::Symbol { module: "", stem: "", name: assoc_fn_name(owner, name), kind: core::SymbolKind::SymTopFn },
                                ty_args: core::TypeArgs::Explicit(slice::empty())
                            }
                        })
                    } else {
                        let (_, pairs) = slice::fold(fparams, (0, (slice::empty() : Slice<(core::Param, core::Expr)>)), |(i, acc), pt| {
                            let pname = string::concat("__a", strconv::itoa(i));
                            let pe = core::Expr {
                                ty: pt,
                                kind: core::ExprKind::Var {
                                    sym: core::Symbol { module: "", stem: "", name: pname, kind: core::SymbolKind::SymParam },
                                    ty_args: core::TypeArgs::Explicit(slice::empty())
                                }
                            };
                            (i + 1, slice::append(acc, (core::Param { name: pname, ty: pt }, pe)))
                        });
                        let lam_params = slice::map(pairs, |p| p.0);
                        let arg_exprs = if slice::len(pairs) > 1 { slice::map(pairs[1..], |p| p.1) } else { slice::empty() };
                        let recv_var = pairs[0].1;
                        let body = core::Expr {
                            ty: fres,
                            kind: core::ExprKind::Dispatch {
                                recv: recv_var,
                                method: name,
                                args: arg_exprs,
                                ty_args: core::TypeArgs::Explicit(slice::empty())
                            }
                        };
                        Some(core::Expr { ty: et, kind: core::ExprKind::Lam { params: lam_params, body } })
                    },
                    _ -> None
                }
            }
        }
    }
}

fn path_member(l: &mut Lifter, sp: surface::Span, recv: surface::Expr, name: String) -> core::Expr {
    let id_hit = match recv.kind {
        .Ident(id_name) -> {
            let ffi_hit = match typecheck::lookup_pair(l.chk.imports, id_name) {
                .Some(pkg) -> match ffi::lookup_value(&pkg, name) {
                    .Some(vs) -> Some(core::Expr {
                        ty: type_of(l, sp),
                        kind: core::ExprKind::Var {
                            sym: core::Symbol { module: pkg.path, stem: pkg.name, name: vs.go_name, kind: core::SymbolKind::SymForeign },
                            ty_args: core::TypeArgs::Explicit(slice::empty())
                        }
                    }),
                    .None -> None
                },
                .None -> None
            };
            match ffi_hit {
                .Some(e) -> Some(e),
                .None -> match typecheck::lookup_pair(l.chk.rei_modules, id_name) {
                    .Some(mod_) -> {
                        let sym = if mod_.same_package {
                            core::Symbol { module: "", stem: id_name, name, kind: core::SymbolKind::SymTopFn }
                        } else {
                            core::Symbol { module: mod_.go_import_path, stem: mod_.go_pkg_name, name, kind: core::SymbolKind::SymCrossPkg }
                        };
                        let targs = ty_args(l, typecheck::lookup_span_pair(l.chk.info.call_type_args, sp));
                        Some(core::Expr { ty: type_of(l, sp), kind: core::ExprKind::Var { sym, ty_args: targs } })
                    },
                    .None -> if typecheck::is_prelude_module(id_name) {
                        let targs = ty_args(l, typecheck::lookup_span_pair(l.chk.info.call_type_args, sp));
                        Some(core::Expr {
                            ty: type_of(l, sp),
                            kind: core::ExprKind::Var {
                                sym: core::Symbol { module: "", stem: "", name: string::join([id_name, ".", name], ""), kind: core::SymbolKind::SymBuiltin },
                                ty_args: targs
                            }
                        })
                    } else {
                        None
                    }
                }
            }
        },
        _ -> None
    };
    match id_hit {
        .Some(e) -> e,
        .None -> match method_value(l, sp, recv, name) {
            .Some(mv) -> mv,
            .None -> {
                fail(l, string::join(["path member access \"", name, "\" is not yet supported"], ""));
                unit_expr()
            }
        }
    }
}

fn arg_types(l: &mut Lifter, args: Slice<surface::Expr>) -> Slice<types::Type> {
    slice::map(args, |a| type_of(l, a.span))
}

fn format_args(l: &mut Lifter, args: Slice<surface::Expr>) -> Slice<core::Expr> {
    if slice::len(args) == 0 {
        slice::empty()
    } else {
        match args[0].kind {
            .Literal { kind, lit } -> if kind == surface::LitKind::LitString {
                let segs = strlit::format_segments(lit);
                let values = lift_exprs(l, args[1..]);
                if slice::len(values) != slice::len(segs) - 1 {
                    fail(l, "debug.printf placeholder/argument count mismatch");
                    lift_exprs(l, args)
                } else {
                    let (_, interleaved) = slice::fold(segs, (0, (slice::empty() : Slice<core::Expr>)), |(i, acc), seg| {
                        let acc1 = if i > 0 { slice::append(acc, values[i - 1]) } else { acc };
                        (i + 1, slice::append(acc1, string_lit(seg)))
                    });
                    interleaved
                }
            } else {
                fail(l, "debug.printf format is not a string literal");
                lift_exprs(l, args)
            },
            _ -> {
                fail(l, "debug.printf format is not a string literal");
                lift_exprs(l, args)
            }
        }
    }
}

fn debug_call(l: &mut Lifter, sp: surface::Span, name: String, args: Slice<surface::Expr>) -> core::Expr {
    let cargs = if name == "printf" { format_args(l, args) } else { lift_exprs(l, args) };
    let params = slice::map(cargs, |a| a.ty);
    if name == "abort" {
        let ret_t = type_of(l, sp);
        let callee = core::Expr {
            ty: types::Type::Fn { params, result: ret_t },
            kind: core::ExprKind::Var {
                sym: core::Symbol { module: "", stem: "", name: "debug.abort", kind: core::SymbolKind::SymBuiltin },
                ty_args: core::TypeArgs::Explicit(slice::empty())
            }
        };
        core::Expr {
            ty: ret_t,
            kind: core::ExprKind::App { callee, args: cargs, ty_args: core::TypeArgs::Explicit(slice::empty()) }
        }
    } else {
        let callee = core::Expr {
            ty: types::Type::Fn { params, result: types::t_unit() },
            kind: core::ExprKind::Var {
                sym: core::Symbol { module: "", stem: "", name: string::concat("debug.", name), kind: core::SymbolKind::SymBuiltin },
                ty_args: core::TypeArgs::Explicit(slice::empty())
            }
        };
        core::Expr {
            ty: types::t_unit(),
            kind: core::ExprKind::App { callee, args: cargs, ty_args: core::TypeArgs::Explicit(slice::empty()) }
        }
    }
}

fn dispatch_or_foreign_method(
    l: &mut Lifter,
    sp: surface::Span,
    recv_e: surface::Expr,
    name: String,
    args: Slice<surface::Expr>
) -> core::Expr {
    let recv = lift_expr(l, recv_e);
    let base_ty = match recv.ty {
        .Ref { mut_: _, elem } -> elem,
        other -> other
    };
    let foreign_hit = match base_ty {
        .Con { name: cname, args: _ } -> match typecheck::lookup_pair(l.chk.foreign_types, cname) {
            .Some(ft) -> match ffi::lookup_method(&ft, name) {
                .Some(sig) -> if sig.opaque == "" { Some((ft.import_path, sig)) } else { None },
                .None -> None
            },
            .None -> None
        },
        _ -> None
    };
    match foreign_hit {
        .Some((imp_path, sig)) -> core::Expr {
            ty: type_of(l, sp),
            kind: core::ExprKind::ForeignCall {
                path: imp_path,
                sel: "",
                recv: Some(recv),
                go_name: sig.go_name,
                args: lift_exprs(l, args),
                variadic: sig.variadic
            }
        },
        .None -> core::Expr {
            ty: type_of(l, sp),
            kind: core::ExprKind::Dispatch {
                recv,
                method: name,
                args: lift_exprs(l, args),
                ty_args: ty_args(l, typecheck::lookup_span_pair(l.chk.info.call_type_args, sp))
            }
        }
    }
}

fn lift_method_call(
    l: &mut Lifter,
    sp: surface::Span,
    recv: surface::Expr,
    name: String,
    args: Slice<surface::Expr>,
    path: Bool
) -> core::Expr {
    let id_hit = match recv.kind {
        .Ident(id_name) -> {
            let is_local = match typecheck::lookup_span_pair(l.chk.info.idents, recv.span) {
                .Some(ik) -> ik == typecheck::IdentKind::IdentLocal || ik == typecheck::IdentKind::IdentParam,
                .None -> false
            };
            if !path && is_local {
                None
            } else if id_name == "debug" {
                Some(debug_call(l, sp, name, args))
            } else if typecheck::is_prelude_module(id_name) {
                let res_t = type_of(l, sp);
                let callee = core::Expr {
                    ty: types::Type::Fn { params: arg_types(l, args), result: res_t },
                    kind: core::ExprKind::Var {
                        sym: core::Symbol { module: "", stem: "", name: string::join([id_name, ".", name], ""), kind: core::SymbolKind::SymBuiltin },
                        ty_args: core::TypeArgs::Explicit(slice::empty())
                    }
                };
                Some(core::Expr {
                    ty: res_t,
                    kind: core::ExprKind::App {
                        callee,
                        args: lift_exprs(l, args),
                        ty_args: ty_args(l, typecheck::lookup_span_pair(l.chk.info.call_type_args, sp))
                    }
                })
            } else {
                match typecheck::lookup_pair(l.chk.rei_modules, id_name) {
                    .Some(mod_) -> {
                        let res_t = type_of(l, sp);
                        let fn_ty = types::Type::Fn { params: arg_types(l, args), result: res_t };
                        let sym = if mod_.same_package {
                            core::Symbol { module: "", stem: id_name, name, kind: core::SymbolKind::SymTopFn }
                        } else {
                            core::Symbol { module: mod_.go_import_path, stem: mod_.go_pkg_name, name, kind: core::SymbolKind::SymCrossPkg }
                        };
                        let callee = core::Expr {
                            ty: fn_ty,
                            kind: core::ExprKind::Var { sym, ty_args: core::TypeArgs::Explicit(slice::empty()) }
                        };
                        Some(core::Expr {
                            ty: res_t,
                            kind: core::ExprKind::App {
                                callee,
                                args: lift_exprs(l, args),
                                ty_args: ty_args(l, typecheck::lookup_span_pair(l.chk.info.call_type_args, sp))
                            }
                        })
                    },
                    .None -> match typecheck::lookup_pair(l.chk.imports, id_name) {
                        .Some(pkg) -> match ffi::lookup_func(&pkg, name) {
                            .None -> {
                                fail(l, string::join(["no signature for foreign function ", id_name, ".", name], ""));
                                Some(unit_expr())
                            },
                            .Some(sig) -> Some(core::Expr {
                                ty: type_of(l, sp),
                                kind: core::ExprKind::ForeignCall {
                                    path: pkg.path,
                                    sel: pkg.name,
                                    recv: None,
                                    go_name: sig.go_name,
                                    args: lift_exprs(l, args),
                                    variadic: sig.variadic
                                }
                            })
                        },
                        .None -> None
                    }
                }
            }
        },
        _ -> None
    };
    match id_hit {
        .Some(e) -> e,
        .None -> match is_bare_local_owner(l, recv) {
            .Some(owner) -> match typecheck::lookup_method(&l.chk, owner, name) {
                .Some(mi) -> if mi.recv == surface::Receiver::RecvNone {
                    let res_t = type_of(l, sp);
                    let callee = core::Expr {
                        ty: types::Type::Fn { params: zonk_all(l, mi.params), result: zonk(l, mi.result) },
                        kind: core::ExprKind::Var {
                            sym: core::Symbol { module: "", stem: "", name: assoc_fn_name(owner, name), kind: core::SymbolKind::SymTopFn },
                            ty_args: core::TypeArgs::Explicit(slice::empty())
                        }
                    };
                    core::Expr {
                        ty: res_t,
                        kind: core::ExprKind::App {
                            callee,
                            args: lift_exprs(l, args),
                            ty_args: ty_args(l, typecheck::lookup_span_pair(l.chk.info.call_type_args, sp))
                        }
                    }
                } else if slice::len(args) >= 1 {
                    core::Expr {
                        ty: type_of(l, sp),
                        kind: core::ExprKind::Dispatch {
                            recv: lift_expr(l, args[0]),
                            method: name,
                            args: lift_exprs(l, args[1..]),
                            ty_args: ty_args(l, typecheck::lookup_span_pair(l.chk.info.call_type_args, sp))
                        }
                    }
                } else {
                    fail(l, string::join(["static/associated call ", owner, "::", name, " not resolved"], ""));
                    unit_expr()
                },
                .None -> {
                    fail(l, string::join(["static/associated call ", owner, "::", name, " not resolved"], ""));
                    unit_expr()
                }
            },
            .None -> dispatch_or_foreign_method(l, sp, recv, name, args)
        }
    }
}

fn lift_constructor(
    l: &mut Lifter,
    sp: surface::Span,
    con: surface::ConPath,
    args: Slice<surface::Expr>,
    fields: Slice<surface::FieldInit>,
    is_record: Bool
) -> core::Expr {
    match typecheck::lookup_span_pair(l.chk.info.cons, sp) {
        .None -> {
            fail(l, string::concat("unresolved constructor ", con.name));
            unit_expr()
        },
        .Some(ref) -> {
            let cr = core::ConRef { module: "", ty: ref.adt, variant: ref.variant };
            let et = type_of(l, sp);
            match et {
                .Fn { params: fparams, result: fres } -> {
                    let (_, pairs) = slice::fold(fparams, (0, (slice::empty() : Slice<(core::Param, core::Expr)>)), |(i, acc), pt| {
                        let pname = string::concat("__a", strconv::itoa(i));
                        let pe = core::Expr {
                            ty: pt,
                            kind: core::ExprKind::Var {
                                sym: core::Symbol { module: "", stem: "", name: pname, kind: core::SymbolKind::SymParam },
                                ty_args: core::TypeArgs::Explicit(slice::empty())
                            }
                        };
                        (i + 1, slice::append(acc, (core::Param { name: pname, ty: pt }, pe)))
                    });
                    let lam_ps = slice::map(pairs, |p| p.0);
                    let con_args = slice::map(pairs, |p| p.1);
                    core::Expr {
                        ty: et,
                        kind: core::ExprKind::Lam {
                            params: lam_ps,
                            body: core::Expr { ty: fres, kind: core::ExprKind::Con { con: cr, args: con_args } }
                        }
                    }
                },
                _ -> if is_record {
                    match variant_def(l, ref) {
                        .None -> {
                            fail(l, string::join(["no variant def for ", ref.adt, ".", ref.variant], ""));
                            unit_expr()
                        },
                        .Some(vd) -> {
                            let (_, cargs) = slice::fold(vd.field_names, (0, (slice::empty() : Slice<core::Expr>)), |(i, acc), fname| {
                                let ft = if i < slice::len(vd.fields) { zonk(l, vd.fields[i]) } else { types::t_unit() };
                                let matched = slice::filter(fields, |fi| fi.name == fname);
                                let ce = if slice::len(matched) == 0 {
                                    fail(l, string::join(["missing field \"", fname, "\" in ", con.name], ""));
                                    unit_expr()
                                } else {
                                    match matched[0].value {
                                        .None -> core::Expr {
                                            ty: ft,
                                            kind: core::ExprKind::Var {
                                                sym: core::Symbol { module: "", stem: "", name: fname, kind: core::SymbolKind::SymLocal },
                                                ty_args: core::TypeArgs::Explicit(slice::empty())
                                            }
                                        },
                                        .Some(ve) -> lift_expr(l, ve)
                                    }
                                };
                                (i + 1, slice::append(acc, ce))
                            });
                            core::Expr { ty: et, kind: core::ExprKind::Con { con: cr, args: cargs } }
                        }
                    }
                } else {
                    core::Expr { ty: et, kind: core::ExprKind::Con { con: cr, args: lift_exprs(l, args) } }
                }
            }
        }
    }
}

fn lift_record_lit(l: &mut Lifter, sp: surface::Span, fields: Slice<surface::FieldInit>) -> core::Expr {
    let rec_ty = type_of(l, sp);
    let fstruct_opt = match rec_ty {
        .Con { name, args: _ } -> match typecheck::lookup_pair(l.chk.foreign_types, name) {
            .Some(ft) -> if ft.is_struct {
                if ft.import_path != "" {
                    l.foreign_imports = slice::append(l.foreign_imports, core::Import {
                        path: ft.import_path,
                        alias: ft.pkg_name
                    });
                };
                Some(ft)
            } else {
                None
            },
            .None -> None
        },
        _ -> None
    };
    let cfields = slice::map(fields, |fi| {
        let (go_name, unopt) = match fstruct_opt {
            .None -> ("", core::FieldUnopt::UnoptNone),
            .Some(fs) -> match ffi::lookup_field(&fs, fi.name) {
                .None -> ("", core::FieldUnopt::UnoptNone),
                .Some(ff) -> {
                    let u = if ff.unopt_ptr {
                        core::FieldUnopt::UnoptPtr
                    } else if ff.unopt_slice {
                        core::FieldUnopt::UnoptPtrSlice
                    } else if ff.unopt_err || ff.unopt_iface {
                        core::FieldUnopt::UnoptVal
                    } else {
                        core::FieldUnopt::UnoptNone
                    };
                    (ff.go_name, u)
                }
            }
        };
        let val = match fi.value {
            .None -> core::Expr {
                ty: record_field_type(l, rec_ty, fi.name),
                kind: core::ExprKind::Var {
                    sym: core::Symbol { module: "", stem: "", name: fi.name, kind: core::SymbolKind::SymLocal },
                    ty_args: core::TypeArgs::Explicit(slice::empty())
                }
            },
            .Some(ve) -> lift_expr(l, ve)
        };
        core::FieldInit { name: fi.name, go_name, unopt, value: val }
    });
    core::Expr { ty: rec_ty, kind: core::ExprKind::Record(cfields) }
}

fn lift_closure(
    l: &mut Lifter,
    sp: surface::Span,
    params: Slice<surface::ClosureParam>,
    body: surface::Expr
) -> core::Expr {
    let et = type_of(l, sp);
    match et {
        .Fn { params: fparams, result: _ } -> {
            let mut lam_params = (slice::empty() : Slice<core::Param>);
            let mut prologue = (slice::empty() : Slice<core::Stmt>);
            let _ = slice::fold(params, 0, |i, cp| {
                let pt = if i < slice::len(fparams) { fparams[i] } else { types::t_unit() };
                match cp.pat.kind {
                    .BindPat(bname) -> {
                        lam_params = slice::append(lam_params, core::Param { name: bname, ty: pt });
                    },
                    .WildcardPat -> {
                        lam_params = slice::append(lam_params, core::Param { name: "_", ty: pt });
                    },
                    _ -> {
                        let pname = string::concat("__p", strconv::itoa(i));
                        lam_params = slice::append(lam_params, core::Param { name: pname, ty: pt });
                        let init_v = core::Expr {
                            ty: pt,
                            kind: core::ExprKind::Var {
                                sym: core::Symbol { module: "", stem: "", name: pname, kind: core::SymbolKind::SymParam },
                                ty_args: core::TypeArgs::Explicit(slice::empty())
                            }
                        };
                        prologue = slice::append(prologue, core::Stmt::Let {
                            mut_: false,
                            pat: lift_pattern(l, cp.pat, pt),
                            init: init_v
                        });
                    }
                };
                i + 1
            });
            let cbody0 = lift_expr(l, body);
            let cbody = if slice::len(prologue) > 0 {
                core::Expr {
                    ty: cbody0.ty,
                    kind: core::ExprKind::BlockExpr(core::Block {
                        ty: cbody0.ty,
                        stmts: prologue,
                        result: Some(cbody0)
                    })
                }
            } else {
                cbody0
            };
            core::Expr { ty: et, kind: core::ExprKind::Lam { params: lam_params, body: cbody } }
        },
        _ -> {
            fail(l, "closure without a function type");
            unit_expr()
        }
    }
}

fn lift_if(
    l: &mut Lifter,
    sp: surface::Span,
    head: surface::IfHead,
    then_: surface::Block,
    else_: Option<surface::Expr>
) -> core::Expr {
    let if_t = type_of(l, sp);
    let then_e = core::Expr { ty: if_t, kind: core::ExprKind::BlockExpr(lift_block(l, then_, if_t)) };
    let else_e = match else_ {
        .None -> unit_expr(),
        .Some(el) -> match el.kind {
            .BlockExpr(eb) -> core::Expr { ty: if_t, kind: core::ExprKind::BlockExpr(lift_block(l, eb, if_t)) },
            _ -> lift_expr(l, el)
        }
    };
    match head {
        .IfCond(cond) -> core::Expr {
            ty: if_t,
            kind: core::ExprKind::If { cond: lift_expr(l, cond), then_: then_e, else_: else_e }
        },
        .IfLet { pat, expr } -> {
            let scrut_t = type_of(l, expr.span);
            let arm0 = core::MatchArm { pat: lift_pattern(l, pat, scrut_t), guard: None, body: then_e };
            let arm1 = core::MatchArm {
                pat: core::Pattern { ty: scrut_t, kind: core::PatternKind::WildcardPat },
                guard: None,
                body: else_e
            };
            core::Expr {
                ty: if_t,
                kind: core::ExprKind::Match { scrutinee: lift_expr(l, expr), arms: [arm0, arm1] }
            }
        }
    }
}

fn lift_exprs(l: &mut Lifter, xs: Slice<surface::Expr>) -> Slice<core::Expr> {
    slice::map(xs, |x| lift_expr(l, x))
}

fn lift_expr(l: &mut Lifter, e: surface::Expr) -> core::Expr {
    match e.kind {
        .Paren(x) -> lift_expr(l, x),
        .Ascription { x, ty: _ } -> {
            let inner = lift_expr(l, x);
            let asc_t = type_of(l, e.span);
            if types::show(asc_t) != types::show(inner.ty) {
                core::Expr { ty: asc_t, kind: core::ExprKind::Coerce(inner) }
            } else {
                inner
            }
        },
        .UnsafeExpr(body) -> {
            let bt = type_of(l, e.span);
            core::Expr { ty: bt, kind: core::ExprKind::BlockExpr(lift_block(l, body, bt)) }
        },
        .Downcast { ty: _, x } -> {
            let dt = type_of(l, e.span);
            let target = match dt {
                .Con { name, args } -> if name == "Option" && slice::len(args) == 1 { args[0] } else { types::t_unit() },
                _ -> types::t_unit()
            };
            let cx0 = lift_expr(l, x);
            let cx = if !is_dynamic(cx0.ty) {
                core::Expr { ty: types::t_dynamic(), kind: core::ExprKind::Coerce(cx0) }
            } else {
                cx0
            };
            core::Expr { ty: dt, kind: core::ExprKind::Downcast { target, x: cx } }
        },
        .Pipe { left: _, right: _ } -> match typecheck::lookup_span_pair(l.chk.info.pipes, e.span) {
            .Some(d) -> lift_expr(l, d),
            .None -> {
                fail(l, "pipe was not desugared");
                unit_expr()
            }
        },
        .Literal { kind, lit } -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::Lit(decode_lit(l, kind, lit))
        },
        .Ident(name) -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::Var {
                sym: symbol_of(l, e.span, name),
                ty_args: core::TypeArgs::Explicit(slice::empty())
            }
        },
        .Binary { op, left, right } -> if op == surface::BinOp::Dollar {
            match typecheck::lookup_span_pair(l.chk.info.apps, e.span) {
                .Some(d) -> lift_expr(l, d),
                .None -> {
                    fail(l, "`$` was not desugared");
                    unit_expr()
                }
            }
        } else if op == surface::BinOp::PipeOp {
            match typecheck::lookup_span_pair(l.chk.info.pipes, e.span) {
                .Some(d) -> lift_expr(l, d),
                .None -> {
                    fail(l, "pipe was not desugared");
                    unit_expr()
                }
            }
        } else {
            match lift_bin_op(op) {
                .Some(cop) -> core::Expr {
                    ty: type_of(l, e.span),
                    kind: core::ExprKind::Binary { op: cop, left: lift_expr(l, left), right: lift_expr(l, right) }
                },
                .None -> {
                    fail(l, "unsupported binary operator");
                    unit_expr()
                }
            }
        },
        .Call { callee, args } -> {
            let res_t = type_of(l, e.span);
            let targs_opt = match typecheck::lookup_span_pair(l.chk.info.call_type_args, callee.span) {
                .Some(ts) -> Some(ts),
                .None -> typecheck::lookup_span_pair(l.chk.info.call_type_args, e.span)
            };
            let ccallee = match callee.kind {
                .Ident(id_name) -> match typecheck::lookup_span_pair(l.chk.info.expr_types, callee.span) {
                    .Some(_) -> lift_expr(l, callee),
                    .None -> core::Expr {
                        ty: types::Type::Fn { params: arg_types(l, args), result: res_t },
                        kind: core::ExprKind::Var {
                            sym: core::Symbol { module: "", stem: "", name: id_name, kind: core::SymbolKind::SymBuiltin },
                            ty_args: core::TypeArgs::Explicit(slice::empty())
                        }
                    }
                },
                _ -> lift_expr(l, callee)
            };
            core::Expr {
                ty: res_t,
                kind: core::ExprKind::App {
                    callee: ccallee,
                    args: lift_exprs(l, args),
                    ty_args: ty_args(l, targs_opt)
                }
            }
        },
        .IfExpr { head, then_, else_ } -> lift_if(l, e.span, head, then_, else_),
        .BlockExpr(b) -> {
            let bt = type_of(l, e.span);
            core::Expr { ty: bt, kind: core::ExprKind::BlockExpr(lift_block(l, b, bt)) }
        },
        .TupleLit(elems) -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::Tuple(lift_exprs(l, elems))
        },
        .TupleField { recv, index } -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::TupleField { recv: base_expr(l, recv), index }
        },
        .RecordLit { ty: _, fields } -> lift_record_lit(l, e.span, fields),
        .RecordUpd { base, fields } -> {
            let rt = type_of(l, e.span);
            let cbase = lift_expr(l, base);
            let cfields = slice::map(fields, |fi| {
                let val = match fi.value {
                    .None -> core::Expr {
                        ty: record_field_type(l, rt, fi.name),
                        kind: core::ExprKind::Var {
                            sym: core::Symbol { module: "", stem: "", name: fi.name, kind: core::SymbolKind::SymLocal },
                            ty_args: core::TypeArgs::Explicit(slice::empty())
                        }
                    },
                    .Some(ve) -> lift_expr(l, ve)
                };
                core::FieldInit { name: fi.name, go_name: "", unopt: core::FieldUnopt::UnoptNone, value: val }
            });
            core::Expr { ty: rt, kind: core::ExprKind::RecordUpd { base: cbase, fields: cfields } }
        },
        .FieldAccess { recv, name, path } -> if path {
            path_member(l, e.span, recv, name)
        } else {
            match method_value(l, e.span, recv, name) {
                .Some(mv) -> mv,
                .None -> {
                    let crecv = base_expr(l, recv);
                    let go_name = match crecv.ty {
                        .Con { name: cname, args: _ } -> match typecheck::lookup_pair(l.chk.foreign_types, cname) {
                            .Some(ft) -> if ft.is_struct {
                                match ffi::lookup_field(&ft, name) {
                                    .Some(ff) -> ff.go_name,
                                    .None -> ""
                                }
                            } else {
                                ""
                            },
                            .None -> ""
                        },
                        _ -> ""
                    };
                    core::Expr {
                        ty: type_of(l, e.span),
                        kind: core::ExprKind::Select { recv: crecv, name, go_name }
                    }
                }
            }
        },
        .Constructor { con, args, fields, is_record, has_parens: _ } -> lift_constructor(l, e.span, con, args, fields, is_record),
        .MatchExpr { scrutinee, arms } -> {
            let mt = type_of(l, e.span);
            let cscrut = lift_expr(l, scrutinee);
            let scrut_t = type_of(l, scrutinee.span);
            let carms = slice::map(arms, |arm| core::MatchArm {
                pat: lift_pattern(l, arm.pat, scrut_t),
                guard: option::map(arm.guard, |g| lift_expr(l, g)),
                body: lift_expr(l, arm.body)
            });
            core::Expr { ty: mt, kind: core::ExprKind::Match { scrutinee: cscrut, arms: carms } }
        },
        .Closure { params, result: _, body } -> lift_closure(l, e.span, params, body),
        .MethodCall { recv, name, args, path } -> lift_method_call(l, e.span, recv, name, args, path),
        .Unary { op, mut_: _, x } -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::Unary { op: lift_un_op(op), x: lift_expr(l, x) }
        },
        .Index { recv, index } -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::Index { recv: base_expr(l, recv), index: lift_expr(l, index) }
        },
        .SliceLit { elems, tail } -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::SliceLit {
                elems: lift_exprs(l, elems),
                tail: option::map(tail, |t| lift_expr(l, t))
            }
        },
        .SliceExpr { recv, low, high, inclusive } -> core::Expr {
            ty: type_of(l, e.span),
            kind: core::ExprKind::SliceRange {
                recv: base_expr(l, recv),
                lo: option::map(low, |lo_e| lift_expr(l, lo_e)),
                hi: option::map(high, |hi_e| lift_expr(l, hi_e)),
                inclusive
            }
        }
    }
}

fn lift_stmt(l: &mut Lifter, s: surface::Stmt) -> core::Stmt {
    match s.kind {
        .ExprStmt(x) -> core::Stmt::ExprStmt(lift_expr(l, x)),
        .BlockStmt(b) -> {
            let bt = type_of(l, b.span);
            core::Stmt::ExprStmt(core::Expr { ty: bt, kind: core::ExprKind::BlockExpr(lift_block(l, b, bt)) })
        },
        .LetStmt { mut_, pat, ty, init } -> {
            let init0 = lift_expr(l, init);
            let bind_t0 = type_of(l, init.span);
            let (init_final, bind_t) = match ty {
                .None -> (init0, bind_t0),
                .Some(ann) -> {
                    let st = typecheck::resolve_type(&mut l.chk, ann);
                    let decl_t = zonk(l, st);
                    if is_dynamic(decl_t) && !is_dynamic(bind_t0) {
                        (core::Expr { ty: decl_t, kind: core::ExprKind::Coerce(init0) }, decl_t)
                    } else {
                        (init0, decl_t)
                    }
                }
            };
            core::Stmt::Let { mut_, pat: lift_pattern(l, pat, bind_t), init: init_final }
        },
        .AssignStmt { lvalue, op, value } -> {
            let val0 = lift_expr(l, value);
            let val = match surface::compound_bin_op(op) {
                .None -> val0,
                .Some(bop) -> match lift_bin_op(bop) {
                    .Some(cop) -> core::Expr {
                        ty: type_of(l, lvalue.span),
                        kind: core::ExprKind::Binary { op: cop, left: lift_expr(l, lvalue), right: val0 }
                    },
                    .None -> {
                        fail(l, "unsupported assignment operator");
                        val0
                    }
                }
            };
            core::Stmt::Assign { lvalue: lift_expr(l, lvalue), value: val }
        },
        .UseStmt { pats: _, call: _ } -> {
            fail(l, "unexpected non-tail use statement");
            core::Stmt::ExprStmt(unit_expr())
        }
    }
}

fn lift_block_loop(
    l: &mut Lifter,
    stmts: Slice<surface::Stmt>,
    has_value: Bool,
    idx: Int,
    acc: Slice<core::Stmt>
) -> (Slice<core::Stmt>, Option<core::Expr>) {
    let n = slice::len(stmts);
    if idx >= n {
        (acc, None)
    } else {
        let s = stmts[idx];
        match s.kind {
            .UseStmt { pats: _, call: _ } -> match typecheck::lookup_span_pair(l.chk.info.uses, s.span) {
                .Some(call_e) -> (acc, Some(lift_expr(l, call_e))),
                .None -> {
                    fail(l, "use statement was not elaborated");
                    (acc, None)
                }
            },
            _ -> if idx == n - 1 && has_value {
                match s.kind {
                    .ExprStmt(x) -> (acc, Some(lift_expr(l, x))),
                    _ -> (slice::append(acc, lift_stmt(l, s)), None)
                }
            } else {
                let cs = lift_stmt(l, s);
                lift_block_loop(l, stmts, has_value, idx + 1, slice::append(acc, cs))
            }
        }
    }
}

fn lift_block(l: &mut Lifter, b: surface::Block, expected: types::Type) -> core::Block {
    let (stmts, result) = lift_block_loop(l, b.stmts, b.has_value, 0, slice::empty());
    core::Block { ty: expected, stmts, result }
}

fn lift_scheme_tparams(l: &mut Lifter, sch: stypes::Scheme) -> Slice<core::TypeParam> {
    slice::map(sch.vars, |vp| {
        let bs = option::or(typecheck::lookup_int_pair(sch.bounds, vp.0), slice::empty());
        core::TypeParam { name: vp.1, bounds: zonk_all(l, bs) }
    })
}

fn lift_def_tparams(l: &mut Lifter, params: Slice<typecheck::VarRef>, bounds: Slice<Slice<stypes::Type>>) -> Slice<core::TypeParam> {
    let (_, out) = slice::fold(params, (0, (slice::empty() : Slice<core::TypeParam>)), |(i, acc), v| {
        let bs = if i < slice::len(bounds) { zonk_all(l, bounds[i]) } else { slice::empty() };
        (i + 1, slice::append(acc, core::TypeParam { name: v.name, bounds: bs }))
    });
    out
}

fn owner_type(l: &Lifter, owner: String) -> types::Type {
    let params = match typecheck::lookup_pair(l.chk.records, owner) {
        .Some(r) -> r.params,
        .None -> match typecheck::lookup_pair(l.chk.adts, owner) {
            .Some(a) -> a.params,
            .None -> slice::empty()
        }
    };
    if slice::len(params) == 0 {
        types::base(owner)
    } else {
        types::Type::Con { name: owner, args: slice::map(params, |v| types::Type::Var(v.name)) }
    }
}

fn reexport_target(l: &mut Lifter, v: surface::Expr) -> core::Expr {
    match v.kind {
        .FieldAccess { recv, name, path: _ } -> match recv.kind {
            .Ident(mod_name) -> match typecheck::lookup_pair(l.chk.rei_modules, mod_name) {
                .Some(mod_) -> {
                    let sym = if mod_.same_package {
                        core::Symbol { module: "", stem: mod_name, name, kind: core::SymbolKind::SymTopFn }
                    } else {
                        core::Symbol { module: mod_.go_import_path, stem: mod_.go_pkg_name, name, kind: core::SymbolKind::SymCrossPkg }
                    };
                    core::Expr {
                        ty: types::t_unit(),
                        kind: core::ExprKind::Var { sym, ty_args: core::TypeArgs::Explicit(slice::empty()) }
                    }
                },
                .None -> lift_expr(l, v)
            },
            _ -> lift_expr(l, v)
        },
        .Ident(name) -> core::Expr {
            ty: types::t_unit(),
            kind: core::ExprKind::Var {
                sym: core::Symbol { module: "", stem: l.stem, name, kind: core::SymbolKind::SymTopFn },
                ty_args: core::TypeArgs::Explicit(slice::empty())
            }
        },
        _ -> lift_expr(l, v)
    }
}

fn lift_decl(l: &mut Lifter, d: surface::Decl) -> Option<core::Decl> {
    match d.kind {
        .FnDecl { is_pub, name, params, result: _, where_: _, body } -> {
            match typecheck::lookup_pair(l.chk.info.fn_schemes, name) {
                .None -> {
                    fail(l, string::concat("no resolved scheme for fn ", name));
                    None
                },
                .Some(sch) -> match stypes::force(&l.chk.solver, sch.ty) {
                    .Fn { params: fpts, result: fres } -> {
                        let (_, cparams) = slice::fold(params, (0, (slice::empty() : Slice<core::Param>)), |(i, acc), p| {
                            let pt = if i < slice::len(fpts) { zonk(l, fpts[i]) } else { types::t_unit() };
                            (i + 1, slice::append(acc, core::Param { name: p.name, ty: pt }))
                        });
                        let res_t = zonk(l, fres);
                        let tps = lift_scheme_tparams(l, sch);
                        let cbody = lift_block(l, body, res_t);
                        Some(core::Decl {
                            stem: l.stem,
                            kind: core::DeclKind::FnDecl {
                                export: export_of(l, name, is_pub),
                                name,
                                type_params: tps,
                                params: cparams,
                                result: res_t,
                                body: cbody
                            }
                        })
                    },
                    _ -> None
                }
            }
        },
        .TypeDecl { is_pub, name, params: _, where_: _, body, derives } -> match body.kind {
            .RecordBody(_) -> match typecheck::lookup_pair(l.chk.records, name) {
                .None -> {
                    fail(l, string::concat("no resolved record def for ", name));
                    None
                },
                .Some(def) -> {
                    let tps = lift_def_tparams(l, def.params, def.param_bounds);
                    let fs = slice::map(def.fields, |f| core::Field { name: f.name, ty: zonk(l, f.ty) });
                    Some(core::Decl {
                        stem: l.stem,
                        kind: core::DeclKind::TypeDecl {
                            export: export_of(l, name, is_pub),
                            name,
                            type_params: tps,
                            body: core::TypeBody::RecordBody(fs),
                            derives
                        }
                    })
                }
            },
            .SumBody(_) -> match typecheck::lookup_pair(l.chk.adts, name) {
                .None -> {
                    fail(l, string::concat("no resolved ADT def for ", name));
                    None
                },
                .Some(def) -> {
                    let tps = lift_def_tparams(l, def.params, def.param_bounds);
                    let vs = slice::map(def.variants, |v| {
                        let (_, vfs) = slice::fold(v.fields, (0, (slice::empty() : Slice<core::Field>)), |(i, acc), ft| {
                            let fn_ = if i < slice::len(v.field_names) { v.field_names[i] } else { "" };
                            (i + 1, slice::append(acc, core::Field { name: fn_, ty: zonk(l, ft) }))
                        });
                        core::Variant { name: v.name, is_record: v.is_record, fields: vfs }
                    });
                    Some(core::Decl {
                        stem: l.stem,
                        kind: core::DeclKind::TypeDecl {
                            export: export_of(l, name, is_pub),
                            name,
                            type_params: tps,
                            body: core::TypeBody::SumBody(vs),
                            derives
                        }
                    })
                }
            },
            .AliasBody(_) -> {
                fail(l, "unsupported alias type body");
                None
            }
        },
        .InterfaceDecl { is_pub, name, params: _, embeds: _, methods: _ } -> match typecheck::lookup_pair(l.chk.ifaces, name) {
            .None -> {
                fail(l, string::concat("no resolved interface def for ", name));
                None
            },
            .Some(def) -> {
                let embs = zonk_all(l, def.embeds);
                let tps = lift_def_tparams(l, def.params, slice::empty());
                let msigs = slice::map(def.methods, |mi| core::MethodSig {
                    name: mi.name,
                    recv: lift_recv(mi.recv),
                    params: slice::map(mi.params, |pt| core::Param { name: "", ty: zonk(l, pt) }),
                    result: zonk(l, mi.result)
                });
                Some(core::Decl {
                    stem: l.stem,
                    kind: core::DeclKind::InterfaceDecl {
                        export: export_of(l, name, is_pub),
                        name,
                        type_params: tps,
                        embeds: embs,
                        methods: msigs
                    }
                })
            }
        },
        .ImplDecl { ty, params: _, methods } -> {
            let owner = ty.name;
            let recv_type = owner_type(l, owner);
            let mut cmethods = (slice::empty() : Slice<core::Method>);
            let _ = slice::fold(methods, (), |_, m| {
                match typecheck::lookup_method(&l.chk, owner, m.name) {
                    .None -> fail(l, string::join(["no resolved method info for ", owner, ".", m.name], "")),
                    .Some(mi) -> {
                        let res_t = zonk(l, mi.result);
                        let (_, cparams) = slice::fold(m.params, (0, (slice::empty() : Slice<core::Param>)), |(i, acc), p| {
                            let pt = if i < slice::len(mi.params) { zonk(l, mi.params[i]) } else { types::t_unit() };
                            (i + 1, slice::append(acc, core::Param { name: p.name, ty: pt }))
                        });
                        if m.recv == surface::Receiver::RecvNone {
                            let fn_d = core::Decl {
                                stem: l.stem,
                                kind: core::DeclKind::FnDecl {
                                    export: core::ExportLevel::FilePrivate,
                                    name: assoc_fn_name(owner, m.name),
                                    type_params: slice::empty(),
                                    params: cparams,
                                    result: res_t,
                                    body: lift_block(l, m.body, res_t)
                                }
                            };
                            l.extra = slice::append(l.extra, fn_d);
                        } else {
                            let mtps = slice::map(mi.tparams, |tv| core::TypeParam { name: tv.name, bounds: slice::empty() });
                            cmethods = slice::append(cmethods, core::Method {
                                export: method_export(m.is_pub),
                                name: m.name,
                                recv: lift_recv(m.recv),
                                recv_type,
                                type_params: mtps,
                                params: cparams,
                                result: res_t,
                                body: lift_block(l, m.body, res_t)
                            });
                        };
                    }
                }
            });
            Some(core::Decl { stem: l.stem, kind: core::DeclKind::ImplDecl { ty: owner, methods: cmethods } })
        },
        .UsingDecl { is_pub, name, target } -> match target {
            .ValueReexport(val) -> {
                let tgt_expr = reexport_target(l, val);
                let gen_wrapper = match typecheck::lookup_pair(l.chk.info.fn_schemes, name) {
                    .None -> None,
                    .Some(sch) -> if slice::len(sch.vars) == 0 {
                        None
                    } else {
                        match zonk(l, sch.ty) {
                            .Fn { params: fpts, result: fres } -> {
                                let tps = lift_scheme_tparams(l, sch);
                                let ty_args = core::TypeArgs::Explicit(slice::map(tps, |tp| types::Type::Var(tp.name)));
                                let (_, pairs) = slice::fold(fpts, (0, (slice::empty() : Slice<(core::Param, core::Expr)>)), |(i, acc), pt| {
                                    let pn = string::concat("__a", strconv::itoa(i));
                                    let pv = core::Expr {
                                        ty: pt,
                                        kind: core::ExprKind::Var {
                                            sym: core::Symbol { module: "", stem: "", name: pn, kind: core::SymbolKind::SymParam },
                                            ty_args: core::TypeArgs::Explicit(slice::empty())
                                        }
                                    };
                                    (i + 1, slice::append(acc, (core::Param { name: pn, ty: pt }, pv)))
                                });
                                let cparams = slice::map(pairs, |p| p.0);
                                let cargs = slice::map(pairs, |p| p.1);
                                let app = core::Expr {
                                    ty: fres,
                                    kind: core::ExprKind::App { callee: tgt_expr, args: cargs, ty_args }
                                };
                                Some(core::Decl {
                                    stem: l.stem,
                                    kind: core::DeclKind::FnDecl {
                                        export: export_of(l, name, is_pub),
                                        name,
                                        type_params: tps,
                                        params: cparams,
                                        result: fres,
                                        body: core::Block { ty: fres, stmts: slice::empty(), result: Some(app) }
                                    }
                                })
                            },
                            _ -> None
                        }
                    }
                };
                match gen_wrapper {
                    .Some(fd) -> Some(fd),
                    .None -> Some(core::Decl {
                        stem: l.stem,
                        kind: core::DeclKind::ReexportDecl {
                            export: export_of(l, name, is_pub),
                            name,
                            target: tgt_expr
                        }
                    })
                }
            },
            .TypeAlias { params: _, ty: _ } -> match typecheck::lookup_pair(l.chk.aliases, name) {
                .None -> None,
                .Some(ai) -> match ai.target {
                    .None -> None,
                    .Some(tgt) -> {
                        let tps = slice::map(ai.params, |v| core::TypeParam { name: v.name, bounds: slice::empty() });
                        Some(core::Decl {
                            stem: l.stem,
                            kind: core::DeclKind::AliasDecl {
                                export: export_of(l, name, is_pub),
                                name,
                                type_params: tps,
                                target: zonk(l, tgt)
                            }
                        })
                    }
                }
            }
        }
    }
}

fn last_seg(path: String) -> String {
    let slash = strings::lastIndexByte(path, '/');
    if slash >= 0 { string::from_bytes(string::as_bytes(path)[slash + 1..]) } else { path }
}

fn codegen_foreign_types(ifc: iface::Module) -> Slice<core::ForeignType> {
    let from_adts = slice::map(ifc.adts, |a| {
        let vs = slice::map(a.variants, |v| core::Variant {
            name: v.name,
            is_record: v.is_record,
            fields: slice::map(v.field_names, |fn_| core::Field { name: fn_, ty: types::t_unit() })
        });
        core::ForeignType {
            name: string::join([ifc.go_pkg_name, ".", a.name], ""),
            is_sum: true,
            is_interface: false,
            derives: a.derives,
            variants: vs
        }
    });
    let from_recs = slice::map(ifc.records, |r| core::ForeignType {
        name: string::join([ifc.go_pkg_name, ".", r.name], ""),
        is_sum: false,
        is_interface: false,
        derives: r.derives,
        variants: slice::empty()
    });
    let from_ifaces = slice::map(ifc.interfaces, |d| core::ForeignType {
        name: string::join([ifc.go_pkg_name, ".", d.name], ""),
        is_sum: false,
        is_interface: true,
        derives: slice::empty(),
        variants: slice::empty()
    });
    slice::concat(from_adts, slice::concat(from_recs, from_ifaces))
}

fn lift_module(l: &mut Lifter, m: surface::Module) -> core::Module {
    let surf_imps = slice::map(m.imports, |im| {
        let raw_al = option::or(im.alias, "");
        let alias = if raw_al == "" {
            let (unq, err) = strconv::unquote(im.path);
            match err {
                .None -> match typecheck::lookup_pair(l.chk.imports, last_seg(unq)) {
                    .Some(pkg) -> pkg.name,
                    .None -> ""
                },
                .Some(_) -> ""
            }
        } else {
            raw_al
        };
        core::Import { path: im.path, alias }
    });

    let (ffi_type_imps, ffi_foreign_ifaces) = slice::fold(
        l.chk.imports,
        ((slice::empty() : Slice<core::Import>), (slice::empty() : Slice<core::ForeignType>)),
        |(imp_acc, ft_acc), p| {
            slice::fold(p.1.types, (imp_acc, ft_acc), |(ia, fa), tp| {
                let ft = tp.1;
                let ia2 = if ft.import_path != "" && ft.pkg_name != "" {
                    slice::append(ia, core::Import { path: ft.import_path, alias: ft.pkg_name })
                } else {
                    ia
                };
                let fa2 = if ft.is_interface {
                    slice::append(fa, core::ForeignType {
                        name: ft.name,
                        is_sum: false,
                        is_interface: true,
                        derives: slice::empty(),
                        variants: slice::empty()
                    })
                } else {
                    fa
                };
                (ia2, fa2)
            })
        }
    );

    let (rei_imps, foreign_tys) = slice::fold(
        l.chk.rei_type_modules,
        ((slice::empty() : Slice<core::Import>), ffi_foreign_ifaces),
        |(imps_acc, ft_acc), p| {
            let ifc = p.1;
            if ifc.same_package || ifc.go_import_path == "" {
                (imps_acc, ft_acc)
            } else {
                let imp = core::Import { path: ifc.go_import_path, alias: ifc.go_pkg_name };
                (slice::append(imps_acc, imp), slice::concat(ft_acc, codegen_foreign_types(ifc)))
            }
        }
    );

    let mut decls = (slice::empty() : Slice<core::Decl>);
    let _ = slice::fold(m.decls, (), |_, d| {
        match lift_decl(l, d) {
            .Some(cd) -> { decls = slice::append(decls, cd); },
            .None -> ()
        };
        decls = slice::concat(decls, l.extra);
        l.extra = slice::empty();
    });

    let all_imports = slice::concat(surf_imps, slice::concat(ffi_type_imps, slice::concat(rei_imps, l.foreign_imports)));
    core::Module {
        path: "",
        imports: all_imports,
        foreign: foreign_tys,
        decls
    }
}

fn single_file_external(m: surface::Module) -> Slice<(String, String)> {
    slice::fold(m.decls, slice::empty(), |acc, d| match d.kind {
        .FnDecl { is_pub, name, params: _, result: _, where_: _, body: _ } ->
            if is_pub { slice::append(acc, ("", name)) } else { acc },
        .TypeDecl { is_pub, name, params: _, where_: _, body: _, derives: _ } ->
            if is_pub { slice::append(acc, ("", name)) } else { acc },
        .InterfaceDecl { is_pub, name, params: _, embeds: _, methods: _ } ->
            if is_pub { slice::append(acc, ("", name)) } else { acc },
        .UsingDecl { is_pub, name, target: _ } ->
            if is_pub { slice::append(acc, ("", name)) } else { acc },
        _ -> acc
    })
}

pub fn elaborate_file(
    m: surface::Module,
    rei_deps: Slice<(String, iface::Module)>,
    dir: String,
    loader: &mut ffi::Loader,
    bstd: &typecheck::BuiltinStd,
    with_prelude: Bool
) -> (core::Module, Option<String>, Slice<diag::Diagnostic>) {
    let (cf, _, diags) = typecheck::check_file(m, rei_deps, dir, loader, bstd, with_prelude);
    if diag::has_errors(diags) {
        (core::Module { path: "", imports: slice::empty(), foreign: slice::empty(), decls: slice::empty() }, None, diags)
    } else {
        let mut lifter = Lifter {
            chk: cf.checker,
            stem: "",
            external: single_file_external(m),
            extra: slice::empty(),
            foreign_imports: slice::empty(),
            errors: slice::empty()
        };
        let cm = lift_module(&mut lifter, m);
        let lerr = if slice::len(lifter.errors) > 0 { Some(lifter.errors[0]) } else { None };
        (cm, lerr, diags)
    }
}

pub type PackageElabResult = {
    core_mod: core::Module,
    pkg_iface: iface::Module,
    lift_err: Option<String>,
    diags: Slice<(String, Slice<diag::Diagnostic>)>
}

pub fn elaborate_package_files(
    files: Slice<(String, surface::Module)>,
    external_deps: Slice<(String, iface::Module)>,
    dir: String,
    loader: &mut ffi::Loader,
    bstd: &typecheck::BuiltinStd
) -> PackageElabResult {
    let checked = typecheck::check_package(files, external_deps, dir, loader, bstd);
    let any_err = slice::len(slice::filter(checked.diags, |p| diag::has_errors(p.1))) > 0;
    if any_err {
        PackageElabResult {
            core_mod: core::Module { path: "", imports: slice::empty(), foreign: slice::empty(), decls: slice::empty() },
            pkg_iface: checked.pkg_iface,
            lift_err: None,
            diags: checked.diags
        }
    } else {
        let mut all_imports = (slice::empty() : Slice<core::Import>);
        let mut all_foreign = (slice::empty() : Slice<core::ForeignType>);
        let mut all_decls = (slice::empty() : Slice<core::Decl>);
        let mut first_err = (None : Option<String>);

        let _ = slice::fold(checked.stems, (), |_, stem| {
            match (typecheck::lookup_pair(checked.files, stem), typecheck::lookup_pair(files, stem)) {
                (.Some(cf), .Some(fmod)) -> {
                    let mut lifter = Lifter {
                        chk: cf.checker,
                        stem,
                        external: checked.external,
                        extra: slice::empty(),
                        foreign_imports: slice::empty(),
                        errors: slice::empty()
                    };
                    let fm = lift_module(&mut lifter, fmod);
                    all_imports = slice::concat(all_imports, fm.imports);
                    all_foreign = slice::concat(all_foreign, fm.foreign);
                    all_decls = slice::concat(all_decls, fm.decls);
                    if slice::len(lifter.errors) > 0 {
                        match first_err {
                            .None -> { first_err = Some(lifter.errors[0]); },
                            .Some(_) -> ()
                        };
                    };
                },
                _ -> ()
            }
        });

        PackageElabResult {
            core_mod: core::Module {
                path: "",
                imports: all_imports,
                foreign: all_foreign,
                decls: all_decls
            },
            pkg_iface: checked.pkg_iface,
            lift_err: first_err,
            diags: checked.diags
        }
    }
}
