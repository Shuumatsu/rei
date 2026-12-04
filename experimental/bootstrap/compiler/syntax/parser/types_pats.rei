import "rei.bootstrap/compiler/syntax/token"
import "rei.bootstrap/surface"
import "strconv"

pub fn parse_type_name(c: &mut cursor::Cursor) -> surface::TypeName {
    let start = cursor::at(c).pos;
    let module = if cursor::is_kind(c, token::Kind::Ident) {
        let m = cursor::advance(c).lit;
        let _ = cursor::expect(c, token::Kind::ColonColon);
        Some(m)
    } else {
        None
    };
    let name = cursor::expect(c, token::Kind::Uident);
    surface::TypeName { span: surface::make_span(start, name.end), module, name: name.lit }
}

fn parse_type_comma_tail(c: &mut cursor::Cursor, acc: Slice<surface::TypeExpr>) -> Slice<surface::TypeExpr> {
    let next = slice::append(acc, parse_type(c));
    match cursor::accept(c, token::Kind::Comma) {
        .Some(_) -> parse_type_comma_tail(c, next),
        .None -> next
    }
}

fn parse_named_tail(c: &mut cursor::Cursor, start: Int, module: Option<String>, name: String) -> surface::TypeExpr {
    let args = match cursor::accept(c, token::Kind::Lt) {
        .Some(_) -> {
            let xs = parse_type_comma_tail(c, slice::empty());
            cursor::close_angle(c);
            xs
        },
        .None -> slice::empty()
    };
    surface::TypeExpr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::TypeKind::NamedType { module, name, args }
    }
}

fn parse_fn_params_loop(c: &mut cursor::Cursor, acc: Slice<surface::TypeExpr>) -> Slice<surface::TypeExpr> {
    if cursor::is_kind(c, token::Kind::RParen) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let next = slice::append(acc, parse_type(c));
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_fn_params_loop(c, next),
            .None -> next
        }
    }
}

fn parse_fn_type(c: &mut cursor::Cursor, start: Int) -> surface::TypeExpr {
    let _ = cursor::expect(c, token::Kind::Fn);
    let _ = cursor::expect(c, token::Kind::LParen);
    cursor::push_suppress(c);
    let params = parse_fn_params_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RParen);
    let _ = cursor::expect(c, token::Kind::Arrow);
    let result = parse_type(c);
    surface::TypeExpr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::TypeKind::FnType { params, result }
    }
}

fn parse_paren_type(c: &mut cursor::Cursor, start: Int) -> surface::TypeExpr {
    let _ = cursor::expect(c, token::Kind::LParen);
    cursor::push_suppress(c);
    let first = parse_type(c);
    let out = match cursor::accept(c, token::Kind::Comma) {
        .None -> {
            let _ = cursor::expect(c, token::Kind::RParen);
            first
        },
        .Some(_) -> {
            let elems = parse_fn_params_loop(c, [first]);
            let _ = cursor::expect(c, token::Kind::RParen);
            surface::TypeExpr {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::TypeKind::TupleType(elems)
            }
        }
    };
    cursor::pop_suppress(c);
    out
}

pub fn parse_type(c: &mut cursor::Cursor) -> surface::TypeExpr {
    let start = cursor::at(c).pos;
    match cursor::at(c).kind {
        .Amp -> {
            let _ = cursor::advance(c);
            let mut_ = match cursor::accept(c, token::Kind::Mut) {
                .Some(_) -> true,
                .None -> false
            };
            let elem = parse_type(c);
            surface::TypeExpr {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::TypeKind::RefType { mut_, elem }
            }
        },
        .Fn -> parse_fn_type(c, start),
        .LParen -> parse_paren_type(c, start),
        .Ident -> {
            let id = cursor::advance(c);
            if cursor::is_kind(c, token::Kind::ColonColon) {
                let _ = cursor::advance(c);
                let name = cursor::expect(c, token::Kind::Uident);
                parse_named_tail(c, start, Some(id.lit), name.lit)
            } else {
                surface::TypeExpr {
                    span: surface::make_span(start, id.end),
                    kind: surface::TypeKind::VarType(id.lit)
                }
            }
        },
        .Uident -> {
            let name = cursor::advance(c);
            parse_named_tail(c, start, None, name.lit)
        },
        _ -> {
            let t = cursor::at(c);
            cursor::expected(c, "a type");
            surface::TypeExpr {
                span: surface::make_span(start, t.end),
                kind: surface::TypeKind::NamedType { module: None, name: "?", args: slice::empty() }
            }
        }
    }
}

