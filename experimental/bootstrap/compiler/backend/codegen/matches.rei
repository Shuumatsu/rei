import "rei.bootstrap/core"
import "rei.bootstrap/types"
import "go/ast"
import "go/token"
import "strconv"
import "strings"

fn map_pat_combos(
    subs: Slice<core::Pattern>,
    idx: Int,
    cur: Slice<core::Pattern>,
    build: fn(Slice<core::Pattern>) -> core::Pattern
) -> Slice<core::Pattern> {
    if idx >= slice::len(subs) {
        [build(cur)]
    } else {
        let choices = distribute_or(subs[idx]);
        slice::fold(choices, slice::empty(), |acc, ch| {
            slice::concat(acc, map_pat_combos(subs, idx + 1, slice::append(cur, ch), build))
        })
    }
}

pub fn distribute_or(p: core::Pattern) -> Slice<core::Pattern> {
    match p.kind {
        .OrPat(alts) -> slice::fold(alts, slice::empty(), |acc, a| slice::concat(acc, distribute_or(a))),
        .ConPat { con, args } -> map_pat_combos(args, 0, slice::empty(), |xs| core::Pattern {
            ty: p.ty,
            kind: core::PatternKind::ConPat { con, args: xs }
        }),
        .TuplePat(elems) -> map_pat_combos(elems, 0, slice::empty(), |xs| core::Pattern {
            ty: p.ty,
            kind: core::PatternKind::TuplePat(xs)
        }),
        .SlicePat { elems, rest } -> map_pat_combos(elems, 0, slice::empty(), |xs| core::Pattern {
            ty: p.ty,
            kind: core::PatternKind::SlicePat { elems: xs, rest }
        }),
        .RecordPat(fields) -> {
            let subs = slice::map(fields, |f| f.pat);
            map_pat_combos(subs, 0, slice::empty(), |xs| {
                let (_, rebuilt) = slice::fold(xs, (0, (slice::empty() : Slice<core::FieldPat>)), |(i, acc), sub| {
                    (i + 1, slice::append(acc, core::FieldPat { name: fields[i].name, pat: sub }))
                });
                core::Pattern { ty: p.ty, kind: core::PatternKind::RecordPat(rebuilt) }
            })
        },
        .AsPat { name, pat } -> slice::map(distribute_or(pat), |inner| core::Pattern {
            ty: p.ty,
            kind: core::PatternKind::AsPat { name, pat: inner }
        }),
        _ -> [p]
    }
}

fn pat_needs_chain(p: core::Pattern, top: Bool) -> Bool {
    match p.kind {
        .SlicePat { elems, rest } -> true,
        .LitPat(_) -> !top,
        .ConPat { con, args } -> !top || slice::len(slice::filter(args, |a| pat_needs_chain(a, false))) > 0,
        .TuplePat(elems) -> slice::len(slice::filter(elems, |e| pat_needs_chain(e, false))) > 0,
        .RecordPat(fields) -> slice::len(slice::filter(fields, |f| pat_needs_chain(f.pat, false))) > 0,
        .AsPat { name, pat } -> true,
        _ -> false
    }
}

pub fn needs_chain(arms: Slice<core::MatchArm>) -> Bool {
    slice::len(slice::filter(arms, |arm| {
        match arm.guard {
            .Some(_) -> true,
            .None -> slice::len(slice::filter(distribute_or(arm.pat), |p| pat_needs_chain(p, true))) > 0
        }
    })) > 0
}

fn pat_binds(p: core::Pattern) -> Bool {
    match p.kind {
        .WildcardPat | .LitPat(_) -> false,
        .BindPat(name) -> name != "_",
        .AsPat { name, pat } -> name != "_" || pat_binds(pat),
        .ConPat { con, args } -> slice::len(slice::filter(args, |a| pat_binds(a))) > 0,
        .TuplePat(elems) -> slice::len(slice::filter(elems, |e| pat_binds(e))) > 0,
        .RecordPat(fields) -> slice::len(slice::filter(fields, |f| pat_binds(f.pat))) > 0,
        .SlicePat { elems, rest } -> match rest {
            .Some(r) -> r != "" || slice::len(slice::filter(elems, |e| pat_binds(e))) > 0,
            .None -> slice::len(slice::filter(elems, |e| pat_binds(e))) > 0
        },
        .OrPat(alts) -> slice::len(slice::filter(alts, |a| pat_binds(a))) > 0
    }
}

