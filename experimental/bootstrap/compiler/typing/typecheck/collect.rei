import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/typing/solver" as stypes
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "strings"

fn type_exists(c: &state::Checker, name: String) -> Bool {
    let r = match state::lookup_pair(c.records, name) { .Some(_) -> true, .None -> false };
    let a = match state::lookup_pair(c.adts, name) { .Some(_) -> true, .None -> false };
    let al = match state::lookup_pair(c.aliases, name) { .Some(_) -> true, .None -> false };
    r || a || al
}

pub fn known_type_name(c: &state::Checker, name: String) -> Bool {
    if stypes::is_base_name(name) || type_exists(c, name) {
        true
    } else if match state::lookup_pair(c.ifaces, name) { .Some(_) -> true, .None -> false } {
        true
    } else {
        name == "Option" || name == "Result" || name == "Slice" ||
        name == "Map" || name == "Chan" || name == "Error" || name == "List"
    }
}

pub fn collect_type_vars(t: surface::TypeExpr, acc: Slice<String>) -> Slice<String> {
    match t.kind {
        .VarType(name) -> state::add_str_unique(acc, name),
        .NamedType { module: _, name: _, args } -> slice::fold(args, acc, |a, arg| collect_type_vars(arg, a)),
        .RefType { mut_: _, elem } -> collect_type_vars(elem, acc),
        .FnType { params, result } -> {
            let p_acc = slice::fold(params, acc, |a, p| collect_type_vars(p, a));
            collect_type_vars(result, p_acc)
        },
        .TupleType(elems) -> slice::fold(elems, acc, |a, el| collect_type_vars(el, a))
    }
}

pub fn make_vars_of(c: &mut state::Checker, names: Slice<String>) -> (Slice<state::VarRef>, Slice<(String, stypes::Type)>) {
    let vars = slice::map(names, |n| state::fresh_var(c, n));
    let by_name = slice::map(vars, |v| (v.name, state::var_type(v)));
    (vars, by_name)
}

pub fn resolve_constraint(c: &mut state::Checker, t: surface::TypeExpr) -> stypes::Type {
    match t.kind {
        .NamedType { module, name, args } -> {
            let qname = match module {
                .None -> name,
                .Some(m) -> {
                    let pkg = match state::lookup_pair(c.rei_modules, m) {
                        .Some(ifc) -> ifc.go_pkg_name,
                        .None -> m
                    };
                    string::join([pkg, ".", name], "")
                }
            };
            let rargs = slice::map(args, |a| resolve_type(c, a));
            stypes::Type::Con { name: qname, args: rargs }
        },
        _ -> {
            state::error_at(c, t.span.start, "invalid constraint");
            stypes::base("Invalid")
        }
    }
}

pub fn resolve_where_constraint(c: &mut state::Checker, t: surface::TypeExpr) -> stypes::Type {
    let con = resolve_constraint(c, t);
    let cname = match con { .Con { name, args: _ } -> name, _ -> "" };
    c.pending_constr = slice::append(c.pending_constr, state::PendingRef { name: cname, pos: t.span.start });
    con
}

pub fn resolve_alias(c: &mut state::Checker, name: String, a: state::AliasInfo, pos: Int) -> stypes::Type {
    match a.target {
        .Some(t) -> t,
        .None -> if state::has_str(c.alias_resolving, name) {
            state::error_at(c, pos, string::join(["type alias \"", name, "\" is recursive"], ""));
            state::fresh(c)
        } else {
            c.alias_resolving = slice::append(c.alias_resolving, name);
            let saved_tvars = c.tvars;
            let saved_xi = c.xi;
            c.tvars = slice::map(a.params, |v| (v.name, state::var_type(v)));
            c.xi = slice::empty();
            let target = resolve_type(c, a.rhs);
            c.tvars = saved_tvars;
            c.xi = saved_xi;
            c.alias_resolving = slice::filter(c.alias_resolving, |x| x != name);

            let allowed_ids = slice::map(a.params, |v| v.id);
            let mut bad_vars = (slice::empty() : Slice<String>);
            let _ = stypes::map_type(&c.solver, target, |n| {
                match n {
                    .Var { id, name: vname } -> {
                        if slice::len(slice::filter(allowed_ids, |aid| aid == id)) == 0 {
                            bad_vars = slice::append(bad_vars, vname);
                        };
                    },
                    _ -> ()
                };
                n
            });
            let _ = slice::fold(bad_vars, (), |_, vname| {
                state::error_at(c, pos, string::join(["type alias \"", name, "\" references undefined type variable \"", vname, "\""], ""));
            });
            c.aliases = state::set_pair(c.aliases, name, { ..a, target: Some(target) });
            target
        }
    }
}

