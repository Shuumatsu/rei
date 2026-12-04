import "rei.bootstrap/compiler/syntax/token" as reitok
import "rei.bootstrap/compiler/typing/solver" as stypes
import "fmt"
import "go/types" as gotypes
import "golang.org/x/tools/go/packages"
import "strconv"
import "unicode"
import "unicode/utf8"

pub type FnSig = {
    go_name: String,
    params: Slice<stypes::Type>,
    result: stypes::Type,
    vars: Slice<(Int, String)>,
    bounds: Slice<(Int, Slice<stypes::Type>)>,
    variadic: Bool,
    opaque: String
}

pub type ValueSig = {
    go_name: String,
    ty: stypes::Type
}

pub type ForeignField = {
    rei_name: String,
    go_name: String,
    ty: stypes::Type,
    unopt_ptr: Bool,
    unopt_slice: Bool,
    unopt_err: Bool,
    unopt_iface: Bool
}

pub type ForeignType = {
    name: String,
    pkg_name: String,
    import_path: String,
    methods: Slice<(String, FnSig)>,
    is_struct: Bool,
    fields: Slice<ForeignField>,
    is_interface: Bool,
    derives: Slice<String>,
    is_integral: Bool,
    is_floating: Bool
}

pub type Package = {
    path: String,
    name: String,
    funcs: Slice<(String, FnSig)>,
    values: Slice<(String, ValueSig)>,
    types: Slice<(String, ForeignType)>
}

pub type Loader = {
    cache: Slice<(String, String, Result<Package, String>)>
}

pub fn new_loader() -> Loader {
    Loader { cache: slice::empty() }
}

