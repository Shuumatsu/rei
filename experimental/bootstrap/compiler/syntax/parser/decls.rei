import "rei.bootstrap/compiler/base/diag"
import "rei.bootstrap/compiler/syntax/lexer"
import "rei.bootstrap/compiler/syntax/token"
import "rei.bootstrap/surface"
import "strconv"

type ReceiverMode = NoReceiver | OptionalReceiver | RequiredReceiver derive(Eq)

fn parse_receiver_opt(c: &mut cursor::Cursor) -> surface::Receiver {
    match cursor::accept(c, token::Kind::Amp) {
        .Some(_) -> match cursor::accept(c, token::Kind::Mut) {
            .Some(_) -> {
                let _ = cursor::expect(c, token::Kind::SelfKw);
                surface::Receiver::RecvRefMut
            },
            .None -> {
                let _ = cursor::expect(c, token::Kind::SelfKw);
                surface::Receiver::RecvRef
            }
        },
        .None -> match cursor::accept(c, token::Kind::SelfKw) {
            .Some(_) -> surface::Receiver::RecvValue,
            .None -> surface::Receiver::RecvNone
        }
    }
}

fn parse_receiver(c: &mut cursor::Cursor) -> surface::Receiver {
    let r = parse_receiver_opt(c);
    if r != surface::Receiver::RecvNone {
        r
    } else {
        let _ = cursor::expect(c, token::Kind::SelfKw);
        surface::Receiver::RecvValue
    }
}

fn parse_param(c: &mut cursor::Cursor) -> surface::Param {
    let ps = cursor::at(c).pos;
    let name = cursor::expect(c, token::Kind::Ident);
    let _ = cursor::expect(c, token::Kind::Colon);
    let ty = types_pats::parse_type(c);
    surface::Param { span: surface::make_span(ps, cursor::prev_end(c)), name: name.lit, ty }
}

fn parse_params_loop(c: &mut cursor::Cursor, need_comma: Bool, acc: Slice<surface::Param>) -> Slice<surface::Param> {
    if cursor::is_kind(c, token::Kind::RParen) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else if need_comma {
        match cursor::accept(c, token::Kind::Comma) {
            .None -> acc,
            .Some(_) -> if cursor::is_kind(c, token::Kind::RParen) {
                acc
            } else {
                parse_params_loop(c, true, slice::append(acc, parse_param(c)))
            }
        }
    } else {
        parse_params_loop(c, true, slice::append(acc, parse_param(c)))
    }
}

fn parse_params(c: &mut cursor::Cursor, mode: ReceiverMode) -> (surface::Receiver, Slice<surface::Param>) {
    let _ = cursor::expect(c, token::Kind::LParen);
    cursor::push_suppress(c);
    let recv = match mode {
        .RequiredReceiver -> parse_receiver(c),
        .OptionalReceiver -> parse_receiver_opt(c),
        .NoReceiver -> surface::Receiver::RecvNone
    };
    let params = parse_params_loop(c, recv != surface::Receiver::RecvNone, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RParen);
    (recv, params)
}

fn parse_constraints_tail(c: &mut cursor::Cursor, acc: Slice<surface::TypeExpr>) -> Slice<surface::TypeExpr> {
    match cursor::accept(c, token::Kind::Plus) {
        .Some(_) -> parse_constraints_tail(c, slice::append(acc, types_pats::parse_constraint_ref(c))),
        .None -> acc
    }
}

fn parse_bounds_loop(c: &mut cursor::Cursor, acc: Slice<surface::Bound>) -> Slice<surface::Bound> {
    let bs = cursor::at(c).pos;
    let v = cursor::expect(c, token::Kind::Ident);
    let _ = cursor::expect(c, token::Kind::Colon);
    let constraints = parse_constraints_tail(c, [types_pats::parse_constraint_ref(c)]);
    let bound = surface::Bound { span: surface::make_span(bs, cursor::prev_end(c)), var: v.lit, constraints };
    let next = slice::append(acc, bound);
    match cursor::accept(c, token::Kind::Comma) {
        .Some(_) -> parse_bounds_loop(c, next),
        .None -> next
    }
}

