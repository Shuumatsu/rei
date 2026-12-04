import "rei.bootstrap/compiler/syntax/token"
import "rei.bootstrap/surface"
import "strconv"

pub fn parse_expr(c: &mut cursor::Cursor) -> surface::Expr {
    parse_bp(c, 0)
}

pub fn parse_expr_no_struct(c: &mut cursor::Cursor) -> surface::Expr {
    let saved = c.no_struct;
    c.no_struct = true;
    let e = parse_bp(c, 0);
    c.no_struct = saved;
    e
}

fn infix_bp(k: token::Kind) -> Int {
    match cursor::bin_op(k) {
        .Some(op) -> surface::bin_op_info(op).prec,
        .None -> 0
    }
}

fn is_comparison(k: token::Kind) -> Bool {
    match cursor::bin_op(k) {
        .Some(op) -> surface::bin_op_info(op).assoc == surface::Assoc::AssocNone,
        .None -> false
    }
}

fn is_right_assoc(k: token::Kind) -> Bool {
    match cursor::bin_op(k) {
        .Some(op) -> surface::bin_op_info(op).assoc == surface::Assoc::AssocRight,
        .None -> false
    }
}

fn parse_bp_loop(c: &mut cursor::Cursor, rbp: Int, left: surface::Expr, was_cmp: Bool) -> surface::Expr {
    let op_tok = cursor::at(c).kind;
    let lbp = infix_bp(op_tok);
    if lbp == 0 || lbp <= rbp {
        left
    } else {
        if is_comparison(op_tok) && was_cmp {
            cursor::error_at(c, cursor::at(c).pos, "comparison operators do not chain; add parentheses");
        };
        let _ = cursor::advance(c);
        let rbp_right = if is_right_assoc(op_tok) { lbp - 1 } else { lbp };
        let right = parse_bp(c, rbp_right);
        let sp = surface::make_span(left.span.start, right.span.end);
        let next_left = if op_tok == token::Kind::PipeGt {
            surface::Expr { span: sp, kind: surface::ExprKind::Pipe { left, right } }
        } else {
            let bop = option::or(cursor::bin_op(op_tok), surface::BinOp::Add);
            surface::Expr { span: sp, kind: surface::ExprKind::Binary { op: bop, left, right } }
        };
        parse_bp_loop(c, rbp, next_left, is_comparison(op_tok))
    }
}

pub fn parse_bp(c: &mut cursor::Cursor, rbp: Int) -> surface::Expr {
    let left = parse_nud(c);
    parse_bp_loop(c, rbp, left, false)
}

fn parse_nud(c: &mut cursor::Cursor) -> surface::Expr {
    let start = cursor::at(c).pos;
    match cursor::at(c).kind {
        .Pipe | .OrOr -> parse_closure(c, start),
        .Minus | .Bang | .Star -> {
            let op = cursor::advance(c);
            let operand = parse_nud(c);
            let uop = option::or(cursor::un_op(op.kind), surface::UnOp::Neg);
            surface::Expr {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::ExprKind::Unary { op: uop, mut_: false, x: operand }
            }
        },
        .Amp -> {
            let _ = cursor::advance(c);
            let mut_ = match cursor::accept(c, token::Kind::Mut) {
                .Some(_) -> true,
                .None -> false
            };
            let operand = parse_nud(c);
            surface::Expr {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::ExprKind::Unary { op: surface::UnOp::Ref, mut_, x: operand }
            }
        },
        _ -> {
            let atom = parse_atom(c);
            parse_postfix(c, atom)
        }
    }
}

fn find_tuple_dot(bs: Slice<Byte>, i: Int, dot: Int) -> Option<Int> {
    if i >= slice::len(bs) {
        if dot > 0 && dot < slice::len(bs) - 1 { Some(dot) } else { None }
    } else {
        let ch = bs[i];
        if ch >= '0' && ch <= '9' {
            find_tuple_dot(bs, i + 1, dot)
        } else if ch == '.' && dot < 0 {
            find_tuple_dot(bs, i + 1, i)
        } else {
            None
        }
    }
}

fn split_tuple_float(t: token::Token) -> Option<(token::Token, token::Token)> {
    let bs = string::as_bytes(t.lit);
    match find_tuple_dot(bs, 0, -1) {
        .None -> None,
        .Some(dot) -> {
            let lo = token::Token { kind: token::Kind::IntLit, lit: string::from_bytes(bs[..dot]), pos: t.pos, end: t.pos + dot };
            let hi = token::Token { kind: token::Kind::IntLit, lit: string::from_bytes(bs[dot + 1..]), pos: t.pos + dot + 1, end: t.end };
            Some((lo, hi))
        }
    }
}