pub fn lookup_func(pkg: &Package, name: String) -> Option<FnSig> {
    let found = slice::filter(pkg.funcs, |p| p.0 == name);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

pub fn lookup_value(pkg: &Package, name: String) -> Option<ValueSig> {
    let found = slice::filter(pkg.values, |p| p.0 == name);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

pub fn lookup_method(ft: &ForeignType, name: String) -> Option<FnSig> {
    let found = slice::filter(ft.methods, |p| p.0 == name);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

pub fn lookup_field(ft: &ForeignType, rei_name: String) -> Option<ForeignField> {
    let found = slice::filter(ft.fields, |f| f.rei_name == rei_name);
    if slice::len(found) > 0 { Some(found[0]) } else { None }
}

pub fn lower_first(s: String) -> String {
    if s == "" {
        ""
    } else {
        let bs = string::as_bytes(s);
        let (r, sz) = utf8::decodeRune(bs);
        let lr = unicode::toLower(r);
        let prefix = fmt::sprintf("%c", lr);
        string::concat(prefix, string::from_bytes(bs[sz..]))
    }
}

pub fn rei_ident_name(go_name: String) -> String {
    let name = lower_first(go_name);
    let k = reitok::lookup(name);
    if reitok::is_keyword(k) || reitok::is_reserved(k) {
        string::concat(name, "_")
    } else {
        name
    }
}

type BuildCtx = {
    funcs: Slice<(String, FnSig)>,
    values: Slice<(String, ValueSig)>,
    types: Slice<(String, ForeignType)>,
    tparams: Slice<(String, stypes::Type)>,
    next_tp_id: Int
}

fn has_type(ctx: &BuildCtx, qual: String) -> Bool {
    slice::len(slice::filter(ctx.types, |p| p.0 == qual)) > 0
}

fn set_type(ctx: &mut BuildCtx, qual: String, ft: ForeignType) -> Unit {
    let without = slice::filter(ctx.types, |p| p.0 != qual);
    ctx.types = slice::append(without, (qual, ft));
}

fn lookup_tparam(ctx: &BuildCtx, key: String) -> Option<stypes::Type> {
    let found = slice::filter(ctx.tparams, |p| p.0 == key);
    if slice::len(found) > 0 { Some(found[slice::len(found) - 1].1) } else { None }
}

fn tparam_key(tp: &gotypes::TypeParam) -> String {
    match tp.obj() {
        .Some(obj) -> string::join([obj.name(), "@", strconv::itoa(tp.index())], ""),
        .None -> strconv::itoa(tp.index())
    }
}

fn is_error_named(n: &gotypes::Named) -> Bool {
    match n.obj() {
        .Some(obj) -> obj.name() == "error" && match obj.pkg() { .None -> true, .Some(_) -> false },
        .None -> false
    }
}

fn is_error_type(t: gotypes::Type) -> Bool {
    match as<&gotypes::Named>(t) {
        .Some(n) -> is_error_named(n),
        .None -> false
    }
}

fn is_non_empty_named_iface(t: gotypes::Type) -> Bool {
    match gotypes::unalias(t) {
        .Some(ut) -> match as<&gotypes::Named>(ut) {
            .Some(n) -> if is_error_named(n) {
                false
            } else {
                match n.underlying() {
                    .Some(u) -> match as<&gotypes::Interface>(u) {
                        .Some(it) -> !it.empty(),
                        .None -> false
                    },
                    .None -> false
                }
            },
            .None -> false
        },
        .None -> false
    }
}

fn map_basic(b: &gotypes::Basic) -> Option<stypes::Type> {
    let k = b.kind();
    if k == gotypes::int || k == gotypes::untypedInt { Some(stypes::t_int()) }
    else if k == gotypes::int8 { Some(stypes::t_int8()) }
    else if k == gotypes::int16 { Some(stypes::t_int16()) }
    else if k == gotypes::int32 || k == gotypes::untypedRune { Some(stypes::t_int32()) }
    else if k == gotypes::int64 { Some(stypes::t_int64()) }
    else if k == gotypes::uint { Some(stypes::t_uint()) }
    else if k == gotypes::uint8 { Some(stypes::t_byte()) }
    else if k == gotypes::uint16 { Some(stypes::t_uint16()) }
    else if k == gotypes::uint32 { Some(stypes::t_uint32()) }
    else if k == gotypes::uint64 { Some(stypes::t_uint64()) }
    else if k == gotypes::float32 { Some(stypes::t_float32()) }
    else if k == gotypes::float64 || k == gotypes::untypedFloat { Some(stypes::t_float()) }
    else if k == gotypes::string || k == gotypes::untypedString { Some(stypes::t_string()) }
    else if k == gotypes::bool || k == gotypes::untypedBool { Some(stypes::t_bool()) }
    else { None }
}

fn is_integral_basic(t: stypes::Type) -> Bool {
    match t {
        .Con { name, args } -> slice::len(args) == 0 && (
            name == "Int" || name == "Int8" || name == "Int16" || name == "Int32" || name == "Int64" ||
            name == "Uint" || name == "Uint8" || name == "Uint16" || name == "Uint32" || name == "Uint64" ||
            name == "Byte"
        ),
        _ -> false
    }
}

fn is_floating_basic(t: stypes::Type) -> Bool {
    match t {
        .Con { name, args } -> slice::len(args) == 0 && (name == "Float" || name == "Float32"),
        _ -> false
    }
}

fn map_constraint(c: gotypes::Type) -> Option<Slice<stypes::Type>> {
    let cmp_ordered = match as<&gotypes::Named>(c) {
        .Some(named) -> match named.obj() {
            .Some(obj) -> match obj.pkg() {
                .Some(pkg) -> obj.name() == "Ordered" && pkg.path() == "cmp",
                .None -> false
            },
            .None -> false
        },
        .None -> false
    };
    if cmp_ordered {
        Some([stypes::base("Ord")])
    } else {
        match c.underlying() {
            .None -> None,
            .Some(u) -> match as<&gotypes::Interface>(u) {
                .None -> None,
                .Some(ifc) -> if ifc.empty() {
                    Some(slice::empty())
                } else if ifc.isComparable() && ifc.numMethods() == 0 {
                    Some([stypes::base("Comparable")])
                } else {
                    None
                }
            }
        }
    }
}

fn bundle(vals: Slice<stypes::Type>) -> stypes::Type {
    let n = slice::len(vals);
    if n == 0 {
        stypes::t_unit()
    } else if n == 1 {
        vals[0]
    } else {
        stypes::Type::Tuple(vals)
    }
}

fn is_pointer_type(t: gotypes::Type) -> Option<gotypes::Type> {
    match gotypes::unalias(t) {
        .Some(ut) -> match as<&gotypes::Pointer>(ut) {
            .Some(ptr) -> ptr.elem(),
            .None -> None
        },
        .None -> None
    }
}

fn is_ptr_slice_type(t: gotypes::Type) -> Bool {
    match gotypes::unalias(t) {
        .Some(ut) -> match as<&gotypes::Slice>(ut) {
            .Some(sl) -> match sl.elem() {
                .Some(el) -> match is_pointer_type(el) {
                    .Some(_) -> true,
                    .None -> false
                },
                .None -> false
            },
            .None -> false
        },
        .None -> false
    }
}

fn map_func_params(ctx: &mut BuildCtx, tup: &gotypes::Tuple, idx: Int, n: Int, acc: Slice<stypes::Type>) -> Option<Slice<stypes::Type>> {
    if idx >= n {
        Some(acc)
    } else {
        use v <- option::then(tup.at(idx));
        use vt <- option::then(v.type_());
        use mt0 <- option::then(map_type(ctx, vt));
        let mt = if is_non_empty_named_iface(vt) {
            stypes::Type::Con { name: "Option", args: [mt0] }
        } else {
            mt0
        };
        map_func_params(ctx, tup, idx + 1, n, slice::append(acc, mt))
    }
}

fn map_func_type(ctx: &mut BuildCtx, sig: &gotypes::Signature) -> Option<stypes::Type> {
    let has_recv = match sig.recv() { .Some(_) -> true, .None -> false };
    let has_tparams = match sig.typeParams() { .Some(tpl) -> tpl.len() > 0, .None -> false };
    if has_recv || sig.variadic() || has_tparams {
        None
    } else {
        let res_len = match sig.results() { .Some(r) -> r.len(), .None -> 0 };
        if res_len > 1 {
            None
        } else {
            let err_res = if res_len == 1 {
                match sig.results() {
                    .Some(r) -> match r.at(0) {
                        .Some(v0) -> match v0.type_() {
                            .Some(vt0) -> is_error_type(vt0),
                            .None -> true
                        },
                        .None -> true
                    },
                    .None -> true
                }
            } else {
                false
            };
            if err_res {
                None
            } else {
                let params_opt = match sig.params() {
                    .Some(ps) -> map_func_params(ctx, ps, 0, ps.len(), slice::empty()),
                    .None -> Some(slice::empty())
                };
                use params <- option::then(params_opt);
                let result_opt = if res_len == 0 {
                    Some(stypes::t_unit())
                } else {
                    match sig.results() {
                        .Some(r) -> match r.at(0) {
                            .Some(v0) -> match v0.type_() {
                                .Some(vt0) -> match map_type(ctx, vt0) {
                                    .Some(rt0) -> if is_non_empty_named_iface(vt0) {
                                        Some(stypes::Type::Con { name: "Option", args: [rt0] })
                                    } else {
                                        Some(rt0)
                                    },
                                    .None -> None
                                },
                                .None -> None
                            },
                            .None -> None
                        },
                        .None -> None
                    }
                };
                use result <- option::then(result_opt);
                Some(stypes::Type::Fn { params, result })
            }
        }
    }
}

fn surface_struct_fields(ctx: &mut BuildCtx, st: &gotypes::Struct, idx: Int, n: Int, acc: Slice<ForeignField>) -> Slice<ForeignField> {
    if idx >= n {
        acc
    } else {
        let next = match st.field(idx) {
            .None -> acc,
            .Some(f) -> if !f.exported() {
                acc
            } else {
                match f.type_() {
                    .None -> acc,
                    .Some(ft_go) -> match map_type(ctx, ft_go) {
                        .None -> acc,
                        .Some(field_ty0) -> {
                            let is_ptr = match is_pointer_type(ft_go) { .Some(_) -> true, .None -> false };
                            let is_ps = is_ptr_slice_type(ft_go);
                            let is_err = match gotypes::unalias(ft_go) {
                                .Some(uft) -> is_error_type(uft),
                                .None -> false
                            };
                            let is_ifc = is_non_empty_named_iface(ft_go);
                            let field_ty = if is_ifc {
                                stypes::Type::Con { name: "Option", args: [field_ty0] }
                            } else {
                                field_ty0
                            };
                            slice::append(acc, ForeignField {
                                rei_name: rei_ident_name(f.name()),
                                go_name: f.name(),
                                ty: field_ty,
                                unopt_ptr: is_ptr,
                                unopt_slice: is_ps,
                                unopt_err: is_err,
                                unopt_iface: is_ifc
                            })
                        }
                    }
                }
            }
        };
        surface_struct_fields(ctx, st, idx + 1, n, next)
    }
}

fn surface_method_set(ctx: &mut BuildCtx, ms: &gotypes::MethodSet, idx: Int, n: Int, acc: Slice<(String, FnSig)>) -> Slice<(String, FnSig)> {
    if idx >= n {
        acc
    } else {
        let next = match ms.at(idx) {
            .None -> acc,
            .Some(sel) -> match sel.obj() {
                .None -> acc,
                .Some(obj) -> match as<&gotypes::Func>(obj) {
                    .None -> acc,
                    .Some(m) -> if !m.exported() {
                        acc
                    } else {
                        match m.type_() {
                            .None -> acc,
                            .Some(mt) -> match as<&gotypes::Signature>(mt) {
                                .None -> acc,
                                .Some(msig) -> {
                                    let is_gen = match msig.typeParams() { .Some(tpl) -> tpl.len() > 0, .None -> false };
                                    if is_gen {
                                        acc
                                    } else {
                                        let sig = map_signature(ctx, m.name(), msig);
                                        slice::append(acc, (rei_ident_name(m.name()), sig))
                                    }
                                }
                            }
                        }
                    }
                }
            }
        };
        surface_method_set(ctx, ms, idx + 1, n, next)
    }
}

fn surface_named_as_type(ctx: &mut BuildCtx, n: &gotypes::Named, self_go: Option<gotypes::Type>) -> Option<stypes::Type> {
    match n.obj() {
        .None -> None,
        .Some(obj) -> match obj.pkg() {
            .None -> None,
            .Some(pkg) -> {
                let qual = string::join([pkg.name(), ".", obj.name()], "");
                let con = stypes::base(qual);
                if has_type(ctx, qual) {
                    Some(con)
                } else {
                    let placeholder = ForeignType {
                        name: qual,
                        pkg_name: pkg.name(),
                        import_path: pkg.path(),
                        methods: slice::empty(),
                        is_struct: false,
                        fields: slice::empty(),
                        is_interface: false,
                        derives: slice::empty(),
                        is_integral: false,
                        is_floating: false
                    };
                    set_type(ctx, qual, placeholder);

                    let is_ifc = match n.underlying() {
                        .Some(u) -> match as<&gotypes::Interface>(u) { .Some(_) -> true, .None -> false },
                        .None -> false
                    };

                    let methods = match self_go {
                        .None -> slice::empty(),
                        .Some(gt) -> if is_ifc {
                            match gotypes::newMethodSet(gt) {
                                .None -> slice::empty(),
                                .Some(ms) -> surface_method_set(ctx, ms, 0, ms.len(), slice::empty())
                            }
                        } else {
                            match gotypes::newPointer(gt) {
                                .None -> slice::empty(),
                                .Some(ptr) -> match as<gotypes::Type>(ptr) {
                                    .None -> slice::empty(),
                                    .Some(ptr_t) -> match gotypes::newMethodSet(ptr_t) {
                                        .None -> slice::empty(),
                                        .Some(ms) -> surface_method_set(ctx, ms, 0, ms.len(), slice::empty())
                                    }
                                }
                            }
                        }
                    };

                    let mut final_ft = { ..placeholder, methods };
                    match n.underlying() {
                        .None -> (),
                        .Some(u) -> {
                            match as<&gotypes::Basic>(u) {
                                .Some(b) -> match map_basic(b) {
                                    .Some(bt) -> {
                                        final_ft.is_integral = is_integral_basic(bt);
                                        final_ft.is_floating = is_floating_basic(bt);
                                        let is_bool = match bt {
                                            .Con { name: bn, args: _ } -> bn == "Bool",
                                            _ -> false
                                        };
                                        if is_bool {
                                            final_ft.derives = ["Comparable", "Eq", "Hash", "Show", "Clone"];
                                        } else {
                                            final_ft.derives = ["Comparable", "Ord", "Eq", "Hash", "Show", "Clone"];
                                        };
                                    },
                                    .None -> ()
                                },
                                .None -> ()
                            };
                            match as<&gotypes::Struct>(u) {
                                .Some(st) -> {
                                    final_ft.is_struct = true;
                                    final_ft.fields = surface_struct_fields(ctx, st, 0, st.numFields(), slice::empty());
                                },
                                .None -> ()
                            };
                            match as<&gotypes::Interface>(u) {
                                .Some(_) -> { final_ft.is_interface = true; },
                                .None -> ()
                            };
                        }
                    };
                    set_type(ctx, qual, final_ft);
                    Some(con)
                }
            }
        }
    }
}

fn map_type(ctx: &mut BuildCtx, raw_t: gotypes::Type) -> Option<stypes::Type> {
    use t <- option::then(gotypes::unalias(raw_t));
    match as<&gotypes::Basic>(t) {
        .Some(b) -> map_basic(b),
        .None -> match as<&gotypes::Slice>(t) {
            .Some(sl) -> {
                use elem_go <- option::then(sl.elem());
                use el <- option::then(map_type(ctx, elem_go));
                Some(stypes::Type::Con { name: "Slice", args: [el] })
            },
            .None -> match as<&gotypes::Array>(t) {
                .Some(_) -> None,
                .None -> match as<&gotypes::Map>(t) {
                    .Some(mp) -> {
                        use kg <- option::then(mp.key());
                        use vg <- option::then(mp.elem());
                        use kt <- option::then(map_type(ctx, kg));
                        use vt <- option::then(map_type(ctx, vg));
                        Some(stypes::Type::Con { name: "Map", args: [kt, vt] })
                    },
                    .None -> match as<&gotypes::Pointer>(t) {
                        .Some(ptr) -> {
                            use eg <- option::then(ptr.elem());
                            use el <- option::then(map_type(ctx, eg));
                            Some(stypes::Type::Con {
                                name: "Option",
                                args: [stypes::Type::Ref { mut_: false, elem: el }]
                            })
                        },
                        .None -> match as<&gotypes::Named>(t) {
                            .Some(named) -> if is_error_named(named) {
                                Some(stypes::Type::Con { name: "Option", args: [stypes::base("Error")] })
                            } else {
                                let is_empty_ifc = match named.underlying() {
                                    .Some(u) -> match as<&gotypes::Interface>(u) {
                                        .Some(it) -> it.empty(),
                                        .None -> false
                                    },
                                    .None -> false
                                };
                                if is_empty_ifc {
                                    Some(stypes::t_dynamic())
                                } else {
                                    surface_named_as_type(ctx, named, Some(t))
                                }
                            },
                            .None -> match as<&gotypes::Interface>(t) {
                                .Some(it) -> if it.empty() { Some(stypes::t_dynamic()) } else { None },
                                .None -> match as<&gotypes::Chan>(t) {
                                    .Some(ch) -> {
                                        use eg <- option::then(ch.elem());
                                        use el <- option::then(map_type(ctx, eg));
                                        Some(stypes::Type::Con { name: "Chan", args: [el] })
                                    },
                                    .None -> match as<&gotypes::Signature>(t) {
                                        .Some(sig) -> map_func_type(ctx, sig),
                                        .None -> match as<&gotypes::TypeParam>(t) {
                                            .Some(tp) -> lookup_tparam(ctx, tparam_key(tp)),
                                            .None -> None
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

fn map_results_loop(ctx: &mut BuildCtx, res: &gotypes::Tuple, idx: Int, n: Int, acc: Slice<stypes::Type>) -> Option<Slice<stypes::Type>> {
    if idx >= n {
        Some(acc)
    } else {
        use v <- option::then(res.at(idx));
        use vt <- option::then(v.type_());
        use base_t <- option::then(map_type(ctx, vt));
        let wrapped = if is_non_empty_named_iface(vt) {
            stypes::Type::Con { name: "Option", args: [base_t] }
        } else {
            base_t
        };
        map_results_loop(ctx, res, idx + 1, n, slice::append(acc, wrapped))
    }
}

fn unsupported_result(ctx: &mut BuildCtx, res: &gotypes::Tuple, idx: Int, n: Int) -> String {
    if idx >= n {
        "result has an unsupported type"
    } else {
        let bad = match res.at(idx) {
            .Some(v) -> match v.type_() {
                .Some(rt) -> match map_type(ctx, rt) {
                    .Some(_) -> None,
                    .None -> Some(rt.string())
                },
                .None -> Some("unknown")
            },
            .None -> Some("unknown")
        };
        match bad {
            .Some(ts) -> if n == 1 {
                string::concat("result has unsupported type ", ts)
            } else {
                string::join(["result ", strconv::itoa(idx + 1), " has unsupported type ", ts], "")
            },
            .None -> unsupported_result(ctx, res, idx + 1, n)
        }
    }
}

fn opaque_sig(go_name: String, reason: String) -> FnSig {
    FnSig {
        go_name,
        params: slice::empty(),
        result: stypes::t_unit(),
        vars: slice::empty(),
        bounds: slice::empty(),
        variadic: false,
        opaque: reason
    }
}

fn collect_tparams(
    ctx: &mut BuildCtx,
    tpl: &gotypes::TypeParamList,
    idx: Int,
    n: Int,
    vars: Slice<(Int, String)>
) -> Slice<(Int, String)> {
    if idx >= n {
        vars
    } else {
        match tpl.at(idx) {
            .None -> collect_tparams(ctx, tpl, idx + 1, n, vars),
            .Some(tp) -> {
                let raw_name = match tp.obj() { .Some(o) -> lower_first(o.name()), .None -> string::concat("t", strconv::itoa(idx)) };
                let id = ctx.next_tp_id;
                ctx.next_tp_id = id + 1;
                let tv = stypes::Type::Var { id, name: raw_name };
                ctx.tparams = slice::append(ctx.tparams, (tparam_key(tp), tv));
                collect_tparams(ctx, tpl, idx + 1, n, slice::append(vars, (id, raw_name)))
            }
        }
    }
}

fn collect_tparam_bounds(
    tpl: &gotypes::TypeParamList,
    vars: Slice<(Int, String)>,
    idx: Int,
    n: Int,
    acc: Slice<(Int, Slice<stypes::Type>)>
) -> Result<Slice<(Int, Slice<stypes::Type>)>, String> {
    if idx >= n {
        Ok(acc)
    } else {
        match tpl.at(idx) {
            .None -> collect_tparam_bounds(tpl, vars, idx + 1, n, acc),
            .Some(tp) -> {
                let tp_name = match tp.obj() { .Some(o) -> o.name(), .None -> "?" };
                match tp.constraint() {
                    .None -> Err(string::join(["type parameter ", tp_name, " has an unsupported constraint"], "")),
                    .Some(c) -> match map_constraint(c) {
                        .None -> Err(string::join(["type parameter ", tp_name, " has an unsupported constraint"], "")),
                        .Some(bs) -> {
                            let next = if slice::len(bs) > 0 {
                                slice::append(acc, (vars[idx].0, bs))
                            } else {
                                acc
                            };
                            collect_tparam_bounds(tpl, vars, idx + 1, n, next)
                        }
                    }
                }
            }
        }
    }
}

fn map_sig_params(
    ctx: &mut BuildCtx,
    ps: &gotypes::Tuple,
    variadic: Bool,
    idx: Int,
    n: Int,
    acc: Slice<stypes::Type>
) -> Result<Slice<stypes::Type>, String> {
    if idx >= n {
        Ok(acc)
    } else {
        let pt_opt = match ps.at(idx) {
            .Some(v) -> v.type_(),
            .None -> None
        };
        match pt_opt {
            .None -> Err(string::join(["parameter ", strconv::itoa(idx + 1), " has unsupported type"], "")),
            .Some(pt) -> if variadic && idx == n - 1 {
                let elem_opt = match as<&gotypes::Slice>(pt) {
                    .Some(sl) -> sl.elem(),
                    .None -> None
                };
                match elem_opt {
                    .None -> Err(string::join(["variadic parameter ", strconv::itoa(idx + 1), " has unsupported element type"], "")),
                    .Some(elem) -> match map_type(ctx, elem) {
                        .None -> Err(string::join(["variadic parameter ", strconv::itoa(idx + 1), " has unsupported element type ", elem.string()], "")),
                        .Some(t) -> map_sig_params(ctx, ps, variadic, idx + 1, n, slice::append(acc, t))
                    }
                }
            } else {
                match map_type(ctx, pt) {
                    .None -> Err(string::join(["parameter ", strconv::itoa(idx + 1), " has unsupported type ", pt.string()], "")),
                    .Some(t0) -> {
                        let t = match as<&gotypes::Pointer>(pt) {
                            .Some(ptr) -> match ptr.elem() {
                                .Some(pe) -> match map_type(ctx, pe) {
                                    .Some(el) -> stypes::Type::Ref { mut_: false, elem: el },
                                    .None -> t0
                                },
                                .None -> t0
                            },
                            .None -> t0
                        };
                        map_sig_params(ctx, ps, variadic, idx + 1, n, slice::append(acc, t))
                    }
                }
            }
        }
    }
}

fn map_signature(ctx: &mut BuildCtx, go_name: String, sig: &gotypes::Signature) -> FnSig {
    let saved_tparams = ctx.tparams;
    ctx.tparams = slice::empty();
    let tparam_res = match sig.typeParams() {
        .None -> Ok((slice::empty(), slice::empty())),
        .Some(tpl) -> if tpl.len() == 0 {
            Ok((slice::empty(), slice::empty()))
        } else {
            let vars = collect_tparams(ctx, tpl, 0, tpl.len(), slice::empty());
            match collect_tparam_bounds(tpl, vars, 0, tpl.len(), slice::empty()) {
                .Ok(bs) -> Ok((vars, bs)),
                .Err(reason) -> Err(reason)
            }
        }
    };
    let out = match tparam_res {
        .Err(reason) -> opaque_sig(go_name, reason),
        .Ok((vars, bounds)) -> {
            let variadic = sig.variadic();
            let params_res = match sig.params() {
                .None -> Ok(slice::empty()),
                .Some(ps) -> map_sig_params(ctx, ps, variadic, 0, ps.len(), slice::empty())
            };
            match params_res {
                .Err(reason) -> opaque_sig(go_name, reason),
                .Ok(params) -> {
                    let res_opt = match sig.results() {
                        .None -> Some(stypes::t_unit()),
                        .Some(rtup) -> match map_results_loop(ctx, rtup, 0, rtup.len(), slice::empty()) {
                            .Some(vals) -> Some(bundle(vals)),
                            .None -> None
                        }
                    };
                    match res_opt {
                        .Some(result) -> FnSig { go_name, params, result, vars, bounds, variadic, opaque: "" },
                        .None -> {
                            let reason = match sig.results() {
                                .Some(rtup) -> unsupported_result(ctx, rtup, 0, rtup.len()),
                                .None -> "result has an unsupported type"
                            };
                            opaque_sig(go_name, reason)
                        }
                    }
                }
            }
        }
    };
    ctx.tparams = saved_tparams;
    out
}

fn load_uncached(path: String, dir: String) -> Result<Package, String> {
    let cfg = packages::Config {
        mode: packages::needName | packages::needTypes,
        dir
    };
    let (pkgs, err) = packages::load(&cfg, path);
    match err {
        .Some(e) -> Err(e.error()),
        .None -> if slice::len(pkgs) == 0 {
            Err(string::join(["could not load package ", strconv::quote(path)], ""))
        } else {
            match pkgs[0] {
                .None -> Err(string::join(["could not load package ", strconv::quote(path)], "")),
                .Some(pkg0) -> if slice::len(pkg0.errors) > 0 {
                    Err(string::join(["loading ", strconv::quote(path), ": ", pkg0.errors[0].error()], ""))
                } else {
                    match pkg0.types {
                        .None -> Err(string::join(["could not load package ", strconv::quote(path)], "")),
                        .Some(tpkg) -> match tpkg.scope() {
                            .None -> Err(string::join(["could not load package ", strconv::quote(path)], "")),
                            .Some(scope) -> {
                                let mut ctx = BuildCtx {
                                    funcs: slice::empty(),
                                    values: slice::empty(),
                                    types: slice::empty(),
                                    tparams: slice::empty(),
                                    next_tp_id: 100000
                                };
                                let names = scope.names();
                                let _ = slice::fold(names, (), |_, name| {
                                    match scope.lookup(name) {
                                        .None -> (),
                                        .Some(obj) -> if obj.exported() {
                                            match as<&gotypes::Func>(obj) {
                                                .Some(fn_obj) -> match fn_obj.type_() {
                                                    .Some(ft) -> match as<&gotypes::Signature>(ft) {
                                                        .Some(sig) -> {
                                                            let has_recv = match sig.recv() { .Some(_) -> true, .None -> false };
                                                            if !has_recv {
                                                                let fsig = map_signature(&mut ctx, name, sig);
                                                                ctx.funcs = slice::append(ctx.funcs, (rei_ident_name(name), fsig));
                                                            };
                                                        },
                                                        .None -> ()
                                                    },
                                                    .None -> ()
                                                },
                                                .None -> ()
                                            };
                                            match as<&gotypes::Const>(obj) {
                                                .Some(c_obj) -> match c_obj.type_() {
                                                    .Some(ct) -> match map_type(&mut ctx, ct) {
                                                        .Some(mt) -> {
                                                            ctx.values = slice::append(ctx.values, (rei_ident_name(name), ValueSig { go_name: name, ty: mt }));
                                                        },
                                                        .None -> ()
                                                    },
                                                    .None -> ()
                                                },
                                                .None -> ()
                                            };
                                            match as<&gotypes::Var>(obj) {
                                                .Some(v_obj) -> match v_obj.type_() {
                                                    .Some(vt) -> match map_type(&mut ctx, vt) {
                                                        .Some(mt0) -> {
                                                            let mt = if is_non_empty_named_iface(vt) {
                                                                stypes::Type::Con { name: "Option", args: [mt0] }
                                                            } else {
                                                                mt0
                                                            };
                                                            ctx.values = slice::append(ctx.values, (rei_ident_name(name), ValueSig { go_name: name, ty: mt }));
                                                        },
                                                        .None -> ()
                                                    },
                                                    .None -> ()
                                                },
                                                .None -> ()
                                            };
                                            match as<&gotypes::TypeName>(obj) {
                                                .Some(tn_obj) -> match tn_obj.type_() {
                                                    .Some(tt) -> match as<&gotypes::Named>(tt) {
                                                        .Some(named) -> {
                                                            let has_tp = match named.typeParams() { .Some(tpl) -> tpl.len() > 0, .None -> false };
                                                            if !has_tp {
                                                                let _ = surface_named_as_type(&mut ctx, named, Some(tt));
                                                            };
                                                        },
                                                        .None -> ()
                                                    },
                                                    .None -> ()
                                                },
                                                .None -> ()
                                            };
                                        }
                                    }
                                });
                                Ok(Package {
                                    path,
                                    name: pkg0.name,
                                    funcs: ctx.funcs,
                                    values: ctx.values,
                                    types: ctx.types
                                })
                            }
                        }
                    }
                }
            }
        }
    }
}

pub fn load(loader: &mut Loader, path: String, dir: String) -> Result<Package, String> {
    let cached = slice::filter(loader.cache, |e| e.0 == path && e.1 == dir);
    if slice::len(cached) > 0 {
        cached[slice::len(cached) - 1].2
    } else {
        let res = load_uncached(path, dir);
        loader.cache = slice::append(loader.cache, (path, dir, res));
        res
    }
}
