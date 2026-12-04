import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/ffi"
import "rei.bootstrap/compiler/stdlib"
import "rei.bootstrap/iface"
import "rei.bootstrap/surface"
import "rei.bootstrap/types"

pub using VarRef = state::VarRef
pub using FieldDef = state::FieldDef
pub using VariantDef = state::VariantDef
pub using ADTDef = state::ADTDef
pub using RecordDef = state::RecordDef
pub using MethodInfo = state::MethodInfo
pub using IfaceDef = state::IfaceDef
pub using AliasInfo = state::AliasInfo
pub using AliasDef = state::AliasDef
pub using IdentKind = state::IdentKind
pub using ConRef = state::ConRef
pub using Info = state::Info
pub using Checker = state::Checker
pub using CheckedFile = state::CheckedFile
pub using CheckedPackage = state::CheckedPackage

pub using is_prelude_module = entail_exhaust::is_prelude_module
pub using lookup_pair = state::lookup_pair
pub using lookup_int_pair = state::lookup_int_pair
pub using lookup_span_pair = state::lookup_span_pair
pub using find_variant = state::find_variant
pub using find_field = state::find_field
pub using lookup_method = state::lookup_method
pub using var_type = state::var_type
pub using resolve_type = collect::resolve_type

pub type BuiltinStd = {
    prelude_mods: Slice<(String, iface::Module)>,
    std_libs: Slice<(String, iface::Module)>
}

pub fn build_builtin_std(loader: &mut ffi::Loader) -> BuiltinStd {
    let prelude_mods = slice::map(stdlib::modules(), |m| {
        let mut c = state::new_checker("", slice::empty());
        collect::load_imports(&mut c, m.ast, loader, slice::empty());
        collect::collect_module(&mut c, m.ast);
        checker::check_module_decls(&mut c, slice::empty(), m.ast);
        if diag::has_errors(c.diags) {
            debug::abort(string::concat("stdlib: type errors in prelude module ", m.name))
        } else {
            (m.name, iface_io::exported_iface(&c, m.ast))
        }
    });
    let std_libs = slice::map(stdlib::libraries(), |lib| {
        let mut c = state::new_checker("", slice::empty());
        entail_exhaust::register_prelude_from_ifaces(&mut c, prelude_mods);
        collect::load_imports(&mut c, lib.ast, loader, slice::empty());
        collect::collect_module(&mut c, lib.ast);
        collect::validate_constraints(&mut c);
        collect::validate_derives(&mut c, lib.ast);
        checker::check_module_decls(&mut c, prelude_mods, lib.ast);
        if diag::has_errors(c.diags) {
            debug::abort(string::concat("stdlib: type errors in library ", lib.import_path))
        } else {
            let raw_ifc = iface_io::exported_iface(&c, lib.ast);
            let ifc = { ..raw_ifc, go_import_path: lib.import_path, go_pkg_name: lib.name, same_package: false };
            (lib.import_path, ifc)
        }
    });
    BuiltinStd { prelude_mods, std_libs }
}

pub fn check_file(
    m: surface::Module,
    rei_deps: Slice<(String, iface::Module)>,
    dir: String,
    loader: &mut ffi::Loader,
    bstd: &BuiltinStd,
    with_prelude: Bool
) -> (CheckedFile, iface::Module, Slice<diag::Diagnostic>) {
    let mut c = state::new_checker(dir, rei_deps);
    if with_prelude {
        entail_exhaust::register_prelude_from_ifaces(&mut c, bstd.prelude_mods);
    };
    collect::load_imports(&mut c, m, loader, bstd.std_libs);
    collect::collect_module(&mut c, m);
    if with_prelude {
        collect::validate_constraints(&mut c);
        collect::validate_derives(&mut c, m);
    };
    let pmods = if with_prelude { bstd.prelude_mods } else { slice::empty() };
    checker::check_module_decls(&mut c, pmods, m);
    let ifc = iface_io::exported_iface(&c, m);
    let diags = c.diags;
    (state::CheckedFile { stem: "", checker: c }, ifc, diags)
}

fn reexport_scheme_from_ifaces(
    e: surface::Expr,
    stem: String,
    ifaces: Slice<(String, iface::Module)>
) -> Option<iface::Scheme> {
    match e.kind {
        .Ident(name) -> match state::lookup_pair(ifaces, stem) {
            .None -> None,
            .Some(sib) -> {
                let found = slice::filter(sib.funcs, |f| f.name == name);
                if slice::len(found) > 0 { Some(found[0].scheme) } else { None }
            }
        },
        .FieldAccess { recv, name, path: _ } -> match recv.kind {
            .Ident(sib_name) -> match state::lookup_pair(ifaces, sib_name) {
                .None -> None,
                .Some(sib) -> {
                    let found = slice::filter(sib.funcs, |f| f.name == name);
                    if slice::len(found) > 0 { Some(found[0].scheme) } else { None }
                }
            },
            _ -> None
        },
        _ -> None
    }
}