pub fn match_binds(arms: Slice<core::MatchArm>) -> Bool {
    slice::len(slice::filter(arms, |a| pat_binds(a.pat))) > 0
}

pub fn variant_type(ctx: &mut ctx::Ctx, cr: core::ConRef) -> ast::Expr {
    if cr.ty == "Option" { ctx.used_option = true; };
    if cr.ty == "Result" { ctx.used_result = true; };
    match ctx::cross_pkg_type(ctx, cr.ty) {
        .Some((sel, bare, path)) -> {
            ctx::add_import(ctx, path);
            goast::sel(goast::name_expr(sel), string::concat(bare, cr.variant))
        },
        .None -> goast::name_expr(string::concat(ctx::go_type_name(ctx, cr.ty), cr.variant))
    }
}

pub fn con_field_name(ctx: &ctx::Ctx, cr: core::ConRef, idx: Int) -> String {
    let key = string::join([ctx::type_key(ctx, cr.ty), ".", cr.variant], "");
    match ctx::lookup_pair(ctx.variants, key) {
        .Some(v) -> if v.is_record && idx < slice::len(v.fields) && v.fields[idx].name != "" {
            ctx::exported(v.fields[idx].name)
        } else {
            string::concat("F", strconv::itoa(idx))
        },
        .None -> string::concat("F", strconv::itoa(idx))
    }
}

pub fn lit_value(v: core::Value) -> ast::Expr {
    match v {
        .VInt(n) -> goast::int_lit(strconv::formatUint(n, 10)),
        .VByte(b) -> goast::int_lit(strconv::itoa(string::byte_to_int(b))),
        .VFloat(f) -> {
            let s = strconv::formatFloat(f, 'g', -1, 64);
            let s2 = if !strings::contains(s, ".") && !strings::contains(s, "e") && !strings::contains(s, "E") {
                string::concat(s, ".0")
            } else {
                s
            };
            goast::float_lit(s2)
        },
        .VString(s) -> goast::string_lit(strconv::quote(s)),
        .VBool(b) -> goast::name_expr(if b { "true" } else { "false" }),
        .VUnit -> goast::unit_lit()
    }
}

pub fn bind_name(ctx: &mut ctx::Ctx, name: String, rhs: ast::Expr) -> Slice<ast::Stmt> {
    let g = ctx::declare_local(ctx, name);
    if g == "_" {
        slice::empty()
    } else {
        [goast::define([goast::name_expr(g)], [rhs]), goast::blank(goast::name_expr(g))]
    }
}

pub fn bind_con_fields(ctx: &mut ctx::Ctx, struct_val: ast::Expr, con: core::ConRef, args: Slice<core::Pattern>) -> Slice<ast::Stmt> {
    let (_, stmts) = slice::fold(args, (0, (slice::empty() : Slice<ast::Stmt>)), |(i, acc), sub| {
        let fname = con_field_name(ctx, con, i);
        (i + 1, slice::concat(acc, bind_irrefutable(ctx, sub, goast::sel(struct_val, fname))))
    });
    stmts
}

pub fn bind_irrefutable(ctx: &mut ctx::Ctx, sub: core::Pattern, path: ast::Expr) -> Slice<ast::Stmt> {
    match sub.kind {
        .WildcardPat -> slice::empty(),
        .BindPat(name) -> bind_name(ctx, name, path),
        .TuplePat(elems) -> {
            let (_, stmts) = slice::fold(elems, (0, (slice::empty() : Slice<ast::Stmt>)), |(i, acc), el| {
                (i + 1, slice::concat(acc, bind_irrefutable(ctx, el, goast::sel(path, string::concat("F", strconv::itoa(i))))))
            });
            stmts
        },
        .RecordPat(fields) -> slice::fold(fields, slice::empty(), |acc, fp| {
            slice::concat(acc, bind_irrefutable(ctx, fp.pat, goast::sel(path, ctx::exported(fp.name))))
        }),
        .ConPat { con, args } -> {
            let targs = match sub.ty {
                .Con { name, args: ca } -> ctx::lower_type_args(ctx, ca),
                _ -> slice::empty()
            };
            let v = ctx::fresh_tmp(ctx);
            let vt = goast::instantiate(variant_type(ctx, con), targs);
            let head = [
                goast::define([goast::name_expr(v)], [goast::type_assert(path, vt)]),
                goast::blank(goast::name_expr(v))
            ];
            slice::concat(head, bind_con_fields(ctx, goast::name_expr(v), con, args))
        },
        .AsPat { name, pat } -> slice::concat(bind_name(ctx, name, path), bind_irrefutable(ctx, pat, path)),
        _ -> slice::empty()
    }
}