fn parse_args_loop(c: &mut cursor::Cursor, acc: Slice<surface::Expr>) -> Slice<surface::Expr> {
    if cursor::is_kind(c, token::Kind::RParen) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let next = slice::append(acc, parse_expr(c));
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_args_loop(c, next),
            .None -> next
        }
    }
}

fn parse_args(c: &mut cursor::Cursor) -> Slice<surface::Expr> {
    let _ = cursor::expect(c, token::Kind::LParen);
    cursor::push_suppress(c);
    let args = parse_args_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RParen);
    args
}

fn parse_postfix(c: &mut cursor::Cursor, e: surface::Expr) -> surface::Expr {
    let s = e.span.start;
    match cursor::at(c).kind {
        .Dot -> {
            let _ = cursor::advance(c);
            match cursor::at(c).kind {
                .IntLit -> {
                    let idx_tok = cursor::advance(c);
                    let (idx, _) = strconv::atoi(idx_tok.lit);
                    let next = surface::Expr {
                        span: surface::make_span(s, idx_tok.end),
                        kind: surface::ExprKind::TupleField { recv: e, index: idx }
                    };
                    parse_postfix(c, next)
                },
                .FloatLit -> match split_tuple_float(cursor::at(c)) {
                    .Some((lo, hi)) -> {
                        let ft = cursor::advance(c);
                        let (lo_idx, _) = strconv::atoi(lo.lit);
                        let (hi_idx, _) = strconv::atoi(hi.lit);
                        let first = surface::Expr {
                            span: surface::make_span(s, lo.end),
                            kind: surface::ExprKind::TupleField { recv: e, index: lo_idx }
                        };
                        let second = surface::Expr {
                            span: surface::make_span(s, ft.end),
                            kind: surface::ExprKind::TupleField { recv: first, index: hi_idx }
                        };
                        parse_postfix(c, second)
                    },
                    .None -> {
                        cursor::expected(c, "a field name or tuple index after '.'");
                        e
                    }
                },
                .Ident -> {
                    let name = cursor::advance(c);
                    if cursor::is_kind(c, token::Kind::LParen) {
                        let args = parse_args(c);
                        let next = surface::Expr {
                            span: surface::make_span(s, cursor::prev_end(c)),
                            kind: surface::ExprKind::MethodCall { recv: e, name: name.lit, args, path: false }
                        };
                        parse_postfix(c, next)
                    } else {
                        let next = surface::Expr {
                            span: surface::make_span(s, name.end),
                            kind: surface::ExprKind::FieldAccess { recv: e, name: name.lit, path: false }
                        };
                        parse_postfix(c, next)
                    }
                },
                _ -> {
                    cursor::expected(c, "a field name or tuple index after '.'");
                    e
                }
            }
        },
        .ColonColon -> {
            let _ = cursor::advance(c);
            if cursor::is_kind(c, token::Kind::Ident) {
                let name = cursor::advance(c);
                if cursor::is_kind(c, token::Kind::LParen) {
                    let args = parse_args(c);
                    let next = surface::Expr {
                        span: surface::make_span(s, cursor::prev_end(c)),
                        kind: surface::ExprKind::MethodCall { recv: e, name: name.lit, args, path: true }
                    };
                    parse_postfix(c, next)
                } else {
                    let next = surface::Expr {
                        span: surface::make_span(s, name.end),
                        kind: surface::ExprKind::FieldAccess { recv: e, name: name.lit, path: true }
                    };
                    parse_postfix(c, next)
                }
            } else {
                cursor::expected(c, "a member name after '::'");
                e
            }
        },
        .LParen -> {
            let args = parse_args(c);
            let next = surface::Expr {
                span: surface::make_span(s, cursor::prev_end(c)),
                kind: surface::ExprKind::Call { callee: e, args }
            };
            parse_postfix(c, next)
        },
        .LBrack -> {
            let _ = cursor::advance(c);
            cursor::push_suppress(c);
            let low = if !cursor::is_kind(c, token::Kind::DotDot) && !cursor::is_kind(c, token::Kind::DotDotEq) {
                Some(parse_expr(c))
            } else {
                None
            };
            if cursor::is_kind(c, token::Kind::DotDot) || cursor::is_kind(c, token::Kind::DotDotEq) {
                let inclusive = cursor::is_kind(c, token::Kind::DotDotEq);
                let _ = cursor::advance(c);
                let high = if !cursor::is_kind(c, token::Kind::RBrack) {
                    Some(parse_expr(c))
                } else {
                    None
                };
                cursor::pop_suppress(c);
                let _ = cursor::expect(c, token::Kind::RBrack);
                let next = surface::Expr {
                    span: surface::make_span(s, cursor::prev_end(c)),
                    kind: surface::ExprKind::SliceExpr { recv: e, low, high, inclusive }
                };
                parse_postfix(c, next)
            } else {
                cursor::pop_suppress(c);
                let _ = cursor::expect(c, token::Kind::RBrack);
                let idx_expr = match low {
                    .Some(l) -> l,
                    .None -> surface::Expr { span: surface::make_span(s, s), kind: surface::ExprKind::Ident("?") }
                };
                let next = surface::Expr {
                    span: surface::make_span(s, cursor::prev_end(c)),
                    kind: surface::ExprKind::Index { recv: e, index: idx_expr }
                };
                parse_postfix(c, next)
            }
        },
        _ -> e
    }
}

