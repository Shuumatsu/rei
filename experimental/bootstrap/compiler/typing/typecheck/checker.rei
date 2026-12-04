import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/typing/solver" as stypes
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "strconv"

fn builtin_scheme(name: String) -> Option<stypes::Scheme> {
    if name == "print_int" {
        Some(stypes::monotype(stypes::Type::Fn { params: [stypes::t_int()], result: stypes::t_unit() }))
    } else if name == "print_string" {
        Some(stypes::monotype(stypes::Type::Fn { params: [stypes::t_string()], result: stypes::t_unit() }))
    } else {
        None
    }
}

fn is_integral_type(c: &state::Checker, raw_t: stypes::Type) -> Bool {
    let t = stypes::force(&c.solver, raw_t);
    if stypes::is_integral(&c.solver, t) {
        true
    } else {
        match t {
            .Con { name, args } -> slice::len(args) == 0 && match state::lookup_pair(c.foreign_types, name) {
                .Some(ft) -> ft.is_integral,
                .None -> false
            },
            _ -> false
        }
    }
}

fn is_floating_type(c: &state::Checker, raw_t: stypes::Type) -> Bool {
    let t = stypes::force(&c.solver, raw_t);
    if stypes::is_floating(&c.solver, t) {
        true
    } else {
        match t {
            .Con { name, args } -> slice::len(args) == 0 && match state::lookup_pair(c.foreign_types, name) {
                .Some(ft) -> ft.is_floating,
                .None -> false
            },
            _ -> false
        }
    }
}

fn numeric_lit_fits(c: &state::Checker, k: surface::LitKind, expected: stypes::Type) -> Bool {
    match k {
        .LitInt -> is_integral_type(c, expected),
        .LitFloat -> is_floating_type(c, expected),
        _ -> false
    }
}

fn lit_type(k: surface::LitKind) -> stypes::Type {
    match k {
        .LitInt -> stypes::t_int(),
        .LitFloat -> stypes::t_float(),
        .LitString -> stypes::t_string(),
        .LitByte -> stypes::t_byte(),
        .LitBool -> stypes::t_bool(),
        .LitUnit -> stypes::t_unit()
    }
}

fn lit_pat_type(k: surface::LitKind) -> stypes::Type {
    match k {
        .LitInt -> stypes::t_int(),
        .LitFloat -> stypes::t_float(),
        .LitString -> stypes::t_string(),
        .LitByte -> stypes::t_byte(),
        _ -> stypes::t_bool()
    }
}

fn instantiate_args(c: &mut state::Checker, sch: stypes::Scheme, pos: Int) -> (stypes::Type, Slice<stypes::Type>) {
    if slice::len(sch.vars) == 0 {
        (sch.ty, slice::empty())
    } else {
        let pairs = slice::map(sch.vars, |vp| (vp.0, state::fresh(c)));
        let args = slice::map(pairs, |p| p.1);
        let _ = slice::fold(sch.bounds, (), |_, bp| {
            let vid = bp.0;
            let caps = bp.1;
            match state::lookup_int_pair(pairs, vid) {
                .None -> (),
                .Some(m) -> {
                    let _ = slice::fold(caps, (), |_, cap| {
                        let cc = stypes::substitute(&c.solver, cap, pairs);
                        c.obligs = slice::append(c.obligs, state::Obligation { ty: m, cap: cc, pos });
                    });
                }
            }
        });
        (stypes::substitute(&c.solver, sch.ty, pairs), args)
    }
}

fn instantiate(c: &mut state::Checker, sch: stypes::Scheme, pos: Int) -> stypes::Type {
    let (t, _) = instantiate_args(c, sch, pos);
    t
}

fn coerces_to_shared_ref(c: &mut state::Checker, got: stypes::Type, expected: stypes::Type) -> Bool {
    match (stypes::force(&c.solver, got), stypes::force(&c.solver, expected)) {
        (.Ref { mut_: gm, elem: ge }, .Ref { mut_: em, elem: ee }) ->
            gm && !em && match stypes::unify(&mut c.solver, ee, ge) { .Ok(_) -> true, .Err(_) -> false },
        _ -> false
    }
}

fn coerces_to_interface(c: &mut state::Checker, got: stypes::Type, expected: stypes::Type) -> Bool {
    match stypes::force(&c.solver, expected) {
        .Con { name: exp_name, args: exp_args } -> if exp_name == "Dynamic" {
            match stypes::force(&c.solver, got) {
                .Meta(_) | .Var { id: _, name: _ } -> false,
                _ -> true
            }
        } else {
            let foreign_hit = match state::lookup_pair(c.foreign_types, exp_name) {
                .Some(ft) -> if ft.is_interface { Some(ft) } else { None },
                .None -> None
            };
            match foreign_hit {
                .Some(ift) -> entail_exhaust::foreign_satisfies(c, got, ift),
                .None -> {
                    let is_ifc = match state::lookup_pair(c.ifaces, exp_name) { .Some(_) -> true, .None -> false };
                    if !is_ifc {
                        false
                    } else {
                        match stypes::force(&c.solver, got) {
                            .Con { name: gname, args: _ } -> if gname == exp_name {
                                false
                            } else {
                                entail_exhaust::satisfies(c, got, stypes::Type::Con { name: exp_name, args: exp_args })
                            },
                            _ -> false
                        }
                    }
                }
            }
        },
        _ -> false
    }
}

fn proj_mut(c: &state::Checker, recv: surface::Expr) -> (Bool, Bool) {
    match state::lookup_span_pair(c.info.expr_types, recv.span) {
        .Some(rt) -> match stypes::force(&c.solver, rt) {
            .Ref { mut_, elem: _ } -> (mut_, true),
            _ -> place_mut(c, recv)
        },
        .None -> place_mut(c, recv)
    }
}

pub fn place_mut(c: &state::Checker, lv: surface::Expr) -> (Bool, Bool) {
    match lv.kind {
        .Ident(name) -> match state::lookup(c, name) {
            .Some(b) -> (b.mut_, true),
            .None -> (false, false)
        },
        .Paren(x) -> place_mut(c, x),
        .FieldAccess { recv, name: _, path: _ } -> proj_mut(c, recv),
        .TupleField { recv, index: _ } -> proj_mut(c, recv),
        .Index { recv, index: _ } -> proj_mut(c, recv),
        .SliceExpr { recv, low: _, high: _, inclusive: _ } -> proj_mut(c, recv),
        .Unary { op, mut_: _, x } -> if op == surface::UnOp::Deref {
            match state::lookup_span_pair(c.info.expr_types, x.span) {
                .Some(xt) -> match stypes::force(&c.solver, xt) {
                    .Ref { mut_, elem: _ } -> (mut_, true),
                    _ -> (false, true)
                },
                .None -> (false, true)
            }
        } else {
            (false, false)
        },
        _ -> (false, false)
    }
}

fn adt_key(c: &state::Checker, tn: surface::TypeName) -> String {
    match tn.module {
        .Some(m) -> match state::lookup_pair(c.rei_modules, m) {
            .Some(ifc) -> string::join([ifc.go_pkg_name, ".", tn.name], ""),
            .None -> tn.name
        },
        .None -> tn.name
    }
}

fn record_key(c: &state::Checker, tn: surface::TypeName) -> String {
    adt_key(c, tn)
}

fn foreign_struct(c: &state::Checker, tn: surface::TypeName) -> Option<ffi::ForeignType> {
    match tn.module {
        .None -> None,
        .Some(m) -> match state::lookup_pair(c.imports, m) {
            .None -> None,
            .Some(pkg) -> match state::lookup_pair(c.foreign_types, string::join([pkg.name, ".", tn.name], "")) {
                .Some(ft) -> if ft.is_struct { Some(ft) } else { None },
                .None -> None
            }
        }
    }
}

fn check_args(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    args: Slice<surface::Expr>,
    params: Slice<stypes::Type>,
    sub: Slice<(Int, stypes::Type)>
) -> Unit {
    let _ = slice::fold(args, 0, |i, a| {
        if i >= slice::len(params) {
            let _ = synth_expr(c, std_mods, a);
        } else {
            let p = if slice::len(sub) > 0 { stypes::substitute(&c.solver, params[i], sub) } else { params[i] };
            check_expr(c, std_mods, a, p);
        };
        i + 1
    });
}

fn bind_field_pats(
    c: &mut state::Checker,
    fps: Slice<surface::FieldPat>,
    names: Slice<String>,
    field_types: Slice<stypes::Type>,
    sub: Slice<(Int, stypes::Type)>,
    owner: String
) -> Unit {
    let _ = slice::fold(fps, (), |_, fp| {
        let (_, found_idx) = slice::fold(names, (0, -1), |(i, hit), n| {
            if hit >= 0 { (i + 1, hit) } else if n == fp.name { (i + 1, i) } else { (i + 1, -1) }
        });
        if found_idx < 0 {
            state::error_span(c, fp.span, string::join([owner, " has no field \"", fp.name, "\""], ""));
            match fp.pat {
                .Some(sub_p) -> check_pattern(c, sub_p, state::fresh(c)),
                .None -> ()
            };
        } else {
            let ft = stypes::substitute(&c.solver, field_types[found_idx], sub);
            match fp.pat {
                .Some(sub_p) -> check_pattern(c, sub_p, ft),
                .None -> state::bind(c, fp.name, ft, false)
            };
        }
    });
}

