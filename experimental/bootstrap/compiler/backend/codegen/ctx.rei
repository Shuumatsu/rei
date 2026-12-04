import "rei.bootstrap/core"
import "rei.bootstrap/types"
import "go/ast"
import "go/token"
import "strconv"
import "strings"

pub type Placement =
    | PReturn
    | PAssign(String)
    | PBare
    | PBodyReturn
    | PBodyBare derive(Eq)

pub fn is_return_place(place: Placement) -> Bool {
    place == Placement::PReturn || place == Placement::PBodyReturn
}

pub fn is_bare_place(place: Placement) -> Bool {
    place == Placement::PBare || place == Placement::PBodyBare
}

pub fn is_body_place(place: Placement) -> Bool {
    place == Placement::PBodyReturn || place == Placement::PBodyBare
}

pub fn exits(place: Placement) -> Bool {
    is_return_place(place) || is_body_place(place)
}

pub type LoopVar = {
    name: String,
    bound: String,
    carried: String
}

pub type SelfLoop = {
    fn_go_name: String,
    is_method: Bool,
    method_name: String,
    recv_type: types::Type,
    recv_pointer: Bool,
    params: Slice<core::Param>,
    result: types::Type,
    recv: Option<LoopVar>,
    vars: Slice<LoopVar>,
    used: Bool
}

pub type Ctx = {
    pkg_name: String,
    imports: Slice<String>,
    used_option: Bool,
    used_result: Bool,
    used_ffi_opt: Bool,
    used_ffi_opt_s: Bool,
    used_ffi_err: Bool,
    used_ffi_ifc: Bool,
    used_ffi_unopt: Bool,
    used_ffi_unopt_s: Bool,
    used_ffi_unopt_v: Bool,
    used_show: Bool,
    used_tuples: Slice<Int>,
    used_ffi_tuples: Slice<Int>,
    used_mod_fns: Slice<String>,
    scopes: Slice<Slice<(String, String)>>,
    shadow_n: Int,
    tmp_n: Int,
    cur_stem: String,
    import_sel: Slice<(String, String)>,
    import_alias: Slice<(String, String)>,
    top_names: Slice<(String, String)>,
    type_collide: Slice<String>,
    adt_names: Slice<String>,
    iface_names: Slice<String>,
    ord_types: Slice<String>,
    variants: Slice<(String, core::Variant)>,
    adt_variants: Slice<(String, Slice<String>)>,
    methods_of: Slice<(String, Slice<core::Method>)>,
    adt_tparams: Slice<(String, Slice<core::TypeParam>)>,
    reexported_adts: Slice<(String, String)>,
    reexported_ords: Slice<(String, (String, Slice<core::TypeParam>))>,
    self_loop: Option<SelfLoop>,
    self_erased: Bool,
    assign_targets: Slice<String>
}

fn has_str(xs: Slice<String>, s: String) -> Bool {
    slice::len(slice::filter(xs, |x| x == s)) > 0
}

pub fn add_str_unique(xs: Slice<String>, s: String) -> Slice<String> {
    if s == "" || has_str(xs, s) { xs } else { slice::append(xs, s) }
}

pub fn add_int_unique(xs: Slice<Int>, n: Int) -> Slice<Int> {
    if slice::len(slice::filter(xs, |x| x == n)) > 0 { xs } else { slice::append(xs, n) }
}

pub fn add_import(ctx: &mut Ctx, path: String) -> Unit {
    ctx.imports = add_str_unique(ctx.imports, path);
}

pub fn add_mod_fn(ctx: &mut Ctx, name: String) -> Unit {
    ctx.used_mod_fns = add_str_unique(ctx.used_mod_fns, name);
}

pub fn fresh_tmp(ctx: &mut Ctx) -> String {
    ctx.tmp_n = ctx.tmp_n + 1;
    string::concat("__m", strconv::itoa(ctx.tmp_n))
}

fn is_go_keyword(name: String) -> Bool {
    name == "break" || name == "case" || name == "chan" || name == "const" || name == "continue" ||
    name == "default" || name == "defer" || name == "else" || name == "fallthrough" || name == "for" ||
    name == "func" || name == "go" || name == "goto" || name == "if" || name == "import" ||
    name == "interface" || name == "map" || name == "package" || name == "range" || name == "return" ||
    name == "select" || name == "struct" || name == "switch" || name == "type" || name == "var"
}

pub fn go_safe(name: String) -> String {
    if is_go_keyword(name) { string::concat(name, "_") } else { name }
}