fn upsert_named_scheme(funcs: Slice<iface::NamedScheme>, name: String, sch: iface::Scheme) -> Slice<iface::NamedScheme> {
    let without = slice::filter(funcs, |f| f.name != name);
    let added = slice::append(without, iface::NamedScheme { name, scheme: sch });
    let sorted_names = state::sort_strings(slice::map(added, |f| f.name));
    slice::fold(sorted_names, slice::empty(), |acc, n| {
        let matched = slice::filter(added, |f| f.name == n);
        if slice::len(matched) > 0 { slice::append(acc, matched[0]) } else { acc }
    })
}

fn resolve_value_reexports(
    stems: Slice<String>,
    files: Slice<(String, surface::Module)>,
    ifaces: Slice<(String, iface::Module)>
) -> Slice<(String, iface::Module)> {
    slice::fold(stems, ifaces, |acc_ifaces, stem| {
        match state::lookup_pair(files, stem) {
            .None -> acc_ifaces,
            .Some(f) -> slice::fold(f.decls, acc_ifaces, |cur_ifaces, d| match d.kind {
                .UsingDecl { is_pub: _, name, target } -> match target {
                    .ValueReexport(val) -> match reexport_scheme_from_ifaces(val, stem, cur_ifaces) {
                        .None -> cur_ifaces,
                        .Some(sch) -> match state::lookup_pair(cur_ifaces, stem) {
                            .None -> cur_ifaces,
                            .Some(cur_m) -> {
                                let updated = { ..cur_m, funcs: upsert_named_scheme(cur_m.funcs, name, sch) };
                                state::set_pair(cur_ifaces, stem, updated)
                            }
                        }
                    },
                    .TypeAlias { params: _, ty: _ } -> cur_ifaces
                },
                _ -> cur_ifaces
            })
        }
    })
}

fn rewrite_type_con(t: types::Type, sib_to_root: Slice<(String, String)>) -> types::Type {
    match t {
        .Con { name, args } -> {
            let n2 = option::or(state::lookup_pair(sib_to_root, name), name);
            if slice::len(args) == 0 {
                types::base(n2)
            } else {
                types::Type::Con { name: n2, args: slice::map(args, |a| rewrite_type_con(a, sib_to_root)) }
            }
        },
        .Fn { params, result } -> types::Type::Fn {
            params: slice::map(params, |p| rewrite_type_con(p, sib_to_root)),
            result: rewrite_type_con(result, sib_to_root)
        },
        .Ref { mut_, elem } -> types::Type::Ref { mut_, elem: rewrite_type_con(elem, sib_to_root) },
        .Tuple(elems) -> types::Type::Tuple(slice::map(elems, |e| rewrite_type_con(e, sib_to_root))),
        .Var(v) -> types::Type::Var(v)
    }
}

fn rewrite_iface_params(ps: Slice<iface::Param>, sib_to_root: Slice<(String, String)>) -> Slice<iface::Param> {
    slice::map(ps, |p| iface::Param {
        name: p.name,
        bounds: slice::map(p.bounds, |b| rewrite_type_con(b, sib_to_root))
    })
}

fn rewrite_iface_sibling_types(m: iface::Module, sib_to_root: Slice<(String, String)>) -> iface::Module {
    let adts = slice::map(m.adts, |a| {
        ..a,
        params: rewrite_iface_params(a.params, sib_to_root),
        variants: slice::map(a.variants, |v| {
            ..v,
            fields: slice::map(v.fields, |f| rewrite_type_con(f, sib_to_root))
        })
    });
    let records = slice::map(m.records, |r| {
        ..r,
        params: rewrite_iface_params(r.params, sib_to_root),
        fields: slice::map(r.fields, |f| iface::Field { name: f.name, ty: rewrite_type_con(f.ty, sib_to_root) })
    });
    let interfaces = slice::map(m.interfaces, |d| {
        ..d,
        params: rewrite_iface_params(d.params, sib_to_root),
        embeds: slice::map(d.embeds, |e| rewrite_type_con(e, sib_to_root)),
        methods: slice::map(d.methods, |meth| {
            ..meth,
            params: slice::map(meth.params, |p| rewrite_type_con(p, sib_to_root)),
            result: rewrite_type_con(meth.result, sib_to_root)
        })
    });
    let aliases = slice::map(m.aliases, |al| {
        ..al,
        params: rewrite_iface_params(al.params, sib_to_root),
        target: rewrite_type_con(al.target, sib_to_root)
    });
    let funcs = slice::map(m.funcs, |ns| iface::NamedScheme {
        name: ns.name,
        scheme: iface::Scheme {
            params: rewrite_iface_params(ns.scheme.params, sib_to_root),
            ty: rewrite_type_con(ns.scheme.ty, sib_to_root)
        }
    });
    let impls = slice::map(m.impls, |im| iface::Impl {
        owner: im.owner,
        methods: slice::map(im.methods, |meth| {
            ..meth,
            params: slice::map(meth.params, |p| rewrite_type_con(p, sib_to_root)),
            result: rewrite_type_con(meth.result, sib_to_root)
        })
    });
    { ..m, adts, records, interfaces, aliases, funcs, impls }
}