fn instantiate_alias(
    c: &mut state::Checker,
    name: String,
    params: Slice<state::VarRef>,
    target: stypes::Type,
    args: Slice<surface::TypeExpr>,
    pos: Int
) -> stypes::Type {
    if slice::len(args) != slice::len(params) {
        state::error_at(c, pos, string::join([
            "type alias ", name, " expects ", string_int(slice::len(params)),
            " type argument(s), found ", string_int(slice::len(args))
        ], ""));
        target
    } else if slice::len(params) == 0 {
        target
    } else {
        let rargs = slice::map(args, |a| resolve_type(c, a));
        let sub = state::param_sub_vars(params, rargs);
        stypes::substitute(&c.solver, target, sub)
    }
}

fn string_int(n: Int) -> String {
    if n == 0 { "0" }
    else if n < 0 { string::concat("-", string_pos_int(0 - n, "")) }
    else { string_pos_int(n, "") }
}

fn string_pos_int(n: Int, acc: String) -> String {
    if n == 0 {
        acc
    } else {
        let d = string::from_bytes([string::int_to_byte(48 + (n % 10))]);
        string_pos_int(n / 10, string::concat(d, acc))
    }
}

pub fn resolve_type(c: &mut state::Checker, t: surface::TypeExpr) -> stypes::Type {
    match t.kind {
        .NamedType { module, name, args } -> match module {
            .Some(m) -> match state::lookup_pair(c.rei_modules, m) {
                .Some(ifc) -> {
                    let qname = string::join([ifc.go_pkg_name, ".", name], "");
                    match state::lookup_pair(c.rei_aliases, qname) {
                        .Some(ad) -> instantiate_alias(c, qname, ad.params, ad.target, args, t.span.start),
                        .None -> {
                            let rargs = slice::map(args, |a| resolve_type(c, a));
                            entail_exhaust::check_con_wf(c, qname, rargs, t.span.start);
                            stypes::Type::Con { name: qname, args: rargs }
                        }
                    }
                },
                .None -> match state::lookup_pair(c.imports, m) {
                    .Some(pkg) -> {
                        let rargs = slice::map(args, |a| resolve_type(c, a));
                        stypes::Type::Con { name: string::join([pkg.name, ".", name], ""), args: rargs }
                    },
                    .None -> if state::has_str(c.siblings, m) {
                        let rargs = slice::map(args, |a| resolve_type(c, a));
                        stypes::Type::Con { name: string::join([m, ".", name], ""), args: rargs }
                    } else {
                        state::error_at(c, t.span.start, string::join([
                            "module \"", m, "\" is not imported; add `import` to name ", m, "::", name
                        ], ""));
                        state::fresh(c)
                    }
                }
            },
            .None -> {
                let base_hit = if slice::len(args) == 0 { stypes::lookup_base(name) } else { None };
                match base_hit {
                    .Some(bt) -> bt,
                    .None -> match state::lookup_pair(c.aliases, name) {
                        .Some(ai) -> {
                            let tgt = resolve_alias(c, name, ai, t.span.start);
                            instantiate_alias(c, name, ai.params, tgt, args, t.span.start)
                        },
                        .None -> {
                            if !known_type_name(c, name) {
                                if c.collected {
                                    state::error_at(c, t.span.start, string::join(["unknown type \"", name, "\""], ""));
                                    state::fresh(c)
                                } else {
                                    c.pending_type_refs = slice::append(c.pending_type_refs, state::PendingRef { name, pos: t.span.start });
                                    let rargs = slice::map(args, |a| resolve_type(c, a));
                                    entail_exhaust::check_con_wf(c, name, rargs, t.span.start);
                                    stypes::Type::Con { name, args: rargs }
                                }
                            } else {
                                let rargs = slice::map(args, |a| resolve_type(c, a));
                                entail_exhaust::check_con_wf(c, name, rargs, t.span.start);
                                stypes::Type::Con { name, args: rargs }
                            }
                        }
                    }
                }
            }
        },
        .VarType(name) -> match state::lookup_pair(c.tvars, name) {
            .Some(v) -> v,
            .None -> {
                state::error_at(c, t.span.start, string::join(["undefined type variable \"", name, "\""], ""));
                state::fresh(c)
            }
        },
        .RefType { mut_, elem } -> stypes::Type::Ref { mut_, elem: resolve_type(c, elem) },
        .FnType { params, result } -> stypes::Type::Fn {
            params: slice::map(params, |p| resolve_type(c, p)),
            result: resolve_type(c, result)
        },
        .TupleType(elems) -> stypes::Type::Tuple(slice::map(elems, |e| resolve_type(c, e)))
    }
}

