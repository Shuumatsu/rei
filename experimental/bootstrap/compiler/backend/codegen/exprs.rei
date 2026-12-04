import "rei.bootstrap/core"
import "rei.bootstrap/types"
import "go/ast"
import "go/token"
import "strconv"
import "strings"

fn place_value(place: ctx::Placement, v: ast::Expr) -> ast::Stmt {
    match place {
        .PAssign(name) -> goast::assign(goast::name_expr(name), v),
        .PBare -> goast::expr_stmt(v),
        .PReturn -> goast::ret([v])
    }
}

fn is_return_place(place: ctx::Placement) -> Bool {
    place == ctx::Placement::PReturn
}

fn body_place(result: types::Type) -> ctx::Placement {
    if types::is_unit(result) { ctx::Placement::PBare } else { ctx::Placement::PReturn }
}

fn is_non_default_numeric(ty: types::Type) -> Bool {
    match ty {
        .Con { name, args } -> if types::is_integral(ty) {
            name != "Int"
        } else if types::is_floating(ty) {
            name != "Float"
        } else {
            false
        },
        _ -> false
    }
}

fn expr_mentions_any(name: String, es: Slice<core::Expr>) -> Bool {
    slice::len(slice::filter(es, |x| expr_mentions(name, x))) > 0
}

fn stmt_mentions(name: String, s: core::Stmt) -> Bool {
    match s {
        .Let { mut_, pat, init } -> expr_mentions(name, init),
        .Assign { lvalue, value } -> expr_mentions(name, lvalue) || expr_mentions(name, value),
        .ExprStmt(x) -> expr_mentions(name, x)
    }
}

fn mentions_local(name: String, stmts: Slice<core::Stmt>, result: Option<core::Expr>) -> Bool {
    let in_stmts = slice::len(slice::filter(stmts, |s| stmt_mentions(name, s))) > 0;
    in_stmts || match result {
        .Some(r) -> expr_mentions(name, r),
        .None -> false
    }
}

fn expr_mentions(name: String, e: core::Expr) -> Bool {
    match e.kind {
        .Var { sym, ty_args } -> sym.kind == core::SymbolKind::SymLocal && sym.name == name,
        .Lit(_) -> false,
        .Tuple(es) -> expr_mentions_any(name, es),
        .SliceLit { elems, tail } -> expr_mentions_any(name, elems) || match tail { .Some(t) -> expr_mentions(name, t), .None -> false },
        .SliceRange { recv, lo, hi, inclusive } -> expr_mentions(name, recv)
            || match lo { .Some(l) -> expr_mentions(name, l), .None -> false }
            || match hi { .Some(h) -> expr_mentions(name, h), .None -> false },
        .Unary { op, x } -> expr_mentions(name, x),
        .Binary { op, left, right } -> expr_mentions(name, left) || expr_mentions(name, right),
        .App { callee, args, ty_args } -> expr_mentions(name, callee) || expr_mentions_any(name, args),
        .Dispatch { recv, method, args, ty_args } -> expr_mentions(name, recv) || expr_mentions_any(name, args),
        .Index { recv, index } -> expr_mentions(name, recv) || expr_mentions(name, index),
        .Select { recv, name: fn_, go_name } -> expr_mentions(name, recv),
        .TupleField { recv, index } -> expr_mentions(name, recv),
        .Lam { params, body } -> expr_mentions(name, body),
        .Match { scrutinee, arms } -> expr_mentions(name, scrutinee) || slice::len(slice::filter(arms, |a| {
            let g = match a.guard { .Some(ge) -> expr_mentions(name, ge), .None -> false };
            g || expr_mentions(name, a.body)
        })) > 0,
        .If { cond, then_, else_ } -> expr_mentions(name, cond) || expr_mentions(name, then_) || expr_mentions(name, else_),
        .Con { con, args } -> expr_mentions_any(name, args),
        .Record(fs) -> slice::len(slice::filter(fs, |f| expr_mentions(name, f.value))) > 0,
        .RecordUpd { base, fields } -> expr_mentions(name, base) || slice::len(slice::filter(fields, |f| expr_mentions(name, f.value))) > 0,
        .Downcast { target, x } -> expr_mentions(name, x),
        .Coerce(x) -> expr_mentions(name, x),
        .ForeignCall { path, sel, recv, go_name, args, variadic } -> {
            let r = match recv { .Some(re) -> expr_mentions(name, re), .None -> false };
            r || expr_mentions_any(name, args)
        },
        .BlockExpr(b) -> mentions_local(name, b.stmts, b.result)
    }
}

fn is_control_flow(e: core::Expr) -> Bool {
    match e.kind {
        .If { cond, then_, else_ } -> true,
        .Match { scrutinee, arms } -> true,
        .BlockExpr(_) -> true,
        _ -> false
    }
}

fn iife(ctx: &mut ctx::Ctx, rt: types::Type, body: Slice<ast::Stmt>) -> ast::Expr {
    let results = Some(goast::field_list([goast::field_of(ctx::lower_type(ctx, rt))]));
    let full_body = if types::is_unit(rt) {
        slice::append(body, goast::ret([goast::unit_lit()]))
    } else {
        body
    };
    let ft = goast::func_type(None, goast::field_list(slice::empty()), results);
    goast::call(goast::func_lit(ft, full_body), slice::empty())
}

fn bin_tok(op: core::BinOp) -> token::Token {
    match op {
        .Add -> token::aDD, .Sub -> token::sUB, .Mul -> token::mUL, .Quo -> token::qUO, .Rem -> token::rEM,
        .Eq -> token::eQL, .Ne -> token::nEQ, .Lt -> token::lSS, .Le -> token::lEQ, .Gt -> token::gTR, .Ge -> token::gEQ,
        .And -> token::lAND, .Or -> token::lOR,
        .BitAnd -> token::aND, .BitOr -> token::oR, .BitXor -> token::xOR, .Shl -> token::sHL, .Shr -> token::sHR
    }
}

fn is_order_op(op: core::BinOp) -> Bool {
    op == core::BinOp::Lt || op == core::BinOp::Le || op == core::BinOp::Gt || op == core::BinOp::Ge
}

fn sel_base(ctx: &mut ctx::Ctx, e: core::Expr) -> ast::Expr {
    match e.kind {
        .Unary { op, x } -> if op == core::UnOp::Deref { lower_expr(ctx, x) } else { lower_expr(ctx, e) },
        _ -> lower_expr(ctx, e)
    }
}

