import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/typing/solver" as stypes
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "rei.bootstrap/types"
import "strconv"
import "strings"

type Importer = {
    vars: Slice<(String, state::VarRef)>,
    local: Slice<String>,
    pkg: String
}

fn new_importer(local: Slice<String>, pkg: String) -> Importer {
    Importer { vars: slice::empty(), local, pkg }
}

fn importer_bind(c: &mut state::Checker, im: &mut Importer, name: String) -> state::VarRef {
    match state::lookup_pair(im.vars, name) {
        .Some(v) -> v,
        .None -> {
            let v = state::fresh_var(c, name);
            im.vars = slice::append(im.vars, (name, v));
            v
        }
    }
}

fn import_types(c: &mut state::Checker, im: &mut Importer, ts: Slice<types::Type>) -> Slice<stypes::Type> {
    slice::map(ts, |t| import_type(c, im, t))
}

fn import_type(c: &mut state::Checker, im: &mut Importer, t: types::Type) -> stypes::Type {
    match t {
        .Con { name, args } -> {
            let qname = if im.pkg != "" && state::has_str(im.local, name) {
                string::join([im.pkg, ".", name], "")
            } else {
                name
            };
            if slice::len(args) == 0 {
                option::or(stypes::lookup_base(qname), stypes::base(qname))
            } else {
                stypes::Type::Con { name: qname, args: import_types(c, im, args) }
            }
        },
        .Var(name) -> state::var_type(importer_bind(c, im, name)),
        .Fn { params, result } -> stypes::Type::Fn {
            params: import_types(c, im, params),
            result: import_type(c, im, result)
        },
        .Ref { mut_, elem } -> stypes::Type::Ref { mut_, elem: import_type(c, im, elem) },
        .Tuple(elems) -> stypes::Type::Tuple(import_types(c, im, elems))
    }
}

fn import_params(c: &mut state::Checker, im: &mut Importer, ps: Slice<iface::Param>) -> (Slice<state::VarRef>, Slice<Slice<stypes::Type>>) {
    let vars = slice::map(ps, |p| importer_bind(c, im, p.name));
    let bounds = slice::map(ps, |p| import_types(c, im, p.bounds));
    (vars, bounds)
}

pub fn import_scheme(c: &mut state::Checker, local: Slice<String>, pkg: String, s: iface::Scheme) -> stypes::Scheme {
    let mut im = new_importer(local, pkg);
    let (vars, bounds) = import_params(c, &mut im, s.params);
    let ty = import_type(c, &mut im, s.ty);
    let var_pairs = slice::map(vars, |v| (v.id, v.name));
    let (_, bound_pairs) = slice::fold(vars, (0, (slice::empty() : Slice<(Int, Slice<stypes::Type>)>)), |(i, acc), v| {
        if i < slice::len(bounds) && slice::len(bounds[i]) > 0 {
            (i + 1, slice::append(acc, (v.id, bounds[i])))
        } else {
            (i + 1, acc)
        }
    });
    stypes::Scheme { vars: var_pairs, bounds: bound_pairs, ty }
}

fn import_recv(r: iface::Receiver) -> surface::Receiver {
    match r {
        .RecvValue -> .RecvValue,
        .RecvRef -> .RecvRef,
        .RecvRefMut -> .RecvRefMut,
        .RecvNone -> .RecvNone
    }
}

fn import_method(c: &mut state::Checker, im: &mut Importer, m: iface::Method) -> state::MethodInfo {
    state::MethodInfo {
        name: m.name,
        recv: import_recv(m.recv),
        params: import_types(c, im, m.params),
        result: import_type(c, im, m.result),
        tparams: slice::empty()
    }
}

pub fn import_adt_bare(c: &mut state::Checker, a: iface::ADT) -> state::ADTDef {
    let mut im = new_importer(slice::empty(), "");
    let (vars, bounds) = import_params(c, &mut im, a.params);
    let variants = slice::map(a.variants, |v| state::VariantDef {
        name: v.name,
        fields: import_types(c, &mut im, v.fields),
        field_names: v.field_names,
        is_record: v.is_record
    });
    state::ADTDef { name: a.name, params: vars, param_bounds: bounds, derives: a.derives, variants }
}