pub fn load_imports(
    c: &mut state::Checker,
    m: surface::Module,
    loader: &mut ffi::Loader,
    std_libs: Slice<(String, iface::Module)>
) -> Unit {
    let path_aliases = slice::fold(m.imports, (slice::empty() : Slice<(String, String)>), |acc, imp| {
        match (iface_io::unquote_import(imp.path), imp.alias) {
            (.Some(p), .Some(al)) -> if al != "" { slice::append(acc, (p, al)) } else { acc },
            _ -> acc
        }
    });
    let mut imported = (slice::empty() : Slice<String>);
    let _ = slice::fold(m.imports, (), |_, imp| {
        match iface_io::unquote_import(imp.path) {
            .None -> state::error_at(c, imp.span.start, string::concat("malformed import path ", imp.path)),
            .Some(path) -> {
                imported = state::add_str_unique(imported, path);
                let name = match imp.alias {
                    .Some(al) -> if al != "" { al } else { last_seg(path) },
                    .None -> last_seg(path)
                };
                match state::lookup_pair(c.rei_deps, path) {
                    .Some(ifc) -> iface_io::surface_rei_module(c, name, ifc),
                    .None -> match state::lookup_pair(std_libs, path) {
                        .Some(lib_ifc) -> iface_io::surface_rei_module(c, name, lib_ifc),
                        .None -> match ffi::load(loader, path, c.dir) {
                            .Err(err_msg) -> state::error_at(c, imp.span.start, string::join([
                                "cannot import \"", path, "\": ", err_msg
                            ], "")),
                            .Ok(raw_pkg) -> {
                                let pkg = iface_io::rewrite_ffi_aliases(&c.solver, raw_pkg, name, path_aliases);
                                c.imports = state::set_pair(c.imports, name, pkg);
                                let _ = slice::fold(pkg.types, (), |_, tp| {
                                    c.foreign_types = state::set_pair(c.foreign_types, tp.0, tp.1);
                                    if slice::len(tp.1.derives) > 0 {
                                        c.derives = state::set_pair(c.derives, tp.0, tp.1.derives);
                                    };
                                });
                            }
                        }
                    }
                }
            }
        }
    });
    let _ = slice::fold(c.rei_deps, (), |_, dp| {
        if !state::has_str(imported, dp.0) {
            iface_io::surface_rei_types(c, dp.1);
        };
    });
}

fn last_seg(path: String) -> String {
    let slash = strings::lastIndexByte(path, '/');
    if slash >= 0 { string::from_bytes(string::as_bytes(path)[slash + 1..]) } else { path }
}

fn collect_using(c: &mut state::Checker, sp: surface::Span, name: String, target: surface::UsingTarget) -> Unit {
    match target {
        .ValueReexport(_) -> (),
        .TypeAlias { params, ty } -> if stypes::is_base_name(name) {
            state::error_at(c, sp.start, string::join(["cannot redefine built-in type \"", name, "\""], ""));
            state::mark_shadowed(c, sp);
        } else if type_exists(c, name) {
            state::error_at(c, sp.start, string::join(["type \"", name, "\" is already declared"], ""));
            state::mark_shadowed(c, sp);
        } else {
            let (vars, _) = make_vars_of(c, params);
            c.aliases = state::set_pair(c.aliases, name, state::AliasInfo { params: vars, rhs: ty, target: None });
        }
    }
}