fn is_composite_expr(e: core::Expr) -> Bool {
    match e.kind {
        .Record(_) -> true,
        .Con { con: _, args: _ } -> true,
        .Tuple(_) -> true,
        .SliceLit { elems: _, tail: _ } -> true,
        .Lit(v) -> v == core::Value::VUnit,
        _ -> false
    }
}

fn binary_operand(raw_e: core::Expr, ge: ast::Expr) -> ast::Expr {
    if is_composite_expr(raw_e) { goast::paren(ge) } else { ge }
}

type WrapKind = WrapNone | WrapPtr | WrapPtrSlice | WrapErr | WrapIface derive(Eq)

fn option_wrap(t: types::Type) -> WrapKind {
    match t {
        .Con { name, args } -> if name == "Slice" && slice::len(args) == 1 {
            match option_ptr_elem(args[0]) {
                .Some(_) -> WrapKind::WrapPtrSlice,
                .None -> WrapKind::WrapNone
            }
        } else if name == "Option" && slice::len(args) == 1 {
            match args[0] {
                .Ref { mut_, elem } -> WrapKind::WrapPtr,
                .Con { name: inner, args: _ } -> if inner == "Error" {
                    WrapKind::WrapErr
                } else if strings::indexByte(inner, '.') >= 0 {
                    WrapKind::WrapIface
                } else {
                    WrapKind::WrapNone
                },
                _ -> WrapKind::WrapNone
            }
        } else {
            WrapKind::WrapNone
        },
        _ -> WrapKind::WrapNone
    }
}

fn needs_fn_adapter(ty: types::Type) -> Bool {
    match ty {
        .Fn { params, result } -> if types::is_unit(result) || option_wrap(result) != WrapKind::WrapNone || needs_fn_adapter(result) {
            true
        } else {
            slice::len(slice::filter(params, |pt| option_wrap(pt) != WrapKind::WrapNone || needs_fn_adapter(pt))) > 0
        },
        _ -> false
    }
}

fn go_callback_type(ctx: &mut ctx::Ctx, ty: types::Type) -> ast::Expr {
    match option_wrap(ty) {
        .WrapPtr -> match option_ptr_elem(ty) {
            .Some(el) -> goast::star(ctx::lower_type(ctx, el)),
            .None -> ctx::lower_type(ctx, ty)
        },
        .WrapPtrSlice -> match slice_opt_ptr_elem(ty) {
            .Some(el) -> goast::ty_slice(goast::star(ctx::lower_type(ctx, el))),
            .None -> ctx::lower_type(ctx, ty)
        },
        .WrapErr -> goast::name_expr("error"),
        .WrapIface -> match option_val_elem(ty) {
            .Some(el) -> ctx::lower_type(ctx, el),
            .None -> ctx::lower_type(ctx, ty)
        },
        .WrapNone -> match ty {
            .Fn { params, result } -> {
                let ps = goast::field_list(slice::map(params, |p| goast::field_of(go_callback_type(ctx, p))));
                let res = if types::is_unit(result) {
                    None
                } else {
                    Some(goast::field_list([goast::field_of(go_callback_type(ctx, result))]))
                };
                goast::func_type(None, ps, res)
            },
            _ -> ctx::lower_type(ctx, ty)
        }
    }
}

fn unmarshal_callback_val(ctx: &mut ctx::Ctx, val: ast::Expr, ty: types::Type) -> ast::Expr {
    match option_wrap(ty) {
        .WrapPtr -> unopt_field_val(ctx, core::FieldUnopt::UnoptPtr, ty, val),
        .WrapPtrSlice -> unopt_field_val(ctx, core::FieldUnopt::UnoptPtrSlice, ty, val),
        .WrapErr | .WrapIface -> unopt_field_val(ctx, core::FieldUnopt::UnoptVal, ty, val),
        .WrapNone -> if needs_fn_adapter(ty) { marshal_outbound_arg(ctx, val, ty) } else { val }
    }
}

fn marshal_outbound_arg(ctx: &mut ctx::Ctx, val: ast::Expr, ty: types::Type) -> ast::Expr {
    if !needs_fn_adapter(ty) {
        val
    } else {
        match ty {
            .Fn { params, result } -> {
                let (_, pfields, cargs) = slice::fold(
                    params,
                    (0, (slice::empty() : Slice<Option<&ast::Field>>), (slice::empty() : Slice<ast::Expr>)),
                    |(i, pacc, cacc), pt| {
                        let pname = string::concat("__cb", strconv::itoa(i));
                        let pf = goast::named_field(pname, go_callback_type(ctx, pt));
                        let ca = marshal_leaf(ctx, goast::name_expr(pname), pt);
                        (i + 1, slice::append(pacc, pf), slice::append(cacc, ca))
                    }
                );
                let call_e = goast::call(val, cargs);
                let (res_fl, body) = if types::is_unit(result) {
                    (None, [goast::expr_stmt(call_e)])
                } else {
                    (Some(goast::field_list([goast::field_of(go_callback_type(ctx, result))])), [goast::ret([unmarshal_callback_val(ctx, call_e, result)])])
                };
                goast::func_lit(goast::func_type(None, goast::field_list(pfields), res_fl), body)
            },
            _ -> val
        }
    }
}

fn marshal_inbound_fn(ctx: &mut ctx::Ctx, go_fn: ast::Expr, params: Slice<types::Type>, result: types::Type) -> ast::Expr {
    let (_, pfields, cargs) = slice::fold(
        params,
        (0, (slice::empty() : Slice<Option<&ast::Field>>), (slice::empty() : Slice<ast::Expr>)),
        |(i, pacc, cacc), pt| {
            let pname = string::concat("__cb", strconv::itoa(i));
            let pf = goast::named_field(pname, ctx::lower_type(ctx, pt));
            let ca = unmarshal_callback_val(ctx, goast::name_expr(pname), pt);
            (i + 1, slice::append(pacc, pf), slice::append(cacc, ca))
        }
    );
    let call_e = goast::call(go_fn, cargs);
    let body = if types::is_unit(result) {
        [goast::expr_stmt(call_e), goast::ret([goast::unit_lit()])]
    } else {
        [goast::ret([marshal_leaf(ctx, call_e, result)])]
    };
    let res_fl = Some(goast::field_list([goast::field_of(ctx::lower_type(ctx, result))]));
    goast::func_lit(goast::func_type(None, goast::field_list(pfields), res_fl), body)
}