pub fn parse_opt_type_args(c: &mut cursor::Cursor) -> Slice<surface::TypeExpr> {
    match cursor::accept(c, token::Kind::Lt) {
        .Some(_) -> {
            let args = parse_type_comma_tail(c, slice::empty());
            cursor::close_angle(c);
            args
        },
        .None -> slice::empty()
    }
}

pub fn parse_constraint_ref(c: &mut cursor::Cursor) -> surface::TypeExpr {
    let start = cursor::at(c).pos;
    let tn = parse_type_name(c);
    let args = parse_opt_type_args(c);
    surface::TypeExpr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::TypeKind::NamedType { module: tn.module, name: tn.name, args }
    }
}

fn parse_type_params_loop(c: &mut cursor::Cursor, acc: Slice<String>) -> Slice<String> {
    if cursor::is_kind(c, token::Kind::Gt) || cursor::is_kind(c, token::Kind::Shr) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else if cursor::is_kind(c, token::Kind::Ident) {
        let next = slice::append(acc, cursor::advance(c).lit);
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_type_params_loop(c, next),
            .None -> next
        }
    } else if cursor::is_kind(c, token::Kind::Uident) {
        let t = cursor::advance(c);
        cursor::error_at(c, t.pos, string::join(["a type parameter must be a type variable (lowercase); ", strconv::quote(t.lit), " is a concrete type"], ""));
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_type_params_loop(c, acc),
            .None -> acc
        }
    } else {
        cursor::expected(c, "a type parameter (a lowercase type variable)");
        acc
    }
}

pub fn parse_opt_type_params(c: &mut cursor::Cursor) -> Slice<String> {
    match cursor::accept(c, token::Kind::Lt) {
        .None -> slice::empty(),
        .Some(_) -> {
            let params = parse_type_params_loop(c, slice::empty());
            cursor::close_angle(c);
            params
        }
    }
}

fn lit_text(t: token::Token) -> String {
    if t.kind == token::Kind::True {
        "true"
    } else if t.kind == token::Kind::False {
        "false"
    } else {
        t.lit
    }
}

fn parse_con_path(c: &mut cursor::Cursor, start: Int) -> surface::ConPath {
    match cursor::accept(c, token::Kind::Dot) {
        .Some(_) -> {
            let name = cursor::expect(c, token::Kind::Uident).lit;
            surface::ConPath { span: surface::make_span(start, cursor::prev_end(c)), ty: None, name, leading: true }
        },
        .None -> if cursor::is_kind(c, token::Kind::Ident) {
            let module = cursor::advance(c);
            let _ = cursor::expect(c, token::Kind::ColonColon);
            let owner = cursor::expect(c, token::Kind::Uident);
            let _ = cursor::expect(c, token::Kind::ColonColon);
            let variant = cursor::expect(c, token::Kind::Uident);
            let tn = surface::TypeName { span: surface::make_span(module.pos, owner.end), module: Some(module.lit), name: owner.lit };
            surface::ConPath { span: surface::make_span(start, variant.end), ty: Some(tn), name: variant.lit, leading: false }
        } else {
            let first = cursor::expect(c, token::Kind::Uident);
            match cursor::accept(c, token::Kind::ColonColon) {
                .Some(_) -> {
                    let tn = surface::TypeName { span: surface::make_span(first.pos, first.end), module: None, name: first.lit };
                    let variant = cursor::expect(c, token::Kind::Uident).lit;
                    surface::ConPath { span: surface::make_span(start, cursor::prev_end(c)), ty: Some(tn), name: variant, leading: false }
                },
                .None -> surface::ConPath { span: surface::make_span(start, cursor::prev_end(c)), ty: None, name: first.lit, leading: false }
            }
        }
    }
}

