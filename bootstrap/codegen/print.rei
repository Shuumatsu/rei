// print.rei — render the Go output model (goast.rei) to a Doc.
//
// This is the only place that knows Go's concrete syntax. Every function maps a
// node of the Go model to a `doc::Doc`; `render_file` is the entry point that
// `codegen.rei` calls. Nothing here inspects the rei core IR — by the time we
// are here, the translation is done and we are purely formatting.

// --- types ------------------------------------------------------------------

pub fn p_type(t: goast::GoType) -> doc::Doc {
    match t {
        .GoTyName(name, args) -> if slice::len(args) == 0 {
            doc::text(name)
        } else {
            doc::concat([doc::text(name), doc::text("["), doc::comma(slice::map(args, p_type)), doc::text("]")])
        }
        .GoTySlice(elem) -> doc::concat([doc::text("[]"), p_type(elem)])
        .GoTyMap(key, val) -> doc::concat([doc::text("map["), p_type(key), doc::text("]"), p_type(val)])
        .GoTyPtr(elem) -> doc::concat([doc::text("*"), p_type(elem)])
        .GoTyFunc(params, result) -> doc::concat([
            doc::text("func("),
            doc::comma(slice::map(params, p_type)),
            doc::text(") "),
            p_type(result),
        ])
    }
}

// --- expressions ------------------------------------------------------------

fn p_kv(pair: goast::GoKV) -> doc::Doc {
    doc::concat([doc::text(pair.key), doc::text(": "), p_expr(pair.value)])
}

fn p_param(p: goast::GoParam) -> doc::Doc {
    doc::concat([doc::text(p.name), doc::text(" "), p_type(p.ty)])
}

pub fn p_expr(e: goast::GoExpr) -> doc::Doc {
    match e {
        .GoId(name) -> doc::text(name)
        .GoLit(raw) -> doc::text(raw)
        .GoCall(fn_, args) -> doc::concat([p_expr(fn_), doc::text("("), doc::comma(slice::map(args, p_expr)), doc::text(")")])
        .GoSel(recv, name) -> doc::concat([p_expr(recv), doc::text("."), doc::text(name)])
        .GoIndex(recv, idx) -> doc::concat([p_expr(recv), doc::text("["), p_expr(idx), doc::text("]")])
        .GoInst(recv, args) -> doc::concat([p_expr(recv), doc::text("["), doc::comma(slice::map(args, p_type)), doc::text("]")])
        .GoAssert(recv, ty) -> doc::concat([p_expr(recv), doc::text(".("), p_type(ty), doc::text(")")])
        .GoUnary(op, operand) -> doc::concat([doc::text(op), p_expr(operand)])
        .GoBinary(op, left, right) -> doc::concat([p_expr(left), doc::text(" "), doc::text(op), doc::text(" "), p_expr(right)])
        .GoParen(inner) -> doc::concat([doc::text("("), p_expr(inner), doc::text(")")])
        .GoCompositePos(ty, elems) -> doc::concat([p_type(ty), doc::text("{"), doc::comma(slice::map(elems, p_expr)), doc::text("}")])
        .GoCompositeKeyed(ty, kvs) -> doc::concat([p_type(ty), doc::text("{"), doc::comma(slice::map(kvs, p_kv)), doc::text("}")])
        .GoFuncLit(params, result, body) -> doc::concat([
            doc::text("func("),
            doc::comma(slice::map(params, p_param)),
            doc::text(") "),
            p_type(result),
            doc::text(" "),
            p_block(body),
        ])
    }
}

// --- statements -------------------------------------------------------------

// p_block renders a brace-delimited statement list, indented one level.
pub fn p_block(stmts: Slice<goast::GoStmt>) -> doc::Doc {
    if slice::len(stmts) == 0 {
        doc::text("{}")
    } else {
        doc::concat([
            doc::text("{"),
            doc::nest(1, doc::concat([doc::line(), doc::lines(slice::map(stmts, p_stmt))])),
            doc::line(),
            doc::text("}"),
        ])
    }
}

fn p_case(c: goast::GoCase) -> doc::Doc {
    let head = if slice::len(c.types) == 0 {
        doc::text("default:")
    } else {
        doc::concat([doc::text("case "), doc::comma(slice::map(c.types, p_type)), doc::text(":")])
    }
    doc::concat([head, doc::nest(1, doc::concat([doc::line(), doc::lines(slice::map(c.body, p_stmt))]))])
}

fn p_val_case(c: goast::GoValCase) -> doc::Doc {
    let head = if slice::len(c.values) == 0 {
        doc::text("default:")
    } else {
        doc::concat([doc::text("case "), doc::comma(slice::map(c.values, p_expr)), doc::text(":")])
    }
    doc::concat([head, doc::nest(1, doc::concat([doc::line(), doc::lines(slice::map(c.body, p_stmt))]))])
}