fn marshal_leaf(ctx: &mut ctx::Ctx, go_val: ast::Expr, ty: types::Type) -> ast::Expr {
    match option_wrap(ty) {
        .WrapPtr -> {
            ctx.used_ffi_opt = true;
            ctx.used_option = true;
            goast::call(goast::name_expr("reiOption"), [go_val])
        },
        .WrapPtrSlice -> {
            ctx.used_ffi_opt_s = true;
            ctx.used_option = true;
            goast::call(goast::name_expr("reiOptionSlice"), [go_val])
        },
        .WrapErr -> {
            ctx.used_ffi_err = true;
            ctx.used_option = true;
            goast::call(goast::name_expr("reiOptErr"), [go_val])
        },
        .WrapIface -> {
            ctx.used_ffi_ifc = true;
            ctx.used_option = true;
            goast::call(goast::name_expr("reiOptIface"), [go_val])
        },
        .WrapNone -> if needs_fn_adapter(ty) {
            match ty {
                .Fn { params, result } -> marshal_inbound_fn(ctx, go_val, params, result),
                _ -> go_val
            }
        } else {
            go_val
        }
    }
}

fn marshal_result(ctx: &mut ctx::Ctx, go_call: ast::Expr, res_ty: types::Type) -> ast::Expr {
    match res_ty {
        .Tuple(elems) -> {
            let n = slice::len(elems);
            let any_wrap = slice::len(slice::filter(elems, |el| option_wrap(el) != WrapKind::WrapNone || needs_fn_adapter(el))) > 0;
            if !any_wrap {
                ctx.used_tuples = ctx::add_int_unique(ctx.used_tuples, n);
                ctx.used_ffi_tuples = ctx::add_int_unique(ctx.used_ffi_tuples, n);
                goast::call(goast::name_expr(string::concat("reiTuple", strconv::itoa(n))), [go_call])
            } else {
                let t_go = ctx::lower_type(ctx, res_ty);
                let pairs = slice::map(elems, |el| {
                    let tmp = ctx::fresh_tmp(ctx);
                    (goast::name_expr(tmp), marshal_leaf(ctx, goast::name_expr(tmp), el))
                });
                let lhs = slice::map(pairs, |p| p.0);
                let elts = slice::map(pairs, |p| p.1);
                let body = [
                    goast::define(lhs, [go_call]),
                    goast::ret([goast::composite(t_go, elts)])
                ];
                let ft = goast::func_type(None, goast::field_list(slice::empty()), Some(goast::field_list([goast::field_of(t_go)])));
                goast::call(goast::func_lit(ft, body), slice::empty())
            }
        },
        _ -> marshal_leaf(ctx, go_call, res_ty)
    }
}

fn is_ffi_bridge(mod_: String, fn_: String) -> Bool {
    let full = string::join([mod_, ".", fn_], "");
    full == "result.from_go" || full == "result.from_err" || full == "option.from_ok"
}

fn note_bridge_usage(ctx: &mut ctx::Ctx, mod_: String, fn_: String) -> Unit {
    let full = string::join([mod_, ".", fn_], "");
    if full == "result.from_go" {
        ctx.used_result = true;
        ctx.used_option = true;
        ctx.used_tuples = ctx::add_int_unique(ctx.used_tuples, 2);
    } else if full == "result.from_err" {
        ctx.used_result = true;
        ctx.used_option = true;
    } else if full == "option.from_ok" {
        ctx.used_option = true;
        ctx.used_tuples = ctx::add_int_unique(ctx.used_tuples, 2);
    };
}

fn builtin_value(ctx: &mut ctx::Ctx, name: String) -> ast::Expr {
    let dot = strings::indexByte(name, '.');
    if dot > 0 {
        let bs = string::as_bytes(name);
        let mod_ = string::from_bytes(bs[..dot]);
        let fn_ = string::from_bytes(bs[dot + 1..]);
        if mod_ == "option" || mod_ == "result" {
            if is_ffi_bridge(mod_, fn_) {
                ctx::add_mod_fn(ctx, name);
                note_bridge_usage(ctx, mod_, fn_);
                goast::name_expr(string::join(["reilib_", mod_, "_", fn_], ""))
            } else {
                if mod_ == "option" { ctx.used_option = true; } else { ctx.used_result = true; };
                ctx::add_import(ctx, string::concat("rei.dev/std/", mod_));
                goast::sel(goast::name_expr(mod_), ctx::exported(fn_))
            }
        } else if mod_ == "slice" || mod_ == "string" || mod_ == "list" || mod_ == "map" || mod_ == "chan" {
            ctx::add_mod_fn(ctx, name);
            goast::name_expr(string::join(["reilib_", mod_, "_", fn_], ""))
        } else {
            goast::name_expr(ctx::go_safe(name))
        }
    } else {
        goast::name_expr(ctx::go_safe(name))
    }
}

fn stderr_write(arg: ast::Expr) -> ast::Expr {
    goast::call(goast::sel(goast::sel(goast::name_expr("os"), "Stderr"), "WriteString"), [arg])
}

fn debug_printf_chain(ctx: &mut ctx::Ctx, args: Slice<core::Expr>, idx: Int, acc: ast::Expr) -> ast::Expr {
    if idx >= slice::len(args) {
        acc
    } else {
        let hole = goast::call(goast::name_expr("reiShow"), [lower_expr(ctx, args[idx])]);
        let seg = lower_expr(ctx, args[idx + 1]);
        let next = goast::binary(token::aDD, goast::binary(token::aDD, acc, hole), seg);
        debug_printf_chain(ctx, args, idx + 2, next)
    }
}

fn lower_builtin_call(ctx: &mut ctx::Ctx, name: String, args: Slice<core::Expr>, ty_args: core::TypeArgs, ret_ty: types::Type) -> Option<ast::Expr> {
    if name == "print_int" || name == "print_string" {
        ctx::add_import(ctx, "fmt");
        Some(goast::call(goast::sel(goast::name_expr("fmt"), "Println"), lower_exprs(ctx, args)))
    } else if name == "debug.print" {
        ctx.used_show = true;
        ctx::add_import(ctx, "os");
        let s = goast::binary(token::aDD, goast::call(goast::name_expr("reiShow"), [lower_expr(ctx, args[0])]), goast::string_lit("\"\\n\""));
        Some(stderr_write(s))
    } else if name == "debug.printf" {
        ctx.used_show = true;
        ctx::add_import(ctx, "os");
        let expr = debug_printf_chain(ctx, args, 1, lower_expr(ctx, args[0]));
        Some(stderr_write(expr))
    } else if name == "debug.abort" {
        ctx::add_mod_fn(ctx, "debug.abort");
        let callee = goast::instantiate(goast::name_expr("reilib_debug_abort"), [ctx::lower_type(ctx, ret_ty)]);
        Some(goast::call(callee, lower_exprs(ctx, args)))
    } else {
        let dot = strings::indexByte(name, '.');
        if dot > 0 {
            let bs = string::as_bytes(name);
            let mod_ = string::from_bytes(bs[..dot]);
            let fn_ = string::from_bytes(bs[dot + 1..]);
            if mod_ == "option" || mod_ == "result" || mod_ == "slice" || mod_ == "string" || mod_ == "list" || mod_ == "map" || mod_ == "chan" {
                let base = builtin_value(ctx, name);
                let inst = match ty_args {
                    .Explicit(ts) -> if slice::len(ts) > 0 && !(mod_ == "option" && is_ffi_bridge(mod_, fn_)) && !(mod_ == "result" && is_ffi_bridge(mod_, fn_)) {
                        goast::instantiate(base, ctx::lower_type_args(ctx, ts))
                    } else {
                        base
                    },
                    .Elided -> base
                };
                Some(goast::call(inst, lower_exprs(ctx, args)))
            } else {
                None
            }
        } else {
            None
        }
    }
}