fn parse_opt_where(c: &mut cursor::Cursor) -> Slice<surface::Bound> {
    match cursor::accept(c, token::Kind::Where) {
        .Some(_) -> parse_bounds_loop(c, slice::empty()),
        .None -> slice::empty()
    }
}

fn parse_fields_loop(c: &mut cursor::Cursor, acc: Slice<surface::Field>) -> Slice<surface::Field> {
    if cursor::is_kind(c, token::Kind::RBrace) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let fs = cursor::at(c).pos;
        let name = cursor::expect(c, token::Kind::Ident);
        let _ = cursor::expect(c, token::Kind::Colon);
        let ty = types_pats::parse_type(c);
        let f = surface::Field { span: surface::make_span(fs, cursor::prev_end(c)), name: name.lit, ty };
        let next = slice::append(acc, f);
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_fields_loop(c, next),
            .None -> next
        }
    }
}

fn parse_record_body(c: &mut cursor::Cursor, start: Int) -> surface::TypeBody {
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let fields = parse_fields_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    surface::TypeBody {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::TypeBodyKind::RecordBody(fields)
    }
}

fn parse_variant_types_loop(c: &mut cursor::Cursor, acc: Slice<surface::Field>) -> Slice<surface::Field> {
    if cursor::is_kind(c, token::Kind::RParen) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let fs = cursor::at(c).pos;
        let ty = types_pats::parse_type(c);
        let f = surface::Field { span: surface::make_span(fs, cursor::prev_end(c)), name: "", ty };
        let next = slice::append(acc, f);
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_variant_types_loop(c, next),
            .None -> next
        }
    }
}

fn parse_variant(c: &mut cursor::Cursor) -> surface::Variant {
    let start = cursor::at(c).pos;
    let name = cursor::expect(c, token::Kind::Uident);
    let (fields, is_record) = if cursor::is_kind(c, token::Kind::LParen) {
        let _ = cursor::expect(c, token::Kind::LParen);
        cursor::push_suppress(c);
        let fs = parse_variant_types_loop(c, slice::empty());
        cursor::pop_suppress(c);
        let _ = cursor::expect(c, token::Kind::RParen);
        (fs, false)
    } else if cursor::is_kind(c, token::Kind::LBrace) {
        let rb = parse_record_body(c, cursor::at(c).pos);
        let fs = match rb.kind {
            .RecordBody(xs) -> xs,
            _ -> slice::empty()
        };
        (fs, true)
    } else {
        (slice::empty(), false)
    };
    surface::Variant { span: surface::make_span(start, cursor::prev_end(c)), name: name.lit, fields, is_record }
}

fn parse_variants_tail(c: &mut cursor::Cursor, acc: Slice<surface::Variant>) -> Slice<surface::Variant> {
    match cursor::accept(c, token::Kind::Pipe) {
        .Some(_) -> parse_variants_tail(c, slice::append(acc, parse_variant(c))),
        .None -> acc
    }
}

fn parse_sum_body(c: &mut cursor::Cursor, start: Int) -> surface::TypeBody {
    let _ = cursor::accept(c, token::Kind::Pipe);
    let variants = parse_variants_tail(c, [parse_variant(c)]);
    surface::TypeBody {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::TypeBodyKind::SumBody(variants)
    }
}

fn scan_sum_lookahead(c: &cursor::Cursor, i: Int, depth: Int) -> Bool {
    if i >= slice::len(c.toks) {
        false
    } else {
        let k = cursor::tok_at(c, i).kind;
        match k {
            .LParen | .LBrack | .Lt | .LBrace -> scan_sum_lookahead(c, i + 1, depth + 1),
            .RParen | .RBrack | .Gt -> scan_sum_lookahead(c, i + 1, depth - 1),
            .Shr -> scan_sum_lookahead(c, i + 1, depth - 2),
            .RBrace -> if depth > 0 { scan_sum_lookahead(c, i + 1, depth - 1) } else { false },
            .Pipe -> if depth <= 0 { true } else { scan_sum_lookahead(c, i + 1, depth) },
            .Fn | .TypeKw | .Interface | .Impl | .Using | .Import | .Pub | .Semi | .Eof | .Derive | .ColonColon -> {
                if depth <= 0 { false } else { scan_sum_lookahead(c, i + 1, depth) }
            },
            _ -> scan_sum_lookahead(c, i + 1, depth)
        }
    }
}