pub fn check_pattern(c: &mut state::Checker, p: surface::Pattern, t: stypes::Type) -> Unit {
    match p.kind {
        .WildcardPat -> (),
        .BindPat(name) -> state::bind(c, name, t, false),
        .LitPat { kind, lit: _ } -> match stypes::unify(&mut c.solver, t, lit_pat_type(kind)) {
            .Ok(_) -> (),
            .Err(msg) -> state::error_span(c, p.span, msg)
        },
        .AsPat { name, pat } -> {
            state::bind(c, name, t, false);
            check_pattern(c, pat, t);
        },
        .OrPat(alts) -> if slice::len(alts) > 0 {
            let mut agreed = (slice::empty() : Slice<(String, state::Binding)>);
            let _ = slice::fold(alts, 0, |i, alt| {
                state::push_scope(c);
                check_pattern(c, alt, t);
                let got = c.scopes[slice::len(c.scopes) - 1];
                state::pop_scope(c);
                if i == 0 {
                    agreed = got;
                } else {
                    let _ = slice::fold(agreed, (), |_, ap| {
                        match state::lookup_pair(got, ap.0) {
                            .None -> state::error_span(c, alt.span, string::join([
                                "or-pattern alternatives must bind the same variables; \"", ap.0, "\" is not bound in every alternative"
                            ], "")),
                            .Some(_) -> ()
                        }
                    });
                    let _ = slice::fold(got, (), |_, gp| {
                        match state::lookup_pair(agreed, gp.0) {
                            .None -> state::error_span(c, alt.span, string::join([
                                "or-pattern alternatives must bind the same variables; \"", gp.0, "\" is not bound in every alternative"
                            ], "")),
                            .Some(ab) -> match stypes::unify(&mut c.solver, ab.ty, gp.1.ty) {
                                .Ok(_) -> (),
                                .Err(msg) -> state::error_span(c, alt.span, string::join([
                                    "or-pattern binds \"", gp.0, "\" at conflicting types: ", msg
                                ], ""))
                            }
                        }
                    });
                };
                i + 1
            });
            let _ = slice::fold(agreed, (), |_, ap| state::bind(c, ap.0, ap.1.ty, ap.1.mut_));
        },
        .TuplePat(elems) -> match stypes::force(&c.solver, t) {
            .Tuple(ts) -> if slice::len(ts) == slice::len(elems) {
                let _ = slice::fold(elems, 0, |i, el| {
                    check_pattern(c, el, ts[i]);
                    i + 1
                });
            } else {
                state::error_span(c, p.span, string::concat("tuple pattern does not match scrutinee type ", stypes::show(&c.solver, t)));
                let _ = slice::fold(elems, (), |_, el| check_pattern(c, el, state::fresh(c)));
            },
            _ -> {
                state::error_span(c, p.span, string::concat("tuple pattern does not match scrutinee type ", stypes::show(&c.solver, t)));
                let _ = slice::fold(elems, (), |_, el| check_pattern(c, el, state::fresh(c)));
            }
        },
        .ConPat { con, args, fields, is_record } -> match stypes::force(&c.solver, t) {
            .Con { name: cname, args: cargs } -> match state::lookup_pair(c.adts, cname) {
                .None -> state::error_span(c, p.span, string::join(["type ", cname, " is not an ADT"], "")),
                .Some(adt) -> {
                    match con.ty {
                        .Some(tn) -> if adt_key(c, tn) != adt.name {
                            state::error_span(c, p.span, string::join([
                                "constructor ", tn.name, ".", con.name, " does not belong to ", adt.name
                            ], ""));
                        },
                        .None -> ()
                    };
                    match state::find_variant(&adt, con.name) {
                        .None -> state::error_span(c, p.span, string::join(["type ", adt.name, " has no variant \"", con.name, "\""], "")),
                        .Some(vd) -> {
                            let sub = state::param_sub_vars(adt.params, cargs);
                            if vd.is_record {
                                if !is_record {
                                    state::error_span(c, p.span, string::join([
                                        "constructor ", adt.name, ".", vd.name, " is a record variant; match it as .", vd.name, " { … }"
                                    ], ""));
                                    let _ = slice::fold(args, (), |_, a| check_pattern(c, a, state::fresh(c)));
                                } else {
                                    bind_field_pats(c, fields, vd.field_names, vd.fields, sub, string::join([adt.name, ".", vd.name], ""));
                                };
                            } else {
                                if is_record {
                                    state::error_span(c, p.span, string::join([
                                        "constructor ", adt.name, ".", vd.name, " has positional fields; match it as .", vd.name, "(...)"
                                    ], ""));
                                };
                                if slice::len(args) != slice::len(vd.fields) {
                                    state::error_span(c, p.span, string::join([
                                        "constructor pattern ", vd.name, " expects ", strconv::itoa(slice::len(vd.fields)),
                                        " field(s), found ", strconv::itoa(slice::len(args))
                                    ], ""));
                                };
                                let _ = slice::fold(args, 0, |i, sub_p| {
                                    if i < slice::len(vd.fields) {
                                        check_pattern(c, sub_p, stypes::substitute(&c.solver, vd.fields[i], sub));
                                    };
                                    i + 1
                                });
                            };
                            c.info.cons = state::set_span_pair(c.info.cons, p.span, state::ConRef { adt: adt.name, variant: vd.name });
                        }
                    }
                }
            },
            _ -> state::error_span(c, p.span, string::join([
                "constructor pattern .", con.name, " used against non-ADT type ", stypes::show(&c.solver, t)
            ], ""))
        },
        .RecordPat(fields) -> match stypes::force(&c.solver, t) {
            .Con { name: cname, args: cargs } -> match state::lookup_pair(c.records, cname) {
                .None -> state::error_span(c, p.span, string::join(["type ", cname, " is not a record"], "")),
                .Some(def) -> {
                    let names = slice::map(def.fields, |f| f.name);
                    let fts = slice::map(def.fields, |f| f.ty);
                    bind_field_pats(c, fields, names, fts, state::param_sub_vars(def.params, cargs), def.name);
                }
            },
            _ -> state::error_span(c, p.span, string::concat("record pattern used against non-record type ", stypes::show(&c.solver, t)))
        },
        .SlicePat { elems, has_rest, rest } -> {
            let elem = state::fresh(c);
            let sl_t = stypes::Type::Con { name: "Slice", args: [elem] };
            match stypes::unify(&mut c.solver, t, sl_t) {
                .Ok(_) -> (),
                .Err(_) -> state::error_span(c, p.span, string::concat("slice pattern used against non-slice type ", stypes::show(&c.solver, t)))
            };
            let _ = slice::fold(elems, (), |_, e| check_pattern(c, e, elem));
            if has_rest && rest != "" {
                state::bind(c, rest, stypes::Type::Con { name: "Slice", args: [elem] }, false);
            };
        }
    }
}

fn bind_pattern_let(c: &mut state::Checker, p: surface::Pattern, t: stypes::Type, mut_: Bool) -> Unit {
    match p.kind {
        .BindPat(name) -> state::bind(c, name, t, mut_),
        .WildcardPat -> (),
        _ -> check_pattern(c, p, t)
    }
}

fn bind_param_pattern(c: &mut state::Checker, p: surface::Pattern, t: stypes::Type) -> Unit {
    let saved = c.in_params;
    c.in_params = true;
    check_pattern(c, p, t);
    c.in_params = saved;
}

fn check_constructor_record_fields(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    sp: surface::Span,
    fields: Slice<surface::FieldInit>,
    is_record_lit: Bool,
    args: Slice<surface::Expr>,
    adt: state::ADTDef,
    vd: state::VariantDef,
    sub: Slice<(Int, stypes::Type)>
) -> Unit {
    if !is_record_lit {
        state::error_span(c, sp, string::join([
            "constructor ", adt.name, ".", vd.name, " is a record variant; construct it as ", vd.name, " { … }"
        ], ""));
        let _ = slice::fold(args, (), |_, a| { let _ = synth_expr(c, std_mods, a); });
    } else {
        let mut seen = (slice::empty() : Slice<String>);
        let _ = slice::fold(fields, (), |_, fi| {
            let (_, idx) = slice::fold(vd.field_names, (0, -1), |(i, hit), fn_| {
                if hit >= 0 { (i + 1, hit) } else if fn_ == fi.name { (i + 1, i) } else { (i + 1, -1) }
            });
            if idx < 0 {
                state::error_span(c, fi.span, string::join(["constructor ", adt.name, ".", vd.name, " has no field \"", fi.name, "\""], ""));
                match fi.value {
                    .Some(v) -> { let _ = synth_expr(c, std_mods, v); },
                    .None -> ()
                };
            } else {
                if state::has_str(seen, fi.name) {
                    state::error_span(c, fi.span, string::join(["duplicate field \"", fi.name, "\""], ""));
                };
                seen = state::add_str_unique(seen, fi.name);
                let want = stypes::substitute(&c.solver, vd.fields[idx], sub);
                match fi.value {
                    .Some(v) -> check_expr(c, std_mods, v, want),
                    .None -> match state::lookup(c, fi.name) {
                        .Some(b) -> if !coerces_to_shared_ref(c, b.ty, want) && !coerces_to_interface(c, b.ty, want) {
                            match stypes::unify(&mut c.solver, want, b.ty) {
                                .Ok(_) -> (),
                                .Err(msg) -> state::error_span(c, fi.span, msg)
                            }
                        },
                        .None -> state::error_span(c, fi.span, string::join(["undefined name \"", fi.name, "\" in field shorthand"], ""))
                    }
                };
            }
        });
        let _ = slice::fold(vd.field_names, (), |_, fn_| {
            if !state::has_str(seen, fn_) {
                state::error_span(c, sp, string::join(["missing field \"", fn_, "\" in ", adt.name, ".", vd.name], ""));
            };
        });
    }
}

fn apply_constructor(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    args_exprs: Slice<surface::Expr>,
    fields: Slice<surface::FieldInit>,
    is_record: Bool,
    adt: state::ADTDef,
    vd: state::VariantDef,
    inst_args: Option<Slice<stypes::Type>>
) -> stypes::Type {
    let args = match inst_args {
        .Some(ia) -> ia,
        .None -> slice::map(adt.params, |_| state::fresh(c))
    };
    let sub = state::param_sub_vars(adt.params, args);
    if vd.is_record {
        check_constructor_record_fields(c, std_mods, e.span, fields, is_record, args_exprs, adt, vd, sub);
    } else {
        if is_record {
            state::error_span(c, e.span, string::join([
                "constructor ", adt.name, ".", vd.name, " has positional fields; construct it as ", vd.name, "(...)"
            ], ""));
        };
        if slice::len(args_exprs) != slice::len(vd.fields) {
            state::error_span(c, e.span, string::join([
                "constructor ", adt.name, ".", vd.name, " expects ", strconv::itoa(slice::len(vd.fields)),
                " argument(s), found ", strconv::itoa(slice::len(args_exprs))
            ], ""));
        };
        check_args(c, std_mods, args_exprs, vd.fields, sub);
    };
    c.info.cons = state::set_span_pair(c.info.cons, e.span, state::ConRef { adt: adt.name, variant: vd.name });
    let t = stypes::Type::Con { name: adt.name, args };
    state::record_expr(c, e.span, t)
}

