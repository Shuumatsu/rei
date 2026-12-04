import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/stdlib"
import "rei.bootstrap/compiler/syntax/strlit"
import "rei.bootstrap/compiler/typing/solver" as stypes
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "strconv"

pub fn is_prelude_module(name: String) -> Bool {
    name == "option" || name == "result" || name == "slice" || name == "string" ||
    name == "map" || name == "debug" || name == "chan"
}

pub fn bare_constructor(name: String) -> Option<(String, String)> {
    if name == "Some" { Some(("Option", "Some")) }
    else if name == "None" { Some(("Option", "None")) }
    else if name == "Ok" { Some(("Result", "Ok")) }
    else if name == "Err" { Some(("Result", "Err")) }
    else { None }
}

pub fn is_builtin_cap(name: String) -> Bool {
    name == "Comparable" || name == "Ord" || name == "Eq" ||
    name == "Hash" || name == "Show" || name == "Clone"
}

fn base_caps(name: String) -> Option<Slice<String>> {
    let ordered = ["Comparable", "Ord", "Eq", "Hash", "Show", "Clone"];
    let unord = ["Comparable", "Eq", "Hash", "Show", "Clone"];
    if name == "Int" || name == "Int8" || name == "Int16" || name == "Int32" || name == "Int64" ||
       name == "Uint" || name == "Uint8" || name == "Uint16" || name == "Uint32" || name == "Uint64" ||
       name == "Float" || name == "Float32" || name == "Byte" || name == "String" {
        Some(ordered)
    } else if name == "Bool" || name == "Unit" {
        Some(unord)
    } else {
        None
    }
}

pub fn register_prelude_from_ifaces(c: &mut state::Checker, std_mods: Slice<(String, iface::Module)>) -> Unit {
    let _ = slice::fold(std_mods, (), |_, pair| {
        let _ = slice::fold(pair.1.adts, (), |_, a| {
            let def = iface_io::import_adt_bare(c, a);
            c.adts = state::set_pair(c.adts, a.name, def);
        });
    });
    let err_m = state::MethodInfo {
        name: "error",
        recv: surface::Receiver::RecvRef,
        params: slice::empty(),
        result: stypes::t_string(),
        tparams: slice::empty()
    };
    c.ifaces = state::set_pair(c.ifaces, "Error", state::IfaceDef {
        name: "Error",
        params: slice::empty(),
        embeds: slice::empty(),
        methods: [err_m]
    });
}

fn bridge_scheme(c: &mut state::Checker, module: String, name: String) -> Option<stypes::Scheme> {
    let full = string::join([module, ".", name], "");
    let err_t = stypes::base("Error");
    let opt = |t: stypes::Type| stypes::Type::Con { name: "Option", args: [t] };
    let res = |v: stypes::Type, e: stypes::Type| stypes::Type::Con { name: "Result", args: [v, e] };
    if full == "result.from_go" {
        let a = state::fresh_var(c, "a");
        let at = state::var_type(a);
        Some(stypes::Scheme {
            vars: [(a.id, a.name)],
            bounds: slice::empty(),
            ty: stypes::Type::Fn { params: [stypes::Type::Tuple([at, opt(err_t)])], result: res(at, err_t) }
        })
    } else if full == "result.from_err" {
        Some(stypes::monotype(stypes::Type::Fn {
            params: [opt(err_t)],
            result: res(stypes::t_unit(), err_t)
        }))
    } else if full == "option.from_ok" {
        let a = state::fresh_var(c, "a");
        let at = state::var_type(a);
        Some(stypes::Scheme {
            vars: [(a.id, a.name)],
            bounds: slice::empty(),
            ty: stypes::Type::Fn { params: [stypes::Type::Tuple([at, stypes::t_bool()])], result: opt(at) }
        })
    } else {
        None
    }
}