fn collect_type_decl(
    c: &mut state::Checker,
    sp: surface::Span,
    name: String,
    params: Slice<String>,
    where_: Slice<surface::Bound>,
    body: surface::TypeBody,
    derives: Slice<String>
) -> Unit {
    let (vars, by_name) = make_vars_of(c, params);
    c.tvars = by_name;
    c.xi = slice::empty();
    let where_caps = slice::fold(where_, (slice::empty() : Slice<(String, Slice<stypes::Type>)>), |acc, b| {
        let prev = option::or(state::lookup_pair(acc, b.var), slice::empty());
        let added = slice::map(b.constraints, |ct| resolve_where_constraint(c, ct));
        state::set_pair(acc, b.var, slice::concat(prev, added))
    });
    let (_, param_bounds) = slice::fold(params, (0, (slice::empty() : Slice<Slice<stypes::Type>>)), |(i, acc), p| {
        let bs = option::or(state::lookup_pair(where_caps, p), slice::empty());
        if slice::len(bs) > 0 {
            c.xi = slice::append(c.xi, (vars[i].id, bs));
        };
        (i + 1, slice::append(acc, bs))
    });

    match body.kind {
        .RecordBody(fields) -> {
            let fdefs = slice::map(fields, |f| state::FieldDef { name: f.name, ty: resolve_type(c, f.ty) });
            if type_exists(c, name) {
                state::error_at(c, sp.start, string::join(["type \"", name, "\" is already declared"], ""));
                state::mark_shadowed(c, sp);
            } else {
                c.records = state::set_pair(c.records, name, state::RecordDef {
                    name, params: vars, param_bounds, derives, fields: fdefs
                });
                if slice::len(derives) > 0 {
                    c.derives = state::set_pair(c.derives, name, derives);
                };
            };
        },
        .SumBody(variants) -> {
            let mut seen_v = (slice::empty() : Slice<String>);
            let vdefs = slice::map(variants, |v| {
                if state::has_str(seen_v, v.name) {
                    state::error_at(c, v.span.start, string::join(["duplicate variant \"", v.name, "\" in type ", name], ""));
                };
                seen_v = state::add_str_unique(seen_v, v.name);
                let fts = slice::map(v.fields, |f| resolve_type(c, f.ty));
                let fns = slice::map(v.fields, |f| f.name);
                state::VariantDef { name: v.name, fields: fts, field_names: fns, is_record: v.is_record }
            });
            if type_exists(c, name) {
                state::error_at(c, sp.start, string::join(["type \"", name, "\" is already declared"], ""));
                state::mark_shadowed(c, sp);
            } else {
                c.adts = state::set_pair(c.adts, name, state::ADTDef {
                    name, params: vars, param_bounds, derives, variants: vdefs
                });
                if slice::len(derives) > 0 {
                    c.derives = state::set_pair(c.derives, name, derives);
                };
            };
        },
        .AliasBody(_) -> ()
    };
    c.tvars = slice::empty();
    c.xi = slice::empty();
}

fn reject_iface_method_tvars(
    c: &mut state::Checker,
    allowed: Slice<String>,
    ms: surface::MethodSig,
    owner: String
) -> Unit {
    let used0 = slice::fold(ms.params, slice::empty(), |acc, p| collect_type_vars(p.ty, acc));
    let used = collect_type_vars(ms.result, used0);
    let bad = slice::filter(used, |n| !state::has_str(allowed, n));
    if slice::len(bad) > 0 {
        state::error_at(c, ms.span.start, string::join([
            "generic methods are not supported: method \"", ms.name, "\" on interface ", owner,
            " introduces type parameter ", string::join(bad, ", "),
            "; an interface method may mention only ", owner, "'s own type parameters"
        ], ""));
    };
}