fn parse_field_init(c: &mut cursor::Cursor) -> surface::FieldInit {
    let start = cursor::at(c).pos;
    let name = cursor::expect(c, token::Kind::Ident);
    let value = match cursor::accept(c, token::Kind::Colon) {
        .Some(_) -> Some(parse_expr(c)),
        .None -> None
    };
    surface::FieldInit { span: surface::make_span(start, cursor::prev_end(c)), name: name.lit, value }
}

fn parse_field_inits_loop(c: &mut cursor::Cursor, acc: Slice<surface::FieldInit>) -> Slice<surface::FieldInit> {
    if cursor::is_kind(c, token::Kind::RBrace) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let next = slice::append(acc, parse_field_init(c));
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_field_inits_loop(c, next),
            .None -> next
        }
    }
}

fn parse_field_block(c: &mut cursor::Cursor) -> Slice<surface::FieldInit> {
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let fields = parse_field_inits_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    fields
}

fn finish_constructor(c: &mut cursor::Cursor, start: Int, con: surface::ConPath) -> surface::Expr {
    if cursor::is_kind(c, token::Kind::LParen) {
        let args = parse_args(c);
        surface::Expr {
            span: surface::make_span(start, cursor::prev_end(c)),
            kind: surface::ExprKind::Constructor { con, args, fields: slice::empty(), is_record: false, has_parens: true }
        }
    } else if cursor::is_kind(c, token::Kind::LBrace) && !c.no_struct {
        let fields = parse_field_block(c);
        surface::Expr {
            span: surface::make_span(start, cursor::prev_end(c)),
            kind: surface::ExprKind::Constructor { con, args: slice::empty(), fields, is_record: true, has_parens: false }
        }
    } else {
        surface::Expr {
            span: surface::make_span(start, cursor::prev_end(c)),
            kind: surface::ExprKind::Constructor { con, args: slice::empty(), fields: slice::empty(), is_record: false, has_parens: false }
        }
    }
}

fn parse_constructor_atom(c: &mut cursor::Cursor, start: Int, module: Option<String>, name: token::Token) -> surface::Expr {
    let tn = surface::TypeName { span: surface::make_span(start, name.end), module, name: name.lit };
    if cursor::raw(c, 0).kind == token::Kind::LBrace && !c.no_struct {
        let fields = parse_field_block(c);
        surface::Expr {
            span: surface::make_span(start, cursor::prev_end(c)),
            kind: surface::ExprKind::RecordLit { ty: tn, fields }
        }
    } else if cursor::raw(c, 0).kind == token::Kind::ColonColon && cursor::raw(c, 1).kind == token::Kind::Uident {
        let _ = cursor::advance(c);
        let variant = cursor::advance(c);
        let con = surface::ConPath { span: surface::make_span(start, variant.end), ty: Some(tn), name: variant.lit, leading: false };
        finish_constructor(c, start, con)
    } else {
        match module {
            .None -> {
                let con = surface::ConPath { span: surface::make_span(start, name.end), ty: None, name: name.lit, leading: false };
                finish_constructor(c, start, con)
            },
            .Some(m) -> {
                let q = string::join([m, "::", name.lit], "");
                cursor::error_at(c, name.pos, string::join([
                    "`", q, "` names a type, not a value; construct it with `", q, " { … }` or `", q, "::Variant` (an imported type has no value-position reference or static member in v1)"
                ], ""));
                surface::Expr { span: surface::make_span(start, name.end), kind: surface::ExprKind::Ident("?") }
            }
        }
    }
}