fn constructor_or_value(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    args_exprs: Slice<surface::Expr>,
    fields: Slice<surface::FieldInit>,
    is_record: Bool,
    has_parens: Bool,
    adt: state::ADTDef,
    vd: state::VariantDef
) -> stypes::Type {
    if !has_parens && slice::len(args_exprs) == 0 && !is_record && slice::len(vd.fields) > 0 {
        let targs = slice::map(adt.params, |_| state::fresh(c));
        let sub = state::param_sub_vars(adt.params, targs);
        let params = slice::map(vd.fields, |ft| stypes::substitute(&c.solver, ft, sub));
        c.info.cons = state::set_span_pair(c.info.cons, e.span, state::ConRef { adt: adt.name, variant: vd.name });
        state::record_expr(c, e.span, stypes::Type::Fn {
            params,
            result: stypes::Type::Con { name: adt.name, args: targs }
        })
    } else {
        apply_constructor(c, std_mods, e, args_exprs, fields, is_record, adt, vd, None)
    }
}

fn check_constructor_dot(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    con: surface::ConPath,
    args_exprs: Slice<surface::Expr>,
    fields: Slice<surface::FieldInit>,
    is_record: Bool,
    expected: stypes::Type
) -> Unit {
    match stypes::force(&c.solver, expected) {
        .Con { name: cname, args: cargs } -> match state::lookup_pair(c.adts, cname) {
            .None -> state::error_span(c, e.span, string::join(["type ", cname, " is not an ADT"], "")),
            .Some(adt) -> match state::find_variant(&adt, con.name) {
                .None -> state::error_span(c, e.span, string::join(["type ", adt.name, " has no variant \"", con.name, "\""], "")),
                .Some(vd) -> { let _ = apply_constructor(c, std_mods, e, args_exprs, fields, is_record, adt, vd, Some(cargs)); }
            }
        },
        _ -> state::error_span(c, e.span, string::join([
            "expected type ", stypes::show(&c.solver, expected), " is not an ADT, so .", con.name, " has no meaning here"
        ], ""))
    }
}

fn static_member_scheme(c: &state::Checker, owner: String, mi: state::MethodInfo) -> stypes::Scheme {
    let (owner_vars, _, owner_bounds) = collect::owner_params(c, owner);
    let params = if mi.recv != surface::Receiver::RecvNone {
        let self0 = stypes::Type::Con { name: owner, args: state::vars_as_types(owner_vars) };
        let self_t = if mi.recv == surface::Receiver::RecvRefMut {
            stypes::Type::Ref { mut_: true, elem: self0 }
        } else {
            self0
        };
        slice::concat([self_t], mi.params)
    } else {
        mi.params
    };
    let all_vars = slice::map(slice::concat(owner_vars, mi.tparams), |v| (v.id, v.name));
    stypes::Scheme {
        vars: all_vars,
        bounds: owner_bounds,
        ty: stypes::Type::Fn { params, result: mi.result }
    }
}

fn is_bare_type_recv(c: &state::Checker, recv: surface::Expr) -> Option<String> {
    match recv.kind {
        .Constructor { con, args, fields, is_record, has_parens: _ } -> {
            let no_ty = match con.ty { .None -> true, .Some(_) -> false };
            if no_ty && !con.leading && slice::len(args) == 0 && slice::len(fields) == 0 && !is_record {
                let is_rec = match state::lookup_pair(c.records, con.name) { .Some(_) -> true, .None -> false };
                let is_adt = match state::lookup_pair(c.adts, con.name) { .Some(_) -> true, .None -> false };
                if is_rec || is_adt { Some(con.name) } else { None }
            } else {
                None
            }
        },
        _ -> None
    }
}

fn check_ffi_args(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    sp: surface::Span,
    args: Slice<surface::Expr>,
    who: String,
    params: Slice<stypes::Type>,
    variadic: Bool
) -> Unit {
    if !variadic {
        if slice::len(args) != slice::len(params) {
            state::error_span(c, sp, string::join([
                who, " expects ", strconv::itoa(slice::len(params)), " argument(s), found ", strconv::itoa(slice::len(args))
            ], ""));
        };
        check_args(c, std_mods, args, params, slice::empty());
    } else {
        let fixed = slice::len(params) - 1;
        let elem = params[fixed];
        if slice::len(args) < fixed {
            state::error_span(c, sp, string::join([
                who, " expects at least ", strconv::itoa(fixed), " argument(s), found ", strconv::itoa(slice::len(args))
            ], ""));
        };
        let _ = slice::fold(args, 0, |i, arg| {
            if i < fixed { check_expr(c, std_mods, arg, params[i]); }
            else { check_expr(c, std_mods, arg, elem); };
            i + 1
        });
    }
}

fn synth_module_call(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    mod_name: String,
    e: surface::Expr,
    fn_name: String,
    args: Slice<surface::Expr>
) -> stypes::Type {
    if mod_name == "debug" {
        if fn_name == "print" {
            if slice::len(args) != 1 {
                state::error_span(c, e.span, string::join(["debug.print expects 1 argument, found ", strconv::itoa(slice::len(args))], ""));
            };
            let _ = slice::fold(args, (), |_, a| { let _ = synth_expr(c, std_mods, a); });
            state::record_expr(c, e.span, stypes::t_unit())
        } else if fn_name == "printf" {
            if slice::len(args) == 0 {
                state::error_span(c, e.span, "debug.printf expects a format string");
            } else {
                match args[0].kind {
                    .Literal { kind, lit } -> if kind != surface::LitKind::LitString {
                        state::error_span(c, args[0].span, "debug.printf format must be a string literal");
                    } else {
                        let holes = entail_exhaust::format_holes(lit);
                        if holes != slice::len(args) - 1 {
                            state::error_span(c, e.span, string::join([
                                "debug.printf format has ", strconv::itoa(holes),
                                " `{}` placeholder(s) but ", strconv::itoa(slice::len(args) - 1), " argument(s) were given"
                            ], ""));
                        };
                    },
                    _ -> state::error_span(c, args[0].span, "debug.printf format must be a string literal")
                };
            };
            let _ = slice::fold(args, (), |_, a| { let _ = synth_expr(c, std_mods, a); });
            state::record_expr(c, e.span, stypes::t_unit())
        } else if fn_name == "abort" {
            if slice::len(args) != 1 {
                state::error_span(c, e.span, string::join(["debug.abort expects 1 argument, found ", strconv::itoa(slice::len(args))], ""));
            } else {
                check_expr(c, std_mods, args[0], stypes::t_string());
            };
            let ft = state::fresh(c);
            state::record_expr(c, e.span, ft)
        } else {
            state::error_span(c, e.span, string::join(["module debug has no function \"", fn_name, "\""], ""));
            let _ = slice::fold(args, (), |_, a| { let _ = synth_expr(c, std_mods, a); });
            state::record_expr(c, e.span, stypes::t_unit())
        }
    } else {
        match entail_exhaust::module_fn_scheme(c, std_mods, mod_name, fn_name) {
            .None -> {
                state::error_span(c, e.span, string::join(["module ", mod_name, " has no function \"", fn_name, "\""], ""));
                state::fresh(c)
            },
            .Some(sch) -> {
                let (inst, targs) = instantiate_args(c, sch, state::diag_pos(e.span));
                if slice::len(targs) > 0 {
                    c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, targs);
                };
                match stypes::force(&c.solver, inst) {
                    .Fn { params, result } -> {
                        if slice::len(args) != slice::len(params) {
                            state::error_span(c, e.span, string::join([
                                mod_name, ".", fn_name, " expects ", strconv::itoa(slice::len(params)),
                                " argument(s), found ", strconv::itoa(slice::len(args))
                            ], ""));
                        };
                        check_args(c, std_mods, args, params, slice::empty());
                        state::record_expr(c, e.span, result)
                    },
                    _ -> state::fresh(c)
                }
            }
        }
    }
}