pub fn surface_rei_types(c: &mut state::Checker, dep: iface::Module) -> Unit {
    let local = state::local_type_names(&dep);
    let pkg = dep.go_pkg_name;
    if pkg != "" {
        c.rei_type_modules = state::set_pair(c.rei_type_modules, pkg, dep);
    };
    let mut owner_imps = (slice::empty() : Slice<(String, Importer)>);
    let _ = slice::fold(dep.adts, (), |_, a| {
        let mut im = new_importer(local, pkg);
        let q = if pkg != "" { string::join([pkg, ".", a.name], "") } else { a.name };
        let (vars, bounds) = import_params(c, &mut im, a.params);
        let variants = slice::map(a.variants, |v| state::VariantDef {
            name: v.name,
            fields: import_types(c, &mut im, v.fields),
            field_names: v.field_names,
            is_record: v.is_record
        });
        c.adts = state::set_pair(c.adts, q, state::ADTDef {
            name: q, params: vars, param_bounds: bounds, derives: a.derives, variants
        });
        if slice::len(a.derives) > 0 {
            c.derives = state::set_pair(c.derives, q, a.derives);
        };
        owner_imps = state::set_pair(owner_imps, a.name, im);
    });
    let _ = slice::fold(dep.records, (), |_, r| {
        let mut im = new_importer(local, pkg);
        let q = if pkg != "" { string::join([pkg, ".", r.name], "") } else { r.name };
        let (vars, bounds) = import_params(c, &mut im, r.params);
        let fields = slice::map(r.fields, |f| state::FieldDef {
            name: f.name, ty: import_type(c, &mut im, f.ty)
        });
        c.records = state::set_pair(c.records, q, state::RecordDef {
            name: q, params: vars, param_bounds: bounds, derives: r.derives, fields
        });
        if slice::len(r.derives) > 0 {
            c.derives = state::set_pair(c.derives, q, r.derives);
        };
        owner_imps = state::set_pair(owner_imps, r.name, im);
    });
    let _ = slice::fold(dep.interfaces, (), |_, d| {
        let mut im = new_importer(local, pkg);
        let q = if pkg != "" { string::join([pkg, ".", d.name], "") } else { d.name };
        let (vars, _) = import_params(c, &mut im, d.params);
        let embeds = import_types(c, &mut im, d.embeds);
        let methods = slice::map(d.methods, |m| import_method(c, &mut im, m));
        c.ifaces = state::set_pair(c.ifaces, q, state::IfaceDef {
            name: q, params: vars, embeds, methods
        });
        owner_imps = state::set_pair(owner_imps, d.name, im);
    });
    let _ = slice::fold(dep.impls, (), |_, imp_block| {
        let mut im = option::or(state::lookup_pair(owner_imps, imp_block.owner), new_importer(local, pkg));
        let q = if pkg != "" { string::join([pkg, ".", imp_block.owner], "") } else { imp_block.owner };
        let ms = slice::map(imp_block.methods, |m| (m.name, import_method(c, &mut im, m)));
        c.methods = state::set_pair(c.methods, q, ms);
    });
    let _ = slice::fold(dep.aliases, (), |_, al| {
        let mut im = new_importer(local, pkg);
        let q = if pkg != "" { string::join([pkg, ".", al.name], "") } else { al.name };
        let (vars, _) = import_params(c, &mut im, al.params);
        let target = import_type(c, &mut im, al.target);
        c.rei_aliases = state::set_pair(c.rei_aliases, q, state::AliasDef { params: vars, target });
    });
}

pub fn surface_rei_module(c: &mut state::Checker, name: String, raw_dep: iface::Module) -> Unit {
    let dep = if name != "" && name != raw_dep.go_pkg_name && !raw_dep.same_package {
        { ..raw_dep, go_pkg_name: name }
    } else {
        raw_dep
    };
    c.rei_modules = state::set_pair(c.rei_modules, name, dep);
    surface_rei_types(c, dep);
}

fn export_type(c: &state::Checker, t: stypes::Type) -> types::Type {
    option::or(stypes::solved(&c.solver, t), types::t_unit())
}

fn export_types(c: &state::Checker, ts: Slice<stypes::Type>) -> Slice<types::Type> {
    slice::map(ts, |t| export_type(c, t))
}

fn export_params(c: &state::Checker, vars: Slice<state::VarRef>, bounds: Slice<Slice<stypes::Type>>) -> Slice<iface::Param> {
    let (_, out) = slice::fold(vars, (0, (slice::empty() : Slice<iface::Param>)), |(i, acc), v| {
        let bs = if i < slice::len(bounds) { export_types(c, bounds[i]) } else { slice::empty() };
        (i + 1, slice::append(acc, iface::Param { name: v.name, bounds: bs }))
    });
    out
}