fn looks_like_sum(c: &cursor::Cursor) -> Bool {
    if cursor::tok_at(c, c.pos).kind == token::Kind::Uident && c.pos + 1 < slice::len(c.toks) {
        let k1 = cursor::tok_at(c, c.pos + 1).kind;
        if k1 == token::Kind::LParen || k1 == token::Kind::LBrace {
            true
        } else {
            scan_sum_lookahead(c, c.pos, 0)
        }
    } else {
        scan_sum_lookahead(c, c.pos, 0)
    }
}

fn parse_type_body(c: &mut cursor::Cursor) -> surface::TypeBody {
    let start = cursor::at(c).pos;
    if cursor::is_kind(c, token::Kind::LBrace) {
        parse_record_body(c, start)
    } else if cursor::is_kind(c, token::Kind::Pipe) || (cursor::is_kind(c, token::Kind::Uident) && looks_like_sum(c)) {
        parse_sum_body(c, start)
    } else {
        let ty = types_pats::parse_type(c);
        surface::TypeBody { span: ty.span, kind: surface::TypeBodyKind::AliasBody(ty) }
    }
}

fn parse_derives_loop(c: &mut cursor::Cursor, acc: Slice<String>) -> Slice<String> {
    if cursor::is_kind(c, token::Kind::RParen) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let next = slice::append(acc, cursor::expect(c, token::Kind::Uident).lit);
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_derives_loop(c, next),
            .None -> next
        }
    }
}

fn parse_type_decl(c: &mut cursor::Cursor, is_pub: Bool, start: Int, doc: String) -> surface::Decl {
    let _ = cursor::expect(c, token::Kind::TypeKw);
    let name = cursor::expect(c, token::Kind::Uident).lit;
    let params = types_pats::parse_opt_type_params(c);
    let where_ = parse_opt_where(c);
    let _ = cursor::expect(c, token::Kind::Assign);
    let body = parse_type_body(c);
    let derives = match cursor::accept(c, token::Kind::Derive) {
        .None -> slice::empty(),
        .Some(_) -> {
            let _ = cursor::expect(c, token::Kind::LParen);
            cursor::push_suppress(c);
            let ds = parse_derives_loop(c, slice::empty());
            cursor::pop_suppress(c);
            let _ = cursor::expect(c, token::Kind::RParen);
            ds
        }
    };
    surface::Decl {
        span: surface::make_span(start, cursor::prev_end(c)),
        doc,
        kind: surface::DeclKind::TypeDecl { is_pub, name, params, where_, body, derives }
    }
}

fn parse_fn_decl(c: &mut cursor::Cursor, is_pub: Bool, start: Int, doc: String) -> surface::Decl {
    let _ = cursor::expect(c, token::Kind::Fn);
    let name = cursor::expect(c, token::Kind::Ident).lit;
    let (_, params) = parse_params(c, ReceiverMode::NoReceiver);
    let _ = cursor::expect(c, token::Kind::Arrow);
    let result = types_pats::parse_type(c);
    let where_ = parse_opt_where(c);
    let body = exprs::parse_block(c);
    surface::Decl {
        span: surface::make_span(start, cursor::prev_end(c)),
        doc,
        kind: surface::DeclKind::FnDecl { is_pub, name, params, result, where_, body }
    }
}

fn parse_using_decl(c: &mut cursor::Cursor, is_pub: Bool, start: Int, doc: String) -> surface::Decl {
    let _ = cursor::expect(c, token::Kind::Using);
    if cursor::is_kind(c, token::Kind::Ident) {
        let name = cursor::expect(c, token::Kind::Ident).lit;
        let _ = cursor::expect(c, token::Kind::Assign);
        let val = exprs::parse_expr(c);
        surface::Decl {
            span: surface::make_span(start, cursor::prev_end(c)),
            doc,
            kind: surface::DeclKind::UsingDecl { is_pub, name, target: surface::UsingTarget::ValueReexport(val) }
        }
    } else {
        let name = cursor::expect(c, token::Kind::Uident).lit;
        let params = types_pats::parse_opt_type_params(c);
        let _ = cursor::expect(c, token::Kind::Assign);
        let ty = types_pats::parse_type(c);
        surface::Decl {
            span: surface::make_span(start, cursor::prev_end(c)),
            doc,
            kind: surface::DeclKind::UsingDecl { is_pub, name, target: surface::UsingTarget::TypeAlias { params, ty } }
        }
    }
}