fn synth_method_call(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    recv: surface::Expr,
    name: String,
    args: Slice<surface::Expr>,
    path: Bool
) -> stypes::Type {
    match is_bare_type_recv(c, recv) {
        .Some(owner) -> match state::lookup_method(c, owner, name) {
            .None -> {
                state::error_span(c, e.span, string::join(["type ", owner, " has no associated function or method \"", name, "\""], ""));
                state::fresh(c)
            },
            .Some(mi) -> {
                let sch = static_member_scheme(c, owner, mi);
                let (inst, targs) = instantiate_args(c, sch, state::diag_pos(e.span));
                if slice::len(targs) > 0 {
                    c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, targs);
                };
                match stypes::force(&c.solver, inst) {
                    .Fn { params, result } -> {
                        if slice::len(args) != slice::len(params) {
                            state::error_span(c, e.span, string::join([
                                owner, ".", name, " expects ", strconv::itoa(slice::len(params)),
                                " argument(s), found ", strconv::itoa(slice::len(args))
                            ], ""));
                        };
                        check_args(c, std_mods, args, params, slice::empty());
                        state::record_expr(c, e.span, result)
                    },
                    _ -> state::fresh(c)
                }
            }
        },
        .None -> {
            let mod_dispatch = match recv.kind {
                .Ident(id_name) -> {
                    let bound = match state::lookup(c, id_name) { .Some(_) -> true, .None -> false };
                    if path || !bound {
                        if entail_exhaust::is_prelude_module(id_name) {
                            Some(synth_module_call(c, std_mods, id_name, e, name, args))
                        } else {
                            match state::lookup_pair(c.rei_modules, id_name) {
                                .Some(dep) -> {
                                    let found = slice::filter(dep.funcs, |f| f.name == name);
                                    let rty = if slice::len(found) == 0 {
                                        state::error_span(c, e.span, string::join(["module \"", dep.go_pkg_name, "\" has no exported function \"", name, "\""], ""));
                                        state::fresh(c)
                                    } else {
                                        let qsch = iface_io::import_scheme(c, state::local_type_names(&dep), dep.go_pkg_name, found[0].scheme);
                                        let (inst, targs) = instantiate_args(c, qsch, state::diag_pos(e.span));
                                        if slice::len(targs) > 0 {
                                            c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, targs);
                                        };
                                        match stypes::force(&c.solver, inst) {
                                            .Fn { params, result } -> {
                                                if slice::len(args) != slice::len(params) {
                                                    state::error_span(c, e.span, string::join([
                                                        dep.go_pkg_name, ".", name, " expects ", strconv::itoa(slice::len(params)),
                                                        " argument(s), found ", strconv::itoa(slice::len(args))
                                                    ], ""));
                                                };
                                                check_args(c, std_mods, args, params, slice::empty());
                                                state::record_expr(c, e.span, result)
                                            },
                                            _ -> state::fresh(c)
                                        }
                                    };
                                    Some(rty)
                                },
                                .None -> match state::lookup_pair(c.imports, id_name) {
                                    .Some(pkg) -> {
                                        let rty = match ffi::lookup_func(&pkg, name) {
                                            .None -> {
                                                state::error_span(c, e.span, string::join(["package \"", pkg.path, "\" has no exported function \"", name, "\""], ""));
                                                state::fresh(c)
                                            },
                                            .Some(sig) -> if sig.opaque != "" {
                                                state::error_span(c, e.span, string::join(["cannot call ", pkg.name, ".", name, ": ", sig.opaque], ""));
                                                state::fresh(c)
                                            } else {
                                                let (ps, res) = if slice::len(sig.vars) > 0 {
                                                    let sch = stypes::Scheme {
                                                        vars: sig.vars,
                                                        bounds: sig.bounds,
                                                        ty: stypes::Type::Fn { params: sig.params, result: sig.result }
                                                    };
                                                    match stypes::force(&c.solver, instantiate(c, sch, state::diag_pos(e.span))) {
                                                        .Fn { params: ip, result: ir } -> (ip, ir),
                                                        _ -> (sig.params, sig.result)
                                                    }
                                                } else {
                                                    (sig.params, sig.result)
                                                };
                                                check_ffi_args(c, std_mods, e.span, args, string::join([pkg.path, ".", name], ""), ps, sig.variadic);
                                                state::record_expr(c, e.span, res)
                                            }
                                        };
                                        Some(rty)
                                    },
                                    .None -> None
                                }
                            }
                        }
                    } else {
                        None
                    }
                },
                _ -> None
            };
            match mod_dispatch {
                .Some(rty) -> rty,
                .None -> {
                    let recv_t = stypes::force(&c.solver, synth_expr(c, std_mods, recv));
                    let check_mut_recv = |c2: &mut state::Checker, rcv: surface::Receiver| -> Unit {
                        if rcv == surface::Receiver::RecvRefMut {
                            match recv_t {
                                .Ref { mut_, elem: _ } -> if !mut_ {
                                    state::error_span(c2, e.span, string::join([
                                        "method \"", name, "\" needs `&mut self`, but the receiver is an immutable reference `",
                                        stypes::show(&c2.solver, recv_t), "`"
                                    ], ""));
                                },
                                _ -> {
                                    let (mutable, is_pl) = place_mut(c2, recv);
                                    if !is_pl || !mutable {
                                        state::error_span(c2, e.span, string::join([
                                            "method \"", name, "\" needs `&mut self`, but the receiver is not a mutable place"
                                        ], ""));
                                    };
                                }
                            };
                        };
                    };
                    let base = match recv_t {
                        .Ref { mut_: _, elem } -> stypes::force(&c.solver, elem),
                        _ -> recv_t
                    };
                    match base {
                        .Var { id, name: vname } -> {
                            let caps = option::or(state::lookup_int_pair(c.xi, id), slice::empty());
                            let found_m = slice::fold(caps, None, |hit, cap| match hit {
                                .Some(_) -> hit,
                                .None -> match stypes::force(&c.solver, cap) {
                                    .Con { name: cname, args: cargs } -> match entail_exhaust::method_set(c, cname, cargs) {
                                        .None -> None,
                                        .Some(ms) -> {
                                            let matched = slice::filter(ms, |m| m.name == name);
                                            if slice::len(matched) > 0 { Some(matched[0]) } else { None }
                                        }
                                    },
                                    _ -> None
                                }
                            });
                            match found_m {
                                .None -> {
                                    state::error_span(c, e.span, string::join([
                                        "type variable ", vname, " has no method \"", name, "\" (add a `where ", vname, ": Interface` bound that provides it)"
                                    ], ""));
                                    state::fresh(c)
                                },
                                .Some(mi) -> {
                                    check_mut_recv(c, mi.recv);
                                    if slice::len(args) != slice::len(mi.params) {
                                        state::error_span(c, e.span, string::join([
                                            "method \"", name, "\" expects ", strconv::itoa(slice::len(mi.params)),
                                            " argument(s), found ", strconv::itoa(slice::len(args))
                                        ], ""));
                                    };
                                    check_args(c, std_mods, args, mi.params, slice::empty());
                                    state::record_expr(c, e.span, mi.result)
                                }
                            }
                        },
                        .Con { name: cname, args: cargs } -> {
                            let is_ifc = match state::lookup_pair(c.ifaces, cname) { .Some(_) -> true, .None -> false };
                            if is_ifc {
                                let ms = option::or(entail_exhaust::method_set(c, cname, cargs), slice::empty());
                                let matched = slice::filter(ms, |m| m.name == name);
                                if slice::len(matched) == 0 {
                                    state::error_span(c, e.span, string::join(["type ", cname, " has no method \"", name, "\""], ""));
                                    state::fresh(c)
                                } else {
                                    let mi = matched[0];
                                    check_mut_recv(c, mi.recv);
                                    if slice::len(args) != slice::len(mi.params) {
                                        state::error_span(c, e.span, string::join([
                                            "method \"", name, "\" expects ", strconv::itoa(slice::len(mi.params)),
                                            " argument(s), found ", strconv::itoa(slice::len(args))
                                        ], ""));
                                    };
                                    check_args(c, std_mods, args, mi.params, slice::empty());
                                    state::record_expr(c, e.span, mi.result)
                                }
                            } else {
                                match state::lookup_pair(c.foreign_types, cname) {
                                    .Some(ft) -> match ffi::lookup_method(&ft, name) {
                                        .None -> {
                                            state::error_span(c, e.span, string::join(["type ", ft.name, " has no method \"", name, "\""], ""));
                                            state::fresh(c)
                                        },
                                        .Some(sig) -> if sig.opaque != "" {
                                            state::error_span(c, e.span, string::join(["cannot call ", ft.name, ".", name, ": ", sig.opaque], ""));
                                            state::fresh(c)
                                        } else {
                                            check_ffi_args(c, std_mods, e.span, args, string::join([ft.name, ".", name], ""), sig.params, sig.variadic);
                                            state::record_expr(c, e.span, sig.result)
                                        }
                                    },
                                    .None -> match state::lookup_method(c, cname, name) {
                                        .None -> {
                                            state::error_span(c, e.span, string::join(["type ", cname, " has no method \"", name, "\""], ""));
                                            state::fresh(c)
                                        },
                                        .Some(mi) -> {
                                            check_mut_recv(c, mi.recv);
                                            let base_sub = state::param_sub_vars(entail_exhaust::method_owner_params(c, cname), cargs);
                                            let sub = if slice::len(mi.tparams) > 0 {
                                                let mt_pairs = slice::map(mi.tparams, |tp| (tp.id, state::fresh(c)));
                                                let targs = slice::concat(cargs, slice::map(mt_pairs, |p| p.1));
                                                c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, targs);
                                                slice::concat(base_sub, mt_pairs)
                                            } else {
                                                base_sub
                                            };
                                            if slice::len(args) != slice::len(mi.params) {
                                                state::error_span(c, e.span, string::join([
                                                    "method \"", name, "\" expects ", strconv::itoa(slice::len(mi.params)),
                                                    " argument(s), found ", strconv::itoa(slice::len(args))
                                                ], ""));
                                            };
                                            check_args(c, std_mods, args, mi.params, sub);
                                            state::record_expr(c, e.span, stypes::substitute(&c.solver, mi.result, sub))
                                        }
                                    }
                                }
                            }
                        },
                        _ -> {
                            state::error_span(c, e.span, string::join(["type ", stypes::show(&c.solver, recv_t), " has no methods"], ""));
                            state::fresh(c)
                        }
                    }
                }
            }
        }
    }
}

fn synth_field(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    recv: surface::Expr,
    name: String,
    path: Bool
) -> stypes::Type {
    match is_bare_type_recv(c, recv) {
        .Some(owner) -> match state::lookup_method(c, owner, name) {
            .None -> {
                state::error_span(c, e.span, string::join(["type ", owner, " has no method or associated function \"", name, "\""], ""));
                state::fresh(c)
            },
            .Some(mi) -> {
                let (inst, targs) = instantiate_args(c, static_member_scheme(c, owner, mi), state::diag_pos(e.span));
                if slice::len(targs) > 0 {
                    c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, targs);
                };
                state::record_expr(c, e.span, inst)
            }
        },
        .None -> {
            let path_hit = if path {
                match recv.kind {
                    .Ident(id_name) -> match state::lookup_pair(c.rei_modules, id_name) {
                        .Some(dep) -> {
                            let found = slice::filter(dep.funcs, |f| f.name == name);
                            if slice::len(found) > 0 {
                                let qsch = iface_io::import_scheme(c, state::local_type_names(&dep), dep.go_pkg_name, found[0].scheme);
                                let (inst, targs) = instantiate_args(c, qsch, state::diag_pos(e.span));
                                if slice::len(targs) > 0 {
                                    c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, targs);
                                };
                                Some(inst)
                            } else {
                                state::error_span(c, e.span, string::join(["module \"", dep.go_pkg_name, "\" has no exported function \"", name, "\""], ""));
                                Some(state::fresh(c))
                            }
                        },
                        .None -> if entail_exhaust::is_prelude_module(id_name) {
                            match entail_exhaust::module_fn_scheme(c, std_mods, id_name, name) {
                                .Some(sch) -> {
                                    let (inst, targs) = instantiate_args(c, sch, state::diag_pos(e.span));
                                    if slice::len(targs) > 0 {
                                        c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, targs);
                                    };
                                    Some(inst)
                                },
                                .None -> None
                            }
                        } else {
                            match state::lookup_pair(c.imports, id_name) {
                                .Some(pkg) -> match ffi::lookup_value(&pkg, name) {
                                    .Some(vs) -> Some(vs.ty),
                                    .None -> {
                                        state::error_span(c, e.span, string::join([
                                            "package \"", pkg.path, "\" has no exported value \"", name, "\" (or its type is unsupported)"
                                        ], ""));
                                        Some(state::fresh(c))
                                    }
                                },
                                .None -> None
                            }
                        }
                    },
                    _ -> None
                }
            } else {
                match recv.kind {
                    .Ident(id_name) -> match state::lookup(c, id_name) {
                        .Some(_) -> None,
                        .None -> match state::lookup_pair(c.imports, id_name) {
                            .Some(pkg) -> match ffi::lookup_value(&pkg, name) {
                                .Some(vs) -> Some(vs.ty),
                                .None -> {
                                    state::error_span(c, e.span, string::join([
                                        "package \"", pkg.path, "\" has no exported value \"", name, "\" (or its type is unsupported)"
                                    ], ""));
                                    Some(state::fresh(c))
                                }
                            },
                            .None -> None
                        }
                    },
                    _ -> None
                }
            };
            match path_hit {
                .Some(res_ty) -> res_ty,
                .None -> {
                    let rt0 = stypes::force(&c.solver, synth_expr(c, std_mods, recv));
                    let rt = match rt0 {
                        .Ref { mut_: _, elem } -> stypes::force(&c.solver, elem),
                        _ -> rt0
                    };
                    match rt {
                        .Con { name: cname, args: cargs } -> match state::lookup_pair(c.records, cname) {
                            .Some(def) -> match state::find_field(&def, name) {
                                .Some(fd) -> stypes::substitute(&c.solver, fd.ty, state::param_sub_vars(def.params, cargs)),
                                .None -> {
                                    state::error_span(c, e.span, string::join(["record ", cname, " has no field \"", name, "\""], ""));
                                    state::fresh(c)
                                }
                            },
                            .None -> match state::lookup_pair(c.foreign_types, cname) {
                                .Some(ft) -> if ft.is_struct {
                                    match ffi::lookup_field(&ft, name) {
                                        .Some(ff) -> ff.ty,
                                        .None -> {
                                            state::error_span(c, e.span, string::join([cname, " has no field \"", name, "\""], ""));
                                            state::fresh(c)
                                        }
                                    }
                                } else {
                                    state::error_span(c, e.span, string::join(["type ", cname, " has no fields"], ""));
                                    state::fresh(c)
                                },
                                .None -> {
                                    state::error_span(c, e.span, string::join(["type ", cname, " has no fields"], ""));
                                    state::fresh(c)
                                }
                            }
                        },
                        _ -> {
                            state::error_span(c, e.span, string::join(["cannot access field \"", name, "\" on non-record type ", stypes::show(&c.solver, rt)], ""));
                            state::fresh(c)
                        }
                    }
                }
            }
        }
    }
}