fn option_val_elem(ty: types::Type) -> Option<types::Type> {
    match ty {
        .Con { name, args } -> if name == "Option" && slice::len(args) == 1 {
            Some(args[0])
        } else {
            None
        },
        _ -> None
    }
}

fn option_ptr_elem(ty: types::Type) -> Option<types::Type> {
    match ty {
        .Con { name, args } -> if name == "Option" && slice::len(args) == 1 {
            match args[0] {
                .Ref { mut_, elem } -> Some(elem),
                _ -> None
            }
        } else {
            None
        },
        _ -> None
    }
}

fn slice_opt_ptr_elem(ty: types::Type) -> Option<types::Type> {
    match ty {
        .Con { name, args } -> if name == "Slice" && slice::len(args) == 1 {
            option_ptr_elem(args[0])
        } else {
            None
        },
        _ -> None
    }
}

fn unopt_field_val(ctx: &mut ctx::Ctx, unopt: core::FieldUnopt, val_ty: types::Type, raw_val: ast::Expr) -> ast::Expr {
    match unopt {
        .UnoptPtr -> {
            ctx.used_ffi_unopt = true;
            ctx.used_option = true;
            match option_ptr_elem(val_ty) {
                .Some(et) -> goast::call(goast::instantiate(goast::name_expr("reiUnopt"), [ctx::lower_type(ctx, et)]), [raw_val]),
                .None -> goast::call(goast::name_expr("reiUnopt"), [raw_val])
            }
        },
        .UnoptPtrSlice -> {
            ctx.used_ffi_unopt_s = true;
            ctx.used_option = true;
            match slice_opt_ptr_elem(val_ty) {
                .Some(et) -> goast::call(goast::instantiate(goast::name_expr("reiUnoptSlice"), [ctx::lower_type(ctx, et)]), [raw_val]),
                .None -> goast::call(goast::name_expr("reiUnoptSlice"), [raw_val])
            }
        },
        .UnoptVal -> {
            ctx.used_ffi_unopt_v = true;
            ctx.used_option = true;
            match option_val_elem(val_ty) {
                .Some(et) -> goast::call(goast::instantiate(goast::name_expr("reiUnoptVal"), [ctx::lower_type(ctx, et)]), [raw_val]),
                .None -> goast::call(goast::name_expr("reiUnoptVal"), [raw_val])
            }
        },
        .UnoptNone -> raw_val
    }
}

fn lower_lvalue_sel_base(ctx: &mut ctx::Ctx, e: core::Expr) -> ast::Expr {
    match e.kind {
        .Unary { op, x } -> if op == core::UnOp::Deref { lower_lvalue(ctx, x) } else { lower_lvalue(ctx, e) },
        _ -> lower_lvalue(ctx, e)
    }
}

fn lower_lvalue(ctx: &mut ctx::Ctx, e: core::Expr) -> ast::Expr {
    match e.kind {
        .Select { recv, name, go_name } -> {
            let key = if go_name != "" { go_name } else { ctx::exported(name) };
            goast::sel(lower_lvalue_sel_base(ctx, recv), key)
        },
        .Index { recv, index } -> goast::index(lower_lvalue(ctx, recv), lower_expr(ctx, index)),
        .TupleField { recv, index } -> goast::sel(lower_lvalue_sel_base(ctx, recv), string::concat("F", strconv::itoa(index))),
        .Unary { op, x } -> if op == core::UnOp::Deref {
            if ctx::is_slice_type(e.ty) { lower_lvalue(ctx, x) } else { goast::star(lower_lvalue(ctx, x)) }
        } else {
            lower_expr(ctx, e)
        },
        _ -> lower_expr(ctx, e)
    }
}

fn lower_assign_rhs(ctx: &mut ctx::Ctx, lv: core::Expr, rhs: core::Expr) -> ast::Expr {
    let raw_val = lower_expr(ctx, rhs);
    match lv.kind {
        .Select { recv: _, name: _, go_name } -> if go_name == "" {
            raw_val
        } else {
            match option_wrap(lv.ty) {
                .WrapPtr -> unopt_field_val(ctx, core::FieldUnopt::UnoptPtr, rhs.ty, raw_val),
                .WrapPtrSlice -> unopt_field_val(ctx, core::FieldUnopt::UnoptPtrSlice, rhs.ty, raw_val),
                .WrapErr | .WrapIface -> unopt_field_val(ctx, core::FieldUnopt::UnoptVal, rhs.ty, raw_val),
                .WrapNone -> raw_val
            }
        },
        _ -> raw_val
    }
}

pub fn lower_exprs(ctx: &mut ctx::Ctx, es: Slice<core::Expr>) -> Slice<ast::Expr> {
    slice::map(es, |e| lower_expr(ctx, e))
}