pub fn p_stmt(s: goast::GoStmt) -> doc::Doc {
    match s {
        .GoReturn(opt) -> match opt {
            .Some(e) -> doc::concat([doc::text("return "), p_expr(e)])
            .None -> doc::text("return")
        }
        .GoExprStmt(e) -> p_expr(e)
        .GoDefine(names, e) -> doc::concat([doc::comma(slice::map(names, |n| doc::text(n))), doc::text(" := "), p_expr(e)])
        .GoAssign(lhs, op, rhs) -> doc::concat([p_expr(lhs), doc::text(" "), doc::text(op), doc::text(" "), p_expr(rhs)])
        .GoIf(cond, then_, else_) -> if slice::len(else_) == 0 {
            doc::concat([doc::text("if "), p_expr(cond), doc::text(" "), p_block(then_)])
        } else {
            doc::concat([doc::text("if "), p_expr(cond), doc::text(" "), p_block(then_), doc::text(" else "), p_block(else_)])
        }
        // Go (gofmt) keeps `case` labels at the switch's own indentation and
        // indents only each case body — so we add no nest for the case list.
        .GoTypeSwitch(bind, scrut, cases) -> doc::concat([
            doc::text("switch "),
            doc::text(bind),
            doc::text(" := "),
            p_expr(scrut),
            doc::text(".(type) {"),
            doc::line(),
            doc::lines(slice::map(cases, p_case)),
            doc::line(),
            doc::text("}"),
        ])
        .GoSwitch(opt, cases) -> doc::concat([
            doc::text("switch "),
            match opt {
                .Some(e) -> doc::concat([p_expr(e), doc::text(" ")])
                .None -> doc::empty()
            },
            doc::text("{"),
            doc::line(),
            doc::lines(slice::map(cases, p_val_case)),
            doc::line(),
            doc::text("}"),
        ])
        .GoBlock(body) -> p_block(body)
    }
}

// --- declarations -----------------------------------------------------------

fn p_type_params(tps: Slice<goast::GoTypeParam>) -> doc::Doc {
    if slice::len(tps) == 0 {
        doc::empty()
    } else {
        doc::concat([
            doc::text("["),
            doc::comma(slice::map(tps, |tp| doc::concat([doc::text(tp.name), doc::text(" "), p_type(tp.constraint)]))),
            doc::text("]"),
        ])
    }
}

fn p_field(f: goast::GoField) -> doc::Doc {
    doc::concat([doc::text(f.name), doc::text(" "), p_type(f.ty)])
}

// p_result renders a method/func result: " T", or "" for a void method.
fn p_result(result: Option<goast::GoType>) -> doc::Doc {
    match result {
        .Some(t) -> doc::concat([doc::text(" "), p_type(t)])
        .None -> doc::empty()
    }
}

fn p_method_sig(m: goast::GoMethodSig) -> doc::Doc {
    doc::concat([
        doc::text(m.name),
        doc::text("("),
        doc::comma(slice::map(m.params, p_type)),
        doc::text(")"),
        p_result(m.result),
    ])
}

pub fn p_decl(d: goast::GoDecl) -> doc::Doc {
    match d {
        .GoFuncDecl { name, type_params, params, result, body } -> doc::concat([
            doc::text("func "),
            doc::text(name),
            p_type_params(type_params),
            doc::text("("),
            doc::comma(slice::map(params, p_param)),
            doc::text(") "),
            p_type(result),
            doc::text(" "),
            p_block(body),
        ])
        .GoMethodDecl { recv, recv_type_params, name, params, result, body } -> doc::concat([
            doc::text("func ("),
            p_param(recv),
            doc::text(") "),
            doc::text(name),
            doc::text("("),
            doc::comma(slice::map(params, p_param)),
            doc::text(")"),
            p_result(result),
            doc::text(" "),
            p_block(body),
        ])
        .GoStructDecl { name, type_params, fields } -> doc::concat([
            doc::text("type "),
            doc::text(name),
            p_type_params(type_params),
            doc::text(" struct "),
            if slice::len(fields) == 0 {
                doc::text("{}")
            } else {
                doc::concat([
                    doc::text("{"),
                    doc::nest(1, doc::concat([doc::line(), doc::lines(slice::map(fields, p_field))])),
                    doc::line(),
                    doc::text("}"),
                ])
            },
        ])
        .GoInterfaceDecl { name, type_params, embeds, methods } -> doc::concat([
            doc::text("type "),
            doc::text(name),
            p_type_params(type_params),
            doc::text(" interface "),
            p_iface_body(embeds, methods),
        ])
        .GoAliasDecl { name, type_params, target } -> doc::concat([
            doc::text("type "),
            doc::text(name),
            p_type_params(type_params),
            doc::text(" = "),
            p_type(target),
        ])
    }
}

fn p_iface_body(embeds: Slice<goast::GoType>, methods: Slice<goast::GoMethodSig>) -> doc::Doc {
    let members = util::cat(slice::map(embeds, p_type), slice::map(methods, p_method_sig))
    if slice::len(members) == 0 {
        doc::text("{}")
    } else {
        doc::concat([
            doc::text("{"),
            doc::nest(1, doc::concat([doc::line(), doc::lines(members)])),
            doc::line(),
            doc::text("}"),
        ])
    }
}

// --- file -------------------------------------------------------------------

pub fn render_file(f: goast::GoFile) -> String {
    let header = [doc::concat([doc::text("package "), doc::text(f.pkg)])]
    let imports = p_imports(f.imports)
    let decls = slice::map(f.decls, p_decl)
    let all = util::cat(util::cat(header, imports), decls)
    // Declarations are separated by a blank line.
    doc::render(doc::intersperse(doc::concat([doc::line(), doc::line()]), all))
}

fn p_imports(paths: Slice<String>) -> Slice<doc::Doc> {
    if slice::len(paths) == 0 {
        ([] : Slice<doc::Doc>)
    } else {
        [doc::concat([
            doc::text("import ("),
            doc::nest(1, doc::concat([doc::line(), doc::lines(slice::map(paths, |p| doc::concat([doc::text("\""), doc::text(p), doc::text("\"")])))])),
            doc::line(),
            doc::text(")"),
        ])]
    }
}