fn export_loop(bs: Slice<Byte>, i: Int, up: Bool, acc: Slice<Byte>) -> Slice<Byte> {
    if i >= slice::len(bs) {
        acc
    } else if bs[i] == '_' {
        export_loop(bs, i + 1, true, acc)
    } else if up {
        let ch = if bs[i] >= 'a' && bs[i] <= 'z' {
            string::int_to_byte(string::byte_to_int(bs[i]) - 32)
        } else {
            bs[i]
        };
        export_loop(bs, i + 1, false, slice::append(acc, ch))
    } else {
        export_loop(bs, i + 1, false, slice::append(acc, bs[i]))
    }
}

pub fn exported(name: String) -> String {
    if name == "" {
        ""
    } else {
        let out = export_loop(string::as_bytes(name), 0, true, slice::empty());
        if slice::len(out) == 0 { name } else { string::from_bytes(out) }
    }
}

pub fn push_scope(ctx: &mut Ctx) -> Unit {
    ctx.scopes = slice::append(ctx.scopes, slice::empty());
}

pub fn pop_scope(ctx: &mut Ctx) -> Unit {
    let n = slice::len(ctx.scopes);
    if n > 0 {
        ctx.scopes = ctx.scopes[..n - 1];
    };
}

pub fn set_self_loop(ctx: &mut Ctx, target: Option<SelfLoop>) -> Unit {
    ctx.self_loop = target;
}

pub fn set_self_erased(ctx: &mut Ctx, erased: Bool) -> Unit {
    ctx.self_erased = erased;
}

pub fn push_assign_target(ctx: &mut Ctx, name: String) -> Unit {
    ctx.assign_targets = slice::append(ctx.assign_targets, name);
}

pub fn pop_assign_target(ctx: &mut Ctx) -> Unit {
    ctx.assign_targets = ctx.assign_targets[..slice::len(ctx.assign_targets) - 1];
}

pub fn fresh_name(ctx: &mut Ctx, name: String) -> String {
    ctx.shadow_n = ctx.shadow_n + 1;
    string::join([go_safe(name), "__", strconv::itoa(ctx.shadow_n)], "")
}

pub fn declare_local(ctx: &mut Ctx, name: String) -> String {
    if name == "_" {
        "_"
    } else {
        if slice::len(ctx.scopes) == 0 {
            push_scope(ctx);
        };
        let n = slice::len(ctx.scopes);
        let top = ctx.scopes[n - 1];
        let clash = slice::len(slice::filter(top, |p| p.0 == name)) > 0;
        let imp_clash = slice::len(slice::filter(ctx.import_sel, |p| p.0 == name)) > 0;
        let top_clash = slice::len(slice::filter(ctx.top_names, |p| p.0 == name || p.1 == go_safe(name))) > 0;
        let reserved = has_str(ctx.assign_targets, go_safe(name));
        let go_name = if clash || imp_clash || top_clash || reserved || name == "option" || name == "result" || name == "tuple" {
            fresh_name(ctx, name)
        } else {
            go_safe(name)
        };
        let filtered = slice::filter(top, |p| p.0 != name);
        let updated_top = slice::append(filtered, (name, go_name));
        ctx.scopes = slice::append(ctx.scopes[..n - 1], updated_top);
        go_name
    }
}

fn resolve_in_scopes(scopes: Slice<Slice<(String, String)>>, idx: Int, name: String) -> Option<String> {
    if idx < 0 {
        None
    } else {
        let matches = slice::filter(scopes[idx], |p| p.0 == name);
        if slice::len(matches) > 0 {
            Some(matches[slice::len(matches) - 1].1)
        } else {
            resolve_in_scopes(scopes, idx - 1, name)
        }
    }
}

pub fn resolve_local(ctx: &Ctx, name: String) -> String {
    match resolve_in_scopes(ctx.scopes, slice::len(ctx.scopes) - 1, name) {
        .Some(g) -> g,
        .None -> go_safe(name)
    }
}

pub fn lookup_pair(pairs: Slice<(String, a)>, key: String) -> Option<a> {
    let m = slice::filter(pairs, |p| p.0 == key);
    if slice::len(m) > 0 { Some(m[slice::len(m) - 1].1) } else { None }
}

pub fn qual_type(ctx: &Ctx, stem: String, bare: String) -> String {
    if has_str(ctx.type_collide, bare) {
        string::join([go_safe(stem), "_", bare], "")
    } else {
        bare
    }
}