pub fn lower_expr(ctx: &mut ctx::Ctx, e: core::Expr) -> ast::Expr {
    match e.kind {
        .Var { sym, ty_args } -> {
            if sym.kind == core::SymbolKind::SymLocal || sym.kind == core::SymbolKind::SymParam {
                goast::name_expr(ctx::resolve_local(ctx, sym.name))
            } else {
                let base = match sym.kind {
                    .SymCrossPkg -> {
                        ctx::add_import(ctx, sym.module);
                        goast::sel(goast::name_expr(ctx::pkg_selector(ctx, sym.module, sym.stem)), ctx::exported(sym.name))
                    },
                    .SymForeign -> {
                        ctx::add_import(ctx, sym.module);
                        marshal_leaf(ctx, goast::sel(goast::name_expr(ctx::pkg_selector(ctx, sym.module, sym.stem)), sym.name), e.ty)
                    },
                    .SymBuiltin -> builtin_value(ctx, sym.name),
                    .SymTopFn -> goast::name_expr(ctx::decl_go_name(ctx, sym.stem, sym.name)),
                    _ -> goast::name_expr(ctx::go_safe(sym.name))
                };
                match ty_args {
                    .Explicit(ts) -> if slice::len(ts) > 0 { goast::instantiate(base, ctx::lower_type_args(ctx, ts)) } else { base },
                    .Elided -> base
                }
            }
        },
        .Lit(v) -> matches::lit_value(v),
        .Binary { op, left, right } -> {
            let x = lower_expr(ctx, left);
            let y = lower_expr(ctx, right);
            let (x2, y2) = if (op == core::BinOp::Eq || op == core::BinOp::Ne) && ctx::is_interface_type(ctx, left.ty) {
                let it = ctx::lower_type(ctx, left.ty);
                (goast::call(it, [x]), goast::call(it, [y]))
            } else {
                (x, y)
            };
            let ord_call = if is_order_op(op) {
                match left.ty {
                    .Con { name, args } -> match ctx::ord_cmp_expr(ctx, name) {
                        .Some(cmp_fn) -> Some(goast::binary(bin_tok(op), goast::call(cmp_fn, [x2, y2]), goast::int_lit("0"))),
                        .None -> None
                    },
                    _ -> None
                }
            } else {
                None
            };
            match ord_call {
                .Some(oc) -> oc,
                .None -> goast::binary(bin_tok(op), binary_operand(left, x2), binary_operand(right, y2))
            }
        },
        .Unary { op, x } -> match op {
            .Neg -> goast::unary(token::sUB, lower_expr(ctx, x)),
            .Not -> goast::unary(token::nOT, lower_expr(ctx, x)),
            .Deref -> if ctx::is_slice_type(e.ty) { lower_expr(ctx, x) } else { goast::star(lower_expr(ctx, x)) },
            .Ref -> if ctx::is_slice_type(x.ty) { lower_expr(ctx, x) } else { goast::unary(token::aND, lower_expr(ctx, x)) }
        },
        .App { callee, args, ty_args } -> {
            let builtin_opt = match callee.kind {
                .Var { sym, ty_args: _ } -> if sym.kind == core::SymbolKind::SymBuiltin {
                    lower_builtin_call(ctx, sym.name, args, ty_args, e.ty)
                } else {
                    None
                },
                _ -> None
            };
            match builtin_opt {
                .Some(be) -> be,
                .None -> {
                    let fn_e = lower_expr(ctx, callee);
                    let inst = match ty_args {
                        .Explicit(ts) -> if slice::len(ts) > 0 { goast::instantiate(fn_e, ctx::lower_type_args(ctx, ts)) } else { fn_e },
                        .Elided -> fn_e
                    };
                    goast::call(inst, lower_exprs(ctx, args))
                }
            }
        },
        .Dispatch { recv, method, args, ty_args } -> {
            let adt_generic = match recv.ty {
                .Con { name, args: _ } -> {
                    let owner = ctx::go_type_name(ctx, name);
                    if slice::len(slice::filter(ctx.adt_names, |a| a == owner)) > 0 {
                        let ms = option::or(ctx::lookup_pair(ctx.methods_of, owner), slice::empty());
                        let matched = slice::filter(ms, |m| m.name == method && slice::len(m.type_params) > 0);
                        if slice::len(matched) > 0 {
                            let fn_base = goast::name_expr(string::join(["reiM_", owner, "_", method], ""));
                            let fn_inst = match ty_args {
                                .Explicit(ts) -> if slice::len(ts) > 0 { goast::instantiate(fn_base, ctx::lower_type_args(ctx, ts)) } else { fn_base },
                                .Elided -> fn_base
                            };
                            Some(goast::call(fn_inst, slice::concat([lower_expr(ctx, recv)], lower_exprs(ctx, args))))
                        } else {
                            None
                        }
                    } else {
                        None
                    }
                },
                _ -> None
            };
            match adt_generic {
                .Some(ge) -> ge,
                .None -> {
                    let fn_sel = goast::sel(lower_expr(ctx, recv), ctx::exported(method));
                    let trimmed_targs = match ty_args {
                        .Explicit(ts) -> {
                            let drop_n = match recv.ty {
                                .Con { name, args: _ } -> slice::len(option::or(ctx::lookup_pair(ctx.adt_tparams, ctx::type_key(ctx, name)), slice::empty())),
                                _ -> 0
                            };
                            if drop_n > 0 && drop_n <= slice::len(ts) { ts[drop_n..] } else { ts }
                        },
                        .Elided -> slice::empty()
                    };
                    let fn_inst = if slice::len(trimmed_targs) > 0 {
                        goast::instantiate(fn_sel, ctx::lower_type_args(ctx, trimmed_targs))
                    } else {
                        fn_sel
                    };
                    goast::call(fn_inst, lower_exprs(ctx, args))
                }
            }
        },
        .Index { recv, index } -> goast::index(lower_expr(ctx, recv), lower_expr(ctx, index)),
        .Select { recv, name, go_name } -> {
            let key = if go_name != "" { go_name } else { ctx::exported(name) };
            let raw = goast::sel(sel_base(ctx, recv), key);
            if go_name != "" { marshal_leaf(ctx, raw, e.ty) } else { raw }
        },
        .Tuple(es) -> {
            let elem_tys = match e.ty {
                .Tuple(ts) -> ts,
                _ -> slice::map(es, |x| x.ty)
            };
            let n = slice::len(elem_tys);
            ctx.used_tuples = ctx::add_int_unique(ctx.used_tuples, n);
            let tup_t = goast::instantiate(goast::name_expr(string::concat("Tuple", strconv::itoa(n))), ctx::lower_type_args(ctx, elem_tys));
            goast::composite(tup_t, lower_exprs(ctx, es))
        },
        .TupleField { recv, index } -> goast::sel(sel_base(ctx, recv), string::concat("F", strconv::itoa(index))),
        .SliceLit { elems, tail } -> {
            let elem_ty = match e.ty {
                .Con { name, args } -> if slice::len(args) > 0 { args[0] } else { types::t_unit() },
                _ -> types::t_unit()
            };
            let lit = goast::composite(goast::ty_slice(ctx::lower_type(ctx, elem_ty)), lower_exprs(ctx, elems));
            match tail {
                .Some(t) -> goast::call_ellipsis(goast::name_expr("append"), [lit, lower_expr(ctx, t)]),
                .None -> lit
            }
        },
        .SliceRange { recv, lo, hi, inclusive } -> {
            let r = lower_expr(ctx, recv);
            let hi_e = match hi {
                .None -> None,
                .Some(h) -> {
                    let he = lower_expr(ctx, h);
                    Some(if inclusive { goast::binary(token::aDD, he, goast::int_lit("1")) } else { he })
                }
            };
            match (lo, hi_e) {
                (.None, .None) -> goast::slice_expr_00(r),
                (.Some(l), .None) -> goast::slice_expr_10(r, lower_expr(ctx, l)),
                (.None, .Some(he)) -> goast::slice_expr_01(r, he),
                (.Some(l), .Some(he)) -> goast::slice_expr_11(r, lower_expr(ctx, l), he)
            }
        },
        .Con { con, args } -> {
            let targs = match e.ty {
                .Con { name, args: ca } -> ctx::lower_type_args(ctx, ca),
                _ -> slice::empty()
            };
            goast::composite(goast::instantiate(matches::variant_type(ctx, con), targs), lower_exprs(ctx, args))
        },
        .Record(fs) -> {
            let elts = slice::map(fs, |fi| {
                let key = if fi.go_name != "" { fi.go_name } else { ctx::exported(fi.name) };
                let val = unopt_field_val(ctx, fi.unopt, fi.value.ty, lower_expr(ctx, fi.value));
                goast::kv(key, val)
            });
            goast::composite(ctx::lower_type(ctx, e.ty), elts)
        },
        .RecordUpd { base, fields } -> {
            let tmp = ctx::fresh_tmp(ctx);
            let assigns = slice::map(fields, |fi| goast::assign(goast::sel(goast::name_expr(tmp), ctx::exported(fi.name)), lower_expr(ctx, fi.value)));
            let stmts = slice::concat([goast::define([goast::name_expr(tmp)], [lower_expr(ctx, base)])], slice::append(assigns, goast::ret([goast::name_expr(tmp)])));
            let ft = goast::func_type(None, goast::field_list(slice::empty()), Some(goast::field_list([goast::field_of(ctx::lower_type(ctx, e.ty))])));
            goast::call(goast::func_lit(ft, stmts), slice::empty())
        },
        .Lam { params, body } -> {
            ctx::push_scope(ctx);
            let go_params = goast::field_list(slice::map(params, |p| goast::named_field(ctx::declare_local(ctx, p.name), ctx::lower_type(ctx, p.ty))));
            let res_ty = match e.ty {
                .Fn { params: _, result } -> result,
                _ -> types::t_unit()
            };
            let go_res = Some(goast::field_list([goast::field_of(ctx::lower_type(ctx, res_ty))]));
            let body_stmts = tail_stmt(ctx, body, ctx::Placement::PReturn);
            ctx::pop_scope(ctx);
            goast::func_lit(goast::func_type(None, go_params, go_res), body_stmts)
        },
        .If { cond, then_, else_ } -> iife(ctx, e.ty, tail_stmt(ctx, e, ctx::Placement::PReturn)),
        .Match { scrutinee, arms } -> {
            ctx::push_scope(ctx);
            let stmts = switch_stmts(ctx, scrutinee, arms, ctx::Placement::PReturn);
            ctx::pop_scope(ctx);
            iife(ctx, e.ty, stmts)
        },
        .BlockExpr(b) -> if slice::len(b.stmts) == 0 {
            match b.result {
                .Some(r) -> lower_expr(ctx, r),
                .None -> goast::unit_lit()
            }
        } else {
            ctx::push_scope(ctx);
            let stmts = block_stmts(ctx, b, ctx::Placement::PReturn);
            ctx::pop_scope(ctx);
            iife(ctx, b.ty, stmts)
        },
        .Downcast { target, x } -> {
            ctx.used_option = true;
            let tgt = ctx::lower_type(ctx, target);
            let init = goast::define([goast::name_expr("v"), goast::name_expr("ok")], [goast::type_assert(lower_expr(ctx, x), tgt)]);
            let cond = match target {
                .Ref { mut_: _, elem } -> if ctx::is_slice_type(elem) {
                    goast::name_expr("ok")
                } else {
                    goast::binary(token::lAND, goast::name_expr("ok"), goast::binary(token::nEQ, goast::name_expr("v"), goast::name_expr("nil")))
                },
                _ -> goast::name_expr("ok")
            };
            let some_lit = goast::composite(goast::instantiate(goast::name_expr("OptionSome"), [tgt]), [goast::name_expr("v")]);
            let none_lit = goast::composite(goast::instantiate(goast::name_expr("OptionNone"), [tgt]), slice::empty());
            let body = [
                goast::if_init_then(init, cond, goast::block([goast::ret([some_lit])])),
                goast::ret([none_lit])
            ];
            let opt_t = goast::instantiate(goast::name_expr("Option"), [tgt]);
            let ft = goast::func_type(None, goast::field_list(slice::empty()), Some(goast::field_list([goast::field_of(opt_t)])));
            goast::call(goast::func_lit(ft, body), slice::empty())
        },
        .Coerce(x) -> match e.ty {
            .Con { name, args } -> if name == "Dynamic" { goast::call(goast::name_expr("any"), [lower_expr(ctx, x)]) } else { lower_expr(ctx, x) },
            _ -> lower_expr(ctx, x)
        },
        .ForeignCall { path, sel, recv, go_name, args, variadic } -> {
            if path != "" { ctx::add_import(ctx, path); };
            let eff_sel = ctx::pkg_selector(ctx, path, sel);
            let go_args = slice::map(args, |a| marshal_outbound_arg(ctx, lower_expr(ctx, a), a.ty));
            let go_call = match recv {
                .Some(r) -> goast::call(goast::sel(lower_expr(ctx, r), go_name), go_args),
                .None -> goast::call(goast::sel(goast::name_expr(eff_sel), go_name), go_args)
            };
            marshal_result(ctx, go_call, e.ty)
        }
    }
}