pub fn module_fn_scheme(
    c: &mut state::Checker,
    std_mods: Slice<(String, iface::Module)>,
    module: String,
    name: String
) -> Option<stypes::Scheme> {
    match bridge_scheme(c, module, name) {
        .Some(s) -> Some(s),
        .None -> if module == "option" || module == "result" {
            match state::lookup_pair(std_mods, module) {
                .None -> None,
                .Some(im) -> {
                    let found = slice::filter(im.funcs, |f| f.name == name);
                    if slice::len(found) > 0 {
                        Some(iface_io::import_scheme(c, slice::empty(), "", found[0].scheme))
                    } else {
                        None
                    }
                }
            }
        } else {
            let sl = |t: stypes::Type| stypes::Type::Con { name: "Slice", args: [t] };
            let ch = |t: stypes::Type| stypes::Type::Con { name: "Chan", args: [t] };
            let mp = |k: stypes::Type, v: stypes::Type| stypes::Type::Con { name: "Map", args: [k, v] };
            let opt = |t: stypes::Type| stypes::Type::Con { name: "Option", args: [t] };
            let fn_t = |ps: Slice<stypes::Type>, r: stypes::Type| stypes::Type::Fn { params: ps, result: r };
            let full = string::join([module, ".", name], "");

            if full == "map.empty" {
                let k = state::fresh_var(c, "k");
                let v = state::fresh_var(c, "v");
                Some(stypes::Scheme {
                    vars: [(k.id, k.name), (v.id, v.name)],
                    bounds: [(k.id, [stypes::base("Comparable")])],
                    ty: fn_t(slice::empty(), mp(state::var_type(k), state::var_type(v)))
                })
            } else if full == "map.set" {
                let k = state::fresh_var(c, "k");
                let v = state::fresh_var(c, "v");
                let kt = state::var_type(k);
                let vt = state::var_type(v);
                Some(stypes::Scheme {
                    vars: [(k.id, k.name), (v.id, v.name)],
                    bounds: [(k.id, [stypes::base("Comparable")])],
                    ty: fn_t([mp(kt, vt), kt, vt], mp(kt, vt))
                })
            } else if full == "map.get" {
                let k = state::fresh_var(c, "k");
                let v = state::fresh_var(c, "v");
                let kt = state::var_type(k);
                let vt = state::var_type(v);
                Some(stypes::Scheme {
                    vars: [(k.id, k.name), (v.id, v.name)],
                    bounds: [(k.id, [stypes::base("Comparable")])],
                    ty: fn_t([mp(kt, vt), kt], opt(vt))
                })
            } else if full == "map.len" {
                let k = state::fresh_var(c, "k");
                let v = state::fresh_var(c, "v");
                Some(stypes::Scheme {
                    vars: [(k.id, k.name), (v.id, v.name)],
                    bounds: [(k.id, [stypes::base("Comparable")])],
                    ty: fn_t([mp(state::var_type(k), state::var_type(v))], stypes::t_int())
                })
            } else if full == "map.contains" {
                let k = state::fresh_var(c, "k");
                let v = state::fresh_var(c, "v");
                let kt = state::var_type(k);
                Some(stypes::Scheme {
                    vars: [(k.id, k.name), (v.id, v.name)],
                    bounds: [(k.id, [stypes::base("Comparable")])],
                    ty: fn_t([mp(kt, state::var_type(v)), kt], stypes::t_bool())
                })
            } else if full == "slice.map" {
                let a = state::fresh_var(c, "a");
                let b = state::fresh_var(c, "b");
                let at = state::var_type(a);
                let bt = state::var_type(b);
                Some(stypes::Scheme {
                    vars: [(a.id, a.name), (b.id, b.name)],
                    bounds: slice::empty(),
                    ty: fn_t([sl(at), fn_t([at], bt)], sl(bt))
                })
            } else if full == "slice.filter" {
                let a = state::fresh_var(c, "a");
                let at = state::var_type(a);
                Some(stypes::Scheme {
                    vars: [(a.id, a.name)],
                    bounds: slice::empty(),
                    ty: fn_t([sl(at), fn_t([at], stypes::t_bool())], sl(at))
                })
            } else if full == "slice.len" {
                let a = state::fresh_var(c, "a");
                Some(stypes::Scheme {
                    vars: [(a.id, a.name)],
                    bounds: slice::empty(),
                    ty: fn_t([sl(state::var_type(a))], stypes::t_int())
                })
            } else if full == "slice.empty" {
                let a = state::fresh_var(c, "a");
                Some(stypes::Scheme {
                    vars: [(a.id, a.name)],
                    bounds: slice::empty(),
                    ty: fn_t(slice::empty(), sl(state::var_type(a)))
                })
            } else if full == "slice.append" {
                let a = state::fresh_var(c, "a");
                let at = state::var_type(a);
                Some(stypes::Scheme {
                    vars: [(a.id, a.name)],
                    bounds: slice::empty(),
                    ty: fn_t([sl(at), at], sl(at))
                })
            } else if full == "slice.concat" {
                let a = state::fresh_var(c, "a");
                let at = state::var_type(a);
                Some(stypes::Scheme {
                    vars: [(a.id, a.name)],
                    bounds: slice::empty(),
                    ty: fn_t([sl(at), sl(at)], sl(at))
                })
            } else if full == "slice.fold" {
                let a = state::fresh_var(c, "a");
                let b = state::fresh_var(c, "b");
                let at = state::var_type(a);
                let bt = state::var_type(b);
                Some(stypes::Scheme {
                    vars: [(a.id, a.name), (b.id, b.name)],
                    bounds: slice::empty(),
                    ty: fn_t([sl(at), bt, fn_t([bt, at], bt)], bt)
                })
            } else if full == "string.len" {
                Some(stypes::monotype(fn_t([stypes::t_string()], stypes::t_int())))
            } else if full == "string.as_bytes" {
                Some(stypes::monotype(fn_t([stypes::t_string()], sl(stypes::t_byte()))))
            } else if full == "string.from_bytes" {
                Some(stypes::monotype(fn_t([sl(stypes::t_byte())], stypes::t_string())))
            } else if full == "string.concat" {
                Some(stypes::monotype(fn_t([stypes::t_string(), stypes::t_string()], stypes::t_string())))
            } else if full == "string.join" {
                Some(stypes::monotype(fn_t([sl(stypes::t_string()), stypes::t_string()], stypes::t_string())))
            } else if full == "string.byte_to_int" {
                Some(stypes::monotype(fn_t([stypes::t_byte()], stypes::t_int())))
            } else if full == "string.int_to_byte" {
                Some(stypes::monotype(fn_t([stypes::t_int()], stypes::t_byte())))
            } else if full == "chan.recv" {
                let a = state::fresh_var(c, "a");
                let at = state::var_type(a);
                Some(stypes::Scheme { vars: [(a.id, a.name)], bounds: slice::empty(), ty: fn_t([ch(at)], at) })
            } else if full == "chan.send" {
                let a = state::fresh_var(c, "a");
                let at = state::var_type(a);
                Some(stypes::Scheme { vars: [(a.id, a.name)], bounds: slice::empty(), ty: fn_t([ch(at), at], stypes::t_unit()) })
            } else if full == "chan.try_recv" {
                let a = state::fresh_var(c, "a");
                let at = state::var_type(a);
                Some(stypes::Scheme { vars: [(a.id, a.name)], bounds: slice::empty(), ty: fn_t([ch(at)], opt(at)) })
            } else {
                None
            }
        }
    }
}