fn parse_tuple_tail(c: &mut cursor::Cursor, acc: Slice<surface::Expr>) -> Slice<surface::Expr> {
    match cursor::accept(c, token::Kind::Comma) {
        .None -> acc,
        .Some(_) -> if cursor::is_kind(c, token::Kind::RParen) {
            acc
        } else {
            parse_tuple_tail(c, slice::append(acc, parse_expr(c)))
        }
    }
}

fn parse_paren_expr(c: &mut cursor::Cursor, start: Int) -> surface::Expr {
    let _ = cursor::expect(c, token::Kind::LParen);
    cursor::push_suppress(c);
    let out = match cursor::accept(c, token::Kind::RParen) {
        .Some(tok) -> surface::Expr {
            span: surface::make_span(start, tok.end),
            kind: surface::ExprKind::Literal { kind: surface::LitKind::LitUnit, lit: "()" }
        },
        .None -> {
            let first = parse_expr(c);
            match cursor::at(c).kind {
                .Colon -> {
                    let _ = cursor::advance(c);
                    let ty = types_pats::parse_type(c);
                    let _ = cursor::expect(c, token::Kind::RParen);
                    surface::Expr {
                        span: surface::make_span(start, cursor::prev_end(c)),
                        kind: surface::ExprKind::Ascription { x: first, ty }
                    }
                },
                .Comma -> {
                    let elems = parse_tuple_tail(c, [first]);
                    let _ = cursor::expect(c, token::Kind::RParen);
                    surface::Expr {
                        span: surface::make_span(start, cursor::prev_end(c)),
                        kind: surface::ExprKind::TupleLit(elems)
                    }
                },
                _ -> {
                    let _ = cursor::expect(c, token::Kind::RParen);
                    surface::Expr {
                        span: surface::make_span(start, cursor::prev_end(c)),
                        kind: surface::ExprKind::Paren(first)
                    }
                }
            }
        }
    };
    cursor::pop_suppress(c);
    out
}

fn parse_slice_lit_loop(c: &mut cursor::Cursor, acc: Slice<surface::Expr>) -> (Slice<surface::Expr>, Option<surface::Expr>) {
    if cursor::is_kind(c, token::Kind::RBrack) || cursor::is_kind(c, token::Kind::Eof) {
        (acc, None)
    } else {
        match cursor::accept(c, token::Kind::DotDot) {
            .Some(_) -> (acc, Some(parse_expr(c))),
            .None -> {
                let next = slice::append(acc, parse_expr(c));
                match cursor::accept(c, token::Kind::Comma) {
                    .Some(_) -> parse_slice_lit_loop(c, next),
                    .None -> (next, None)
                }
            }
        }
    }
}

fn parse_list_expr(c: &mut cursor::Cursor, start: Int) -> surface::Expr {
    let _ = cursor::expect(c, token::Kind::LBrack);
    cursor::push_suppress(c);
    let (elems, tail) = parse_slice_lit_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrack);
    surface::Expr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::ExprKind::SliceLit { elems, tail }
    }
}

fn parse_record_upd_fields(c: &mut cursor::Cursor, acc: Slice<surface::FieldInit>) -> Slice<surface::FieldInit> {
    match cursor::accept(c, token::Kind::Comma) {
        .None -> acc,
        .Some(_) -> if cursor::is_kind(c, token::Kind::RBrace) {
            acc
        } else {
            parse_record_upd_fields(c, slice::append(acc, parse_field_init(c)))
        }
    }
}

fn parse_record_upd(c: &mut cursor::Cursor, start: Int) -> surface::Expr {
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let _ = cursor::expect(c, token::Kind::DotDot);
    let base = parse_expr(c);
    let fields = parse_record_upd_fields(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    surface::Expr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::ExprKind::RecordUpd { base, fields }
    }
}