fn sort_adts(xs: Slice<iface::ADT>) -> Slice<iface::ADT> {
    let names = state::sort_strings(slice::map(xs, |x| x.name));
    slice::fold(names, slice::empty(), |acc, n| {
        let m = slice::filter(xs, |x| x.name == n);
        if slice::len(m) > 0 { slice::append(acc, m[slice::len(m) - 1]) } else { acc }
    })
}

fn sort_records(xs: Slice<iface::Record>) -> Slice<iface::Record> {
    let names = state::sort_strings(slice::map(xs, |x| x.name));
    slice::fold(names, slice::empty(), |acc, n| {
        let m = slice::filter(xs, |x| x.name == n);
        if slice::len(m) > 0 { slice::append(acc, m[slice::len(m) - 1]) } else { acc }
    })
}

fn sort_interfaces(xs: Slice<iface::Interface>) -> Slice<iface::Interface> {
    let names = state::sort_strings(slice::map(xs, |x| x.name));
    slice::fold(names, slice::empty(), |acc, n| {
        let m = slice::filter(xs, |x| x.name == n);
        if slice::len(m) > 0 { slice::append(acc, m[slice::len(m) - 1]) } else { acc }
    })
}

fn sort_impls(xs: Slice<iface::Impl>) -> Slice<iface::Impl> {
    let names = state::sort_strings(slice::map(xs, |x| x.owner));
    slice::fold(names, slice::empty(), |acc, n| {
        let m = slice::filter(xs, |x| x.owner == n);
        if slice::len(m) > 0 { slice::append(acc, m[slice::len(m) - 1]) } else { acc }
    })
}

fn resolve_type_reexports(
    files: Slice<(String, surface::Module)>,
    ifaces: Slice<(String, iface::Module)>
) -> Slice<(String, iface::Module)> {
    match (state::lookup_pair(files, "package"), state::lookup_pair(ifaces, "package")) {
        (.Some(pkg_mod), .Some(root0)) -> {
            let mut root = root0;
            let mut sib_to_root = (slice::empty() : Slice<(String, String)>);
            let _ = slice::fold(pkg_mod.decls, (), |_, d| match d.kind {
                .UsingDecl { is_pub: _, name: u_name, target } -> match target {
                    .TypeAlias { params: _, ty } -> match ty.kind {
                        .NamedType { module: .Some(sib_mod), name: t_name, args } -> if slice::len(args) == 0 {
                            match state::lookup_pair(ifaces, sib_mod) {
                                .None -> (),
                                .Some(src) -> {
                                    let adt_hit = slice::filter(src.adts, |a| a.name == t_name);
                                    let rec_hit = slice::filter(src.records, |r| r.name == t_name);
                                    let ifc_hit = slice::filter(src.interfaces, |i| i.name == t_name);
                                    let matched = if slice::len(adt_hit) > 0 {
                                        let renamed = { ..adt_hit[0], name: u_name };
                                        root = { ..root, adts: sort_adts(slice::append(slice::filter(root.adts, |x| x.name != u_name), renamed)) };
                                        true
                                    } else if slice::len(rec_hit) > 0 {
                                        let renamed = { ..rec_hit[0], name: u_name };
                                        root = { ..root, records: sort_records(slice::append(slice::filter(root.records, |x| x.name != u_name), renamed)) };
                                        true
                                    } else if slice::len(ifc_hit) > 0 {
                                        let renamed = { ..ifc_hit[0], name: u_name };
                                        root = { ..root, interfaces: sort_interfaces(slice::append(slice::filter(root.interfaces, |x| x.name != u_name), renamed)) };
                                        true
                                    } else {
                                        false
                                    };
                                    if matched {
                                        sib_to_root = state::set_pair(sib_to_root, string::join([sib_mod, ".", t_name], ""), u_name);
                                        let impl_hit = slice::filter(src.impls, |im| im.owner == t_name);
                                        if slice::len(impl_hit) > 0 {
                                            let renamed_im = iface::Impl { owner: u_name, methods: impl_hit[0].methods };
                                            root = { ..root, impls: sort_impls(slice::append(slice::filter(root.impls, |x| x.owner != u_name), renamed_im)) };
                                        };
                                        root = { ..root, aliases: slice::filter(root.aliases, |al| al.name != u_name) };
                                    };
                                }
                            };
                        },
                        _ -> ()
                    },
                    .ValueReexport(_) -> ()
                },
                _ -> ()
            });
            let final_root = if slice::len(sib_to_root) > 0 {
                rewrite_iface_sibling_types(root, sib_to_root)
            } else {
                root
            };
            state::set_pair(ifaces, "package", final_root)
        },
        _ -> ifaces
    }
}