pub fn format_holes(quoted: String) -> Int {
    slice::len(strlit::format_segments(quoted)) - 1
}

fn subst_method_info(s: &stypes::Solver, m: state::MethodInfo, sub: Slice<(Int, stypes::Type)>) -> state::MethodInfo {
    state::MethodInfo {
        name: m.name,
        recv: m.recv,
        params: slice::map(m.params, |p| stypes::substitute(s, p, sub)),
        result: stypes::substitute(s, m.result, sub),
        tparams: slice::empty()
    }
}

fn collect_method_set(
    c: &state::Checker,
    name: String,
    args: Slice<stypes::Type>,
    seen: Slice<String>
) -> Option<Slice<state::MethodInfo>> {
    if state::has_str(seen, name) {
        None
    } else {
        match state::lookup_pair(c.ifaces, name) {
            .None -> None,
            .Some(def) -> {
                let seen2 = slice::append(seen, name);
                let sub = state::param_sub_vars(def.params, args);
                let add_m = |acc: Slice<state::MethodInfo>, m: state::MethodInfo| -> Slice<state::MethodInfo> {
                    if slice::len(slice::filter(acc, |e| e.name == m.name)) > 0 { acc } else { slice::append(acc, m) }
                };
                let own = slice::fold(def.methods, slice::empty(), |acc, m| add_m(acc, subst_method_info(&c.solver, m, sub)));
                let full = slice::fold(def.embeds, own, |acc, emb| match stypes::force(&c.solver, emb) {
                    .Con { name: ename, args: eargs } -> {
                        let inst_args = slice::map(eargs, |a| stypes::substitute(&c.solver, a, sub));
                        match collect_method_set(c, ename, inst_args, seen2) {
                            .Some(ems) -> slice::fold(ems, acc, |a2, em| add_m(a2, em)),
                            .None -> acc
                        }
                    },
                    _ -> acc
                });
                Some(full)
            }
        }
    }
}