pub fn pkg_selector(ctx: &Ctx, path: String, fallback: String) -> String {
    option::or(lookup_pair(ctx.import_alias, path), fallback)
}

pub fn cross_pkg_type(ctx: &Ctx, name: String) -> Option<(String, String, String)> {
    let dot = strings::lastIndexByte(name, '.');
    if dot < 0 {
        None
    } else {
        let bs = string::as_bytes(name);
        let raw_sel = string::from_bytes(bs[..dot]);
        let bare = string::from_bytes(bs[dot + 1..]);
        match lookup_pair(ctx.import_sel, raw_sel) {
            .Some(path) -> Some((pkg_selector(ctx, path, raw_sel), bare, path)),
            .None -> None
        }
    }
}

pub fn go_type_name(ctx: &Ctx, name: String) -> String {
    let dot = strings::lastIndexByte(name, '.');
    if dot >= 0 {
        let bs = string::as_bytes(name);
        let stem = string::from_bytes(bs[..dot]);
        let bare = string::from_bytes(bs[dot + 1..]);
        qual_type(ctx, stem, bare)
    } else {
        qual_type(ctx, ctx.cur_stem, name)
    }
}

pub fn type_key(ctx: &Ctx, con_name: String) -> String {
    match cross_pkg_type(ctx, con_name) {
        .Some(_) -> con_name,
        .None -> go_type_name(ctx, con_name)
    }
}

pub fn is_interface_type(ctx: &Ctx, ty: types::Type) -> Bool {
    match ty {
        .Con { name, args } -> if name == "Option" || name == "Result" || name == "Dynamic" || name == "Error" {
            true
        } else {
            let gn = type_key(ctx, name);
            has_str(ctx.adt_names, gn) || has_str(ctx.iface_names, gn)
        },
        _ -> false
    }
}

pub fn decl_go_name(ctx: &Ctx, stem: String, name: String) -> String {
    let key = string::join([stem, "::", name], "");
    match lookup_pair(ctx.top_names, key) {
        .Some(g) -> g,
        .None -> match lookup_pair(ctx.top_names, name) {
            .Some(g2) -> g2,
            .None -> go_safe(name)
        }
    }
}

fn top_value_go_name(stem: String, name: String, export: core::ExportLevel, colliding: Bool) -> String {
    if export == core::ExportLevel::External && name != "main" {
        exported(name)
    } else if colliding {
        go_safe(string::join([stem, "_", name], ""))
    } else {
        go_safe(name)
    }
}

pub fn is_entry_point(ctx: &Ctx, go_name: String) -> Bool {
    ctx.pkg_name == "main" && go_name == "main"
}

