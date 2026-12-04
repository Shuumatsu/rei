import "rei.bootstrap/core"
import "rei.bootstrap/types"
import "go/ast"
import "go/token"
import "strconv"
import "strings"

fn type_param_idents(tps: Slice<core::TypeParam>) -> Slice<ast::Expr> {
    slice::map(tps, |tp| goast::name_expr(ctx::exported(tp.name)))
}

fn variant_go_field(v: core::Variant, f: core::Field, i: Int) -> String {
    if v.is_record && f.name != "" {
        ctx::exported(f.name)
    } else {
        string::concat("F", strconv::itoa(i))
    }
}

fn cmp_field_expr(ctx: &mut ctx::Ctx, ty: types::Type, x: ast::Expr, y: ast::Expr) -> ast::Expr {
    let nested = match ty {
        .Con { name, args } -> match ctx::ord_cmp_expr(ctx, name) {
            .Some(cmp_fn) -> Some(goast::call(cmp_fn, [x, y])),
            .None -> None
        },
        _ -> None
    };
    match nested {
        .Some(c) -> c,
        .None -> {
            ctx::add_import(ctx, "cmp");
            goast::call(goast::sel(goast::name_expr("cmp"), "Compare"), [x, y])
        }
    }
}

fn cmp_fields(ctx: &mut ctx::Ctx, fcs: Slice<(types::Type, ast::Expr, ast::Expr)>) -> Slice<ast::Stmt> {
    let n = slice::len(fcs);
    if n == 0 {
        [goast::ret([goast::int_lit("0")])]
    } else {
        let (_, stmts) = slice::fold(fcs, (0, (slice::empty() : Slice<ast::Stmt>)), |(i, acc), fc| {
            let c = cmp_field_expr(ctx, fc.0, fc.1, fc.2);
            let s = if i == n - 1 {
                goast::ret([c])
            } else {
                let init = goast::define([goast::name_expr("__c")], [c]);
                let cond = goast::binary(token::nEQ, goast::name_expr("__c"), goast::int_lit("0"));
                goast::if_init_then(init, cond, goast::block([goast::ret([goast::name_expr("__c")])]))
            };
            (i + 1, slice::append(acc, s))
        });
        stmts
    }
}

fn derive_ord_record(ctx: &mut ctx::Ctx, tn: String, tps: Slice<core::TypeParam>, fields: Slice<core::Field>) -> ast::Decl {
    let self_t = goast::instantiate(goast::name_expr(tn), type_param_idents(tps));
    let fcs = slice::map(fields, |f| {
        let gf = ctx::exported(f.name);
        (f.ty, goast::sel(goast::name_expr("a"), gf), goast::sel(goast::name_expr("b"), gf))
    });
    let params = goast::field_list([goast::named_field("a", self_t), goast::named_field("b", self_t)]);
    let results = Some(goast::field_list([goast::field_of(goast::name_expr("int"))]));
    goast::func_decl(None, string::concat("ReiCmp_", tn), ctx::lower_type_params(ctx, tps), params, results, goast::block(cmp_fields(ctx, fcs)))
}

