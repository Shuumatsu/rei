import "rei.bootstrap/core"
import "rei.bootstrap/types"

pub type SelfCall = {
    recv: Option<core::Expr>,
    args: Slice<core::Expr>
}

pub fn new_var(ctx: &mut ctx::Ctx, name: String) -> ctx::LoopVar {
    ctx::LoopVar { name, bound: ctx::declare_local(ctx, name), carried: "" }
}

pub fn fn_loop(go_name: String, params: Slice<core::Param>, result: types::Type, vars: Slice<ctx::LoopVar>) -> ctx::SelfLoop {
    ctx::SelfLoop {
        fn_go_name: go_name,
        is_method: false,
        method_name: "",
        recv_type: types::t_unit(),
        recv_pointer: false,
        recv_erased: false,
        params,
        result,
        recv: None,
        vars,
        used: false
    }
}

pub fn method_loop(m: core::Method, recv_pointer: Bool, recv_erased: Bool, recv: ctx::LoopVar, vars: Slice<ctx::LoopVar>) -> ctx::SelfLoop {
    ctx::SelfLoop {
        fn_go_name: "",
        is_method: true,
        method_name: m.name,
        recv_type: m.recv_type,
        recv_pointer,
        recv_erased,
        params: m.params,
        result: m.result,
        recv: Some(recv),
        vars,
        used: false
    }
}

pub fn carry(ctx: &mut ctx::Ctx, v: ctx::LoopVar) -> ctx::LoopVar {
    if v.carried != "" {
        v
    } else if v.bound == "_" {
        { ..v, carried: "_" }
    } else {
        { ..v, carried: ctx::fresh_name(ctx, v.name) }
    }
}

pub fn go_name(v: ctx::LoopVar) -> String {
    if v.carried == "" { v.bound } else { v.carried }
}

pub fn is_carried(v: ctx::LoopVar) -> Bool {
    v.carried != "" && v.carried != "_"
}

pub fn is_ref_type(ty: types::Type) -> Bool {
    match ty {
        .Ref { mut_, elem } -> true,
        _ -> false
    }
}

fn deref_type(ty: types::Type) -> types::Type {
    match ty {
        .Ref { mut_, elem } -> elem,
        _ -> ty
    }
}

pub fn is_self_var(e: core::Expr) -> Bool {
    match e.kind {
        .Var { sym, ty_args } -> occurs::is_local_sym(sym) && sym.name == "self",
        _ -> false
    }
}

fn args_match(args: Slice<core::Expr>, params: Slice<core::Param>, idx: Int) -> Bool {
    if idx >= slice::len(args) {
        true
    } else if !types::equal(args[idx].ty, params[idx].ty) {
        false
    } else {
        args_match(args, params, idx + 1)
    }
}

pub fn self_call(ctx: &ctx::Ctx, target: ctx::SelfLoop, e: core::Expr) -> Option<SelfCall> {
    let found = match e.kind {
        .App { callee, args, ty_args } -> match callee.kind {
            .Var { sym, ty_args: _ } -> if !target.is_method
                && sym.kind == core::SymbolKind::SymTopFn
                && sym.module == ""
                && ctx::decl_go_name(ctx, sym.stem, sym.name) == target.fn_go_name {
                Some(SelfCall { recv: None, args })
            } else {
                None
            },
            _ -> None
        },
        .Dispatch { recv, method, args, ty_args } -> if target.is_method
            && method == target.method_name
            && types::equal(deref_type(recv.ty), target.recv_type)
            && !(target.recv_erased && is_ref_type(recv.ty) && !is_self_var(recv)) {
            Some(SelfCall { recv: Some(recv), args })
        } else {
            None
        },
        _ -> None
    };
    match found {
        .Some(call) -> if slice::len(call.args) == slice::len(target.params) && types::equal(e.ty, target.result) && args_match(call.args, target.params, 0) {
            Some(call)
        } else {
            None
        },
        .None -> None
    }
}