fn check_one_field_init(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    fi: surface::FieldInit,
    def: state::RecordDef,
    sub: Slice<(Int, stypes::Type)>
) -> Unit {
    match state::find_field(&def, fi.name) {
        .None -> state::error_span(c, fi.span, string::join(["record ", def.name, " has no field \"", fi.name, "\""], "")),
        .Some(fd) -> {
            let want = stypes::substitute(&c.solver, fd.ty, sub);
            match fi.value {
                .Some(v) -> check_expr(c, std_mods, v, want),
                .None -> match state::lookup(c, fi.name) {
                    .Some(b) -> match stypes::unify(&mut c.solver, want, b.ty) {
                        .Ok(_) -> (),
                        .Err(msg) -> state::error_span(c, fi.span, msg)
                    },
                    .None -> state::error_span(c, fi.span, string::join(["undefined name \"", fi.name, "\" in field shorthand"], ""))
                }
            };
        }
    }
}

fn synth_foreign_record_lit(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    fields: Slice<surface::FieldInit>,
    ft: ffi::ForeignType
) -> stypes::Type {
    let mut seen = (slice::empty() : Slice<String>);
    let _ = slice::fold(fields, (), |_, fi| {
        match ffi::lookup_field(&ft, fi.name) {
            .None -> state::error_span(c, fi.span, string::join([ft.name, " has no field \"", fi.name, "\""], "")),
            .Some(ff) -> {
                if state::has_str(seen, fi.name) {
                    state::error_span(c, fi.span, string::join(["duplicate field \"", fi.name, "\" in ", ft.name, " literal"], ""));
                };
                seen = state::add_str_unique(seen, fi.name);
                match fi.value {
                    .Some(v) -> check_expr(c, std_mods, v, ff.ty),
                    .None -> match state::lookup(c, fi.name) {
                        .Some(b) -> if !coerces_to_shared_ref(c, b.ty, ff.ty) && !coerces_to_interface(c, b.ty, ff.ty) {
                            match stypes::unify(&mut c.solver, ff.ty, b.ty) {
                                .Ok(_) -> (),
                                .Err(msg) -> state::error_span(c, fi.span, msg)
                            }
                        },
                        .None -> state::error_span(c, fi.span, string::join(["undefined name \"", fi.name, "\" in field shorthand"], ""))
                    }
                };
            }
        }
    });
    stypes::base(ft.name)
}

fn pipe_desugar(c: &mut state::Checker, sp: surface::Span, left: surface::Expr, right: surface::Expr) -> surface::Expr {
    let syn_sp = state::fresh_synth_span(c, sp);
    match right.kind {
        .Call { callee, args } -> surface::Expr { span: syn_sp, kind: surface::ExprKind::Call { callee, args: slice::concat([left], args) } },
        .MethodCall { recv, name, args, path } -> surface::Expr { span: syn_sp, kind: surface::ExprKind::MethodCall { recv, name, args: slice::concat([left], args), path } },
        .FieldAccess { recv, name, path } -> surface::Expr { span: syn_sp, kind: surface::ExprKind::MethodCall { recv, name, args: [left], path } },
        _ -> surface::Expr { span: syn_sp, kind: surface::ExprKind::Call { callee: right, args: [left] } }
    }
}

fn elaborate_use_expr(
    c: &mut state::Checker,
    u_span: surface::Span,
    pats: Slice<surface::Pattern>,
    call: surface::Expr,
    rest: Slice<surface::Stmt>,
    has_value: Bool
) -> surface::Expr {
    let cont_sp = state::fresh_synth_span(c, u_span);
    let cont = surface::Block { span: cont_sp, stmts: rest, has_value };
    let body_expr = surface::Expr { span: state::fresh_synth_span(c, u_span), kind: surface::ExprKind::BlockExpr(cont) };
    let cps = slice::map(pats, |p| surface::ClosureParam { span: p.span, pat: p, ty: None });
    let closure = surface::Expr {
        span: state::fresh_synth_span(c, u_span),
        kind: surface::ExprKind::Closure { params: cps, result: None, body: body_expr }
    };
    let call_sp = state::fresh_synth_span(c, u_span);
    let desugared = match call.kind {
        .Call { callee, args } -> surface::Expr { span: call_sp, kind: surface::ExprKind::Call { callee, args: slice::append(args, closure) } },
        .MethodCall { recv, name, args, path } -> surface::Expr { span: call_sp, kind: surface::ExprKind::MethodCall { recv, name, args: slice::append(args, closure), path } },
        .FieldAccess { recv, name, path } -> surface::Expr { span: call_sp, kind: surface::ExprKind::MethodCall { recv, name, args: [closure], path } },
        _ -> surface::Expr { span: call_sp, kind: surface::ExprKind::Call { callee: call, args: [closure] } }
    };
    c.info.uses = state::set_span_pair(c.info.uses, u_span, desugared);
    desugared
}

fn is_numeric_lit_expr(e: surface::Expr) -> Bool {
    match e.kind {
        .Literal { kind, lit: _ } -> kind == surface::LitKind::LitInt || kind == surface::LitKind::LitFloat,
        _ -> false
    }
}

fn synth_operands(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    left: surface::Expr,
    right: surface::Expr
) -> stypes::Type {
    if is_numeric_lit_expr(left) {
        let rt = synth_expr(c, std_mods, right);
        check_expr(c, std_mods, left, rt);
        rt
    } else {
        let lt = synth_expr(c, std_mods, left);
        check_expr(c, std_mods, right, lt);
        lt
    }
}

fn require_numeric(c: &mut state::Checker, sp: surface::Span, raw_t: stypes::Type) -> Unit {
    let t = stypes::force(&c.solver, raw_t);
    if !is_integral_type(c, t) && !is_floating_type(c, t) {
        let ts = stypes::show(&c.solver, t);
        match t {
            .Var { id: _, name: _ } | .Meta(_) -> state::error_span(c, sp, string::join([
                "arithmetic is not available on a generic type \"", ts, "\"; use a concrete numeric type"
            ], "")),
            _ -> state::error_span(c, sp, string::concat("arithmetic requires a numeric type, found ", ts))
        };
    };
}

fn require_integral(c: &mut state::Checker, sp: surface::Span, raw_t: stypes::Type) -> Unit {
    let t = stypes::force(&c.solver, raw_t);
    if !is_integral_type(c, t) {
        let ts = stypes::show(&c.solver, t);
        match t {
            .Var { id: _, name: _ } | .Meta(_) -> state::error_span(c, sp, string::join([
                "bitwise operators are not available on a generic type \"", ts, "\"; use a concrete integer type"
            ], "")),
            _ -> state::error_span(c, sp, string::concat("bitwise operators require an integer type, found ", ts))
        };
    };
}

fn synth_binary(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    op: surface::BinOp,
    left: surface::Expr,
    right: surface::Expr
) -> stypes::Type {
    match op {
        .Add | .Sub | .Mul | .Quo | .Rem -> {
            let t = synth_operands(c, std_mods, left, right);
            require_numeric(c, e.span, t);
            t
        },
        .BitAnd | .BitOr | .BitXor | .Shl | .Shr -> {
            let t = synth_operands(c, std_mods, left, right);
            require_integral(c, e.span, t);
            t
        },
        .Eq | .Ne -> {
            let t = synth_operands(c, std_mods, left, right);
            c.obligs = slice::append(c.obligs, state::Obligation {
                ty: t, cap: stypes::base("Comparable"), pos: state::diag_pos(e.span)
            });
            stypes::t_bool()
        },
        .Lt | .Gt | .Le | .Ge -> {
            let t = synth_operands(c, std_mods, left, right);
            c.obligs = slice::append(c.obligs, state::Obligation {
                ty: t, cap: stypes::base("Ord"), pos: state::diag_pos(e.span)
            });
            stypes::t_bool()
        },
        .And | .Or -> {
            check_expr(c, std_mods, left, stypes::t_bool());
            check_expr(c, std_mods, right, stypes::t_bool());
            stypes::t_bool()
        },
        .Dollar -> {
            let call = surface::Expr {
                span: state::fresh_synth_span(c, e.span),
                kind: surface::ExprKind::Call { callee: left, args: [right] }
            };
            c.info.apps = state::set_span_pair(c.info.apps, e.span, call);
            synth_expr(c, std_mods, call)
        },
        .PipeOp -> {
            let eff = pipe_desugar(c, e.span, left, right);
            c.info.pipes = state::set_span_pair(c.info.pipes, e.span, eff);
            synth_expr(c, std_mods, eff)
        }
    }
}