fn derive_ord_adt(ctx: &mut ctx::Ctx, tn: String, tps: Slice<core::TypeParam>, variants: Slice<core::Variant>) -> Slice<ast::Decl> {
    let tp_args = type_param_idents(tps);
    let self_t = goast::instantiate(goast::name_expr(tn), tp_args);
    let variant_t = |vn: String| goast::instantiate(goast::name_expr(string::concat(tn, vn)), tp_args);

    let (_, rank_cases) = slice::fold(variants, (0, (slice::empty() : Slice<ast::Stmt>)), |(i, acc), v| {
        let cc = goast::case_clause([variant_t(v.name)], [goast::ret([goast::int_lit(strconv::itoa(i))])]);
        (i + 1, slice::append(acc, cc))
    });
    let rank_sw = goast::type_switch("", goast::name_expr("s"), rank_cases);
    let rank_fn = goast::func_decl(
        None,
        string::concat("reiRank_", tn),
        ctx::lower_type_params(ctx, tps),
        goast::field_list([goast::named_field("s", self_t)]),
        Some(goast::field_list([goast::field_of(goast::name_expr("int"))])),
        goast::block([rank_sw, goast::ret([goast::int_lit("0")])])
    );

    ctx::add_import(ctx, "cmp");
    let rank_call = |arg: ast::Expr| goast::call(goast::instantiate(goast::name_expr(string::concat("reiRank_", tn)), tp_args), [arg]);
    let rank_init = goast::define([goast::name_expr("__ra"), goast::name_expr("__rb")], [rank_call(goast::name_expr("a")), rank_call(goast::name_expr("b"))]);
    let rank_cond = goast::binary(token::nEQ, goast::name_expr("__ra"), goast::name_expr("__rb"));
    let rank_cmp = goast::call(goast::sel(goast::name_expr("cmp"), "Compare"), [goast::name_expr("__ra"), goast::name_expr("__rb")]);
    let head_stmt = goast::if_init_then(rank_init, rank_cond, goast::block([goast::ret([rank_cmp])]));

    let any_fields = slice::len(slice::filter(variants, |v| slice::len(v.fields) > 0)) > 0;
    let body_mid = if any_fields {
        let cases = slice::map(variants, |v| {
            let cbody = if slice::len(v.fields) == 0 {
                [goast::ret([goast::int_lit("0")])]
            } else {
                let y_def = goast::define([goast::name_expr("y")], [goast::type_assert(goast::name_expr("b"), variant_t(v.name))]);
                let (_, fcs) = slice::fold(v.fields, (0, (slice::empty() : Slice<(types::Type, ast::Expr, ast::Expr)>)), |(i, acc), f| {
                    let fn_ = variant_go_field(v, f, i);
                    (i + 1, slice::append(acc, (f.ty, goast::sel(goast::name_expr("x"), fn_), goast::sel(goast::name_expr("y"), fn_))))
                });
                slice::concat([y_def], cmp_fields(ctx, fcs))
            };
            goast::case_clause([variant_t(v.name)], cbody)
        });
        [goast::type_switch("x", goast::name_expr("a"), cases)]
    } else {
        slice::empty()
    };

    let cmp_body = slice::append(slice::concat([head_stmt], body_mid), goast::ret([goast::int_lit("0")]));
    let cmp_fn = goast::func_decl(
        None,
        string::concat("ReiCmp_", tn),
        ctx::lower_type_params(ctx, tps),
        goast::field_list([goast::named_field("a", self_t), goast::named_field("b", self_t)]),
        Some(goast::field_list([goast::field_of(goast::name_expr("int"))])),
        goast::block(cmp_body)
    );
    [rank_fn, cmp_fn]
}