fn iface_scrutinee(ctx: &mut ctx::Ctx, scrut: core::Expr) -> (Slice<ast::Stmt>, ast::Expr) {
    let ge = lower_expr(ctx, scrut);
    match scrut.kind {
        .Con { con, args } -> {
            let tmp = ctx::fresh_tmp(ctx);
            ([goast::var_decl_init(tmp, ctx::lower_type(ctx, scrut.ty), ge)], goast::name_expr(tmp))
        },
        _ -> (slice::empty(), ge)
    }
}

fn branch_stmts(ctx: &mut ctx::Ctx, e: core::Expr, place: ctx::Placement) -> Slice<ast::Stmt> {
    ctx::push_scope(ctx);
    let out = tail_stmt(ctx, e, place);
    ctx::pop_scope(ctx);
    out
}

fn match_arm_exit(ctx: &mut ctx::Ctx, body: core::Expr, place: ctx::Placement) -> Slice<ast::Stmt> {
    let stmts = tail_stmt(ctx, body, place);
    if is_return_place(place) {
        stmts
    } else {
        slice::append(stmts, goast::ret(slice::empty()))
    }
}

fn chain_match(ctx: &mut ctx::Ctx, scrutinee: core::Expr, arms: Slice<core::MatchArm>, place: ctx::Placement) -> Slice<ast::Stmt> {
    let tmp = ctx::fresh_tmp(ctx);
    let (pre, scrut) = iface_scrutinee(ctx, scrutinee);
    let init = slice::append(pre, goast::define([goast::name_expr(tmp)], [scrut]));
    let (out, done) = slice::fold(arms, (init, false), |(acc0, done0), arm| {
        if done0 {
            (acc0, true)
        } else {
            slice::fold(matches::distribute_or(arm.pat), (acc0, false), |(acc, d), pat| {
                if d {
                    (acc, true)
                } else {
                    ctx::push_scope(ctx);
                    let lo = matches::lower_pattern(ctx, pat, goast::name_expr(tmp));
                    let body = match arm.guard {
                        .Some(g) -> slice::append(lo.binds, goast::if_then(lower_expr(ctx, g), goast::block(match_arm_exit(ctx, arm.body, place)))),
                        .None -> slice::concat(lo.binds, match_arm_exit(ctx, arm.body, place))
                    };
                    ctx::pop_scope(ctx);
                    let unguarded = match arm.guard { .None -> true, .Some(_) -> false };
                    match lo.cond {
                        .None -> if unguarded {
                            let combined = slice::concat(lo.prologue, body);
                            (slice::append(acc, goast::block(combined)), true)
                        } else {
                            let blk = slice::append(lo.prologue, goast::block(body));
                            (slice::concat(acc, blk), false)
                        },
                        .Some(cond) -> {
                            let blk = slice::append(lo.prologue, goast::if_then(cond, goast::block(body)));
                            (slice::concat(acc, blk), false)
                        }
                    }
                }
            })
        }
    });
    if done { out } else { slice::append(out, matches::panic_stmt()) }
}