fn check_if(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    head: surface::IfHead,
    then_: surface::Block,
    else_: Option<surface::Expr>,
    expected: stypes::Type
) -> Unit {
    match head {
        .IfLet { pat, expr } -> {
            let st = synth_expr(c, std_mods, expr);
            state::push_scope(c);
            check_pattern(c, pat, st);
            check_block(c, std_mods, then_, expected);
            state::pop_scope(c);
        },
        .IfCond(cond) -> {
            check_expr(c, std_mods, cond, stypes::t_bool());
            check_block(c, std_mods, then_, expected);
        }
    };
    match else_ {
        .Some(el) -> check_expr(c, std_mods, el, expected),
        .None -> match stypes::unify(&mut c.solver, expected, stypes::t_unit()) {
            .Ok(_) -> (),
            .Err(_) -> state::error_span(c, e.span, string::join([
                "`if` without `else` has type Unit, but ", stypes::show(&c.solver, expected), " was expected"
            ], ""))
        }
    };
    let _ = state::record_expr(c, e.span, expected);
}

fn check_match(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    scrutinee: surface::Expr,
    arms: Slice<surface::MatchArm>,
    expected: stypes::Type
) -> Unit {
    let st = synth_expr(c, std_mods, scrutinee);
    let _ = slice::fold(arms, (), |_, arm| {
        state::push_scope(c);
        check_pattern(c, arm.pat, st);
        match arm.guard {
            .Some(g) -> check_expr(c, std_mods, g, stypes::t_bool()),
            .None -> ()
        };
        check_expr(c, std_mods, arm.body, expected);
        state::pop_scope(c);
    });
    c.exhaust_obligs = slice::append(c.exhaust_obligs, state::ExhaustObligation { expr: e, scrut_ty: st });
    let _ = state::record_expr(c, e.span, expected);
}

fn check_closure(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    params: Slice<surface::ClosureParam>,
    body: surface::Expr,
    expected: stypes::Type
) -> Unit {
    match stypes::force(&c.solver, expected) {
        .Fn { params: fn_ps, result: fn_res } -> {
            if slice::len(params) != slice::len(fn_ps) {
                state::error_span(c, e.span, string::join([
                    "closure takes ", strconv::itoa(slice::len(params)),
                    " parameter(s), but ", strconv::itoa(slice::len(fn_ps)), " were expected"
                ], ""));
            };
            state::push_scope(c);
            let _ = slice::fold(params, 0, |i, cp| {
                let pt = if i < slice::len(fn_ps) { fn_ps[i] } else { state::fresh(c) };
                match cp.ty {
                    .Some(ann) -> {
                        let rt = collect::resolve_type(c, ann);
                        match stypes::unify(&mut c.solver, rt, pt) {
                            .Ok(_) -> (),
                            .Err(msg) -> state::error_span(c, cp.pat.span, msg)
                        };
                    },
                    .None -> ()
                };
                bind_param_pattern(c, cp.pat, pt);
                i + 1
            });
            check_expr(c, std_mods, body, fn_res);
            state::pop_scope(c);
            let _ = state::record_expr(c, e.span, stypes::Type::Fn { params: fn_ps, result: fn_res });
        },
        _ -> {
            state::error_span(c, e.span, string::join([
                "a closure was used where a ", stypes::show(&c.solver, expected), " was expected"
            ], ""));
            state::push_scope(c);
            let _ = slice::fold(params, (), |_, cp| check_pattern(c, cp.pat, state::fresh(c)));
            let _ = synth_expr(c, std_mods, body);
            state::pop_scope(c);
        }
    }
}

fn synth_closure(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    params: Slice<surface::ClosureParam>,
    result_ann: Option<surface::TypeExpr>,
    body: surface::Expr
) -> stypes::Type {
    let unannotated = slice::filter(params, |cp| match cp.ty { .None -> true, .Some(_) -> false });
    if slice::len(unannotated) > 0 {
        state::error_span(c, e.span, "cannot infer the type of this closure parameter; add an annotation or use it where a function type is expected");
        state::fresh(c)
    } else {
        state::push_scope(c);
        let pts = slice::map(params, |cp| {
            let pt = match cp.ty {
                .Some(ann) -> collect::resolve_type(c, ann),
                .None -> state::fresh(c)
            };
            bind_param_pattern(c, cp.pat, pt);
            pt
        });
        let rty = match result_ann {
            .Some(rann) -> {
                let rt = collect::resolve_type(c, rann);
                check_expr(c, std_mods, body, rt);
                rt
            },
            .None -> synth_expr(c, std_mods, body)
        };
        state::pop_scope(c);
        state::record_expr(c, e.span, stypes::Type::Fn { params: pts, result: rty })
    }
}

fn thread_stmt(c: &mut state::Checker, std_mods: Slice<(String, iface::Module)>, s: surface::Stmt) -> Unit {
    match s.kind {
        .LetStmt { mut_, pat, ty, init } -> {
            let t = match ty {
                .Some(ann) -> {
                    let rt = collect::resolve_type(c, ann);
                    check_expr(c, std_mods, init, rt);
                    rt
                },
                .None -> synth_expr(c, std_mods, init)
            };
            bind_pattern_let(c, pat, t, mut_);
        },
        .ExprStmt(x) -> { let _ = synth_expr(c, std_mods, x); },
        .BlockStmt(b) -> { let _ = synth_block(c, std_mods, b); },
        .AssignStmt { lvalue, op: _, value } -> {
            let lt = synth_expr(c, std_mods, lvalue);
            let (mutable, is_pl) = place_mut(c, lvalue);
            if !is_pl {
                state::error_span(c, s.span, "the left-hand side of an assignment must be an assignable place");
            } else if !mutable {
                state::error_span(c, s.span, "cannot assign to an immutable location (declare the binding `let mut`, or assign through a `&mut`)");
            };
            check_expr(c, std_mods, value, lt);
        },
        .UseStmt { pats: _, call: _ } -> state::error_span(c, s.span, "`use` cannot be the last statement of a block (it has no continuation)")
    }
}

fn check_block_loop(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    b: surface::Block,
    idx: Int,
    expected: stypes::Type
) -> Bool {
    let n = slice::len(b.stmts);
    if idx >= n {
        false
    } else {
        let s = b.stmts[idx];
        match s.kind {
            .UseStmt { pats, call } -> {
                let rest = b.stmts[idx + 1..];
                if slice::len(rest) == 0 {
                    state::error_span(c, s.span, "`use` cannot be the last statement of a block (it has no continuation)");
                } else {
                    let call_e = elaborate_use_expr(c, s.span, pats, call, rest, b.has_value);
                    check_expr(c, std_mods, call_e, expected);
                };
                true
            },
            _ -> if idx == n - 1 && b.has_value {
                match s.kind {
                    .ExprStmt(x) -> check_expr(c, std_mods, x, expected),
                    _ -> thread_stmt(c, std_mods, s)
                };
                false
            } else {
                thread_stmt(c, std_mods, s);
                check_block_loop(c, std_mods, b, idx + 1, expected)
            }
        }
    }
}

pub fn check_block(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    b: surface::Block,
    expected: stypes::Type
) -> Unit {
    state::push_scope(c);
    let used_tail = check_block_loop(c, std_mods, b, 0, expected);
    state::pop_scope(c);
    if !used_tail && !b.has_value {
        match stypes::unify(&mut c.solver, expected, stypes::t_unit()) {
            .Ok(_) -> (),
            .Err(_) -> state::error_span(c, b.span, string::join([
                "block with no final expression has type Unit, but ", stypes::show(&c.solver, expected), " was expected"
            ], ""))
        };
    };
    let _ = state::record_expr(c, b.span, expected);
}

fn synth_block_loop(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    b: surface::Block,
    idx: Int
) -> stypes::Type {
    let n = slice::len(b.stmts);
    if idx >= n {
        stypes::t_unit()
    } else {
        let s = b.stmts[idx];
        match s.kind {
            .UseStmt { pats, call } -> {
                let rest = b.stmts[idx + 1..];
                if slice::len(rest) == 0 {
                    state::error_span(c, s.span, "`use` cannot be the last statement of a block (it has no continuation)");
                    state::fresh(c)
                } else {
                    let call_e = elaborate_use_expr(c, s.span, pats, call, rest, b.has_value);
                    synth_expr(c, std_mods, call_e)
                }
            },
            _ -> if idx == n - 1 && b.has_value {
                match s.kind {
                    .ExprStmt(x) -> synth_expr(c, std_mods, x),
                    _ -> {
                        thread_stmt(c, std_mods, s);
                        stypes::t_unit()
                    }
                }
            } else {
                thread_stmt(c, std_mods, s);
                synth_block_loop(c, std_mods, b, idx + 1)
            }
        }
    }
}

pub fn synth_block(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    b: surface::Block
) -> stypes::Type {
    state::push_scope(c);
    let res = synth_block_loop(c, std_mods, b, 0);
    state::pop_scope(c);
    state::record_expr(c, b.span, res)
}