fn lower_adt_decl(ctx: &mut ctx::Ctx, tn: String, tps: Slice<core::TypeParam>, variants: Slice<core::Variant>) -> Slice<ast::Decl> {
    let go_tps = ctx::lower_type_params(ctx, tps);
    let marker_name = string::concat("is", tn);
    let marker_sig = goast::named_field(marker_name, goast::func_type(None, goast::field_list(slice::empty()), None));
    let own_methods = option::or(ctx::lookup_pair(ctx.methods_of, tn), slice::empty());
    let non_generic = slice::filter(own_methods, |m| slice::len(m.type_params) == 0);
    let method_sigs = slice::map(non_generic, |m| {
        let ps = goast::field_list(slice::map(m.params, |p| goast::field_of(ctx::lower_type(ctx, p.ty))));
        goast::named_field(ctx::exported(m.name), goast::func_type(None, ps, ctx::lower_results(ctx, m.result)))
    });
    let iface_d = goast::type_decl(tn, go_tps, false, goast::iface_type(slice::concat([marker_sig], method_sigs)));
    let tp_idents = type_param_idents(tps);
    let v_decls = slice::fold(variants, (slice::empty() : Slice<ast::Decl>), |acc, v| {
        let sname = string::concat(tn, v.name);
        let (_, sfields) = slice::fold(v.fields, (0, (slice::empty() : Slice<Option<&ast::Field>>)), |(i, facc), f| {
            (i + 1, slice::append(facc, goast::named_field(variant_go_field(v, f, i), ctx::lower_type(ctx, f.ty))))
        });
        let sd = goast::type_decl(sname, go_tps, false, goast::struct_type(sfields));
        let recv_fl = Some(goast::field_list([goast::field_of(goast::instantiate(goast::name_expr(sname), tp_idents))]));
        let md = goast::func_decl(recv_fl, marker_name, None, goast::field_list(slice::empty()), None, goast::block(slice::empty()));
        slice::concat(acc, [sd, md])
    });
    slice::concat([iface_d], v_decls)
}

fn declare_params(ctx: &mut ctx::Ctx, params: Slice<core::Param>) -> Slice<(ctx::LoopVar, ast::Expr)> {
    slice::map(params, |p| (selfloop::new_var(ctx, p.name), ctx::lower_type(ctx, p.ty)))
}

fn loop_body(ctx: &mut ctx::Ctx, body: core::Block, place: ctx::Placement) -> Slice<ast::Stmt> {
    let stmts = exprs::block_stmts(ctx, body, place);
    match ctx.self_loop {
        .Some(target) -> if target.used {
            let all = match target.recv {
                .Some(r) -> slice::concat([r], target.vars),
                .None -> target.vars
            };
            let bound = slice::filter(all, |v| selfloop::is_carried(v) && occurs::occurs_free_in_block(v.name, body));
            let binding = if slice::len(bound) == 0 {
                slice::empty()
            } else {
                [goast::define(slice::map(bound, |v| goast::name_expr(v.bound)), slice::map(bound, |v| goast::name_expr(v.carried)))]
            };
            let iteration = slice::concat(binding, stmts);
            if place == ctx::Placement::PBodyBare && !goast::ends_in_jump(iteration) {
                [goast::for_loop(slice::append(iteration, goast::ret(slice::empty())))]
            } else {
                [goast::for_loop(iteration)]
            }
        } else {
            stmts
        },
        .None -> stmts
    }
}

fn loop_param_fields(ctx: &ctx::Ctx, declared: Slice<(ctx::LoopVar, ast::Expr)>) -> Slice<Option<&ast::Field>> {
    let vars = match ctx.self_loop {
        .Some(target) -> target.vars,
        .None -> slice::map(declared, |d| d.0)
    };
    let no_fields: Slice<Option<&ast::Field>> = slice::empty();
    slice::fold(vars, no_fields, |acc, v| slice::append(acc, goast::named_field(selfloop::go_name(v), declared[slice::len(acc)].1)))
}

fn loop_recv_name(ctx: &ctx::Ctx, declared: ctx::LoopVar) -> String {
    match ctx.self_loop {
        .Some(target) -> match target.recv {
            .Some(r) -> selfloop::go_name(r),
            .None -> declared.bound
        },
        .None -> declared.bound
    }
}

fn lower_fn_decl(ctx: &mut ctx::Ctx, stem: String, name: String, tps: Slice<core::TypeParam>, params: Slice<core::Param>, result: types::Type, body: core::Block) -> ast::Decl {
    ctx::push_scope(ctx);
    let declared = declare_params(ctx, params);
    let go_name = ctx::decl_go_name(ctx, stem, name);
    let entry = ctx::is_entry_point(ctx, go_name);
    let go_res = if entry { None } else { ctx::lower_results(ctx, result) };
    let place = if entry { ctx::Placement::PBodyBare } else { ctx::Placement::PBodyReturn };
    ctx::set_self_loop(ctx, Some(selfloop::fn_loop(go_name, params, result, slice::map(declared, |d| d.0))));
    let stmts = loop_body(ctx, body, place);
    let go_params = goast::field_list(loop_param_fields(ctx, declared));
    ctx::set_self_loop(ctx, None);
    ctx::pop_scope(ctx);
    goast::func_decl(None, go_name, ctx::lower_type_params(ctx, tps), go_params, go_res, goast::block(stmts))
}