pub fn method_set(c: &state::Checker, name: String, args: Slice<stypes::Type>) -> Option<Slice<state::MethodInfo>> {
    collect_method_set(c, name, args, slice::empty())
}

pub fn method_owner_params(c: &state::Checker, name: String) -> Slice<state::VarRef> {
    match state::lookup_pair(c.records, name) {
        .Some(r) -> r.params,
        .None -> match state::lookup_pair(c.adts, name) {
            .Some(a) -> a.params,
            .None -> match state::lookup_pair(c.ifaces, name) {
                .Some(i) -> i.params,
                .None -> slice::empty()
            }
        }
    }
}

pub fn satisfies(c: &mut state::Checker, concrete: stypes::Type, iface_con: stypes::Type) -> Bool {
    let (iname, iargs) = match stypes::force(&c.solver, iface_con) {
        .Con { name, args } -> (name, args),
        _ -> ("", slice::empty())
    };
    match method_set(c, iname, iargs) {
        .None -> false,
        .Some(want) -> match stypes::force(&c.solver, concrete) {
            .Con { name: gname, args: gargs } -> {
                let is_ifc = match state::lookup_pair(c.ifaces, gname) { .Some(_) -> true, .None -> false };
                let provided = if is_ifc {
                    option::or(method_set(c, gname, gargs), slice::empty())
                } else {
                    let ms = option::or(state::lookup_pair(c.methods, gname), slice::empty());
                    let sub = state::param_sub_vars(method_owner_params(c, gname), gargs);
                    slice::map(ms, |p| subst_method_info(&c.solver, p.1, sub))
                };
                stypes::trial(&mut c.solver, |s| {
                    slice::fold(want, true, |ok_acc, w| {
                        if !ok_acc {
                            false
                        } else {
                            let found = slice::filter(provided, |m| m.name == w.name);
                            if slice::len(found) == 0 {
                                false
                            } else {
                                let got = found[0];
                                if got.recv != w.recv || slice::len(got.params) != slice::len(w.params) {
                                    false
                                } else {
                                    let (_, pok) = slice::fold(w.params, (0, true), |(i, p_acc), wp| {
                                        if !p_acc {
                                            (i + 1, false)
                                        } else {
                                            match stypes::unify(s, got.params[i], wp) {
                                                .Ok(_) -> (i + 1, true),
                                                .Err(_) -> (i + 1, false)
                                            }
                                        }
                                    });
                                    pok && match stypes::unify(s, got.result, w.result) {
                                        .Ok(_) -> true,
                                        .Err(_) -> false
                                    }
                                }
                            }
                        }
                    })
                })
            },
            _ -> false
        }
    }
}

fn fn_sig_matches(s: &mut stypes::Solver, want: ffi::FnSig, have: ffi::FnSig) -> Bool {
    if want.opaque != "" || have.opaque != "" || want.variadic != have.variadic || slice::len(want.params) != slice::len(have.params) {
        false
    } else {
        let (_, pok) = slice::fold(want.params, (0, true), |(i, acc), wp| {
            if !acc {
                (i + 1, false)
            } else {
                match stypes::unify(s, wp, have.params[i]) {
                    .Ok(_) -> (i + 1, true),
                    .Err(_) -> (i + 1, false)
                }
            }
        });
        pok && match stypes::unify(s, want.result, have.result) {
            .Ok(_) -> true,
            .Err(_) -> false
        }
    }
}

pub fn foreign_satisfies(c: &mut state::Checker, got: stypes::Type, ift: ffi::ForeignType) -> Bool {
    let g0 = stypes::force(&c.solver, got);
    let g = match g0 {
        .Ref { mut_: _, elem } -> stypes::force(&c.solver, elem),
        _ -> g0
    };
    match g {
        .Con { name, args: _ } -> if name == ift.name {
            true
        } else {
            match state::lookup_pair(c.foreign_types, name) {
                .None -> false,
                .Some(provider) -> stypes::trial(&mut c.solver, |s| {
                    slice::fold(ift.methods, true, |acc, wm| {
                        if !acc {
                            false
                        } else {
                            match ffi::lookup_method(&provider, wm.0) {
                                .None -> false,
                                .Some(hm) -> fn_sig_matches(s, wm.1, hm)
                            }
                        }
                    })
                })
            }
        },
        _ -> false
    }
}