fn collect_interface_decl(
    c: &mut state::Checker,
    sp: surface::Span,
    name: String,
    params: Slice<String>,
    embeds: Slice<surface::TypeExpr>,
    methods: Slice<surface::MethodSig>
) -> Unit {
    let (vars, by_name) = make_vars_of(c, params);
    c.tvars = by_name;
    c.xi = slice::empty();
    let embs = slice::map(embeds, |e| resolve_constraint(c, e));
    let mdefs = slice::map(methods, |ms| {
        reject_iface_method_tvars(c, params, ms, name);
        state::MethodInfo {
            name: ms.name,
            recv: ms.recv,
            params: slice::map(ms.params, |p| resolve_type(c, p.ty)),
            result: resolve_type(c, ms.result),
            tparams: slice::empty()
        }
    });
    c.tvars = slice::empty();
    let ifc_dup = match state::lookup_pair(c.ifaces, name) { .Some(_) -> true, .None -> false };
    if type_exists(c, name) || ifc_dup {
        state::error_at(c, sp.start, string::join(["type \"", name, "\" is already declared"], ""));
        state::mark_shadowed(c, sp);
    } else {
        c.ifaces = state::set_pair(c.ifaces, name, state::IfaceDef { name, params: vars, embeds: embs, methods: mdefs });
    };
}

pub fn owner_params(
    c: &state::Checker,
    name: String
) -> (Slice<state::VarRef>, Slice<(String, stypes::Type)>, Slice<(Int, Slice<stypes::Type>)>) {
    let (params, pb) = match state::lookup_pair(c.records, name) {
        .Some(r) -> (r.params, r.param_bounds),
        .None -> match state::lookup_pair(c.adts, name) {
            .Some(a) -> (a.params, a.param_bounds),
            .None -> (slice::empty(), slice::empty())
        }
    };
    let by_name = slice::map(params, |v| (v.name, state::var_type(v)));
    let (_, bounds) = slice::fold(params, (0, (slice::empty() : Slice<(Int, Slice<stypes::Type>)>)), |(i, acc), v| {
        if i < slice::len(pb) && slice::len(pb[i]) > 0 {
            (i + 1, slice::append(acc, (v.id, pb[i])))
        } else {
            (i + 1, acc)
        }
    });
    (params, by_name, bounds)
}

pub fn impl_tvars(
    c: &state::Checker,
    owner: String,
    impl_params: Slice<String>
) -> (Slice<state::VarRef>, Slice<(String, stypes::Type)>, Slice<(Int, Slice<stypes::Type>)>) {
    let (vars, by_name, bounds) = owner_params(c, owner);
    if slice::len(impl_params) == 0 {
        (vars, by_name, bounds)
    } else {
        let (_, renamed) = slice::fold(impl_params, (0, (slice::empty() : Slice<(String, stypes::Type)>)), |(i, acc), pname| {
            if i < slice::len(vars) {
                (i + 1, state::set_pair(acc, pname, state::var_type(vars[i])))
            } else {
                (i + 1, acc)
            }
        });
        (vars, renamed, bounds)
    }
}

fn collect_impl_decl(
    c: &mut state::Checker,
    sp: surface::Span,
    ty: surface::TypeName,
    impl_params: Slice<String>,
    methods: Slice<surface::Method>
) -> Unit {
    let owner = ty.name;
    let has_rec = match state::lookup_pair(c.records, owner) { .Some(_) -> true, .None -> false };
    let has_adt = match state::lookup_pair(c.adts, owner) { .Some(_) -> true, .None -> false };
    if !has_rec && !has_adt {
        state::error_at(c, sp.start, string::join([
            "cannot define methods on ", owner, ": methods may be added only to a record or sum type declared in this module"
        ], ""));
    };
    let (vars, by_name, bounds) = impl_tvars(c, owner, impl_params);
    let n = slice::len(impl_params);
    if n != 0 && n != slice::len(vars) {
        state::error_at(c, sp.start, string::join([
            "impl of ", owner, " declares ", string_int(n), " type parameter(s), but ",
            owner, " declares ", string_int(slice::len(vars))
        ], ""));
    };
    c.tvars = by_name;
    c.xi = bounds;
    let owner_var_names = slice::map(by_name, |p| p.0);

    let _ = slice::fold(methods, (), |_, m| {
        match state::lookup_method(c, owner, m.name) {
            .Some(_) -> {
                state::error_at(c, m.span.start, string::join(["method \"", m.name, "\" is already defined on ", owner], ""));
                state::mark_shadowed(c, m.span);
            },
            .None -> {
                let u0 = slice::fold(m.params, slice::empty(), |acc, p| collect_type_vars(p.ty, acc));
                let used = collect_type_vars(m.result, u0);
                let own_tp_names = slice::filter(used, |vn| !state::has_str(owner_var_names, vn));
                let (mtparams, mt_by_name) = make_vars_of(c, own_tp_names);
                c.tvars = slice::concat(by_name, mt_by_name);
                let ps = slice::map(m.params, |p| resolve_type(c, p.ty));
                let res = resolve_type(c, m.result);
                state::set_method(c, owner, m.name, state::MethodInfo {
                    name: m.name,
                    recv: m.recv,
                    params: ps,
                    result: res,
                    tparams: mtparams
                });
                c.tvars = by_name;
            }
        }
    });
    c.tvars = slice::empty();
    c.xi = slice::empty();
}