fn lower_record_method(ctx: &mut ctx::Ctx, m: core::Method) -> ast::Decl {
    ctx::push_scope(ctx);
    let recv_var = selfloop::new_var(ctx, "self");
    let base_recv_t = ctx::lower_type(ctx, m.recv_type);
    let recv_pointer = m.recv == core::Receiver::RecvRefMut;
    let recv_t = if recv_pointer { goast::star(base_recv_t) } else { base_recv_t };
    let declared = declare_params(ctx, m.params);
    let go_res = ctx::lower_results(ctx, m.result);
    ctx::set_self_loop(ctx, Some(selfloop::method_loop(m, recv_pointer, recv_var, slice::map(declared, |d| d.0))));
    ctx::set_self_erased(ctx, m.recv == core::Receiver::RecvRef);
    let stmts = loop_body(ctx, m.body, ctx::Placement::PBodyReturn);
    let go_params = goast::field_list(loop_param_fields(ctx, declared));
    let recv_name = loop_recv_name(ctx, recv_var);
    ctx::set_self_erased(ctx, false);
    ctx::set_self_loop(ctx, None);
    ctx::pop_scope(ctx);
    let recv_fl = Some(goast::field_list([goast::named_field(recv_name, recv_t)]));
    goast::func_decl(recv_fl, ctx::exported(m.name), ctx::lower_type_params(ctx, m.type_params), go_params, go_res, goast::block(stmts))
}

fn lower_adt_impl(ctx: &mut ctx::Ctx, owner: String, methods: Slice<core::Method>) -> Slice<ast::Decl> {
    let owner_tps = option::or(ctx::lookup_pair(ctx.adt_tparams, owner), slice::empty());
    let owner_pnames = type_param_idents(owner_tps);
    let vnames = option::or(ctx::lookup_pair(ctx.adt_variants, owner), slice::empty());
    slice::fold(methods, slice::empty(), |acc, m| {
        let shared = string::join(["reiM_", owner, "_", m.name], "");
        ctx::push_scope(ctx);
        let recv_var = selfloop::new_var(ctx, "self");
        let recv_t = ctx::lower_type(ctx, m.recv_type);
        let declared = declare_params(ctx, m.params);
        let s_tparams = ctx::lower_type_params(ctx, slice::concat(owner_tps, m.type_params));
        let s_res = ctx::lower_results(ctx, m.result);
        ctx::set_self_loop(ctx, Some(selfloop::method_loop(m, false, recv_var, slice::map(declared, |d| d.0))));
        let s_body = loop_body(ctx, m.body, ctx::Placement::PBodyReturn);
        let rest_ps = loop_param_fields(ctx, declared);
        let self_p = goast::named_field(loop_recv_name(ctx, recv_var), recv_t);
        ctx::set_self_loop(ctx, None);
        ctx::pop_scope(ctx);
        let shared_decl = goast::func_decl(None, shared, s_tparams, goast::field_list(slice::concat([self_p], rest_ps)), s_res, goast::block(s_body));

        let deleg_decls = slice::map(vnames, |vn| {
            ctx::push_scope(ctx);
            let rname = ctx::declare_local(ctx, "self");
            let p_pairs = slice::map(m.params, |p| {
                let pn = ctx::declare_local(ctx, p.name);
                (goast::named_field(pn, ctx::lower_type(ctx, p.ty)), goast::name_expr(pn))
            });
            let d_params = goast::field_list(slice::map(p_pairs, |pr| pr.0));
            let call_args = slice::concat([goast::name_expr(rname)], slice::map(p_pairs, |pr| pr.1));
            let d_res = ctx::lower_results(ctx, m.result);
            let all_targs = slice::concat(owner_pnames, type_param_idents(m.type_params));
            let callee = goast::instantiate(goast::name_expr(shared), all_targs);
            let d_body = [goast::ret([goast::call(callee, call_args)])];
            let recv_fl = Some(goast::field_list([goast::named_field(rname, goast::instantiate(goast::name_expr(string::concat(owner, vn)), owner_pnames))]));
            let d_tparams = ctx::lower_type_params(ctx, m.type_params);
            ctx::pop_scope(ctx);
            goast::func_decl(recv_fl, ctx::exported(m.name), d_tparams, d_params, d_res, goast::block(d_body))
        });
        slice::concat(acc, slice::concat([shared_decl], deleg_decls))
    })
}