fn has_bound(c: &state::Checker, var_id: Int, cap: stypes::Type) -> Bool {
    let bs = option::or(state::lookup_int_pair(c.xi, var_id), slice::empty());
    slice::len(slice::filter(bs, |b| stypes::equal(&c.solver, b, cap))) > 0
}

pub fn entails(c: &mut state::Checker, raw_t: stypes::Type, cap: stypes::Type) -> Bool {
    let cap_name = match stypes::force(&c.solver, cap) {
        .Con { name, args: _ } -> name,
        _ -> ""
    };
    let t = stypes::force(&c.solver, raw_t);
    match t {
        .Var { id, name: _ } -> if has_bound(c, id, cap) {
            true
        } else if cap_name == "Comparable" {
            let bs = option::or(state::lookup_int_pair(c.xi, id), slice::empty());
            slice::len(slice::filter(bs, |b| match stypes::force(&c.solver, b) {
                .Con { name: bn, args: _ } -> bn == "Ord",
                _ -> false
            })) > 0
        } else {
            false
        },
        .Con { name: tname, args: _ } -> {
            let is_ifc = match state::lookup_pair(c.ifaces, cap_name) { .Some(_) -> true, .None -> false };
            if is_ifc {
                satisfies(c, t, cap)
            } else {
                match base_caps(tname) {
                    .Some(facts) -> state::has_str(facts, cap_name) || (cap_name == "Comparable" && state::has_str(facts, "Ord")),
                    .None -> match state::lookup_pair(c.derives, tname) {
                        .Some(ds) -> state::has_str(ds, cap_name)
                            || (cap_name == "Comparable" && (state::has_str(ds, "Eq") || state::has_str(ds, "Hash") || state::has_str(ds, "Ord"))),
                        .None -> false
                    }
                }
            }
        },
        .Tuple(elems) -> {
            let is_ifc = match state::lookup_pair(c.ifaces, cap_name) { .Some(_) -> true, .None -> false };
            if is_ifc || cap_name == "Ord" {
                false
            } else {
                slice::fold(elems, true, |acc, el| acc && entails(c, el, cap))
            }
        },
        _ -> false
    }
}

pub fn con_param_bounds(c: &state::Checker, name: String) -> Slice<Slice<stypes::Type>> {
    if name == "Map" {
        [[stypes::base("Comparable")], slice::empty()]
    } else {
        match state::lookup_pair(c.records, name) {
            .Some(r) -> r.param_bounds,
            .None -> match state::lookup_pair(c.adts, name) {
                .Some(a) -> a.param_bounds,
                .None -> slice::empty()
            }
        }
    }
}

pub fn check_con_wf(c: &mut state::Checker, name: String, args: Slice<stypes::Type>, pos: Int) -> Unit {
    let bounds = con_param_bounds(c, name);
    let _ = slice::fold(bounds, 0, |i, caps| {
        if i < slice::len(args) {
            let _ = slice::fold(caps, (), |_, cap| {
                if !entails(c, args[i], cap) {
                    let arg_s = stypes::show(&c.solver, args[i]);
                    let cap_s = stypes::show(&c.solver, cap);
                    state::error_at(c, pos, string::join([
                        name, " requires its type argument ", arg_s, " to be ", cap_s, " (add a `where` bound)"
                    ], ""));
                };
            });
        };
        i + 1
    });
}

type NormPat =
    | NWild
    | NCtor { ctor: String, args: Slice<NormPat> }

type CtorSig = {
    name: String,
    fields: Slice<stypes::Type>
}

fn type_signature(c: &state::Checker, raw_t: stypes::Type) -> (Slice<CtorSig>, Bool) {
    match stypes::force(&c.solver, raw_t) {
        .Con { name, args } -> match state::lookup_pair(c.adts, name) {
            .Some(adt) -> {
                let sub = state::param_sub_vars(adt.params, args);
                let sigs = slice::map(adt.variants, |v| CtorSig {
                    name: v.name,
                    fields: slice::map(v.fields, |f| stypes::substitute(&c.solver, f, sub))
                });
                (sigs, true)
            },
            .None -> match state::lookup_pair(c.records, name) {
                .Some(rec) -> {
                    let sub = state::param_sub_vars(rec.params, args);
                    let fs = slice::map(rec.fields, |f| stypes::substitute(&c.solver, f.ty, sub));
                    ([CtorSig { name: "{}", fields: fs }], true)
                },
                .None -> if name == "Bool" {
                    ([CtorSig { name: "true", fields: slice::empty() }, CtorSig { name: "false", fields: slice::empty() }], true)
                } else {
                    (slice::empty(), false)
                }
            }
        },
        .Tuple(elems) -> ([CtorSig { name: "()", fields: elems }], true),
        _ -> (slice::empty(), false)
    }
}