fn parse_if(c: &mut cursor::Cursor, start: Int) -> surface::Expr {
    let _ = cursor::expect(c, token::Kind::If);
    let head = match cursor::accept(c, token::Kind::Let) {
        .Some(_) -> {
            let pat = types_pats::parse_pattern(c);
            let _ = cursor::expect(c, token::Kind::Assign);
            let expr = parse_expr_no_struct(c);
            surface::IfHead::IfLet { pat, expr }
        },
        .None -> surface::IfHead::IfCond(parse_expr_no_struct(c))
    };
    let then_ = parse_block(c);
    let else_ = match cursor::accept(c, token::Kind::Else) {
        .None -> None,
        .Some(_) -> if cursor::is_kind(c, token::Kind::If) {
            Some(parse_if(c, cursor::at(c).pos))
        } else {
            let b = parse_block(c);
            Some(surface::Expr { span: b.span, kind: surface::ExprKind::BlockExpr(b) })
        }
    };
    surface::Expr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::ExprKind::IfExpr { head, then_, else_ }
    }
}

fn parse_arm(c: &mut cursor::Cursor) -> surface::MatchArm {
    let start = cursor::at(c).pos;
    let pat = types_pats::parse_pattern(c);
    let guard = match cursor::accept(c, token::Kind::If) {
        .Some(_) -> Some(parse_expr_no_struct(c)),
        .None -> None
    };
    let _ = cursor::expect(c, token::Kind::Arrow);
    let body = parse_expr(c);
    surface::MatchArm { span: surface::make_span(start, cursor::prev_end(c)), pat, guard, body }
}

fn parse_arms_loop(c: &mut cursor::Cursor, acc: Slice<surface::MatchArm>) -> Slice<surface::MatchArm> {
    if cursor::is_kind(c, token::Kind::RBrace) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let before = c.pos;
        let next = slice::append(acc, parse_arm(c));
        if c.panicking {
            cursor::sync(c, token::Kind::RBrace);
        };
        if cursor::is_kind(c, token::Kind::RBrace) {
            next
        } else {
            match cursor::accept(c, token::Kind::Comma) {
                .Some(_) -> {
                    c.panicking = false;
                    parse_arms_loop(c, next)
                },
                .None -> {
                    let _ = cursor::expect(c, token::Kind::Comma);
                    cursor::sync(c, token::Kind::RBrace);
                    if c.pos == before {
                        let _ = cursor::advance(c);
                    };
                    parse_arms_loop(c, next)
                }
            }
        }
    }
}

fn parse_match(c: &mut cursor::Cursor, start: Int) -> surface::Expr {
    let _ = cursor::expect(c, token::Kind::Match);
    let scrutinee = parse_expr_no_struct(c);
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let arms = parse_arms_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    surface::Expr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::ExprKind::MatchExpr { scrutinee, arms }
    }
}

fn parse_closure_params_loop(c: &mut cursor::Cursor, acc: Slice<surface::ClosureParam>) -> Slice<surface::ClosureParam> {
    if cursor::is_kind(c, token::Kind::Pipe) || cursor::is_kind(c, token::Kind::Eof) {
        acc
    } else {
        let cps = cursor::at(c).pos;
        let pat = types_pats::parse_pattern_primary(c);
        let ty = match cursor::accept(c, token::Kind::Colon) {
            .Some(_) -> Some(types_pats::parse_type(c)),
            .None -> None
        };
        let cp = surface::ClosureParam { span: surface::make_span(cps, cursor::prev_end(c)), pat, ty };
        let next = slice::append(acc, cp);
        match cursor::accept(c, token::Kind::Comma) {
            .Some(_) -> parse_closure_params_loop(c, next),
            .None -> next
        }
    }
}

fn parse_closure(c: &mut cursor::Cursor, start: Int) -> surface::Expr {
    let params = match cursor::accept(c, token::Kind::OrOr) {
        .Some(_) -> slice::empty(),
        .None -> {
            let _ = cursor::expect(c, token::Kind::Pipe);
            cursor::push_suppress(c);
            let ps = parse_closure_params_loop(c, slice::empty());
            cursor::pop_suppress(c);
            let _ = cursor::expect(c, token::Kind::Pipe);
            ps
        }
    };
    let (result, body) = match cursor::accept(c, token::Kind::Arrow) {
        .Some(_) -> {
            let rty = types_pats::parse_type(c);
            let b = parse_block(c);
            (Some(rty), surface::Expr { span: b.span, kind: surface::ExprKind::BlockExpr(b) })
        },
        .None -> (None, parse_bp(c, 0))
    };
    surface::Expr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::ExprKind::Closure { params, result, body }
    }
}