fn type_switch_match(
    ctx: &mut ctx::Ctx,
    scrutinee: core::Expr,
    con_args: Slice<types::Type>,
    arms: Slice<core::MatchArm>,
    place: ctx::Placement
) -> Slice<ast::Stmt> {
    let tmp = ctx::fresh_tmp(ctx);
    let targs = ctx::lower_type_args(ctx, con_args);
    let (pre, scrut) = iface_scrutinee(ctx, scrutinee);
    let bind_name = if matches::match_binds(arms) { tmp } else { "" };
    let (cases, has_def) = slice::fold(arms, ((slice::empty() : Slice<ast::Stmt>), false), |(acc0, def0), arm| {
        slice::fold(matches::distribute_or(arm.pat), (acc0, def0), |(acc, def), pat| {
            match pat.kind {
                .ConPat { con, args } -> {
                    ctx::push_scope(ctx);
                    let binds = matches::bind_con_fields(ctx, goast::name_expr(tmp), con, args);
                    let stmts = slice::concat(binds, tail_stmt(ctx, arm.body, place));
                    ctx::pop_scope(ctx);
                    let cc = goast::case_clause([goast::instantiate(matches::variant_type(ctx, con), targs)], stmts);
                    (slice::append(acc, cc), def)
                },
                .WildcardPat -> (slice::append(acc, goast::default_case(branch_stmts(ctx, arm.body, place))), true),
                .BindPat(name) -> {
                    ctx::push_scope(ctx);
                    let bpre = matches::bind_name(ctx, name, goast::name_expr(tmp));
                    let stmts = slice::concat(bpre, tail_stmt(ctx, arm.body, place));
                    ctx::pop_scope(ctx);
                    (slice::append(acc, goast::default_case(stmts)), true)
                },
                _ -> (acc, def)
            }
        })
    });
    let all_cases = if has_def { cases } else { slice::append(cases, matches::unreachable_case()) };
    slice::append(pre, goast::type_switch(bind_name, scrut, all_cases))
}

fn value_switch_match(ctx: &mut ctx::Ctx, scrutinee: core::Expr, arms: Slice<core::MatchArm>, place: ctx::Placement) -> Slice<ast::Stmt> {
    let scrut = lower_expr(ctx, scrutinee);
    let (cases, has_def) = slice::fold(arms, ((slice::empty() : Slice<ast::Stmt>), false), |(acc, def), arm| {
        let (lits, is_def) = slice::fold(matches::distribute_or(arm.pat), ((slice::empty() : Slice<ast::Expr>), false), |(ls, d), pat| {
            match pat.kind {
                .LitPat(v) -> (slice::append(ls, matches::lit_value(v)), d),
                .WildcardPat | .BindPat(_) -> (ls, true),
                _ -> (ls, d)
            }
        });
        let body_stmts = branch_stmts(ctx, arm.body, place);
        if is_def {
            (slice::append(acc, goast::default_case(body_stmts)), true)
        } else {
            (slice::append(acc, goast::case_clause(lits, body_stmts)), def)
        }
    });
    let all_cases = if has_def { cases } else { slice::append(cases, matches::unreachable_case()) };
    [goast::value_switch(scrut, all_cases)]
}

fn switch_stmts(ctx: &mut ctx::Ctx, scrutinee: core::Expr, arms: Slice<core::MatchArm>, place: ctx::Placement) -> Slice<ast::Stmt> {
    if matches::needs_chain(arms) {
        chain_match(ctx, scrutinee, arms, place)
    } else {
        let adt_args = match scrutinee.ty {
            .Con { name, args } -> {
                let key = ctx::type_key(ctx, name);
                if slice::len(slice::filter(ctx.adt_names, |a| a == key)) > 0 { Some(args) } else { None }
            },
            _ -> None
        };
        match adt_args {
            .Some(cargs) -> type_switch_match(ctx, scrutinee, cargs, arms, place),
            .None -> {
                let is_single_irref = if slice::len(arms) == 1 {
                    match arms[0].pat.kind {
                        .TuplePat(_) | .RecordPat(_) | .BindPat(_) | .WildcardPat -> true,
                        _ -> false
                    }
                } else {
                    false
                };
                if is_single_irref {
                    ctx::push_scope(ctx);
                    let arm = arms[0];
                    let tmp = ctx::fresh_tmp(ctx);
                    let head = [goast::define([goast::name_expr(tmp)], [lower_expr(ctx, scrutinee)])];
                    let binds = matches::bind_irrefutable(ctx, arm.pat, goast::name_expr(tmp));
                    let tail = tail_stmt(ctx, arm.body, place);
                    ctx::pop_scope(ctx);
                    slice::concat(head, slice::concat(binds, tail))
                } else {
                    value_switch_match(ctx, scrutinee, arms, place)
                }
            }
        }
    }
}