fn parse_method_sig(c: &mut cursor::Cursor) -> surface::MethodSig {
    let start = cursor::at(c).pos;
    let _ = cursor::expect(c, token::Kind::Fn);
    let name = cursor::expect(c, token::Kind::Ident).lit;
    if c.panicking {
        let dummy = surface::TypeExpr { span: surface::make_span(start, start), kind: surface::TypeKind::NamedType { module: None, name: "?", args: slice::empty() } };
        surface::MethodSig { span: surface::make_span(start, cursor::prev_end(c)), name, recv: surface::Receiver::RecvNone, params: slice::empty(), result: dummy }
    } else {
        let (recv, params) = parse_params(c, ReceiverMode::RequiredReceiver);
        let _ = cursor::expect(c, token::Kind::Arrow);
        let result = types_pats::parse_type(c);
        surface::MethodSig { span: surface::make_span(start, cursor::prev_end(c)), name, recv, params, result }
    }
}

fn parse_method_sigs_loop(c: &mut cursor::Cursor, acc: Slice<surface::MethodSig>) -> Slice<surface::MethodSig> {
    if cursor::is_kind(c, token::Kind::RBrace) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let before = c.pos;
        let next = slice::append(acc, parse_method_sig(c));
        cursor::end_stmt(c);
        if c.panicking {
            cursor::sync(c, token::Kind::RBrace);
            cursor::skip_semis_and_commas(c);
        };
        if c.pos == before {
            let _ = cursor::advance(c);
        };
        parse_method_sigs_loop(c, next)
    }
}

fn parse_interface_decl(c: &mut cursor::Cursor, is_pub: Bool, start: Int, doc: String) -> surface::Decl {
    let _ = cursor::expect(c, token::Kind::Interface);
    let name = cursor::expect(c, token::Kind::Uident).lit;
    let params = types_pats::parse_opt_type_params(c);
    let embeds = match cursor::accept(c, token::Kind::Colon) {
        .Some(_) -> parse_constraints_tail(c, [types_pats::parse_constraint_ref(c)]),
        .None -> slice::empty()
    };
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let methods = parse_method_sigs_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    surface::Decl {
        span: surface::make_span(start, cursor::prev_end(c)),
        doc,
        kind: surface::DeclKind::InterfaceDecl { is_pub, name, params, embeds, methods }
    }
}

fn parse_method(c: &mut cursor::Cursor) -> surface::Method {
    let start = cursor::at(c).pos;
    let is_pub = match cursor::accept(c, token::Kind::Pub) {
        .Some(_) -> true,
        .None -> false
    };
    let _ = cursor::expect(c, token::Kind::Fn);
    let name = cursor::expect(c, token::Kind::Ident).lit;
    if c.panicking {
        let dummy = surface::TypeExpr { span: surface::make_span(start, start), kind: surface::TypeKind::NamedType { module: None, name: "?", args: slice::empty() } };
        let empty_b = surface::Block { span: surface::make_span(start, start), stmts: slice::empty(), has_value: false };
        surface::Method { span: surface::make_span(start, cursor::prev_end(c)), is_pub, name, recv: surface::Receiver::RecvNone, params: slice::empty(), result: dummy, body: empty_b }
    } else {
        let (recv, params) = parse_params(c, ReceiverMode::OptionalReceiver);
        let _ = cursor::expect(c, token::Kind::Arrow);
        let result = types_pats::parse_type(c);
        let body = exprs::parse_block(c);
        surface::Method { span: surface::make_span(start, cursor::prev_end(c)), is_pub, name, recv, params, result, body }
    }
}