pub fn init_ctx(m: core::Module, pkg_name: String) -> Ctx {
    let builtin_variants = [
        ("Option.Some", core::Variant { name: "Some", is_record: false, fields: [core::Field { name: "", ty: types::t_unit() }] }),
        ("Option.None", core::Variant { name: "None", is_record: false, fields: slice::empty() }),
        ("Result.Ok", core::Variant { name: "Ok", is_record: false, fields: [core::Field { name: "", ty: types::t_unit() }] }),
        ("Result.Err", core::Variant { name: "Err", is_record: false, fields: [core::Field { name: "", ty: types::t_unit() }] })
    ];
    let mut ctx = Ctx {
        pkg_name,
        imports: slice::empty(),
        used_option: false,
        used_result: false,
        used_ffi_opt: false,
        used_ffi_opt_s: false,
        used_ffi_err: false,
        used_ffi_ifc: false,
        used_ffi_unopt: false,
        used_ffi_unopt_s: false,
        used_ffi_unopt_v: false,
        used_show: false,
        used_tuples: slice::empty(),
        used_ffi_tuples: slice::empty(),
        used_mod_fns: slice::empty(),
        scopes: slice::empty(),
        shadow_n: 0,
        tmp_n: 0,
        cur_stem: "",
        import_sel: slice::empty(),
        import_alias: slice::empty(),
        top_names: slice::empty(),
        type_collide: slice::empty(),
        adt_names: ["Option", "Result"],
        iface_names: slice::empty(),
        ord_types: slice::empty(),
        variants: builtin_variants,
        adt_variants: slice::empty(),
        methods_of: slice::empty(),
        adt_tparams: slice::empty(),
        reexported_adts: slice::empty(),
        reexported_ords: slice::empty(),
        self_loop: None,
        self_erased: false,
        assign_targets: slice::empty()
    };

    let _ = slice::fold(m.imports, (), |_, im| {
        let (unq, err) = strconv::unquote(im.path);
        let path = match err { .None -> unq, .Some(_) -> im.path };
        let slash = strings::lastIndexByte(path, '/');
        let last = if slash >= 0 { string::from_bytes(string::as_bytes(path)[slash + 1..]) } else { path };
        let raw_sel = if im.alias != "" { im.alias } else { last };
        let sel = option::or(lookup_pair(ctx.import_alias, path), raw_sel);
        ctx.import_sel = slice::append(ctx.import_sel, (raw_sel, path));
        ctx.import_sel = slice::append(ctx.import_sel, (sel, path));
        if sel != "" && sel != last {
            ctx.import_alias = slice::append(ctx.import_alias, (path, sel));
        };
    });

    let _ = slice::fold(m.foreign, (), |_, ft| {
        if ft.is_interface {
            ctx.iface_names = add_str_unique(ctx.iface_names, ft.name);
        };
        if has_str(ft.derives, "Ord") {
            ctx.ord_types = add_str_unique(ctx.ord_types, ft.name);
        };
        if ft.is_sum {
            ctx.adt_names = add_str_unique(ctx.adt_names, ft.name);
            let vnames = slice::map(ft.variants, |v| v.name);
            ctx.adt_variants = slice::append(ctx.adt_variants, (ft.name, vnames));
            let _ = slice::fold(ft.variants, (), |_, v| {
                ctx.variants = slice::append(ctx.variants, (string::join([ft.name, ".", v.name], ""), v));
            });
        };
    });

    let fn_stems = slice::fold(m.decls, (slice::empty() : Slice<(String, String)>), |acc, d| match d.kind {
        .FnDecl { export, name, type_params, params, result, body } -> slice::append(acc, (name, d.stem)),
        .ReexportDecl { export, name, target } -> slice::append(acc, (name, d.stem)),
        _ -> acc
    });
    let ty_stems = slice::fold(m.decls, (slice::empty() : Slice<(String, String)>), |acc, d| match d.kind {
        .TypeDecl { export, name, type_params, body, derives } -> slice::append(acc, (name, d.stem)),
        .InterfaceDecl { export, name, type_params, embeds, methods } -> slice::append(acc, (name, d.stem)),
        .AliasDecl { export, name, type_params, target } -> slice::append(acc, (name, d.stem)),
        _ -> acc
    });

    let _ = slice::fold(ty_stems, (), |_, pair| {
        let distinct = slice::fold(slice::filter(ty_stems, |p| p.0 == pair.0), slice::empty(), |st, p| add_str_unique(st, p.1));
        if slice::len(distinct) > 1 {
            ctx.type_collide = add_str_unique(ctx.type_collide, pair.0);
        };
    });

    let _ = slice::fold(m.decls, (), |_, d| match d.kind {
        .FnDecl { export, name, type_params, params, result, body } -> {
            let distinct = slice::fold(slice::filter(fn_stems, |p| p.0 == name), slice::empty(), |st, p| add_str_unique(st, p.1));
            let colliding = slice::len(distinct) > 1;
            let gn = top_value_go_name(d.stem, name, export, colliding);
            ctx.top_names = slice::append(ctx.top_names, (string::join([d.stem, "::", name], ""), gn));
            if !colliding {
                ctx.top_names = slice::append(ctx.top_names, (name, gn));
            };
        },
        .ReexportDecl { export, name, target } -> {
            let distinct = slice::fold(slice::filter(fn_stems, |p| p.0 == name), slice::empty(), |st, p| add_str_unique(st, p.1));
            let colliding = slice::len(distinct) > 1;
            let gn = top_value_go_name(d.stem, name, export, colliding);
            ctx.top_names = slice::append(ctx.top_names, (string::join([d.stem, "::", name], ""), gn));
            if !colliding {
                ctx.top_names = slice::append(ctx.top_names, (name, gn));
            };
        },
        .InterfaceDecl { export, name, type_params, embeds, methods } -> {
            let gn = qual_type(&ctx, d.stem, name);
            ctx.iface_names = add_str_unique(ctx.iface_names, gn);
            ctx.adt_tparams = slice::append(ctx.adt_tparams, (gn, type_params));
        },
        .TypeDecl { export, name, type_params, body, derives } -> {
            let gn = qual_type(&ctx, d.stem, name);
            ctx.adt_tparams = slice::append(ctx.adt_tparams, (gn, type_params));
            if has_str(derives, "Ord") {
                ctx.ord_types = add_str_unique(ctx.ord_types, gn);
            };
            match body {
                .SumBody(vs) -> {
                    ctx.adt_names = add_str_unique(ctx.adt_names, gn);
                    ctx.adt_variants = slice::append(ctx.adt_variants, (gn, slice::map(vs, |v| v.name)));
                    let _ = slice::fold(vs, (), |_, v| {
                        ctx.variants = slice::append(ctx.variants, (string::join([gn, ".", v.name], ""), v));
                    });
                },
                _ -> ()
            }
        },
        .ImplDecl { ty, methods } -> {
            let owner = qual_type(&ctx, d.stem, ty);
            let prev = option::or(lookup_pair(ctx.methods_of, owner), slice::empty());
            ctx.methods_of = slice::append(ctx.methods_of, (owner, slice::concat(prev, methods)));
        },
        .AliasDecl { export, name, type_params, target } -> {
            if export == core::ExportLevel::External && has_str(ctx.type_collide, name) {
                match target {
                    .Con { name: tname, args } -> {
                        let dot = strings::lastIndexByte(tname, '.');
                        let (tstem, tbare) = if dot >= 0 {
                            let bs = string::as_bytes(tname);
                            (string::from_bytes(bs[..dot]), string::from_bytes(bs[dot + 1..]))
                        } else {
                            (d.stem, tname)
                        };
                        if tbare == name {
                            let target_gn = qual_type(&ctx, tstem, tbare);
                            let _ = slice::fold(m.decls, (), |_, other| match other.kind {
                                .TypeDecl { export: _, name: oname, type_params: otps, body: obody, derives: odrvs } -> {
                                    if other.stem == tstem && oname == tbare {
                                        match obody {
                                            .SumBody(_) -> { ctx.reexported_adts = slice::append(ctx.reexported_adts, (name, target_gn)); },
                                            _ -> ()
                                        };
                                        if has_str(odrvs, "Ord") {
                                            ctx.reexported_ords = slice::append(ctx.reexported_ords, (name, (target_gn, otps)));
                                        };
                                    };
                                },
                                _ -> ()
                            });
                        };
                    },
                    _ -> ()
                }
            };
        }
    });

    ctx
}