pub fn check_expr(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr,
    expected: stypes::Type
) -> Unit {
    let handled = match e.kind {
        .BlockExpr(b) -> {
            check_block(c, std_mods, b, expected);
            let _ = state::record_expr(c, e.span, expected);
            true
        },
        .MatchExpr { scrutinee, arms } -> {
            check_match(c, std_mods, e, scrutinee, arms, expected);
            true
        },
        .IfExpr { head, then_, else_ } -> {
            check_if(c, std_mods, e, head, then_, else_, expected);
            true
        },
        .Closure { params, result: _, body } -> {
            check_closure(c, std_mods, e, params, body, expected);
            true
        },
        .UnsafeExpr(body) -> {
            check_block(c, std_mods, body, expected);
            let _ = state::record_expr(c, e.span, expected);
            true
        },
        .SliceLit { elems, tail } -> match stypes::force(&c.solver, expected) {
            .Con { name, args } -> if name == "Slice" && slice::len(args) == 1 {
                let elem = args[0];
                let _ = slice::fold(elems, (), |_, el| check_expr(c, std_mods, el, elem));
                match tail {
                    .Some(t) -> check_expr(c, std_mods, t, stypes::Type::Con { name: "Slice", args: [elem] }),
                    .None -> ()
                };
                let _ = state::record_expr(c, e.span, stypes::Type::Con { name: "Slice", args: [elem] });
                true
            } else {
                false
            },
            _ -> false
        },
        .Literal { kind, lit: _ } -> if numeric_lit_fits(c, kind, expected) {
            let ft = stypes::force(&c.solver, expected);
            let _ = state::record_expr(c, e.span, ft);
            true
        } else {
            false
        },
        .Constructor { con, args, fields, is_record, has_parens } -> if con.leading {
            check_constructor_dot(c, std_mods, e, con, args, fields, is_record, expected);
            true
        } else {
            let adt_hit = match con.ty {
                .None -> match entail_exhaust::bare_constructor(con.name) {
                    .Some((adt_name, var_name)) -> match state::lookup_pair(c.adts, adt_name) {
                        .Some(adt) -> match state::find_variant(&adt, var_name) {
                            .Some(vd) -> Some((adt, vd)),
                            .None -> None
                        },
                        .None -> None
                    },
                    .None -> None
                },
                .Some(tn) -> match state::lookup_pair(c.adts, adt_key(c, tn)) {
                    .Some(adt) -> match state::find_variant(&adt, con.name) {
                        .Some(vd) -> Some((adt, vd)),
                        .None -> None
                    },
                    .None -> None
                }
            };
            match adt_hit {
                .None -> false,
                .Some((adt, vd)) -> match stypes::force(&c.solver, expected) {
                    .Con { name: cname, args: cargs } -> if cname == adt.name && (has_parens || slice::len(args) > 0 || is_record || slice::len(vd.fields) == 0) {
                        let _ = apply_constructor(c, std_mods, e, args, fields, is_record, adt, vd, Some(cargs));
                        true
                    } else {
                        false
                    },
                    _ -> false
                }
            }
        },
        _ -> false
    };
    if !handled {
        let got = synth_expr(c, std_mods, e);
        if !coerces_to_shared_ref(c, got, expected) && !coerces_to_interface(c, got, expected) {
            match stypes::unify(&mut c.solver, expected, got) {
                .Ok(_) -> (),
                .Err(msg) -> state::error_span(c, e.span, msg)
            };
        };
    };
}

pub fn synth_expr(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    e: surface::Expr
) -> stypes::Type {
    match e.kind {
        .Literal { kind, lit: _ } -> state::record_expr(c, e.span, lit_type(kind)),
        .Ident(name) -> {
            let t = match state::lookup(c, name) {
                .Some(b) -> {
                    let k = if b.param { state::IdentKind::IdentParam } else { state::IdentKind::IdentLocal };
                    c.info.idents = state::set_span_pair(c.info.idents, e.span, k);
                    b.ty
                },
                .None -> match state::lookup_pair(c.sigma, name) {
                    .Some(sch) -> {
                        c.info.idents = state::set_span_pair(c.info.idents, e.span, state::IdentKind::IdentFunc);
                        let (inst, args) = instantiate_args(c, sch, state::diag_pos(e.span));
                        if slice::len(args) > 0 {
                            c.info.call_type_args = state::set_span_pair(c.info.call_type_args, e.span, args);
                        };
                        inst
                    },
                    .None -> match builtin_scheme(name) {
                        .Some(bsch) -> {
                            c.info.idents = state::set_span_pair(c.info.idents, e.span, state::IdentKind::IdentBuiltin);
                            instantiate(c, bsch, state::diag_pos(e.span))
                        },
                        .None -> {
                            state::error_span(c, e.span, string::join(["undefined name \"", name, "\""], ""));
                            state::fresh(c)
                        }
                    }
                }
            };
            state::record_expr(c, e.span, t)
        },
        .Paren(x) -> {
            let xt = synth_expr(c, std_mods, x);
            state::record_expr(c, e.span, xt)
        },
        .Ascription { x, ty } -> {
            let rt = collect::resolve_type(c, ty);
            check_expr(c, std_mods, x, rt);
            state::record_expr(c, e.span, rt)
        },
        .Downcast { ty, x } -> {
            check_expr(c, std_mods, x, stypes::t_dynamic());
            let rt = collect::resolve_type(c, ty);
            state::record_expr(c, e.span, stypes::Type::Con { name: "Option", args: [rt] })
        },
        .Call { callee, args } -> {
            let ft = stypes::force(&c.solver, synth_expr(c, std_mods, callee));
            let res = match ft {
                .Fn { params, result } -> {
                    if slice::len(args) != slice::len(params) {
                        state::error_span(c, e.span, string::join([
                            "wrong number of arguments: expected ", strconv::itoa(slice::len(params)),
                            ", found ", strconv::itoa(slice::len(args))
                        ], ""));
                    };
                    check_args(c, std_mods, args, params, slice::empty());
                    result
                },
                _ -> {
                    state::error_span(c, callee.span, string::join(["this value is not callable (type ", stypes::show(&c.solver, ft), ")"], ""));
                    state::fresh(c)
                }
            };
            state::record_expr(c, e.span, res)
        },
        .Binary { op, left, right } -> {
            let bt = synth_binary(c, std_mods, e, op, left, right);
            state::record_expr(c, e.span, bt)
        },
        .Unary { op, mut_, x } -> {
            let ut = match op {
                .Neg -> {
                    let t = synth_expr(c, std_mods, x);
                    require_numeric(c, e.span, t);
                    t
                },
                .Not -> {
                    check_expr(c, std_mods, x, stypes::t_bool());
                    stypes::t_bool()
                },
                .Deref -> {
                    let t = stypes::force(&c.solver, synth_expr(c, std_mods, x));
                    match t {
                        .Ref { mut_: _, elem } -> elem,
                        _ -> {
                            state::error_span(c, e.span, string::join(["cannot dereference a non-reference (type ", stypes::show(&c.solver, t), ")"], ""));
                            state::fresh(c)
                        }
                    }
                },
                .Ref -> {
                    let et = synth_expr(c, std_mods, x);
                    if mut_ {
                        let (mutable, is_pl) = place_mut(c, x);
                        if !is_pl || !mutable {
                            state::error_span(c, e.span, "`&mut` requires a mutable place (a `let mut` binding or a field/deref of one)");
                        };
                    };
                    stypes::Type::Ref { mut_, elem: et }
                }
            };
            state::record_expr(c, e.span, ut)
        },
        .BlockExpr(b) -> {
            let bt = synth_block(c, std_mods, b);
            state::record_expr(c, e.span, bt)
        },
        .FieldAccess { recv, name, path } -> {
            let ft = synth_field(c, std_mods, e, recv, name, path);
            state::record_expr(c, e.span, ft)
        },
        .RecordLit { ty, fields } -> {
            let key = record_key(c, ty);
            let rty = match state::lookup_pair(c.records, key) {
                .Some(def) -> {
                    let args = slice::map(def.params, |_| state::fresh(c));
                    let sub = state::param_sub_vars(def.params, args);
                    let mut seen = (slice::empty() : Slice<String>);
                    let _ = slice::fold(fields, (), |_, fi| {
                        seen = state::add_str_unique(seen, fi.name);
                        check_one_field_init(c, std_mods, fi, def, sub);
                    });
                    let _ = slice::fold(def.fields, (), |_, f| {
                        if !state::has_str(seen, f.name) {
                            state::error_span(c, e.span, string::join(["missing field \"", f.name, "\" in ", def.name, " literal"], ""));
                        };
                    });
                    stypes::Type::Con { name: def.name, args }
                },
                .None -> match foreign_struct(c, ty) {
                    .Some(ft) -> synth_foreign_record_lit(c, std_mods, fields, ft),
                    .None -> {
                        state::error_span(c, e.span, string::join(["unknown record type \"", key, "\""], ""));
                        state::fresh(c)
                    }
                }
            };
            state::record_expr(c, e.span, rty)
        },
        .RecordUpd { base, fields } -> {
            let bt = stypes::force(&c.solver, synth_expr(c, std_mods, base));
            match bt {
                .Con { name, args } -> match state::lookup_pair(c.records, name) {
                    .Some(def) -> {
                        let sub = state::param_sub_vars(def.params, args);
                        let _ = slice::fold(fields, (), |_, fi| check_one_field_init(c, std_mods, fi, def, sub));
                    },
                    .None -> state::error_span(c, e.span, string::join(["type ", name, " is not a record"], ""))
                },
                _ -> state::error_span(c, base.span, string::join(["record update requires a record, found ", stypes::show(&c.solver, bt)], ""))
            };
            state::record_expr(c, e.span, bt)
        },
        .Constructor { con, args, fields, is_record, has_parens } -> if con.leading {
            state::error_span(c, e.span, string::join([
                "cannot infer the type of constructor .", con.name, "; supply an expected type (e.g. an annotation)"
            ], ""));
            state::fresh(c)
        } else {
            match con.ty {
                .None -> match entail_exhaust::bare_constructor(con.name) {
                    .Some((adt_name, var_name)) -> match state::lookup_pair(c.adts, adt_name) {
                        .Some(adt) -> match state::find_variant(&adt, var_name) {
                            .Some(vd) -> constructor_or_value(c, std_mods, e, args, fields, is_record, has_parens, adt, vd),
                            .None -> state::fresh(c)
                        },
                        .None -> state::fresh(c)
                    },
                    .None -> {
                        state::error_span(c, e.span, string::join([
                            "unknown constructor ", con.name, " (bare constructors are reserved for the prelude; write Type.", con.name, ")"
                        ], ""));
                        state::fresh(c)
                    }
                },
                .Some(tn) -> match state::lookup_pair(c.adts, adt_key(c, tn)) {
                    .None -> {
                        state::error_span(c, e.span, string::join(["unknown type \"", tn.name, "\""], ""));
                        state::fresh(c)
                    },
                    .Some(adt) -> match state::find_variant(&adt, con.name) {
                        .None -> {
                            state::error_span(c, e.span, string::join(["type ", adt.name, " has no variant \"", con.name, "\""], ""));
                            state::fresh(c)
                        },
                        .Some(vd) -> constructor_or_value(c, std_mods, e, args, fields, is_record, has_parens, adt, vd)
                    }
                }
            }
        },
        .MatchExpr { scrutinee, arms } -> {
            let rt = state::fresh(c);
            check_match(c, std_mods, e, scrutinee, arms, rt);
            rt
        },
        .IfExpr { head, then_, else_ } -> {
            let rt = state::fresh(c);
            check_if(c, std_mods, e, head, then_, else_, rt);
            rt
        },
        .Pipe { left, right } -> {
            let eff = pipe_desugar(c, e.span, left, right);
            c.info.pipes = state::set_span_pair(c.info.pipes, e.span, eff);
            let pt = synth_expr(c, std_mods, eff);
            state::record_expr(c, e.span, pt)
        },
        .MethodCall { recv, name, args, path } -> synth_method_call(c, std_mods, e, recv, name, args, path),
        .Closure { params, result, body } -> synth_closure(c, std_mods, e, params, result, body),
        .TupleLit(elems) -> {
            let ts = slice::map(elems, |el| synth_expr(c, std_mods, el));
            state::record_expr(c, e.span, stypes::Type::Tuple(ts))
        },
        .TupleField { recv, index } -> {
            let t0 = stypes::force(&c.solver, synth_expr(c, std_mods, recv));
            let t = match t0 {
                .Ref { mut_: _, elem } -> stypes::force(&c.solver, elem),
                _ -> t0
            };
            match t {
                .Tuple(ts) -> if index >= 0 && index < slice::len(ts) {
                    state::record_expr(c, e.span, ts[index])
                } else {
                    state::error_span(c, e.span, string::join([
                        "tuple index .", strconv::itoa(index), " is not valid for type ", stypes::show(&c.solver, t)
                    ], ""));
                    state::fresh(c)
                },
                _ -> {
                    state::error_span(c, e.span, string::join([
                        "tuple index .", strconv::itoa(index), " is not valid for type ", stypes::show(&c.solver, t)
                    ], ""));
                    state::fresh(c)
                }
            }
        },
        .SliceLit { elems, tail } -> {
            let elem = state::fresh(c);
            let _ = slice::fold(elems, (), |_, el| check_expr(c, std_mods, el, elem));
            match tail {
                .Some(t) -> check_expr(c, std_mods, t, stypes::Type::Con { name: "Slice", args: [elem] }),
                .None -> ()
            };
            state::record_expr(c, e.span, stypes::Type::Con { name: "Slice", args: [elem] })
        },
        .Index { recv, index } -> {
            let r0 = stypes::force(&c.solver, synth_expr(c, std_mods, recv));
            let r = match r0 {
                .Ref { mut_: _, elem } -> stypes::force(&c.solver, elem),
                _ -> r0
            };
            match r {
                .Con { name, args } -> if name == "Slice" && slice::len(args) == 1 {
                    check_expr(c, std_mods, index, stypes::t_int());
                    state::record_expr(c, e.span, args[0])
                } else if name == "Map" && slice::len(args) == 2 {
                    check_expr(c, std_mods, index, args[0]);
                    state::record_expr(c, e.span, args[1])
                } else {
                    state::error_span(c, e.span, string::concat("cannot index a value of type ", stypes::show(&c.solver, r)));
                    state::fresh(c)
                },
                _ -> {
                    state::error_span(c, e.span, string::concat("cannot index a value of type ", stypes::show(&c.solver, r)));
                    state::fresh(c)
                }
            }
        },
        .SliceExpr { recv, low, high, inclusive: _ } -> {
            let r0 = stypes::force(&c.solver, synth_expr(c, std_mods, recv));
            let r = match r0 {
                .Ref { mut_: _, elem } -> stypes::force(&c.solver, elem),
                _ -> r0
            };
            match r {
                .Con { name, args } -> if name == "Slice" {
                    match low { .Some(l) -> check_expr(c, std_mods, l, stypes::t_int()), .None -> () };
                    match high { .Some(h) -> check_expr(c, std_mods, h, stypes::t_int()), .None -> () };
                    state::record_expr(c, e.span, stypes::Type::Con { name, args })
                } else {
                    state::error_span(c, e.span, string::join([
                        "cannot range-slice a value of type ", stypes::show(&c.solver, r), " (only Slice supports `[a..b]`)"
                    ], ""));
                    state::fresh(c)
                },
                _ -> {
                    state::error_span(c, e.span, string::join([
                        "cannot range-slice a value of type ", stypes::show(&c.solver, r), " (only Slice supports `[a..b]`)"
                    ], ""));
                    state::fresh(c)
                }
            }
        },
        .UnsafeExpr(body) -> {
            let bt = synth_block(c, std_mods, body);
            state::record_expr(c, e.span, bt)
        }
    }
}