fn lower_decl(ctx: &mut ctx::Ctx, d: core::Decl) -> Slice<ast::Decl> {
    ctx.cur_stem = d.stem;
    match d.kind {
        .FnDecl { export, name, type_params, params, result, body } -> [lower_fn_decl(ctx, d.stem, name, type_params, params, result, body)],
        .TypeDecl { export, name, type_params, body, derives } -> {
            let tn = ctx::qual_type(ctx, d.stem, name);
            let is_ord = slice::len(slice::filter(ctx.ord_types, |o| o == gn_id(tn))) > 0;
            match body {
                .RecordBody(fields) -> {
                    let sfields = slice::map(fields, |f| goast::named_field(ctx::exported(f.name), ctx::lower_type(ctx, f.ty)));
                    let sd = goast::type_decl(tn, ctx::lower_type_params(ctx, type_params), false, goast::struct_type(sfields));
                    if is_ord { [sd, derive_ord_record(ctx, tn, type_params, fields)] } else { [sd] }
                },
                .SumBody(variants) -> {
                    let base = lower_adt_decl(ctx, tn, type_params, variants);
                    if is_ord { slice::concat(base, derive_ord_adt(ctx, tn, type_params, variants)) } else { base }
                },
                .NewtypeBody(t) -> [goast::type_decl(tn, ctx::lower_type_params(ctx, type_params), false, ctx::lower_type(ctx, t))]
            }
        },
        .InterfaceDecl { export, name, type_params, embeds, methods } -> {
            let tn = ctx::qual_type(ctx, d.stem, name);
            let emb_fields = slice::map(embeds, |em| goast::field_of(ctx::lower_type(ctx, em)));
            let sig_fields = slice::map(methods, |sig| {
                let ps = goast::field_list(slice::map(sig.params, |p| goast::field_of(ctx::lower_type(ctx, p.ty))));
                goast::named_field(ctx::exported(sig.name), goast::func_type(None, ps, ctx::lower_results(ctx, sig.result)))
            });
            [goast::type_decl(tn, ctx::lower_type_params(ctx, type_params), false, goast::iface_type(slice::concat(emb_fields, sig_fields)))]
        },
        .ImplDecl { ty, methods } -> {
            let owner = ctx::qual_type(ctx, d.stem, ty);
            if slice::len(slice::filter(ctx.adt_names, |a| a == owner)) > 0 {
                lower_adt_impl(ctx, owner, methods)
            } else {
                slice::map(methods, |m| lower_record_method(ctx, m))
            }
        },
        .AliasDecl { export, name, type_params, target } -> {
            let alias_name = if export == core::ExportLevel::External { name } else { ctx::qual_type(ctx, d.stem, name) };
            let (alias_tps, alias_target) = if slice::len(type_params) > 0 {
                (type_params, ctx::lower_type(ctx, target))
            } else {
                let raw_tgt = ctx::lower_type(ctx, target);
                match target {
                    .Con { name: tname, args } -> if slice::len(args) == 0 {
                        let orig_tps = option::or(ctx::lookup_pair(ctx.adt_tparams, ctx::go_type_name(ctx, tname)), slice::empty());
                        if slice::len(orig_tps) > 0 {
                            (orig_tps, goast::instantiate(raw_tgt, type_param_idents(orig_tps)))
                        } else {
                            (type_params, raw_tgt)
                        }
                    } else {
                        (type_params, raw_tgt)
                    },
                    _ -> (type_params, raw_tgt)
                }
            };
            let base = [goast::type_decl(alias_name, ctx::lower_type_params(ctx, alias_tps), true, alias_target)];
            let with_variants = match ctx::lookup_pair(ctx.reexported_adts, name) {
                .None -> base,
                .Some(target_adt) -> {
                    let tps = option::or(ctx::lookup_pair(ctx.adt_tparams, target_adt), slice::empty());
                    let tp_args = type_param_idents(tps);
                    let vnames = option::or(ctx::lookup_pair(ctx.adt_variants, target_adt), slice::empty());
                    let valias = slice::map(vnames, |vn| {
                        let rhs = goast::instantiate(goast::name_expr(string::concat(target_adt, vn)), tp_args);
                        goast::type_decl(string::concat(name, vn), ctx::lower_type_params(ctx, tps), true, rhs)
                    });
                    slice::concat(base, valias)
                }
            };
            match ctx::lookup_pair(ctx.reexported_ords, name) {
                .None -> with_variants,
                .Some((ord_tgt, ord_tps)) -> {
                    let tp_args = type_param_idents(ord_tps);
                    let self_t = goast::instantiate(goast::name_expr(name), tp_args);
                    let call_fn = goast::instantiate(goast::name_expr(string::concat("ReiCmp_", ord_tgt)), tp_args);
                    let cmp_wrap = goast::func_decl(
                        None,
                        string::concat("ReiCmp_", name),
                        ctx::lower_type_params(ctx, ord_tps),
                        goast::field_list([goast::named_field("a", self_t), goast::named_field("b", self_t)]),
                        Some(goast::field_list([goast::field_of(goast::name_expr("int"))])),
                        goast::block([goast::ret([goast::call(call_fn, [goast::name_expr("a"), goast::name_expr("b")])])])
                    );
                    slice::append(with_variants, cmp_wrap)
                }
            }
        },
        .ReexportDecl { export, name, target } -> [goast::top_var_decl(ctx::decl_go_name(ctx, d.stem, name), exprs::lower_expr(ctx, target))]
    }
}