fn ctors_present(matrix: Slice<Slice<NormPat>>) -> Slice<String> {
    slice::fold(matrix, slice::empty(), |acc, row| {
        if slice::len(row) > 0 {
            match row[0] {
                .NCtor { ctor, args: _ } -> state::add_str_unique(acc, ctor),
                .NWild -> acc
            }
        } else {
            acc
        }
    })
}

fn is_complete(sigs: Slice<CtorSig>, present: Slice<String>) -> Bool {
    slice::len(slice::filter(sigs, |s| !state::has_str(present, s.name))) == 0
}

fn make_wilds(n: Int, acc: Slice<NormPat>) -> Slice<NormPat> {
    if slice::len(acc) >= n { acc } else { make_wilds(n, slice::append(acc, NormPat::NWild)) }
}

fn pad_or_trim_pats(args: Slice<NormPat>, arity: Int) -> Slice<NormPat> {
    let n = slice::len(args);
    if n == arity {
        args
    } else if n < arity {
        slice::concat(args, make_wilds(arity - n, slice::empty()))
    } else {
        args[..arity]
    }
}

fn specialize_matrix(matrix: Slice<Slice<NormPat>>, s: CtorSig) -> Slice<Slice<NormPat>> {
    let arity = slice::len(s.fields);
    slice::fold(matrix, slice::empty(), |acc, row| {
        if slice::len(row) == 0 {
            acc
        } else {
            match row[0] {
                .NWild -> slice::append(acc, slice::concat(make_wilds(arity, slice::empty()), row[1..])),
                .NCtor { ctor, args } -> if ctor == s.name {
                    slice::append(acc, slice::concat(pad_or_trim_pats(args, arity), row[1..]))
                } else {
                    acc
                }
            }
        }
    })
}

fn default_matrix(matrix: Slice<Slice<NormPat>>) -> Slice<Slice<NormPat>> {
    slice::fold(matrix, slice::empty(), |acc, row| {
        if slice::len(row) > 0 {
            match row[0] {
                .NWild -> slice::append(acc, row[1..]),
                .NCtor { ctor: _, args: _ } -> acc
            }
        } else {
            acc
        }
    })
}

fn is_missing(c: &state::Checker, col_types: Slice<stypes::Type>, matrix: Slice<Slice<NormPat>>) -> Bool {
    if slice::len(col_types) == 0 {
        slice::len(matrix) == 0
    } else {
        let (sigs, finite) = type_signature(c, col_types[0]);
        let present = ctors_present(matrix);
        if finite && is_complete(sigs, present) {
            slice::len(slice::filter(sigs, |s| {
                let sub_cols = slice::concat(s.fields, col_types[1..]);
                is_missing(c, sub_cols, specialize_matrix(matrix, s))
            })) > 0
        } else {
            is_missing(c, col_types[1..], default_matrix(matrix))
        }
    }
}

fn make_dynamic_cols(n: Int, acc: Slice<stypes::Type>) -> Slice<stypes::Type> {
    if slice::len(acc) >= n { acc } else { make_dynamic_cols(n, slice::append(acc, stypes::t_dynamic())) }
}

fn ctor_fields_for(c: &state::Checker, col_t: stypes::Type, ctor_name: String, fallback_arity: Int) -> Slice<stypes::Type> {
    let (sigs, _) = type_signature(c, col_t);
    let matched = slice::filter(sigs, |s| s.name == ctor_name);
    if slice::len(matched) > 0 {
        matched[0].fields
    } else {
        make_dynamic_cols(fallback_arity, slice::empty())
    }
}