pub type PatLowering = {
    prologue: Slice<ast::Stmt>,
    cond: Option<ast::Expr>,
    binds: Slice<ast::Stmt>
}

fn and_cond(a: Option<ast::Expr>, b: Option<ast::Expr>) -> Option<ast::Expr> {
    match a {
        .None -> b,
        .Some(ea) -> match b {
            .None -> Some(ea),
            .Some(eb) -> Some(goast::binary(token::lAND, ea, eb))
        }
    }
}

fn merge_pat(a: PatLowering, b: PatLowering) -> PatLowering {
    PatLowering {
        prologue: slice::concat(a.prologue, b.prologue),
        cond: and_cond(a.cond, b.cond),
        binds: slice::concat(a.binds, b.binds)
    }
}

pub fn lower_pattern(ctx: &mut ctx::Ctx, p: core::Pattern, path: ast::Expr) -> PatLowering {
    let empty = PatLowering { prologue: slice::empty(), cond: None, binds: slice::empty() };
    match p.kind {
        .WildcardPat -> empty,
        .BindPat(name) -> { ..empty, binds: bind_name(ctx, name, path) },
        .LitPat(v) -> { ..empty, cond: Some(goast::binary(token::eQL, path, lit_value(v))) },
        .AsPat { name, pat } -> {
            let inner = lower_pattern(ctx, pat, path);
            { ..inner, binds: slice::concat(inner.binds, bind_name(ctx, name, path)) }
        },
        .TuplePat(elems) -> {
            let (_, out) = slice::fold(elems, (0, empty), |(i, acc), sub| {
                (i + 1, merge_pat(acc, lower_pattern(ctx, sub, goast::sel(path, string::concat("F", strconv::itoa(i))))))
            });
            out
        },
        .RecordPat(fields) -> slice::fold(fields, empty, |acc, fp| {
            merge_pat(acc, lower_pattern(ctx, fp.pat, goast::sel(path, ctx::exported(fp.name))))
        }),
        .ConPat { con, args } -> {
            let targs = match p.ty {
                .Con { name, args: ca } -> ctx::lower_type_args(ctx, ca),
                _ -> slice::empty()
            };
            let val_tmp = ctx::fresh_tmp(ctx);
            let ok_tmp = ctx::fresh_tmp(ctx);
            let vt = goast::instantiate(variant_type(ctx, con), targs);
            let base = PatLowering {
                prologue: [
                    goast::define([goast::name_expr(val_tmp), goast::name_expr(ok_tmp)], [goast::type_assert(path, vt)]),
                    goast::blank(goast::name_expr(val_tmp))
                ],
                cond: Some(goast::name_expr(ok_tmp)),
                binds: slice::empty()
            };
            let (_, out) = slice::fold(args, (0, base), |(i, acc), sub| {
                let fn_ = con_field_name(ctx, con, i);
                (i + 1, merge_pat(acc, lower_pattern(ctx, sub, goast::sel(goast::name_expr(val_tmp), fn_))))
            });
            out
        },
        .SlicePat { elems, rest } -> {
            let n = slice::len(elems);
            let op = match rest { .Some(_) -> token::gEQ, .None -> token::eQL };
            let len_cond = goast::binary(op, goast::call(goast::name_expr("len"), [path]), goast::int_lit(strconv::itoa(n)));
            let base = { ..empty, cond: Some(len_cond) };
            let (_, after_elems) = slice::fold(elems, (0, base), |(i, acc), sub| {
                let idx_e = goast::index(path, goast::int_lit(strconv::itoa(i)));
                (i + 1, merge_pat(acc, lower_pattern(ctx, sub, idx_e)))
            });
            match rest {
                .Some(r) -> if r != "" {
                    let tail_slice = goast::slice_expr_10(path, goast::int_lit(strconv::itoa(n)));
                    { ..after_elems, binds: slice::concat(after_elems.binds, bind_name(ctx, r, tail_slice)) }
                } else {
                    after_elems
                },
                .None -> after_elems
            }
        },
        .OrPat(_) -> empty
    }
}

pub fn panic_stmt() -> ast::Stmt {
    goast::expr_stmt(goast::call(goast::name_expr("panic"), [goast::string_lit("\"unreachable: non-exhaustive match\"")]))
}

pub fn unreachable_case() -> ast::Stmt {
    goast::default_case([panic_stmt()])
}