fn gn_id(s: String) -> String { s }

fn sort_strings(xs: Slice<String>) -> Slice<String> {
    slice::fold(xs, slice::empty(), |acc, s| {
        let lo = slice::filter(acc, |x| x <= s);
        let hi = slice::filter(acc, |x| x > s);
        slice::concat(slice::append(lo, s), hi)
    })
}

fn sort_ints(xs: Slice<Int>) -> Slice<Int> {
    slice::fold(xs, slice::empty(), |acc, n| {
        let lo = slice::filter(acc, |x| x <= n);
        let hi = slice::filter(acc, |x| x > n);
        slice::concat(slice::append(lo, n), hi)
    })
}

fn declares_adt(ctx: &ctx::Ctx, name: String) -> Bool {
    match ctx::lookup_pair(ctx.adt_variants, name) {
        .Some(_) -> true,
        .None -> false
    }
}

fn assemble_runtime(ctx: &mut ctx::Ctx) -> String {
    let _ = slice::fold(ctx.used_mod_fns, (), |_, k| {
        if strings::hasPrefix(k, "option.") || k == "chan.try_recv" || k == "map.get" {
            ctx.used_option = true;
        };
        if strings::hasPrefix(k, "result.") {
            ctx.used_result = true;
        };
        if k == "string.join" {
            ctx::add_import(ctx, "strings");
        };
    });

    let opt_part = if ctx.used_option && !declares_adt(ctx, "Option") {
        ctx::add_import(ctx, "rei.dev/std/option");
        render::option_aliases()
    } else {
        ""
    };
    let res_part = if ctx.used_result && !declares_adt(ctx, "Result") {
        ctx::add_import(ctx, "rei.dev/std/result");
        render::result_aliases()
    } else {
        ""
    };
    let ffi_opt = if ctx.used_ffi_opt || ctx.used_ffi_opt_s { render::rei_option_runtime() } else { "" };
    let ffi_opt_s = if ctx.used_ffi_opt_s { render::rei_option_slice_runtime() } else { "" };
    let ffi_err = if ctx.used_ffi_err { render::rei_opt_err_runtime() } else { "" };
    let ffi_ifc = if ctx.used_ffi_ifc { render::rei_opt_iface_runtime() } else { "" };
    let ffi_unopt = if ctx.used_ffi_unopt || ctx.used_ffi_unopt_s { render::rei_unopt_runtime() } else { "" };
    let ffi_unopt_s = if ctx.used_ffi_unopt_s { render::rei_unopt_slice_runtime() } else { "" };
    let ffi_unopt_v = if ctx.used_ffi_unopt_v { render::rei_unopt_val_runtime() } else { "" };

    if slice::len(ctx.used_tuples) > 0 {
        ctx::add_import(ctx, "rei.dev/std/tuple");
    };
    let tup_parts = slice::map(sort_ints(ctx.used_tuples), |n| render::tuple_runtime(n));
    let ffi_tup_parts = slice::map(sort_ints(ctx.used_ffi_tuples), |n| render::rei_tuple_runtime(n));
    let comb_parts = slice::map(sort_strings(ctx.used_mod_fns), |k| render::combinator_impl(k));

    let show_part = if ctx.used_show {
        ctx::add_import(ctx, "reflect");
        ctx::add_import(ctx, "strconv");
        ctx::add_import(ctx, "strings");
        ctx::add_import(ctx, "fmt");
        ctx::add_import(ctx, "sort");
        ctx::add_import(ctx, "unicode");
        render::rei_show_runtime()
    } else {
        ""
    };

    string::join([
        opt_part, res_part, ffi_opt, ffi_opt_s, ffi_err, ffi_ifc, ffi_unopt, ffi_unopt_s, ffi_unopt_v,
        string::join(tup_parts, ""),
        string::join(ffi_tup_parts, ""),
        string::join(comb_parts, ""),
        show_part
    ], "")
}

pub fn translate(m: core::Module, pkg_name: String) -> String {
    let mut ctx = ctx::init_ctx(m, pkg_name);
    let go_decls = slice::fold(m.decls, (slice::empty() : Slice<ast::Decl>), |acc, d| {
        slice::concat(acc, lower_decl(&mut ctx, d))
    });
    let rendered_decls = slice::map(go_decls, |d| render::render_decl(d));
    let body = string::join(rendered_decls, "\n\n");
    let prelude = assemble_runtime(&mut ctx);
    let imps = sort_strings(ctx.imports);
    let import_block = if slice::len(imps) == 0 {
        ""
    } else {
        let lines = slice::map(imps, |imp| match ctx::lookup_pair(ctx.import_alias, imp) {
            .Some(al) -> string::join(["\t", al, " ", strconv::quote(imp), "\n"], ""),
            .None -> string::join(["\t", strconv::quote(imp), "\n"], "")
        });
        string::join(["import (\n", string::join(lines, ""), ")\n\n"], "")
    };
    let raw = string::join(["package ", pkg_name, "\n\n", import_block, prelude, body, "\n"], "");
    render::gofmt_source(raw)
}