pub fn export_scheme(c: &state::Checker, sch: stypes::Scheme) -> iface::Scheme {
    let params = slice::map(sch.vars, |vp| {
        let bs = option::or(state::lookup_int_pair(sch.bounds, vp.0), slice::empty());
        iface::Param { name: vp.1, bounds: export_types(c, bs) }
    });
    iface::Scheme { params, ty: export_type(c, sch.ty) }
}

fn export_recv(r: surface::Receiver) -> iface::Receiver {
    match r {
        .RecvValue -> .RecvValue,
        .RecvRef -> .RecvRef,
        .RecvRefMut -> .RecvRefMut,
        .RecvNone -> .RecvNone
    }
}

fn export_method(c: &state::Checker, m: state::MethodInfo) -> iface::Method {
    iface::Method {
        name: m.name,
        recv: export_recv(m.recv),
        params: export_types(c, m.params),
        result: export_type(c, m.result)
    }
}

pub fn exported_iface(c: &state::Checker, m: surface::Module) -> iface::Module {
    let mut fn_names = slice::empty();
    let mut adt_names = slice::empty();
    let mut rec_names = slice::empty();
    let mut ifc_names = slice::empty();
    let mut alias_names = slice::empty();

    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .FnDecl { is_pub, name, params, result, where_, body } -> if is_pub {
            fn_names = state::add_str_unique(fn_names, name);
        },
        .TypeDecl { is_pub, name, params, where_, body, derives } -> if is_pub {
            match state::lookup_pair(c.adts, name) {
                .Some(_) -> { adt_names = state::add_str_unique(adt_names, name); },
                .None -> ()
            };
            match state::lookup_pair(c.records, name) {
                .Some(_) -> { rec_names = state::add_str_unique(rec_names, name); },
                .None -> ()
            };
        },
        .InterfaceDecl { is_pub, name, params, embeds, methods } -> if is_pub {
            ifc_names = state::add_str_unique(ifc_names, name);
        },
        .UsingDecl { is_pub, name, target } -> if is_pub {
            match target {
                .ValueReexport(_) -> { fn_names = state::add_str_unique(fn_names, name); },
                .TypeAlias { params: _, ty: _ } -> { alias_names = state::add_str_unique(alias_names, name); }
            };
        },
        _ -> ()
    });

    let adts = slice::fold(state::sort_strings(adt_names), slice::empty(), |acc, name| {
        match state::lookup_pair(c.adts, name) {
            .None -> acc,
            .Some(a) -> {
                let vs = slice::map(a.variants, |v| iface::Variant {
                    name: v.name,
                    fields: export_types(c, v.fields),
                    field_names: v.field_names,
                    is_record: v.is_record
                });
                let out_a = iface::ADT {
                    name: a.name,
                    params: export_params(c, a.params, a.param_bounds),
                    derives: state::sort_strings(a.derives),
                    variants: vs
                };
                slice::append(acc, out_a)
            }
        }
    });

    let records = slice::fold(state::sort_strings(rec_names), slice::empty(), |acc, name| {
        match state::lookup_pair(c.records, name) {
            .None -> acc,
            .Some(r) -> {
                let fs = slice::map(r.fields, |f| iface::Field {
                    name: f.name,
                    ty: export_type(c, f.ty)
                });
                let out_r = iface::Record {
                    name: r.name,
                    params: export_params(c, r.params, r.param_bounds),
                    derives: state::sort_strings(r.derives),
                    fields: fs
                };
                slice::append(acc, out_r)
            }
        }
    });

    let interfaces = slice::fold(state::sort_strings(ifc_names), slice::empty(), |acc, name| {
        match state::lookup_pair(c.ifaces, name) {
            .None -> acc,
            .Some(d) -> {
                let ms = slice::map(d.methods, |mi| export_method(c, mi));
                let out_d = iface::Interface {
                    name: d.name,
                    params: export_params(c, d.params, slice::empty()),
                    embeds: export_types(c, d.embeds),
                    methods: ms
                };
                slice::append(acc, out_d)
            }
        }
    });

    let aliases = slice::fold(state::sort_strings(alias_names), slice::empty(), |acc, name| {
        match state::lookup_pair(c.aliases, name) {
            .None -> acc,
            .Some(a) -> match a.target {
                .None -> acc,
                .Some(tgt) -> slice::append(acc, iface::Alias {
                    name,
                    params: export_params(c, a.params, slice::empty()),
                    target: export_type(c, tgt)
                })
            }
        }
    });

    let funcs = slice::fold(state::sort_strings(fn_names), slice::empty(), |acc, name| {
        match state::lookup_pair(c.sigma, name) {
            .None -> acc,
            .Some(sch) -> slice::append(acc, iface::NamedScheme { name, scheme: export_scheme(c, sch) })
        }
    });

    let exported_owners = state::sort_strings(slice::concat(adt_names, rec_names));
    let impls = slice::fold(exported_owners, slice::empty(), |acc, owner| {
        match state::lookup_pair(c.methods, owner) {
            .None -> acc,
            .Some(ms) -> if slice::len(ms) == 0 {
                acc
            } else {
                let mnames = state::sort_strings(slice::map(ms, |p| p.0));
                let exported_ms = slice::fold(mnames, slice::empty(), |macc, mn| {
                    match state::lookup_pair(ms, mn) {
                        .Some(mi) -> slice::append(macc, export_method(c, mi)),
                        .None -> macc
                    }
                });
                slice::append(acc, iface::Impl { owner, methods: exported_ms })
            }
        }
    });

    let deps = state::sort_strings(slice::fold(c.rei_modules, slice::empty(), |acc, p| {
        if p.1.go_import_path != "" { state::add_str_unique(acc, p.1.go_import_path) } else { acc }
    }));

    iface::Module {
        go_import_path: "",
        go_pkg_name: "",
        same_package: false,
        deps,
        adts,
        records,
        interfaces,
        aliases,
        funcs,
        impls
    }
}