fn parse_downcast(c: &mut cursor::Cursor, start: Int) -> surface::Expr {
    let _ = cursor::expect(c, token::Kind::As);
    let _ = cursor::expect(c, token::Kind::Lt);
    let ty = types_pats::parse_type(c);
    cursor::close_angle(c);
    let _ = cursor::expect(c, token::Kind::LParen);
    let x = parse_expr(c);
    let _ = cursor::expect(c, token::Kind::RParen);
    surface::Expr {
        span: surface::make_span(start, cursor::prev_end(c)),
        kind: surface::ExprKind::Downcast { ty, x }
    }
}

fn parse_atom(c: &mut cursor::Cursor) -> surface::Expr {
    let start = cursor::at(c).pos;
    match cursor::at(c).kind {
        .IntLit | .FloatLit | .StringLit | .ByteLit -> {
            let t = cursor::advance(c);
            let k = option::or(cursor::lit_kind(t.kind), surface::LitKind::LitInt);
            surface::Expr { span: surface::make_span(start, t.end), kind: surface::ExprKind::Literal { kind: k, lit: t.lit } }
        },
        .True | .False -> {
            let t = cursor::advance(c);
            surface::Expr {
                span: surface::make_span(start, t.end),
                kind: surface::ExprKind::Literal { kind: surface::LitKind::LitBool, lit: token::kind_str(t.kind) }
            }
        },
        .Ident -> {
            if cursor::raw(c, 1).kind == token::Kind::ColonColon && cursor::raw(c, 2).kind == token::Kind::Uident {
                let module = cursor::advance(c);
                let _ = cursor::advance(c);
                let name = cursor::advance(c);
                parse_constructor_atom(c, start, Some(module.lit), name)
            } else {
                let t = cursor::advance(c);
                surface::Expr { span: surface::make_span(start, t.end), kind: surface::ExprKind::Ident(t.lit) }
            }
        },
        .SelfKw -> {
            let t = cursor::advance(c);
            surface::Expr { span: surface::make_span(start, t.end), kind: surface::ExprKind::Ident("self") }
        },
        .Uident -> {
            let name = cursor::advance(c);
            parse_constructor_atom(c, start, None, name)
        },
        .Dot -> {
            let _ = cursor::advance(c);
            let variant = cursor::expect(c, token::Kind::Uident);
            let con = surface::ConPath { span: surface::make_span(start, variant.end), ty: None, name: variant.lit, leading: true };
            finish_constructor(c, start, con)
        },
        .LParen -> parse_paren_expr(c, start),
        .LBrack -> parse_list_expr(c, start),
        .LBrace -> if cursor::raw(c, 1).kind == token::Kind::DotDot {
            parse_record_upd(c, start)
        } else {
            let b = parse_block(c);
            surface::Expr { span: b.span, kind: surface::ExprKind::BlockExpr(b) }
        },
        .If -> parse_if(c, start),
        .Match -> parse_match(c, start),
        .Unsafe -> {
            let _ = cursor::advance(c);
            let body = parse_block(c);
            surface::Expr { span: surface::make_span(start, cursor::prev_end(c)), kind: surface::ExprKind::UnsafeExpr(body) }
        },
        .As -> parse_downcast(c, start),
        _ -> {
            let t = cursor::at(c);
            if token::is_reserved(t.kind) {
                if !c.panicking {
                    cursor::error_at(c, t.pos, string::join([strconv::quote(token::kind_str(t.kind)), " is reserved for a future version of rei"], ""));
                    c.panicking = true;
                };
                let _ = cursor::advance(c);
            } else {
                let first_detect = !c.panicking;
                cursor::expected(c, "an expression");
                if first_detect {
                    let _ = cursor::advance(c);
                };
            };
            surface::Expr { span: surface::make_span(start, t.end), kind: surface::ExprKind::Ident("?") }
        }
    }
}

fn is_lvalue_chain(e: surface::Expr) -> Bool {
    match e.kind {
        .Ident(_) -> true,
        .FieldAccess { recv, name, path } -> !path && is_lvalue_chain(recv),
        .Index { recv, index } -> is_lvalue_chain(recv),
        _ -> false
    }
}