fn is_useful(c: &state::Checker, matrix: Slice<Slice<NormPat>>, q: Slice<NormPat>, col_types: Slice<stypes::Type>) -> Bool {
    if slice::len(q) == 0 {
        slice::len(matrix) == 0
    } else {
        match q[0] {
            .NCtor { ctor, args } -> {
                let fields = ctor_fields_for(c, col_types[0], ctor, slice::len(args));
                let s = CtorSig { name: ctor, fields };
                let head_args = pad_or_trim_pats(args, slice::len(fields));
                let sub_q = slice::concat(head_args, q[1..]);
                let next_cols = slice::concat(fields, col_types[1..]);
                is_useful(c, specialize_matrix(matrix, s), sub_q, next_cols)
            },
            .NWild -> {
                let (sigs, finite) = type_signature(c, col_types[0]);
                let present = ctors_present(matrix);
                if finite && is_complete(sigs, present) {
                    slice::len(slice::filter(sigs, |s| {
                        let wilds = make_wilds(slice::len(s.fields), slice::empty());
                        let sub_q = slice::concat(wilds, q[1..]);
                        let next_cols = slice::concat(s.fields, col_types[1..]);
                        is_useful(c, specialize_matrix(matrix, s), sub_q, next_cols)
                    })) > 0
                } else {
                    is_useful(c, default_matrix(matrix), q[1..], col_types[1..])
                }
            }
        }
    }
}

fn product_pat(ctor: String, sub_alts: Slice<Slice<NormPat>>) -> Slice<NormPat> {
    let combos = slice::fold(sub_alts, ([slice::empty()] : Slice<Slice<NormPat>>), |acc, alts| {
        slice::fold(acc, (slice::empty() : Slice<Slice<NormPat>>), |next, combo| {
            slice::fold(alts, next, |n2, a| slice::append(n2, slice::append(combo, a)))
        })
    });
    slice::map(combos, |combo| NormPat::NCtor { ctor, args: combo })
}

fn sub_alts(c: &state::Checker, subs: Slice<surface::Pattern>, sub_types: Slice<stypes::Type>) -> Slice<Slice<NormPat>> {
    let (_, out) = slice::fold(subs, (0, (slice::empty() : Slice<Slice<NormPat>>)), |(i, acc), sp| {
        let ft = if i < slice::len(sub_types) { sub_types[i] } else { stypes::t_dynamic() };
        (i + 1, slice::append(acc, normalize_pat(c, sp, ft)))
    });
    out
}

fn field_alts(
    c: &state::Checker,
    fields: Slice<surface::FieldPat>,
    names: Slice<String>,
    field_types: Slice<stypes::Type>
) -> Slice<Slice<NormPat>> {
    let (_, out) = slice::fold(names, (0, (slice::empty() : Slice<Slice<NormPat>>)), |(i, acc), fname| {
        let ft = if i < slice::len(field_types) { field_types[i] } else { stypes::t_dynamic() };
        let matched = slice::filter(fields, |fp| fp.name == fname);
        let alts = if slice::len(matched) > 0 {
            match matched[0].pat {
                .Some(sub_p) -> normalize_pat(c, sub_p, ft),
                .None -> [NormPat::NWild]
            }
        } else {
            [NormPat::NWild]
        };
        (i + 1, slice::append(acc, alts))
    });
    out
}

fn normalize_pat(c: &state::Checker, p: surface::Pattern, raw_t: stypes::Type) -> Slice<NormPat> {
    let t = stypes::force(&c.solver, raw_t);
    match p.kind {
        .WildcardPat | .BindPat(_) -> [NormPat::NWild],
        .AsPat { name: _, pat } -> normalize_pat(c, pat, t),
        .LitPat { kind: _, lit } -> [NormPat::NCtor { ctor: lit, args: slice::empty() }],
        .OrPat(alts) -> slice::fold(alts, slice::empty(), |acc, alt| slice::concat(acc, normalize_pat(c, alt, t))),
        .TuplePat(elems) -> {
            let elem_ts = match t {
                .Tuple(ts) -> if slice::len(ts) == slice::len(elems) { ts } else { make_dynamic_cols(slice::len(elems), slice::empty()) },
                _ -> make_dynamic_cols(slice::len(elems), slice::empty())
            };
            product_pat("()", sub_alts(c, elems, elem_ts))
        },
        .ConPat { con, args, fields, is_record } -> {
            let v_opt = match t {
                .Con { name: cname, args: cargs } -> match state::lookup_pair(c.adts, cname) {
                    .Some(adt) -> match state::find_variant(&adt, con.name) {
                        .Some(vd) -> {
                            let sub = state::param_sub_vars(adt.params, cargs);
                            let fts = slice::map(vd.fields, |f| stypes::substitute(&c.solver, f, sub));
                            Some((vd, fts))
                        },
                        .None -> None
                    },
                    .None -> None
                },
                _ -> None
            };
            match v_opt {
                .None -> product_pat(con.name, sub_alts(c, args, slice::empty())),
                .Some((vd, fts)) -> if is_record || slice::len(fields) > 0 {
                    product_pat(con.name, field_alts(c, fields, vd.field_names, fts))
                } else {
                    product_pat(con.name, sub_alts(c, args, fts))
                }
            }
        },
        .RecordPat(fields) -> {
            let r_opt = match t {
                .Con { name: cname, args: cargs } -> match state::lookup_pair(c.records, cname) {
                    .Some(rec) -> {
                        let sub = state::param_sub_vars(rec.params, cargs);
                        let names = slice::map(rec.fields, |f| f.name);
                        let fts = slice::map(rec.fields, |f| stypes::substitute(&c.solver, f.ty, sub));
                        Some((names, fts))
                    },
                    .None -> None
                },
                _ -> None
            };
            match r_opt {
                .Some((names, fts)) -> product_pat("{}", field_alts(c, fields, names, fts)),
                .None -> [NormPat::NWild]
            }
        },
        .SlicePat { elems, has_rest, rest: _ } -> if has_rest && slice::len(elems) == 0 {
            [NormPat::NWild]
        } else {
            let base_key = string::concat("[]list/", strconv::itoa(slice::len(elems)));
            let key = if has_rest { string::concat(base_key, "+") } else { base_key };
            let elem_ts = match t {
                .Con { name: cname, args: cargs } -> if cname == "Slice" && slice::len(cargs) == 1 {
                    slice::map(elems, |_| cargs[0])
                } else {
                    make_dynamic_cols(slice::len(elems), slice::empty())
                },
                _ -> make_dynamic_cols(slice::len(elems), slice::empty())
            };
            product_pat(key, sub_alts(c, elems, elem_ts))
        }
    }
}