fn rewrite_ffi_type(s: &stypes::Solver, qual_map: Slice<(String, String)>, t: stypes::Type) -> stypes::Type {
    stypes::map_type(s, t, |n| match n {
        .Con { name, args } -> match state::lookup_pair(qual_map, name) {
            .Some(nq) -> stypes::Type::Con { name: nq, args },
            .None -> stypes::Type::Con { name, args }
        },
        other -> other
    })
}

fn rewrite_ffi_sig(s: &stypes::Solver, qual_map: Slice<(String, String)>, sig: ffi::FnSig) -> ffi::FnSig {
    if sig.opaque != "" {
        sig
    } else {
        {
            ..sig,
            params: slice::map(sig.params, |p| rewrite_ffi_type(s, qual_map, p)),
            result: rewrite_ffi_type(s, qual_map, sig.result)
        }
    }
}

pub fn rewrite_ffi_aliases(
    s: &stypes::Solver,
    pkg: ffi::Package,
    self_name: String,
    path_aliases: Slice<(String, String)>
) -> ffi::Package {
    let qual_map = slice::fold(pkg.types, (slice::empty() : Slice<(String, String)>), |acc, p| {
        let qual = p.0;
        let ft = p.1;
        let target_sel = if ft.import_path == pkg.path && self_name != "" {
            self_name
        } else {
            option::or(state::lookup_pair(path_aliases, ft.import_path), ft.pkg_name)
        };
        let dot = strings::lastIndexByte(qual, '.');
        if dot >= 0 {
            let bs = string::as_bytes(qual);
            let bare = string::from_bytes(bs[dot + 1..]);
            let nq = string::join([target_sel, ".", bare], "");
            if nq != qual { slice::append(acc, (qual, nq)) } else { acc }
        } else {
            acc
        }
    });
    let eff_self = if self_name != "" { self_name } else { pkg.name };
    if slice::len(qual_map) == 0 && eff_self == pkg.name {
        pkg
    } else {
        let funcs = slice::map(pkg.funcs, |p| (p.0, rewrite_ffi_sig(s, qual_map, p.1)));
        let values = slice::map(pkg.values, |p| (p.0, ffi::ValueSig {
            go_name: p.1.go_name,
            ty: rewrite_ffi_type(s, qual_map, p.1.ty)
        }));
        let types = slice::map(pkg.types, |p| {
            let old_qual = p.0;
            let ft = p.1;
            let new_pkg_name = if ft.import_path == pkg.path && self_name != "" {
                self_name
            } else {
                option::or(state::lookup_pair(path_aliases, ft.import_path), ft.pkg_name)
            };
            let new_qual = option::or(state::lookup_pair(qual_map, old_qual), old_qual);
            let methods = slice::map(ft.methods, |mp| (mp.0, rewrite_ffi_sig(s, qual_map, mp.1)));
            let fields = slice::map(ft.fields, |f| {
                ..f,
                ty: rewrite_ffi_type(s, qual_map, f.ty)
            });
            (new_qual, {
                ..ft,
                name: new_qual,
                pkg_name: new_pkg_name,
                methods,
                fields
            })
        });
        ffi::Package { path: pkg.path, name: eff_self, funcs, values, types }
    }
}

pub fn unquote_import(raw: String) -> Option<String> {
    let (s, err) = strconv::unquote(raw);
    match err {
        .Some(_) -> None,
        .None -> Some(s)
    }
}