fn parse_pat_list_loop(c: &mut cursor::Cursor, acc: Slice<surface::Pattern>) -> Slice<surface::Pattern> {
    if cursor::is_kind(c, token::Kind::RParen) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let next = slice::append(acc, parse_pattern(c));
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_pat_list_loop(c, next),
            .None -> next
        }
    }
}

fn parse_field_pats_loop(c: &mut cursor::Cursor, acc: Slice<surface::FieldPat>) -> Slice<surface::FieldPat> {
    if cursor::is_kind(c, token::Kind::RBrace) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let fs = cursor::at(c).pos;
        let name = cursor::expect(c, token::Kind::Ident);
        let pat = match cursor::accept(c, token::Kind::Colon) {
            .Some(_) -> Some(parse_pattern(c)),
            .None -> None
        };
        let fp = surface::FieldPat { span: surface::make_span(fs, cursor::prev_end(c)), name: name.lit, pat };
        let next = slice::append(acc, fp);
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_field_pats_loop(c, next),
            .None -> next
        }
    }
}

pub fn parse_field_pats(c: &mut cursor::Cursor) -> Slice<surface::FieldPat> {
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let fields = parse_field_pats_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    fields
}

fn parse_con_pattern(c: &mut cursor::Cursor, start: Int) -> surface::Pattern {
    let con = parse_con_path(c, start);
    if cursor::is_kind(c, token::Kind::LParen) {
        let _ = cursor::expect(c, token::Kind::LParen);
        cursor::push_suppress(c);
        let args = parse_pat_list_loop(c, slice::empty());
        cursor::pop_suppress(c);
        let _ = cursor::expect(c, token::Kind::RParen);
        surface::Pattern {
            span: surface::make_span(start, cursor::prev_end(c)),
            kind: surface::PatternKind::ConPat { con, args, fields: slice::empty(), is_record: false }
        }
    } else if cursor::is_kind(c, token::Kind::LBrace) {
        let fields = parse_field_pats(c);
        surface::Pattern {
            span: surface::make_span(start, cursor::prev_end(c)),
            kind: surface::PatternKind::ConPat { con, args: slice::empty(), fields, is_record: true }
        }
    } else {
        surface::Pattern {
            span: surface::make_span(start, cursor::prev_end(c)),
            kind: surface::PatternKind::ConPat { con, args: slice::empty(), fields: slice::empty(), is_record: false }
        }
    }
}

fn parse_tuple_pattern(c: &mut cursor::Cursor, start: Int) -> surface::Pattern {
    let _ = cursor::expect(c, token::Kind::LParen);
    cursor::push_suppress(c);
    let first = parse_pattern(c);
    let out = match cursor::accept(c, token::Kind::Comma) {
        .None -> {
            let _ = cursor::expect(c, token::Kind::RParen);
            first
        },
        .Some(_) -> {
            let elems = parse_pat_list_loop(c, [first]);
            let _ = cursor::expect(c, token::Kind::RParen);
            surface::Pattern {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::PatternKind::TuplePat(elems)
            }
        }
    };
    cursor::pop_suppress(c);
    out
}

fn parse_slice_pat_loop(c: &mut cursor::Cursor, acc: Slice<surface::Pattern>) -> (Slice<surface::Pattern>, Bool, String) {
    if cursor::is_kind(c, token::Kind::RBrack) || cursor::is_kind(c, token::Kind::Eof) {
        (acc, false, "")
    } else {
        match cursor::accept(c, token::Kind::DotDot) {
            .Some(_) -> {
                let rest = if cursor::is_kind(c, token::Kind::Ident) { cursor::advance(c).lit } else { "" };
                (acc, true, rest)
            },
            .None -> {
                let next = slice::append(acc, parse_pattern(c));
                match cursor::accept(c, token::Kind::Comma) {
                    .Some(_) -> parse_slice_pat_loop(c, next),
                    .None -> (next, false, "")
                }
            }
        }
    }
}