fn is_lvalue(e: surface::Expr) -> Bool {
    match e.kind {
        .Unary { op, mut_, x } -> op == surface::UnOp::Deref && is_lvalue_chain(x),
        _ -> is_lvalue_chain(e)
    }
}

fn parse_use_pats_tail(c: &mut cursor::Cursor, acc: Slice<surface::Pattern>) -> Slice<surface::Pattern> {
    match cursor::accept(c, token::Kind::Comma) {
        .Some(_) -> parse_use_pats_tail(c, slice::append(acc, types_pats::parse_pattern(c))),
        .None -> acc
    }
}

fn parse_stmt(c: &mut cursor::Cursor) -> surface::Stmt {
    let start = cursor::at(c).pos;
    match cursor::at(c).kind {
        .Let -> {
            let _ = cursor::expect(c, token::Kind::Let);
            let mut_ = match cursor::accept(c, token::Kind::Mut) {
                .Some(_) -> true,
                .None -> false
            };
            let pat = types_pats::parse_pattern(c);
            let ty = match cursor::accept(c, token::Kind::Colon) {
                .Some(_) -> Some(types_pats::parse_type(c)),
                .None -> None
            };
            let _ = cursor::expect(c, token::Kind::Assign);
            let init = parse_expr(c);
            surface::Stmt {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::StmtKind::LetStmt { mut_, pat, ty, init }
            }
        },
        .Use -> {
            let _ = cursor::expect(c, token::Kind::Use);
            let pats = parse_use_pats_tail(c, [types_pats::parse_pattern(c)]);
            let _ = cursor::expect(c, token::Kind::LArrow);
            let call = parse_expr(c);
            surface::Stmt {
                span: surface::make_span(start, cursor::prev_end(c)),
                kind: surface::StmtKind::UseStmt { pats, call }
            }
        },
        _ -> {
            let e = parse_expr(c);
            match cursor::assign_op(cursor::at(c).kind) {
                .Some(aop) -> {
                    let _ = cursor::advance(c);
                    let val = parse_expr(c);
                    if !is_lvalue(e) {
                        cursor::error_at(c, e.span.start, "the left side of `=` must be an assignable place");
                    };
                    surface::Stmt {
                        span: surface::make_span(start, cursor::prev_end(c)),
                        kind: surface::StmtKind::AssignStmt { lvalue: e, op: aop, value: val }
                    }
                },
                .None -> match e.kind {
                    .BlockExpr(b) -> if cursor::is_kind(c, token::Kind::Semi) {
                        surface::Stmt { span: b.span, kind: surface::StmtKind::ExprStmt(e) }
                    } else {
                        surface::Stmt { span: e.span, kind: surface::StmtKind::ExprStmt(e) }
                    },
                    _ -> surface::Stmt { span: e.span, kind: surface::StmtKind::ExprStmt(e) }
                }
            }
        }
    }
}

fn parse_block_loop(c: &mut cursor::Cursor, acc: Slice<surface::Stmt>) -> (Slice<surface::Stmt>, Bool) {
    if cursor::is_kind(c, token::Kind::RBrace) || cursor::is_kind(c, token::Kind::Eof) {
        (acc, false)
    } else {
        let before = c.pos;
        let stmt = parse_stmt(c);
        let next = slice::append(acc, stmt);
        if cursor::is_kind(c, token::Kind::RBrace) {
            let has_value = match stmt.kind {
                .ExprStmt(_) -> true,
                _ -> false
            };
            (next, has_value)
        } else if cursor::is_kind(c, token::Kind::Semi) {
            cursor::skip_semis(c);
            c.panicking = false;
            if cursor::is_kind(c, token::Kind::RBrace) {
                (next, false)
            } else {
                parse_block_loop(c, next)
            }
        } else {
            let _ = cursor::expect(c, token::Kind::Semi);
            cursor::sync_stmt(c);
            if c.pos == before {
                let _ = cursor::advance(c);
            };
            parse_block_loop(c, next)
        }
    }
}

pub fn parse_block(c: &mut cursor::Cursor) -> surface::Block {
    let start = cursor::at(c).pos;
    let _ = cursor::expect(c, token::Kind::LBrace);
    cursor::push_suppress(c);
    let (stmts, has_value) = parse_block_loop(c, slice::empty());
    cursor::pop_suppress(c);
    let _ = cursor::expect(c, token::Kind::RBrace);
    surface::Block { span: surface::make_span(start, cursor::prev_end(c)), stmts, has_value }
}