fn discharge_obligations(c: &mut state::Checker, start: Int) -> Unit {
    let pending = c.obligs[start..];
    c.obligs = c.obligs[..start];
    let _ = slice::fold(pending, (), |_, o| {
        let t = stypes::force(&c.solver, o.ty);
        match t {
            .Meta(_) -> state::error_at(c, o.pos, string::join([
                "cannot infer a type satisfying ", stypes::show(&c.solver, o.cap), " here"
            ], "")),
            _ -> if !entail_exhaust::entails(c, t, o.cap) {
                state::error_at(c, o.pos, string::join([
                    "type ", stypes::show(&c.solver, t), " does not satisfy ", stypes::show(&c.solver, o.cap)
                ], ""));
            }
        }
    });
}

fn discharge_exhaustive(c: &mut state::Checker, start: Int) -> Unit {
    let pending = c.exhaust_obligs[start..];
    c.exhaust_obligs = c.exhaust_obligs[..start];
    let _ = slice::fold(pending, (), |_, eo| {
        entail_exhaust::check_exhaustive_match(c, eo.expr, eo.scrut_ty);
    });
}

fn embed_reaches(c: &state::Checker, from: String, target: String, seen: Slice<String>) -> Bool {
    match state::lookup_pair(c.ifaces, from) {
        .None -> false,
        .Some(def) -> {
            let (found, _) = slice::fold(def.embeds, (false, seen), |(hit, vis), emb| {
                if hit {
                    (true, vis)
                } else {
                    let ename = match stypes::force(&c.solver, emb) {
                        .Con { name, args: _ } -> name,
                        _ -> ""
                    };
                    if ename == target {
                        (true, vis)
                    } else if state::has_str(vis, ename) {
                        (false, vis)
                    } else {
                        let vis2 = slice::append(vis, ename);
                        (embed_reaches(c, ename, target, vis2), vis2)
                    }
                }
            });
            found
        }
    }
}

fn check_interface_embeds(c: &mut state::Checker, sp: surface::Span, name: String) -> Unit {
    match state::lookup_pair(c.ifaces, name) {
        .None -> (),
        .Some(def) -> {
            let _ = slice::fold(def.embeds, (), |_, emb| {
                let ename = match stypes::force(&c.solver, emb) {
                    .Con { name: en, args: _ } -> en,
                    _ -> ""
                };
                match state::lookup_pair(c.ifaces, ename) {
                    .Some(_) -> (),
                    .None -> state::error_span(c, sp, string::join([
                        "interface ", name, " cannot embed ", ename, ": not an interface"
                    ], ""))
                };
            });
            if embed_reaches(c, name, name, slice::empty()) {
                state::error_span(c, sp, string::join(["interface ", name, " has a cyclic embedding"], ""));
            };
        }
    }
}

fn check_fn_decl(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    name: String,
    params: Slice<surface::Param>,
    body: surface::Block
) -> Unit {
    match state::lookup_pair(c.sigma, name) {
        .None -> (),
        .Some(sch) -> match stypes::force(&c.solver, sch.ty) {
            .Fn { params: pts, result } -> {
                c.xi = sch.bounds;
                c.tvars = slice::map(sch.vars, |vp| (vp.1, stypes::Type::Var { id: vp.0, name: vp.1 }));
                let ob_start = slice::len(c.obligs);
                let ex_start = slice::len(c.exhaust_obligs);
                state::push_scope(c);
                let saved = c.in_params;
                c.in_params = true;
                let _ = slice::fold(params, 0, |i, p| {
                    state::bind(c, p.name, pts[i], false);
                    i + 1
                });
                c.in_params = saved;
                check_block(c, std_mods, body, result);
                state::pop_scope(c);
                discharge_obligations(c, ob_start);
                discharge_exhaustive(c, ex_start);
                c.xi = slice::empty();
                c.tvars = slice::empty();
            },
            _ -> ()
        }
    }
}

fn check_impl_decl(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    owner: String,
    impl_params: Slice<String>,
    methods: Slice<surface::Method>
) -> Unit {
    let (params, by_name, bounds) = collect::impl_tvars(c, owner, impl_params);
    c.tvars = by_name;
    c.xi = bounds;
    let self_t = stypes::Type::Con { name: owner, args: state::vars_as_types(params) };
    let is_adt = match state::lookup_pair(c.adts, owner) { .Some(_) -> true, .None -> false };

    let _ = slice::fold(methods, (), |_, m| {
        if !state::is_shadowed(c, m.span) {
            match state::lookup_method(c, owner, m.name) {
                .None -> (),
                .Some(mi) -> {
                    let mt_by_name = slice::map(mi.tparams, |tp| (tp.name, state::var_type(tp)));
                    c.tvars = slice::concat(by_name, mt_by_name);
                    let ob_start = slice::len(c.obligs);
                    let ex_start = slice::len(c.exhaust_obligs);
                    state::push_scope(c);
                    match mi.recv {
                        .RecvNone -> (),
                        .RecvRef -> if is_adt {
                            state::bind(c, "self", self_t, false);
                        } else {
                            state::bind(c, "self", stypes::Type::Ref { mut_: false, elem: self_t }, false);
                        },
                        .RecvRefMut -> if is_adt {
                            state::bind(c, "self", self_t, false);
                        } else {
                            state::bind(c, "self", stypes::Type::Ref { mut_: true, elem: self_t }, false);
                        },
                        .RecvValue -> state::bind(c, "self", self_t, false)
                    };
                    let saved = c.in_params;
                    c.in_params = true;
                    let _ = slice::fold(m.params, 0, |i, p| {
                        state::bind(c, p.name, mi.params[i], false);
                        i + 1
                    });
                    c.in_params = saved;
                    check_block(c, std_mods, m.body, mi.result);
                    state::pop_scope(c);
                    discharge_obligations(c, ob_start);
                    discharge_exhaustive(c, ex_start);
                }
            };
        };
    });
    c.tvars = slice::empty();
    c.xi = slice::empty();
}

pub fn check_module_decls(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    m: surface::Module
) -> Unit {
    let _ = slice::fold(m.decls, (), |_, d| {
        if !state::is_shadowed(c, d.span) {
            match d.kind {
                .FnDecl { is_pub: _, name, params, result: _, where_: _, body } -> check_fn_decl(c, std_mods, name, params, body),
                .ImplDecl { ty, params, methods } -> check_impl_decl(c, std_mods, ty.name, params, methods),
                .InterfaceDecl { is_pub: _, name, params: _, embeds: _, methods: _ } -> check_interface_embeds(c, d.span, name),
                _ -> ()
            };
        };
    });
}