fn parse_slice_pattern(c: &mut cursor::Cursor, start: Int) -> surface::Pattern {
    let _ = cursor::expect(c, token::Kind::LBrack);
    cursor::push_suppress(c);
    let (elems, has_rest, rest) = parse_slice_pat_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrack);
    surface::Pattern {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::PatternKind::SlicePat { elems, has_rest, rest }
    }
}

pub fn parse_pattern_primary(c: &mut cursor::Cursor) -> surface::Pattern {
    let start = cursor::at(c).pos;
    match cursor::at(c).kind {
        .Ident -> {
            if cursor::raw(c, 1).kind == token::Kind::ColonColon
                && cursor::raw(c, 2).kind == token::Kind::Uident
                && cursor::raw(c, 3).kind == token::Kind::ColonColon
                && cursor::raw(c, 4).kind == token::Kind::Uident {
                parse_con_pattern(c, start)
            } else {
                let id = cursor::advance(c);
                if id.lit == "_" {
                    surface::Pattern { span: surface::make_span(start, id.end), kind: surface::PatternKind::WildcardPat }
                } else {
                    match cursor::accept(c, token::Kind::At) {
                        .Some(_) -> {
                            let inner = parse_pattern_primary(c);
                            surface::Pattern {
                                span: surface::make_span(start, cursor::prev_end(c)),
                                kind: surface::PatternKind::AsPat { name: id.lit, pat: inner }
                            }
                        },
                        .None -> surface::Pattern { span: surface::make_span(start, id.end), kind: surface::PatternKind::BindPat(id.lit) }
                    }
                }
            }
        },
        .IntLit | .FloatLit | .StringLit | .ByteLit | .True | .False -> {
            let t = cursor::advance(c);
            let k = option::or(cursor::lit_kind(t.kind), surface::LitKind::LitInt);
            surface::Pattern {
                span: surface::make_span(start, t.end),
                kind: surface::PatternKind::LitPat { kind: k, lit: lit_text(t) }
            }
        },
        .Minus -> {
            let _ = cursor::advance(c);
            let t = cursor::at(c);
            if t.kind == token::Kind::IntLit || t.kind == token::Kind::FloatLit {
                let _ = cursor::advance(c);
                let k = option::or(cursor::lit_kind(t.kind), surface::LitKind::LitInt);
                surface::Pattern {
                    span: surface::make_span(start, t.end),
                    kind: surface::PatternKind::LitPat { kind: k, lit: string::concat("-", t.lit) }
                }
            } else {
                cursor::expected(c, "a numeric literal after '-' in a pattern");
                surface::Pattern { span: surface::make_span(start, t.end), kind: surface::PatternKind::WildcardPat }
            }
        },
        .Dot | .Uident -> parse_con_pattern(c, start),
        .LParen -> parse_tuple_pattern(c, start),
        .LBrace -> {
            let fs = parse_field_pats(c);
            surface::Pattern {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::PatternKind::RecordPat(fs)
            }
        },
        .LBrack -> parse_slice_pattern(c, start),
        _ -> {
            let t = cursor::at(c);
            cursor::expected(c, "a pattern");
            surface::Pattern { span: surface::make_span(start, t.end), kind: surface::PatternKind::WildcardPat }
        }
    }
}

fn parse_or_alts(c: &mut cursor::Cursor, acc: Slice<surface::Pattern>) -> Slice<surface::Pattern> {
    match cursor::accept(c, token::Kind::Pipe) {
        .Some(_) -> parse_or_alts(c, slice::append(acc, parse_pattern_primary(c))),
        .None -> acc
    }
}

pub fn parse_pattern(c: &mut cursor::Cursor) -> surface::Pattern {
    let left = parse_pattern_primary(c);
    if !cursor::is_kind(c, token::Kind::Pipe) {
        left
    } else {
        let alts = parse_or_alts(c, [left]);
        surface::Pattern {
            span: surface::make_span(left.span.start, cursor::prev_end(c)),
            kind: surface::PatternKind::OrPat(alts)
        }
    }
}