fn uncovered_hint(c: &state::Checker, st: stypes::Type, matrix: Slice<Slice<NormPat>>) -> String {
    let (sigs, finite) = type_signature(c, st);
    if !finite {
        ""
    } else {
        let present = ctors_present(matrix);
        let missing = slice::fold(sigs, slice::empty(), |acc, s| {
            if state::has_str(present, s.name) { acc } else { slice::append(acc, s.name) }
        });
        if slice::len(missing) == 0 {
            ""
        } else {
            string::concat("missing case(s): ", string::join(state::sort_strings(missing), ", "))
        }
    }
}

pub fn check_exhaustive_match(c: &mut state::Checker, e: surface::Expr, st: stypes::Type) -> Unit {
    match stypes::force(&c.solver, st) {
        .Meta(_) -> state::error_at(c, e.span.start, "cannot determine the type of the matched value; add a type annotation"),
        _ -> match e.kind {
            .MatchExpr { scrutinee: _, arms } -> {
                let matrix = slice::fold(arms, (slice::empty() : Slice<Slice<NormPat>>), |acc, arm| {
                    match arm.guard {
                        .Some(_) -> acc,
                        .None -> {
                            let rows = normalize_pat(c, arm.pat, st);
                            slice::fold(rows, acc, |a2, row| slice::append(a2, [row]))
                        }
                    }
                });
                if is_missing(c, [st], matrix) {
                    let hint = uncovered_hint(c, st, matrix);
                    if hint != "" {
                        state::error_at(c, e.span.start, string::concat("non-exhaustive match: ", hint));
                    } else {
                        state::error_at(c, e.span.start, string::join([
                            "non-exhaustive match on ", stypes::show(&c.solver, st), ": add the missing cases or a wildcard `_`"
                        ], ""));
                    };
                };
                let mut prior = (slice::empty() : Slice<Slice<NormPat>>);
                let mut warn_spans = (slice::empty() : Slice<Int>);
                let _ = slice::fold(arms, (), |_, arm| {
                    match arm.guard {
                        .Some(_) -> (),
                        .None -> {
                            let rows = normalize_pat(c, arm.pat, st);
                            let useful = slice::len(slice::filter(rows, |row| is_useful(c, prior, [row], [st]))) > 0;
                            if !useful && slice::len(rows) > 0 {
                                warn_spans = slice::append(warn_spans, arm.pat.span.start);
                            };
                            prior = slice::fold(rows, prior, |p2, row| slice::append(p2, [row]));
                        }
                    }
                });
                let _ = slice::fold(warn_spans, (), |_, pos| {
                    state::warn_at(c, pos, "unreachable match arm: every value it matches is already covered by an earlier arm");
                });
            },
            _ -> ()
        }
    }
}