fn collect_fn_decl(
    c: &mut state::Checker,
    sp: surface::Span,
    name: String,
    params: Slice<surface::Param>,
    result: surface::TypeExpr,
    where_: Slice<surface::Bound>
) -> Unit {
    let u0 = slice::fold(params, slice::empty(), |acc, p| collect_type_vars(p.ty, acc));
    let u1 = collect_type_vars(result, u0);
    let var_names = slice::fold(where_, u1, |acc, b| state::add_str_unique(acc, b.var));
    let (vars, by_name) = make_vars_of(c, var_names);
    c.tvars = by_name;
    let mut bounds = (slice::empty() : Slice<(Int, Slice<stypes::Type>)>);
    let _ = slice::fold(where_, (), |_, b| {
        let matched = slice::filter(vars, |v| v.name == b.var);
        if slice::len(matched) > 0 {
            let vid = matched[0].id;
            let prev = option::or(state::lookup_int_pair(bounds, vid), slice::empty());
            let cs = slice::map(b.constraints, |ct| resolve_where_constraint(c, ct));
            let without = slice::filter(bounds, |p| p.0 != vid);
            bounds = slice::append(without, (vid, slice::concat(prev, cs)));
        };
    });
    c.xi = bounds;
    let pts = slice::map(params, |p| resolve_type(c, p.ty));
    let rt = resolve_type(c, result);
    c.tvars = slice::empty();
    c.xi = slice::empty();

    let sch = stypes::Scheme {
        vars: slice::map(vars, |v| (v.id, v.name)),
        bounds,
        ty: stypes::Type::Fn { params: pts, result: rt }
    };
    match state::lookup_pair(c.sigma, name) {
        .Some(_) -> {
            state::error_at(c, sp.start, string::join(["function \"", name, "\" is already declared"], ""));
            state::mark_shadowed(c, sp);
        },
        .None -> {
            c.sigma = state::set_pair(c.sigma, name, sch);
            c.info.fn_schemes = state::set_pair(c.info.fn_schemes, name, sch);
        }
    };
}

fn reexport_scheme(c: &mut state::Checker, e: surface::Expr) -> Option<stypes::Scheme> {
    match e.kind {
        .Ident(name) -> state::lookup_pair(c.sigma, name),
        .FieldAccess { recv, name, path: _ } -> match recv.kind {
            .Ident(mod_name) -> match state::lookup_pair(c.rei_modules, mod_name) {
                .None -> None,
                .Some(dep) -> {
                    let found = slice::filter(dep.funcs, |f| f.name == name);
                    if slice::len(found) > 0 {
                        Some(iface_io::import_scheme(c, state::local_type_names(&dep), dep.go_pkg_name, found[0].scheme))
                    } else {
                        None
                    }
                }
            },
            _ -> None
        },
        _ -> None
    }
}