fn parse_methods_loop(c: &mut cursor::Cursor, acc: Slice<surface::Method>) -> Slice<surface::Method> {
    if cursor::is_kind(c, token::Kind::RBrace) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let before = c.pos;
        let next = slice::append(acc, parse_method(c));
        cursor::end_stmt(c);
        if c.panicking {
            cursor::sync(c, token::Kind::RBrace);
            cursor::skip_semis_and_commas(c);
        };
        if c.pos == before {
            let _ = cursor::advance(c);
        };
        parse_methods_loop(c, next)
    }
}

fn parse_impl_decl(c: &mut cursor::Cursor, start: Int, doc: String) -> surface::Decl {
    let _ = cursor::expect(c, token::Kind::Impl);
    let ty = types_pats::parse_type_name(c);
    let params = types_pats::parse_opt_type_params(c);
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let methods = parse_methods_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    surface::Decl {
        span: surface::make_span(start, cursor::prev_end(c)),
        doc,
        kind: surface::DeclKind::ImplDecl { ty, params, methods }
    }
}

fn parse_decl(c: &mut cursor::Cursor) -> Option<surface::Decl> {
    let start = cursor::at(c).pos;
    let doc = cursor::doc_for(c, start);
    let is_pub = match cursor::accept(c, token::Kind::Pub) {
        .Some(_) -> true,
        .None -> false
    };
    match cursor::at(c).kind {
        .Fn -> Some(parse_fn_decl(c, is_pub, start, doc)),
        .TypeKw -> Some(parse_type_decl(c, is_pub, start, doc)),
        .Using -> Some(parse_using_decl(c, is_pub, start, doc)),
        .Interface -> Some(parse_interface_decl(c, is_pub, start, doc)),
        .Impl -> Some(parse_impl_decl(c, start, doc)),
        _ -> {
            let t = cursor::at(c);
            if token::is_reserved(t.kind) {
                cursor::error_at(c, t.pos, string::join([strconv::quote(token::kind_str(t.kind)), " is reserved for a future version of rei"], ""));
            } else {
                cursor::error_at(c, t.pos, string::join(["expected a declaration (fn, type, interface, impl), found ", cursor::desc(t)], ""));
            };
            cursor::sync_decl(c);
            None
        }
    }
}

fn parse_import(c: &mut cursor::Cursor) -> surface::Import {
    let kw = cursor::expect(c, token::Kind::Import);
    let path = cursor::expect(c, token::Kind::StringLit).lit;
    let alias = match cursor::accept(c, token::Kind::As) {
        .Some(_) -> Some(cursor::expect(c, token::Kind::Ident).lit),
        .None -> None
    };
    surface::Import { span: surface::make_span(kw.pos, cursor::prev_end(c)), path, alias }
}

fn parse_imports_loop(c: &mut cursor::Cursor, acc: Slice<surface::Import>) -> Slice<surface::Import> {
    if cursor::is_kind(c, token::Kind::Import) {
        let imp = parse_import(c);
        cursor::end_stmt(c);
        parse_imports_loop(c, slice::append(acc, imp))
    } else {
        acc
    }
}

fn parse_decls_loop(c: &mut cursor::Cursor, acc: Slice<surface::Decl>) -> Slice<surface::Decl> {
    if cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let before = c.pos;
        let next = match parse_decl(c) {
            .Some(d) -> slice::append(acc, d),
            .None -> acc
        };
        cursor::end_stmt(c);
        if c.panicking {
            cursor::sync(c, token::Kind::Eof);
            cursor::skip_semis_and_commas(c);
        };
        if c.pos == before {
            let _ = cursor::advance(c);
        };
        parse_decls_loop(c, next)
    }
}

pub type ParseOutput = {
    module: surface::Module,
    diags: Slice<diag::Diagnostic>
}

pub fn parse(src: String) -> ParseOutput {
    let lexed = lexer::tokenize(src);
    let mut cur = cursor::new_cursor(src, lexed.tokens, lexed.comments, lexed.diags);
    let start = cursor::at(&cur).pos;
    let imports = parse_imports_loop(&mut cur, slice::empty());
    let decls = parse_decls_loop(&mut cur, slice::empty());
    let end = cursor::at(&cur).pos;
    ParseOutput {
        module: surface::Module { span: surface::make_span(start, end), imports, decls },
        diags: cur.diags
    }
}