fn is_effectful_unit_expr(e: core::Expr) -> Bool {
    match e.kind {
        .App { callee, args, ty_args } -> true,
        .Dispatch { recv, method, args, ty_args } -> true,
        .ForeignCall { path, sel, recv, go_name, args, variadic } -> true,
        .If { cond, then_, else_ } -> true,
        .Match { scrutinee, arms } -> true,
        .BlockExpr(b) -> slice::len(b.stmts) > 0 || match b.result { .Some(r) -> is_effectful_unit_expr(r), .None -> false },
        _ -> false
    }
}

pub fn tail_stmt(ctx: &mut ctx::Ctx, e: core::Expr, place: ctx::Placement) -> Slice<ast::Stmt> {
    match e.kind {
        .If { cond, then_, else_ } -> {
            let c = lower_expr(ctx, cond);
            let tb = goast::block(branch_stmts(ctx, then_, place));
            let eb = goast::block(branch_stmts(ctx, else_, place));
            [goast::if_else(c, tb, eb)]
        },
        .Match { scrutinee, arms } -> if !is_return_place(place) && matches::needs_chain(arms) {
            [place_value(place, lower_expr(ctx, e))]
        } else {
            switch_stmts(ctx, scrutinee, arms, place)
        },
        .BlockExpr(b) -> {
            ctx::push_scope(ctx);
            let inner = block_stmts(ctx, b, place);
            ctx::pop_scope(ctx);
            if slice::len(inner) == 0 { slice::empty() } else { [goast::block(inner)] }
        },
        _ -> if place == ctx::Placement::PBare {
            match e.kind {
                .Lit(v) -> if v == core::Value::VUnit { slice::empty() } else { [goast::expr_stmt(lower_expr(ctx, e))] },
                _ -> [goast::expr_stmt(lower_expr(ctx, e))]
            }
        } else if types::is_unit(e.ty) {
            let ge = lower_expr(ctx, e);
            if is_effectful_unit_expr(e) {
                [goast::expr_stmt(ge), place_value(place, goast::unit_lit())]
            } else {
                [place_value(place, goast::unit_lit())]
            }
        } else {
            [place_value(place, lower_expr(ctx, e))]
        }
    }
}

fn let_stmt(ctx: &mut ctx::Ctx, mut_: Bool, pat: core::Pattern, init: core::Expr, rest: Slice<core::Stmt>, result: Option<core::Expr>) -> Slice<ast::Stmt> {
    let inline_cf = match pat.kind {
        .BindPat(bname) -> if bname != "_" && is_control_flow(init) && !expr_mentions(bname, init) && !types::is_unit(init.ty) {
            let name = ctx::declare_local(ctx, bname);
            let d0 = [goast::var_decl_zero(name, ctx::lower_type(ctx, init.ty))];
            let body = tail_stmt(ctx, init, ctx::Placement::PAssign(name));
            let unused = if !mentions_local(bname, rest, result) { [goast::blank(goast::name_expr(name))] } else { slice::empty() };
            Some(slice::concat(d0, slice::concat(body, unused)))
        } else {
            None
        },
        _ -> None
    };
    match inline_cf {
        .Some(stmts) -> stmts,
        .None -> {
            let rhs = lower_expr(ctx, init);
            match pat.kind {
                .WildcardPat -> [goast::blank(rhs)],
                .BindPat(bname) -> {
                    let name = ctx::declare_local(ctx, bname);
                    if name == "_" {
                        [goast::blank(rhs)]
                    } else {
                        let decl = if ctx::is_interface_type(ctx, pat.ty) || is_non_default_numeric(pat.ty) {
                            goast::var_decl_init(name, ctx::lower_type(ctx, pat.ty), rhs)
                        } else {
                            goast::define([goast::name_expr(name)], [rhs])
                        };
                        if !mentions_local(bname, rest, result) {
                            [decl, goast::blank(goast::name_expr(name))]
                        } else {
                            [decl]
                        }
                    }
                },
                .ConPat { con, args } -> {
                    let tmp = ctx::fresh_tmp(ctx);
                    let decl = goast::var_decl_init(tmp, ctx::lower_type(ctx, pat.ty), rhs);
                    slice::concat([decl], matches::bind_irrefutable(ctx, pat, goast::name_expr(tmp)))
                },
                _ -> {
                    let tmp = ctx::fresh_tmp(ctx);
                    let decl = goast::define([goast::name_expr(tmp)], [rhs]);
                    slice::concat([decl], matches::bind_irrefutable(ctx, pat, goast::name_expr(tmp)))
                }
            }
        }
    }
}

fn block_stmts_from(ctx: &mut ctx::Ctx, stmts: Slice<core::Stmt>, idx: Int, result: Option<core::Expr>, acc: Slice<ast::Stmt>) -> Slice<ast::Stmt> {
    if idx >= slice::len(stmts) {
        acc
    } else {
        let cur = match stmts[idx] {
            .Let { mut_, pat, init } -> let_stmt(ctx, mut_, pat, init, stmts[idx + 1..], result),
            .Assign { lvalue, value } -> [goast::assign(lower_lvalue(ctx, lvalue), lower_assign_rhs(ctx, lvalue, value))],
            .ExprStmt(x) -> tail_stmt(ctx, x, ctx::Placement::PBare)
        };
        block_stmts_from(ctx, stmts, idx + 1, result, slice::concat(acc, cur))
    }
}

pub fn block_stmts(ctx: &mut ctx::Ctx, b: core::Block, place: ctx::Placement) -> Slice<ast::Stmt> {
    let prefix = block_stmts_from(ctx, b.stmts, 0, b.result, slice::empty());
    match b.result {
        .Some(res) -> slice::concat(prefix, tail_stmt(ctx, res, place)),
        .None -> if place == ctx::Placement::PBare {
            prefix
        } else {
            slice::append(prefix, place_value(place, goast::unit_lit()))
        }
    }
}