pub fn go_scalar(name: String) -> Option<ast::Expr> {
    if name == "Int" { Some(goast::name_expr("int")) }
    else if name == "Int8" { Some(goast::name_expr("int8")) }
    else if name == "Int16" { Some(goast::name_expr("int16")) }
    else if name == "Int32" { Some(goast::name_expr("int32")) }
    else if name == "Int64" { Some(goast::name_expr("int64")) }
    else if name == "Uint" { Some(goast::name_expr("uint")) }
    else if name == "Uint8" { Some(goast::name_expr("uint8")) }
    else if name == "Uint16" { Some(goast::name_expr("uint16")) }
    else if name == "Uint32" { Some(goast::name_expr("uint32")) }
    else if name == "Uint64" { Some(goast::name_expr("uint64")) }
    else if name == "Float" { Some(goast::name_expr("float64")) }
    else if name == "Float32" { Some(goast::name_expr("float32")) }
    else if name == "String" { Some(goast::name_expr("string")) }
    else if name == "Bool" { Some(goast::name_expr("bool")) }
    else if name == "Byte" { Some(goast::name_expr("byte")) }
    else if name == "Unit" { Some(goast::ty_unit()) }
    else if name == "Dynamic" { Some(goast::name_expr("any")) }
    else if name == "Error" { Some(goast::name_expr("error")) }
    else { None }
}

pub fn is_slice_type(t: types::Type) -> Bool {
    match t {
        .Con { name, args } -> name == "Slice",
        _ -> false
    }
}

pub fn lower_type_args(ctx: &mut Ctx, ts: Slice<types::Type>) -> Slice<ast::Expr> {
    slice::map(ts, |t| lower_type(ctx, t))
}

pub fn lower_results(ctx: &mut Ctx, ty: types::Type) -> Option<&ast::FieldList> {
    Some(goast::field_list([goast::field_of(lower_type(ctx, ty))]))
}