fn package_interface(ifaces: Slice<(String, iface::Module)>) -> (iface::Module, Slice<(String, String)>) {
    match state::lookup_pair(ifaces, "package") {
        .None -> (iface::empty_module(), slice::empty()),
        .Some(root) -> {
            let e_fns = slice::map(root.funcs, |f| ("package", f.name));
            let e_adts = slice::map(root.adts, |a| ("package", a.name));
            let e_recs = slice::map(root.records, |r| ("package", r.name));
            let e_als = slice::map(root.aliases, |a| ("package", a.name));
            let e_ifcs = slice::map(root.interfaces, |i| ("package", i.name));
            let ext = slice::concat(e_fns, slice::concat(e_adts, slice::concat(e_recs, slice::concat(e_als, e_ifcs))));
            let out = { ..root, go_import_path: "", go_pkg_name: "", same_package: false };
            (out, ext)
        }
    }
}

pub fn check_package(
    files: Slice<(String, surface::Module)>,
    external_deps: Slice<(String, iface::Module)>,
    dir: String,
    loader: &mut ffi::Loader,
    bstd: &BuiltinStd
) -> CheckedPackage {
    let stems = state::sort_strings(slice::map(files, |p| p.0));
    let mut ifaces = slice::map(stems, |stem| {
        let m = option::or(state::lookup_pair(files, stem), surface::Module {
            span: surface::make_span(0, 0), imports: slice::empty(), decls: slice::empty()
        });
        let mut c = state::new_checker(dir, external_deps);
        c.siblings = stems;
        entail_exhaust::register_prelude_from_ifaces(&mut c, bstd.prelude_mods);
        collect::load_imports(&mut c, m, loader, bstd.std_libs);
        collect::collect_module(&mut c, m);
        let raw_ifc = iface_io::exported_iface(&c, m);
        (stem, { ..raw_ifc, go_pkg_name: stem, same_package: true })
    });

    let mut checked_files = (slice::empty() : Slice<(String, CheckedFile)>);
    let mut file_diags = (slice::empty() : Slice<(String, Slice<diag::Diagnostic>)>);

    let _ = slice::fold(stems, (), |_, stem| {
        let m = option::or(state::lookup_pair(files, stem), surface::Module {
            span: surface::make_span(0, 0), imports: slice::empty(), decls: slice::empty()
        });
        let mut c = state::new_checker(dir, external_deps);
        entail_exhaust::register_prelude_from_ifaces(&mut c, bstd.prelude_mods);
        let _ = slice::fold(stems, (), |_, sib| {
            if sib != stem {
                match state::lookup_pair(ifaces, sib) {
                    .Some(sib_ifc) -> iface_io::surface_rei_module(&mut c, sib, sib_ifc),
                    .None -> ()
                };
            };
        });
        collect::load_imports(&mut c, m, loader, bstd.std_libs);
        collect::collect_module(&mut c, m);
        collect::validate_constraints(&mut c);
        collect::validate_derives(&mut c, m);
        checker::check_module_decls(&mut c, bstd.prelude_mods, m);
        let raw_ifc = iface_io::exported_iface(&c, m);
        ifaces = state::set_pair(ifaces, stem, { ..raw_ifc, go_pkg_name: stem, same_package: true });
        let ds = c.diags;
        checked_files = state::set_pair(checked_files, stem, state::CheckedFile { stem, checker: c });
        file_diags = state::set_pair(file_diags, stem, ds);
    });

    let ifaces2 = resolve_value_reexports(stems, files, ifaces);
    let ifaces3 = resolve_type_reexports(files, ifaces2);
    let (pkg_iface, external) = package_interface(ifaces3);
    state::CheckedPackage {
        stems,
        files: checked_files,
        diags: file_diags,
        pkg_iface,
        external
    }
}