fn collect_value_reexport(c: &mut state::Checker, sp: surface::Span, name: String, val: surface::Expr) -> Unit {
    match reexport_scheme(c, val) {
        .None -> {
            state::error_at(c, sp.start, string::join([
                "re-exported value in `using ", name, "` is not a function or value in scope"
            ], ""));
            state::mark_shadowed(c, sp);
        },
        .Some(sch) -> match state::lookup_pair(c.sigma, name) {
            .Some(_) -> {
                state::error_at(c, sp.start, string::join(["\"", name, "\" is already declared"], ""));
                state::mark_shadowed(c, sp);
            },
            .None -> {
                c.sigma = state::set_pair(c.sigma, name, sch);
                c.info.fn_schemes = state::set_pair(c.info.fn_schemes, name, sch);
            }
        }
    }
}

pub fn collect_module(c: &mut state::Checker, m: surface::Module) -> Unit {
    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .UsingDecl { is_pub: _, name, target } -> collect_using(c, d.span, name, target),
        _ -> ()
    });
    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .TypeDecl { is_pub: _, name, params, where_, body, derives } -> collect_type_decl(c, d.span, name, params, where_, body, derives),
        .InterfaceDecl { is_pub: _, name, params, embeds, methods } -> collect_interface_decl(c, d.span, name, params, embeds, methods),
        _ -> ()
    });
    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .UsingDecl { is_pub: _, name, target: _ } -> match state::lookup_pair(c.aliases, name) {
            .Some(ai) -> { let _ = resolve_alias(c, name, ai, d.span.start); },
            .None -> ()
        },
        _ -> ()
    });
    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .ImplDecl { ty, params, methods } -> collect_impl_decl(c, d.span, ty, params, methods),
        _ -> ()
    });
    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .FnDecl { is_pub: _, name, params, result, where_, body: _ } -> collect_fn_decl(c, d.span, name, params, result, where_),
        _ -> ()
    });
    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .UsingDecl { is_pub: _, name, target } -> match target {
            .ValueReexport(val) -> collect_value_reexport(c, d.span, name, val),
            .TypeAlias { params: _, ty: _ } -> ()
        },
        _ -> ()
    });
    let pending = c.pending_type_refs;
    c.pending_type_refs = slice::empty();
    let _ = slice::fold(pending, (), |_, r| {
        if !known_type_name(c, r.name) {
            state::error_at(c, r.pos, string::join(["unknown type \"", r.name, "\""], ""));
        };
    });
    c.collected = true;
}

pub fn validate_constraints(c: &mut state::Checker) -> Unit {
    let pending = c.pending_constr;
    let _ = slice::fold(pending, (), |_, pc| {
        let is_ifc = match state::lookup_pair(c.ifaces, pc.name) { .Some(_) -> true, .None -> false };
        if !entail_exhaust::is_builtin_cap(pc.name) && !is_ifc {
            state::error_at(c, pc.pos, string::join([
                "unknown capability or interface \"", pc.name, "\" in a where bound"
            ], ""));
        };
    });
}

fn decl_field_types(c: &state::Checker, name: String) -> Slice<stypes::Type> {
    match state::lookup_pair(c.adts, name) {
        .Some(a) -> slice::fold(a.variants, slice::empty(), |acc, v| slice::concat(acc, v.fields)),
        .None -> match state::lookup_pair(c.records, name) {
            .Some(r) -> slice::map(r.fields, |f| f.ty),
            .None -> slice::empty()
        }
    }
}

pub fn validate_derives(c: &mut state::Checker, m: surface::Module) -> Unit {
    let ord_con = stypes::base("Ord");
    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .TypeDecl { is_pub: _, name, params: _, where_: _, body: _, derives } -> if state::has_str(derives, "Ord") {
            let (_, _, bounds) = owner_params(c, name);
            c.xi = bounds;
            let fts = decl_field_types(c, name);
            let _ = slice::fold(fts, (), |_, ft| {
                if !entail_exhaust::entails(c, ft, ord_con) {
                    state::error_at(c, d.span.start, string::join([
                        "derive(Ord) requires every field to be Ord, but ", stypes::show(&c.solver, ft),
                        " is not — a field must be a number, Byte, String, an Ord-bounded type parameter, or an Ord-deriving type"
                    ], ""));
                };
            });
            c.xi = slice::empty();
        },
        _ -> ()
    });
}