pub fn lower_type(ctx: &mut Ctx, ty: types::Type) -> ast::Expr {
    match ty {
        .Con { name, args } -> match go_scalar(name) {
            .Some(g) -> g,
            .None -> if name == "Slice" {
                goast::ty_slice(lower_type(ctx, args[0]))
            } else if name == "Map" {
                goast::ty_map(lower_type(ctx, args[0]), lower_type(ctx, args[1]))
            } else if name == "Chan" {
                goast::ty_chan(lower_type(ctx, args[0]))
            } else if name == "Option" {
                ctx.used_option = true;
                goast::instantiate(goast::name_expr("Option"), lower_type_args(ctx, args))
            } else if name == "Result" {
                ctx.used_result = true;
                goast::instantiate(goast::name_expr("Result"), lower_type_args(ctx, args))
            } else {
                match cross_pkg_type(ctx, name) {
                    .Some((sel, bare, path)) -> {
                        add_import(ctx, path);
                        goast::instantiate(goast::sel(goast::name_expr(sel), bare), lower_type_args(ctx, args))
                    },
                    .None -> goast::instantiate(goast::name_expr(go_type_name(ctx, name)), lower_type_args(ctx, args))
                }
            }
        },
        .Var(name) -> goast::name_expr(exported(name)),
        .Ref { mut_, elem } -> if is_slice_type(elem) {
            lower_type(ctx, elem)
        } else {
            goast::star(lower_type(ctx, elem))
        },
        .Fn { params, result } -> {
            let ps = goast::field_list(slice::map(params, |p| goast::field_of(lower_type(ctx, p))));
            let res = Some(goast::field_list([goast::field_of(lower_type(ctx, result))]));
            goast::func_type(None, ps, res)
        },
        .Tuple(elems) -> {
            let n = slice::len(elems);
            ctx.used_tuples = add_int_unique(ctx.used_tuples, n);
            goast::instantiate(goast::name_expr(string::concat("Tuple", strconv::itoa(n))), lower_type_args(ctx, elems))
        }
    }
}

pub fn ord_cmp_expr(ctx: &mut Ctx, con_name: String) -> Option<ast::Expr> {
    let gn = type_key(ctx, con_name);
    if !has_str(ctx.ord_types, gn) {
        None
    } else {
        match cross_pkg_type(ctx, con_name) {
            .Some((sel, bare, path)) -> {
                add_import(ctx, path);
                Some(goast::sel(goast::name_expr(sel), string::concat("ReiCmp_", bare)))
            },
            .None -> Some(goast::name_expr(string::concat("ReiCmp_", gn)))
        }
    }
}

pub fn go_constraint(ctx: &mut Ctx, bounds: Slice<types::Type>) -> ast::Expr {
    let terms = slice::fold(bounds, (slice::empty() : Slice<(String, ast::Expr)>), |acc, b| match b {
        .Con { name, args } -> {
            let add_one = |k: String, e: ast::Expr| -> Slice<(String, ast::Expr)> {
                if slice::len(slice::filter(acc, |p| p.0 == k)) > 0 { acc } else { slice::append(acc, (k, e)) }
            };
            if name == "Ord" {
                add_import(ctx, "cmp");
                add_one("cmp.Ordered", goast::sel(goast::name_expr("cmp"), "Ordered"))
            } else if name == "Comparable" || name == "Eq" || name == "Hash" {
                add_one("comparable", goast::name_expr("comparable"))
            } else if name == "Show" || name == "Clone" {
                acc
            } else if name == "Error" {
                add_one("error", goast::name_expr("error"))
            } else if has_str(ctx.iface_names, type_key(ctx, name)) {
                let base = match cross_pkg_type(ctx, name) {
                    .Some((sel, bare, path)) -> {
                        add_import(ctx, path);
                        goast::sel(goast::name_expr(sel), bare)
                    },
                    .None -> goast::name_expr(go_type_name(ctx, name))
                };
                let inst = goast::instantiate(base, lower_type_args(ctx, args));
                add_one(types::show(b), inst)
            } else {
                acc
            }
        },
        _ -> acc
    });
    let n = slice::len(terms);
    if n == 0 {
        goast::name_expr("any")
    } else if n == 1 {
        terms[0].1
    } else {
        goast::iface_type(slice::map(terms, |p| goast::field_of(p.1)))
    }
}

pub fn lower_type_params(ctx: &mut Ctx, tps: Slice<core::TypeParam>) -> Option<&ast::FieldList> {
    if slice::len(tps) == 0 {
        None
    } else {
        Some(goast::field_list(slice::map(tps, |tp| goast::named_field(exported(tp.name), go_constraint(ctx, tp.bounds)))))
    }
}
