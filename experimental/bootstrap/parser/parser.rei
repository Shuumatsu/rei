import "rei.bootstrap/astlib" as ast

fn span(start: ast::Pos, end: ast::Pos) -> ast::Span {
    ast::Span { start, end }
}

fn empty_pos() -> ast::Pos {
    ast::Pos { offset: 0, line: 1, col: 1 }
}

fn empty_span() -> ast::Span {
    let p = empty_pos();
    span(p, p)
}

fn error_at(token: ast::Token, expected: String) -> combinator::ParseError {
    combinator::ParseError { span: token.span, expected }
}

fn current(state: combinator::ParseState) -> Result<ast::Token, combinator::ParseError> {
    use parsed <- result::try(combinator::run(combinator::peek(), state));
    Ok(parsed.value)
}

fn take_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Token>, combinator::ParseError> {
    combinator::run(combinator::take(), state)
}

fn expect_state(kind: ast::TokenKind, state: combinator::ParseState) -> Result<combinator::Parsed<ast::Token>, combinator::ParseError> {
    combinator::run(combinator::token(kind), state)
}

fn is_separator(kind: ast::TokenKind) -> Bool {
    match kind {
        .Newline | .Semi -> true,
        _ -> false
    }
}

fn is_assign(kind: ast::TokenKind) -> Bool {
    match kind {
        .Assign | .PlusEq | .MinusEq | .StarEq | .SlashEq | .PercentEq | .AmpEq | .PipeEq | .CaretEq | .ShiftLeftEq | .ShiftRightEq -> true,
        _ -> false
    }
}

fn is_comparison(kind: ast::TokenKind) -> Bool {
    match kind {
        .EqEq | .NotEq | .Lt | .Gt | .LessEq | .GreaterEq -> true,
        _ -> false
    }
}

fn infix_bp(kind: ast::TokenKind) -> Int {
    match kind {
        .PipeGt -> 10,
        .OrOr -> 20,
        .AndAnd -> 30,
        .EqEq | .NotEq | .Lt | .Gt | .LessEq | .GreaterEq -> 40,
        .Pipe -> 50,
        .Caret -> 60,
        .Amp -> 70,
        .ShiftLeft | .ShiftRight -> 80,
        .Plus | .Minus -> 90,
        .Star | .Slash | .Percent -> 100,
        _ -> 0
    }
}

fn skip_soft_state(state: combinator::ParseState) -> Result<combinator::Parsed<Unit>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Newline -> {
            use next <- result::try(take_state(state));
            skip_soft_state(next.state)
        },
        _ -> Ok(combinator::Parsed { value: (), state })
    }
}

fn skip_separators_state(state: combinator::ParseState) -> Result<combinator::Parsed<Unit>, combinator::ParseError> {
    use token <- result::try(current(state));
    if is_separator(token.kind) {
        use next <- result::try(take_state(state));
        skip_separators_state(next.state)
    } else {
        Ok(combinator::Parsed { value: (), state })
    }
}

fn require_separator_state(state: combinator::ParseState) -> Result<combinator::Parsed<Unit>, combinator::ParseError> {
    use token <- result::try(current(state));
    if is_separator(token.kind) {
        skip_separators_state(state)
    } else {
        Err(error_at(token, "statement separator"))
    }
}

fn advance_pos(p: ast::Pos, amount: Int) -> ast::Pos {
    ast::Pos { offset: p.offset + amount, line: p.line, col: p.col + amount }
}

fn split_token(token: ast::Token, kind: ast::TokenKind, start_offset: Int) -> ast::Token {
    let start = advance_pos(token.span.start, start_offset);
    ast::Token {
        kind,
        lit: "",
        span: span(start, token.span.end)
    }
}

fn close_angle_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Token>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Gt -> take_state(state),
        .ShiftRight -> {
            use consumed <- result::try(take_state(state));
            let first = ast::Token {
                kind: ast::TokenKind::Gt,
                lit: "",
                span: span(token.span.start, advance_pos(token.span.start, 1))
            };
            let next = combinator::ParseState {
                tokens: consumed.state.tokens,
                index: consumed.state.index,
                pending: Some(split_token(token, ast::TokenKind::Gt, 1)),
                step: consumed.state.step
            };
            Ok(combinator::Parsed { value: first, state: next })
        },
        .GreaterEq -> {
            use consumed <- result::try(take_state(state));
            let first = ast::Token {
                kind: ast::TokenKind::Gt,
                lit: "",
                span: span(token.span.start, advance_pos(token.span.start, 1))
            };
            let next = combinator::ParseState {
                tokens: consumed.state.tokens,
                index: consumed.state.index,
                pending: Some(split_token(token, ast::TokenKind::Assign, 1)),
                step: consumed.state.step
            };
            Ok(combinator::Parsed { value: first, state: next })
        },
        .ShiftRightEq -> {
            use consumed <- result::try(take_state(state));
            let first = ast::Token {
                kind: ast::TokenKind::Gt,
                lit: "",
                span: span(token.span.start, advance_pos(token.span.start, 1))
            };
            let next = combinator::ParseState {
                tokens: consumed.state.tokens,
                index: consumed.state.index,
                pending: Some(split_token(token, ast::TokenKind::GreaterEq, 1)),
                step: consumed.state.step
            };
            Ok(combinator::Parsed { value: first, state: next })
        },
        _ -> Err(error_at(token, ">"))
    }
}

fn lower_ident_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Token>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Ident -> take_state(state),
        _ -> Err(error_at(token, "lowercase identifier"))
    }
}

fn upper_ident_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Token>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .UpperIdent -> take_state(state),
        _ -> Err(error_at(token, "uppercase identifier"))
    }
}

fn parse_type_args_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::TypeExpr>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .Gt | .ShiftRight | .GreaterEq | .ShiftRightEq -> {
            use close <- result::try(close_angle_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::TypeExpr>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_type_state(soft.state));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_type_args_state(comma.state));
                    Ok(combinator::Parsed {
                        value: [first.value, ..rest.value],
                        state: rest.state
                    })
                },
                .Gt | .ShiftRight | .GreaterEq | .ShiftRightEq -> {
                    use close <- result::try(close_angle_state(after.state));
                    Ok(combinator::Parsed {
                        value: [first.value],
                        state: close.state
                    })
                },
                _ -> Err(error_at(next, ", or >"))
            }
        }
    }
}

fn finish_named_type(module: Option<String>, name: ast::Token, state: combinator::ParseState) -> Result<combinator::Parsed<ast::TypeExpr>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Lt -> {
            use open <- result::try(take_state(state));
            use args <- result::try(parse_type_args_state(open.state));
            Ok(combinator::Parsed {
                value: ast::TypeExpr {
                    span: span(name.span.start, if slice::len(args.value) == 0 {
                        name.span.end
                    } else {
                        args.value[slice::len(args.value) - 1].span.end
                    }),
                    kind: ast::TypeKind::NamedType {
                        module,
                        name: name.lit,
                        args: args.value
                    }
                },
                state: args.state
            })
        },
        _ -> Ok(combinator::Parsed {
            value: ast::TypeExpr {
                span: name.span,
                kind: ast::TypeKind::NamedType {
                    module,
                    name: name.lit,
                    args: ([] : Slice<ast::TypeExpr>)
                }
            },
            state
        })
    }
}

fn parse_type_list_state(state: combinator::ParseState, closing: ast::TokenKind) -> Result<combinator::Parsed<Slice<ast::TypeExpr>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    if token.kind == closing {
        use close <- result::try(take_state(soft.state));
        Ok(combinator::Parsed { value: ([] : Slice<ast::TypeExpr>), state: close.state })
    } else {
        use first <- result::try(parse_type_state(soft.state));
        use after <- result::try(skip_soft_state(first.state));
        use next <- result::try(current(after.state));
        match next.kind {
            .Comma -> {
                use comma <- result::try(take_state(after.state));
                use rest <- result::try(parse_type_list_state(comma.state, closing));
                Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
            },
            _ -> if next.kind == closing {
                use close <- result::try(take_state(after.state));
                Ok(combinator::Parsed { value: [first.value], state: close.state })
            } else {
                Err(error_at(next, ", or closing delimiter"))
            }
        }
    }
}

fn parse_type_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::TypeExpr>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Amp -> {
            use amp <- result::try(take_state(state));
            use next <- result::try(current(amp.state));
            let mutable = match next.kind {
                .Mut -> true,
                _ -> false
            };
            let elem_state = if mutable {
                match take_state(amp.state) {
                    .Ok(parsed) -> parsed.state,
                    .Err(_) -> amp.state
                }
            } else {
                amp.state
            };
            use elem <- result::try(parse_type_state(elem_state));
            Ok(combinator::Parsed {
                value: ast::TypeExpr {
                    span: span(token.span.start, elem.value.span.end),
                    kind: ast::TypeKind::RefType { mutable, elem: elem.value }
                },
                state: elem.state
            })
        },
        .Fn -> {
            use fn_token <- result::try(take_state(state));
            use open <- result::try(expect_state(ast::TokenKind::LParen, fn_token.state));
            use params <- result::try(parse_type_list_state(open.state, ast::TokenKind::RParen));
            use arrow <- result::try(expect_state(ast::TokenKind::Arrow, params.state));
            use result_type <- result::try(parse_type_state(arrow.state));
            Ok(combinator::Parsed {
                value: ast::TypeExpr {
                    span: span(token.span.start, result_type.value.span.end),
                    kind: ast::TypeKind::FnType {
                        params: params.value,
                        result: result_type.value
                    }
                },
                state: result_type.state
            })
        },
        .LParen -> {
            use open <- result::try(take_state(state));
            use soft <- result::try(skip_soft_state(open.state));
            use first <- result::try(parse_type_state(soft.state));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .RParen -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: first.value, state: close.state })
                },
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_type_list_state(comma.state, ast::TokenKind::RParen));
                    let elems = [first.value, ..rest.value];
                    Ok(combinator::Parsed {
                        value: ast::TypeExpr {
                            span: span(token.span.start, match current(rest.state) {
                                .Ok(t) -> t.span.start,
                                .Err(_) -> first.value.span.end
                            }),
                            kind: ast::TypeKind::TupleType(elems)
                        },
                        state: rest.state
                    })
                },
                _ -> Err(error_at(next, ") or ,"))
            }
        },
        .UpperIdent -> {
            use name <- result::try(take_state(state));
            finish_named_type(None, name.value, name.state)
        },
        .Ident -> {
            use first <- result::try(take_state(state));
            use next <- result::try(current(first.state));
            match next.kind {
                .Dot -> {
                    use dot <- result::try(take_state(first.state));
                    use name <- result::try(upper_ident_state(dot.state));
                    finish_named_type(Some(first.value.lit), name.value, name.state)
                },
                _ -> Ok(combinator::Parsed {
                    value: ast::TypeExpr {
                        span: first.value.span,
                        kind: ast::TypeKind::VarType(first.value.lit)
                    },
                    state: first.state
                })
            }
        },
        _ -> Err(error_at(token, "type"))
    }
}

fn parse_type() -> combinator::Parser<ast::TypeExpr> {
    |state| parse_type_state(state)
}

fn parse_type_params_tail(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<String>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .Gt | .ShiftRight | .GreaterEq | .ShiftRightEq -> {
            use close <- result::try(close_angle_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<String>), state: close.state })
        },
        _ -> {
            use name <- result::try(lower_ident_state(soft.state));
            use after <- result::try(skip_soft_state(name.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_type_params_tail(comma.state));
                    Ok(combinator::Parsed { value: [name.value.lit, ..rest.value], state: rest.state })
                },
                .Gt | .ShiftRight | .GreaterEq | .ShiftRightEq -> {
                    use close <- result::try(close_angle_state(after.state));
                    Ok(combinator::Parsed { value: [name.value.lit], state: close.state })
                },
                _ -> Err(error_at(next, ", or >"))
            }
        }
    }
}

fn parse_opt_type_params_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<String>>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Lt -> {
            use open <- result::try(take_state(state));
            parse_type_params_tail(open.state)
        },
        _ -> Ok(combinator::Parsed { value: ([] : Slice<String>), state })
    }
}

fn parse_param_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Param>, combinator::ParseError> {
    use name <- result::try(lower_ident_state(state));
    use colon <- result::try(expect_state(ast::TokenKind::Colon, name.state));
    use ty <- result::try(parse_type_state(colon.state));
    Ok(combinator::Parsed {
        value: ast::Param {
            span: span(name.value.span.start, ty.value.span.end),
            name: name.value.lit,
            ty: ty.value
        },
        state: ty.state
    })
}

fn parse_params_tail(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Param>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RParen -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::Param>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_param_state(soft.state));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_params_tail(comma.state));
                    Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
                },
                .RParen -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: [first.value], state: close.state })
                },
                _ -> Err(error_at(next, ", or )"))
            }
        }
    }
}

fn parse_param_list_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Param>>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LParen, state));
    parse_params_tail(open.state)
}

fn parse_constraint_list_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::TypeExpr>>, combinator::ParseError> {
    use first <- result::try(parse_type_state(state));
    use token <- result::try(current(first.state));
    match token.kind {
        .Plus -> {
            use plus <- result::try(take_state(first.state));
            use rest <- result::try(parse_constraint_list_state(plus.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        },
        _ -> Ok(combinator::Parsed { value: [first.value], state: first.state })
    }
}

fn parse_bound_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Bound>, combinator::ParseError> {
    use name <- result::try(lower_ident_state(state));
    use colon <- result::try(expect_state(ast::TokenKind::Colon, name.state));
    use constraints <- result::try(parse_constraint_list_state(colon.state));
    let end = if slice::len(constraints.value) == 0 {
        name.value.span.end
    } else {
        constraints.value[slice::len(constraints.value) - 1].span.end
    };
    Ok(combinator::Parsed {
        value: ast::Bound {
            span: span(name.value.span.start, end),
            tyvar: name.value.lit,
            constraints: constraints.value
        },
        state: constraints.state
    })
}

fn parse_bounds_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Bound>>, combinator::ParseError> {
    use first <- result::try(parse_bound_state(state));
    use token <- result::try(current(first.state));
    match token.kind {
        .Comma -> {
            use comma <- result::try(take_state(first.state));
            use rest <- result::try(parse_bounds_tail_state(comma.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        },
        _ -> Ok(combinator::Parsed { value: [first.value], state: first.state })
    }
}

fn parse_opt_bounds_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Bound>>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Where -> {
            use where_token <- result::try(take_state(state));
            parse_bounds_tail_state(where_token.state)
        },
        _ -> Ok(combinator::Parsed { value: ([] : Slice<ast::Bound>), state })
    }
}

fn parse_field_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Field>, combinator::ParseError> {
    use name <- result::try(lower_ident_state(state));
    use colon <- result::try(expect_state(ast::TokenKind::Colon, name.state));
    use ty <- result::try(parse_type_state(colon.state));
    Ok(combinator::Parsed {
        value: ast::Field {
            span: span(name.value.span.start, ty.value.span.end),
            name: name.value.lit,
            ty: ty.value
        },
        state: ty.state
    })
}

fn parse_fields_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Field>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBrace -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::Field>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_field_state(soft.state));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_fields_tail_state(comma.state));
                    Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
                },
                .RBrace -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: [first.value], state: close.state })
                },
                _ -> Err(error_at(next, ", or }"))
            }
        }
    }
}

fn parse_record_fields_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Field>>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LBrace, state));
    parse_fields_tail_state(open.state)
}

fn parse_variant_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Variant>, combinator::ParseError> {
    use name <- result::try(upper_ident_state(state));
    use token <- result::try(current(name.state));
    match token.kind {
        .LParen -> {
            use open <- result::try(take_state(name.state));
            use types <- result::try(parse_type_list_state(open.state, ast::TokenKind::RParen));
            let fields = slice::map(types.value, |ty| ast::Field {
                span: ty.span,
                name: "",
                ty
            });
            Ok(combinator::Parsed {
                value: ast::Variant {
                    span: span(name.value.span.start, if slice::len(types.value) == 0 {
                        name.value.span.end
                    } else {
                        types.value[slice::len(types.value) - 1].span.end
                    }),
                    name: name.value.lit,
                    fields,
                    is_record: false
                },
                state: types.state
            })
        },
        .LBrace -> {
            use fields <- result::try(parse_record_fields_state(name.state));
            Ok(combinator::Parsed {
                value: ast::Variant {
                    span: span(name.value.span.start, if slice::len(fields.value) == 0 {
                        name.value.span.end
                    } else {
                        fields.value[slice::len(fields.value) - 1].span.end
                    }),
                    name: name.value.lit,
                    fields: fields.value,
                    is_record: true
                },
                state: fields.state
            })
        },
        _ -> Ok(combinator::Parsed {
            value: ast::Variant {
                span: name.value.span,
                name: name.value.lit,
                fields: ([] : Slice<ast::Field>),
                is_record: false
            },
            state: name.state
        })
    }
}

fn parse_variants_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Variant>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .Pipe -> {
            use pipe <- result::try(take_state(soft.state));
            use variant <- result::try(parse_variant_state(pipe.state));
            use rest <- result::try(parse_variants_tail_state(variant.state));
            Ok(combinator::Parsed { value: [variant.value, ..rest.value], state: rest.state })
        },
        _ -> Ok(combinator::Parsed { value: ([] : Slice<ast::Variant>), state: soft.state })
    }
}

fn parse_sum_body_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::TypeBody>, combinator::ParseError> {
    use token <- result::try(current(state));
    let first_state = match token.kind {
        .Pipe -> match take_state(state) {
            .Ok(parsed) -> parsed.state,
            .Err(_) -> state
        },
        _ -> state
    };
    use first <- result::try(parse_variant_state(first_state));
    use rest <- result::try(parse_variants_tail_state(first.state));
    let variants = [first.value, ..rest.value];
    Ok(combinator::Parsed {
        value: ast::TypeBody {
            span: span(first.value.span.start, variants[slice::len(variants) - 1].span.end),
            kind: ast::TypeBodyKind::SumBody(variants)
        },
        state: rest.state
    })
}

fn parse_derives_names_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<String>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RParen -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<String>), state: close.state })
        },
        _ -> {
            use name <- result::try(upper_ident_state(soft.state));
            use next <- result::try(current(name.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(name.state));
                    use rest <- result::try(parse_derives_names_state(comma.state));
                    Ok(combinator::Parsed { value: [name.value.lit, ..rest.value], state: rest.state })
                },
                .RParen -> {
                    use close <- result::try(take_state(name.state));
                    Ok(combinator::Parsed { value: [name.value.lit], state: close.state })
                },
                _ -> Err(error_at(next, ", or )"))
            }
        }
    }
}

fn parse_opt_derives_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<String>>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Derive -> {
            use derive_token <- result::try(take_state(state));
            use open <- result::try(expect_state(ast::TokenKind::LParen, derive_token.state));
            parse_derives_names_state(open.state)
        },
        _ -> Ok(combinator::Parsed { value: ([] : Slice<String>), state })
    }
}

fn looks_like_sum_state(state: combinator::ParseState) -> Result<Bool, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Pipe -> Ok(true),
        .UpperIdent -> {
            use name <- result::try(take_state(state));
            use next <- result::try(current(name.state));
            match next.kind {
                .Pipe | .LParen | .LBrace -> Ok(true),
                .Newline -> {
                    use soft <- result::try(skip_soft_state(name.state));
                    use after <- result::try(current(soft.state));
                    match after.kind {
                        .Pipe -> Ok(true),
                        _ -> Ok(false)
                    }
                },
                _ -> Ok(false)
            }
        },
        _ -> Ok(false)
    }
}

fn parse_type_decl_state(is_pub: Bool, start: ast::Token, state: combinator::ParseState) -> Result<combinator::Parsed<ast::Decl>, combinator::ParseError> {
    use name <- result::try(upper_ident_state(state));
    use params <- result::try(parse_opt_type_params_state(name.state));
    use bounds <- result::try(parse_opt_bounds_state(params.state));
    use assign <- result::try(expect_state(ast::TokenKind::Assign, bounds.state));
    use soft <- result::try(skip_soft_state(assign.state));
    use next <- result::try(current(soft.state));
    let body_result = match next.kind {
        .LBrace -> match parse_record_fields_state(soft.state) {
            .Ok(fields) -> Ok(combinator::Parsed {
                value: ast::TypeBody {
                    span: span(next.span.start, if slice::len(fields.value) == 0 {
                        next.span.end
                    } else {
                        fields.value[slice::len(fields.value) - 1].span.end
                    }),
                    kind: ast::TypeBodyKind::RecordBody(fields.value)
                },
                state: fields.state
            }),
            .Err(error) -> Err(error)
        },
        _ -> {
            use is_sum <- result::try(looks_like_sum_state(soft.state));
            if is_sum {
                parse_sum_body_state(soft.state)
            } else {
                match parse_type_state(soft.state) {
                .Err(error) -> Err(error),
                .Ok(ty) -> Ok(combinator::Parsed {
                    value: ast::TypeBody {
                        span: ty.value.span,
                        kind: ast::TypeBodyKind::AliasBody(ty.value)
                    },
                    state: ty.state
                })
            }
            }
        }
    };
    use body <- result::try(body_result);
    use derives <- result::try(parse_opt_derives_state(body.state));
    let decl_span = span(start.span.start, body.value.span.end);
    Ok(combinator::Parsed {
        value: ast::Decl {
            span: decl_span,
            kind: ast::DeclKind::TypeDecl {
                is_pub,
                name: name.value.lit,
                params: params.value,
                bounds: bounds.value,
                body: body.value,
                derives: derives.value
            }
        },
        state: derives.state
    })
}

fn parse_using_decl_state(is_pub: Bool, start: ast::Token, state: combinator::ParseState) -> Result<combinator::Parsed<ast::Decl>, combinator::ParseError> {
    use name <- result::try(upper_ident_state(state));
    use params <- result::try(parse_opt_type_params_state(name.state));
    use assign <- result::try(expect_state(ast::TokenKind::Assign, params.state));
    use target <- result::try(parse_type_state(assign.state));
    Ok(combinator::Parsed {
        value: ast::Decl {
            span: span(start.span.start, target.value.span.end),
            kind: ast::DeclKind::UsingDecl {
                is_pub,
                name: name.value.lit,
                params: params.value,
                target: target.value
            }
        },
        state: target.state
    })
}

fn parse_receiver_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Receiver>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .SelfKw -> {
            use self_token <- result::try(take_state(state));
            Ok(combinator::Parsed { value: ast::Receiver::RecvValue, state: self_token.state })
        },
        .Amp -> {
            use amp <- result::try(take_state(state));
            use next <- result::try(current(amp.state));
            match next.kind {
                .Mut -> {
                    use mut_token <- result::try(take_state(amp.state));
                    use self_token <- result::try(expect_state(ast::TokenKind::SelfKw, mut_token.state));
                    Ok(combinator::Parsed { value: ast::Receiver::RecvRefMut, state: self_token.state })
                },
                .SelfKw -> {
                    use self_token <- result::try(take_state(amp.state));
                    Ok(combinator::Parsed { value: ast::Receiver::RecvRef, state: self_token.state })
                },
                _ -> Err(error_at(next, "self or mut self"))
            }
        },
        _ -> Err(error_at(token, "receiver"))
    }
}

fn parse_method_params_after_receiver_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Param>>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .RParen -> {
            use close <- result::try(take_state(state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::Param>), state: close.state })
        },
        .Comma -> {
            use comma <- result::try(take_state(state));
            parse_params_tail(comma.state)
        },
        _ -> Err(error_at(token, ", or )"))
    }
}

fn parse_method_sig_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::MethodSig>, combinator::ParseError> {
    use fn_token <- result::try(expect_state(ast::TokenKind::Fn, state));
    use name <- result::try(lower_ident_state(fn_token.state));
    use open <- result::try(expect_state(ast::TokenKind::LParen, name.state));
    use recv <- result::try(parse_receiver_state(open.state));
    use params <- result::try(parse_method_params_after_receiver_state(recv.state));
    use arrow <- result::try(expect_state(ast::TokenKind::Arrow, params.state));
    use result_type <- result::try(parse_type_state(arrow.state));
    Ok(combinator::Parsed {
        value: ast::MethodSig {
            span: span(fn_token.value.span.start, result_type.value.span.end),
            name: name.value.lit,
            recv: recv.value,
            params: params.value,
            result: result_type.value
        },
        state: result_type.state
    })
}

fn parse_method_sigs_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::MethodSig>>, combinator::ParseError> {
    use soft <- result::try(skip_separators_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBrace -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::MethodSig>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_method_sig_state(soft.state));
            use rest <- result::try(parse_method_sigs_state(first.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        }
    }
}

fn parse_embeds_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::TypeExpr>>, combinator::ParseError> {
    use first <- result::try(parse_type_state(state));
    use token <- result::try(current(first.state));
    match token.kind {
        .Plus -> {
            use plus <- result::try(take_state(first.state));
            use rest <- result::try(parse_embeds_tail_state(plus.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        },
        _ -> Ok(combinator::Parsed { value: [first.value], state: first.state })
    }
}

fn parse_interface_decl_state(is_pub: Bool, start: ast::Token, state: combinator::ParseState) -> Result<combinator::Parsed<ast::Decl>, combinator::ParseError> {
    use name <- result::try(upper_ident_state(state));
    use params <- result::try(parse_opt_type_params_state(name.state));
    use token <- result::try(current(params.state));
    let embeds_result = match token.kind {
        .Colon -> match take_state(params.state) {
            .Err(error) -> Err(error),
            .Ok(colon) -> parse_embeds_tail_state(colon.state)
        },
        _ -> Ok(combinator::Parsed {
            value: ([] : Slice<ast::TypeExpr>),
            state: params.state
        })
    };
    use embeds <- result::try(embeds_result);
    use open <- result::try(expect_state(ast::TokenKind::LBrace, embeds.state));
    use methods <- result::try(parse_method_sigs_state(open.state));
    Ok(combinator::Parsed {
        value: ast::Decl {
            span: span(start.span.start, name.value.span.end),
            kind: ast::DeclKind::InterfaceDecl {
                is_pub,
                name: name.value.lit,
                params: params.value,
                embeds: embeds.value,
                methods: methods.value
            }
        },
        state: methods.state
    })
}

fn parse_type_name_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::TypeName>, combinator::ParseError> {
    use first <- result::try(current(state));
    match first.kind {
        .UpperIdent -> {
            use name <- result::try(take_state(state));
            Ok(combinator::Parsed {
                value: ast::TypeName { span: name.value.span, module: None, name: name.value.lit },
                state: name.state
            })
        },
        .Ident -> {
            use module <- result::try(take_state(state));
            use dot <- result::try(expect_state(ast::TokenKind::Dot, module.state));
            use name <- result::try(upper_ident_state(dot.state));
            Ok(combinator::Parsed {
                value: ast::TypeName {
                    span: span(module.value.span.start, name.value.span.end),
                    module: Some(module.value.lit),
                    name: name.value.lit
                },
                state: name.state
            })
        },
        _ -> Err(error_at(first, "type name"))
    }
}

fn parse_method_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Method>, combinator::ParseError> {
    use first <- result::try(current(state));
    let is_pub = match first.kind {
        .Pub -> true,
        _ -> false
    };
    let fn_state = if is_pub {
        match take_state(state) {
            .Ok(parsed) -> parsed.state,
            .Err(_) -> state
        }
    } else {
        state
    };
    use fn_token <- result::try(expect_state(ast::TokenKind::Fn, fn_state));
    use name <- result::try(lower_ident_state(fn_token.state));
    use open <- result::try(expect_state(ast::TokenKind::LParen, name.state));
    use recv <- result::try(parse_receiver_state(open.state));
    use params <- result::try(parse_method_params_after_receiver_state(recv.state));
    use arrow <- result::try(expect_state(ast::TokenKind::Arrow, params.state));
    use result_type <- result::try(parse_type_state(arrow.state));
    use body <- result::try(parse_block_state(result_type.state));
    Ok(combinator::Parsed {
        value: ast::Method {
            span: span(first.span.start, body.value.span.end),
            is_pub,
            name: name.value.lit,
            recv: recv.value,
            params: params.value,
            result: result_type.value,
            body: body.value
        },
        state: body.state
    })
}

fn parse_methods_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Method>>, combinator::ParseError> {
    use soft <- result::try(skip_separators_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBrace -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::Method>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_method_state(soft.state));
            use rest <- result::try(parse_methods_state(first.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        }
    }
}

fn parse_impl_decl_state(start: ast::Token, state: combinator::ParseState) -> Result<combinator::Parsed<ast::Decl>, combinator::ParseError> {
    use ty <- result::try(parse_type_name_state(state));
    use params <- result::try(parse_opt_type_params_state(ty.state));
    use open <- result::try(expect_state(ast::TokenKind::LBrace, params.state));
    use methods <- result::try(parse_methods_state(open.state));
    Ok(combinator::Parsed {
        value: ast::Decl {
            span: span(start.span.start, ty.value.span.end),
            kind: ast::DeclKind::ImplDecl {
                ty: ty.value,
                params: params.value,
                methods: methods.value
            }
        },
        state: methods.state
    })
}

fn parse_fn_decl_state(is_pub: Bool, start: ast::Token, state: combinator::ParseState) -> Result<combinator::Parsed<ast::Decl>, combinator::ParseError> {
    use name <- result::try(lower_ident_state(state));
    use params <- result::try(parse_param_list_state(name.state));
    use arrow <- result::try(expect_state(ast::TokenKind::Arrow, params.state));
    use result_type <- result::try(parse_type_state(arrow.state));
    use bounds <- result::try(parse_opt_bounds_state(result_type.state));
    use body <- result::try(parse_block_state(bounds.state));
    Ok(combinator::Parsed {
        value: ast::Decl {
            span: span(start.span.start, body.value.span.end),
            kind: ast::DeclKind::FnDecl {
                is_pub,
                name: name.value.lit,
                params: params.value,
                result: result_type.value,
                bounds: bounds.value,
                body: body.value
            }
        },
        state: body.state
    })
}

fn parse_decl_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Decl>, combinator::ParseError> {
    use first <- result::try(current(state));
    let is_pub = match first.kind {
        .Pub -> true,
        _ -> false
    };
    let start_state = if is_pub {
        match take_state(state) {
            .Ok(parsed) -> parsed.state,
            .Err(_) -> state
        }
    } else {
        state
    };
    use keyword <- result::try(current(start_state));
    use consumed <- result::try(take_state(start_state));
    match keyword.kind {
        .Fn -> parse_fn_decl_state(is_pub, first, consumed.state),
        .TypeKw -> parse_type_decl_state(is_pub, first, consumed.state),
        .Using -> parse_using_decl_state(is_pub, first, consumed.state),
        .Interface -> parse_interface_decl_state(is_pub, first, consumed.state),
        .Impl -> if is_pub {
            Err(error_at(first, "impl cannot be pub"))
        } else {
            parse_impl_decl_state(first, consumed.state)
        },
        _ -> Err(error_at(keyword, "declaration"))
    }
}

fn parse_import_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::ImportDecl>, combinator::ParseError> {
    use keyword <- result::try(expect_state(ast::TokenKind::Import, state));
    use path <- result::try(expect_state(ast::TokenKind::StringLit, keyword.state));
    use next <- result::try(current(path.state));
    match next.kind {
        .As -> {
            use as_token <- result::try(take_state(path.state));
            use alias <- result::try(lower_ident_state(as_token.state));
            Ok(combinator::Parsed {
                value: ast::ImportDecl {
                    span: span(keyword.value.span.start, alias.value.span.end),
                    path: path.value.lit,
                    alias: Some(alias.value.lit)
                },
                state: alias.state
            })
        },
        _ -> Ok(combinator::Parsed {
            value: ast::ImportDecl {
                span: span(keyword.value.span.start, path.value.span.end),
                path: path.value.lit,
                alias: None
            },
            state: path.state
        })
    }
}

fn parse_imports_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::ImportDecl>>, combinator::ParseError> {
    use soft <- result::try(skip_separators_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .Import -> {
            use first <- result::try(parse_import_state(soft.state));
            use separated <- result::try(require_separator_state(first.state));
            use rest <- result::try(parse_imports_state(separated.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        },
        _ -> Ok(combinator::Parsed { value: ([] : Slice<ast::ImportDecl>), state: soft.state })
    }
}

fn parse_decls_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Decl>>, combinator::ParseError> {
    use soft <- result::try(skip_separators_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .Eof -> Ok(combinator::Parsed { value: ([] : Slice<ast::Decl>), state: soft.state }),
        _ -> {
            use first <- result::try(parse_decl_state(soft.state));
            use after <- result::try(skip_separators_state(first.state));
            use rest <- result::try(parse_decls_state(after.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        }
    }
}

fn parse_pattern_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Pattern>, combinator::ParseError> {
    use first <- result::try(parse_pattern_primary_state(state));
    use token <- result::try(current(first.state));
    match token.kind {
        .Pipe -> {
            use pipe <- result::try(take_state(first.state));
            use rest <- result::try(parse_pattern_state(pipe.state));
            let alts = match rest.value.kind {
                .OrPat(xs) -> [first.value, ..xs],
                _ -> [first.value, rest.value]
            };
            Ok(combinator::Parsed {
                value: ast::Pattern {
                    span: span(first.value.span.start, rest.value.span.end),
                    kind: ast::PatternKind::OrPat(alts)
                },
                state: rest.state
            })
        },
        _ -> Ok(first)
    }
}

fn parse_tuple_pattern_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Pattern>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LParen, state));
    use first <- result::try(parse_pattern_state(open.state));
    use next <- result::try(current(first.state));
    match next.kind {
        .Comma -> {
            use comma <- result::try(take_state(first.state));
            use rest <- result::try(parse_pattern_args_tail_state(comma.state));
            Ok(combinator::Parsed {
                value: ast::Pattern {
                    span: span(open.value.span.start, first.value.span.end),
                    kind: ast::PatternKind::TuplePat([first.value, ..rest.value])
                },
                state: rest.state
            })
        },
        .RParen -> {
            use close <- result::try(take_state(first.state));
            Ok(combinator::Parsed { value: first.value, state: close.state })
        },
        _ -> Err(error_at(next, ", or )"))
    }
}

fn parse_record_pattern_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Pattern>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LBrace, state));
    use fields <- result::try(parse_field_pats_tail_state(open.state));
    Ok(combinator::Parsed {
        value: ast::Pattern {
            span: span(open.value.span.start, if slice::len(fields.value) == 0 {
                open.value.span.end
            } else {
                fields.value[slice::len(fields.value) - 1].span.end
            }),
            kind: ast::PatternKind::RecordPat(fields.value)
        },
        state: fields.state
    })
}

fn parse_list_patterns_state(state: combinator::ParseState) -> Result<combinator::Parsed<(Slice<ast::Pattern>, Option<String>)>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBracket -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: (([] : Slice<ast::Pattern>), None), state: close.state })
        },
        .DotDot -> {
            use dots <- result::try(take_state(soft.state));
            use rest <- result::try(lower_ident_state(dots.state));
            use close <- result::try(expect_state(ast::TokenKind::RBracket, rest.state));
            Ok(combinator::Parsed { value: (([] : Slice<ast::Pattern>), Some(rest.value.lit)), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_pattern_state(soft.state));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_list_patterns_state(comma.state));
                    Ok(combinator::Parsed { value: ([first.value, ..rest.value.0], rest.value.1), state: rest.state })
                },
                .RBracket -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: ([first.value], None), state: close.state })
                },
                _ -> Err(error_at(next, ", or ]"))
            }
        }
    }
}

fn parse_list_pattern_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Pattern>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LBracket, state));
    use items <- result::try(parse_list_patterns_state(open.state));
    Ok(combinator::Parsed {
        value: ast::Pattern {
            span: open.value.span,
            kind: ast::PatternKind::ListPat { elems: items.value.0, rest: items.value.1 }
        },
        state: items.state
    })
}

fn parse_field_pats_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::FieldPat>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBrace -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::FieldPat>), state: close.state })
        },
        _ -> {
            use name <- result::try(lower_ident_state(soft.state));
            use next <- result::try(current(name.state));
            let pat_result = match next.kind {
                .Colon -> match take_state(name.state) {
                    .Err(error) -> Err(error),
                    .Ok(colon) -> match parse_pattern_state(colon.state) {
                        .Err(error) -> Err(error),
                        .Ok(pat) -> Ok(combinator::Parsed { value: Some(pat.value), state: pat.state })
                    }
                },
                _ -> Ok(combinator::Parsed { value: None, state: name.state })
            };
            use pat <- result::try(pat_result);
            let field = ast::FieldPat {
                span: span(name.value.span.start, match pat.value {
                    .Some(p) -> p.span.end,
                    .None -> name.value.span.end
                }),
                name: name.value.lit,
                pat: pat.value
            };
            use after <- result::try(skip_soft_state(pat.state));
            use separator <- result::try(current(after.state));
            match separator.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_field_pats_tail_state(comma.state));
                    Ok(combinator::Parsed { value: [field, ..rest.value], state: rest.state })
                },
                .RBrace -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: [field], state: close.state })
                },
                _ -> Err(error_at(separator, ", or }"))
            }
        }
    }
}

fn parse_con_path_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::ConPath>, combinator::ParseError> {
    use first <- result::try(current(state));
    match first.kind {
        .Dot -> {
            use dot <- result::try(take_state(state));
            use name <- result::try(upper_ident_state(dot.state));
            Ok(combinator::Parsed {
                value: ast::ConPath {
                    span: span(first.span.start, name.value.span.end),
                    ty: None,
                    name: name.value.lit,
                    leading: true
                },
                state: name.state
            })
        },
        .UpperIdent -> {
            use owner <- result::try(take_state(state));
            use next <- result::try(current(owner.state));
            match next.kind {
                .Dot -> {
                    use dot <- result::try(take_state(owner.state));
                    use name <- result::try(upper_ident_state(dot.state));
                    let ty = ast::TypeName {
                        span: owner.value.span,
                        module: None,
                        name: owner.value.lit
                    };
                    Ok(combinator::Parsed {
                        value: ast::ConPath {
                            span: span(owner.value.span.start, name.value.span.end),
                            ty: Some(ty),
                            name: name.value.lit,
                            leading: false
                        },
                        state: name.state
                    })
                },
                _ -> Ok(combinator::Parsed {
                    value: ast::ConPath {
                        span: owner.value.span,
                        ty: None,
                        name: owner.value.lit,
                        leading: false
                    },
                    state: owner.state
                })
            }
        },
        .Ident -> {
            use module <- result::try(take_state(state));
            use dot1 <- result::try(expect_state(ast::TokenKind::Dot, module.state));
            use owner <- result::try(upper_ident_state(dot1.state));
            use dot2 <- result::try(expect_state(ast::TokenKind::Dot, owner.state));
            use name <- result::try(upper_ident_state(dot2.state));
            let ty = ast::TypeName {
                span: span(module.value.span.start, owner.value.span.end),
                module: Some(module.value.lit),
                name: owner.value.lit
            };
            Ok(combinator::Parsed {
                value: ast::ConPath {
                    span: span(module.value.span.start, name.value.span.end),
                    ty: Some(ty),
                    name: name.value.lit,
                    leading: false
                },
                state: name.state
            })
        },
        _ -> Err(error_at(first, "constructor"))
    }
}

fn parse_pattern_args_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Pattern>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RParen -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::Pattern>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_pattern_state(soft.state));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_pattern_args_tail_state(comma.state));
                    Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
                },
                .RParen -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: [first.value], state: close.state })
                },
                _ -> Err(error_at(next, ", or )"))
            }
        }
    }
}

fn parse_con_pattern_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Pattern>, combinator::ParseError> {
    use con <- result::try(parse_con_path_state(state));
    use token <- result::try(current(con.state));
    match token.kind {
        .LParen -> {
            use open <- result::try(take_state(con.state));
            use args <- result::try(parse_pattern_args_tail_state(open.state));
            Ok(combinator::Parsed {
                value: ast::Pattern {
                    span: span(con.value.span.start, if slice::len(args.value) == 0 {
                        con.value.span.end
                    } else {
                        args.value[slice::len(args.value) - 1].span.end
                    }),
                    kind: ast::PatternKind::ConPat {
                        con: con.value,
                        args: args.value,
                        fields: ([] : Slice<ast::FieldPat>)
                    }
                },
                state: args.state
            })
        },
        .LBrace -> {
            use open <- result::try(take_state(con.state));
            use fields <- result::try(parse_field_pats_tail_state(open.state));
            Ok(combinator::Parsed {
                value: ast::Pattern {
                    span: span(con.value.span.start, if slice::len(fields.value) == 0 {
                        con.value.span.end
                    } else {
                        fields.value[slice::len(fields.value) - 1].span.end
                    }),
                    kind: ast::PatternKind::ConPat {
                        con: con.value,
                        args: ([] : Slice<ast::Pattern>),
                        fields: fields.value
                    }
                },
                state: fields.state
            })
        },
        _ -> Ok(combinator::Parsed {
            value: ast::Pattern {
                span: con.value.span,
                kind: ast::PatternKind::ConPat {
                    con: con.value,
                    args: ([] : Slice<ast::Pattern>),
                    fields: ([] : Slice<ast::FieldPat>)
                }
            },
            state: con.state
        })
    }
}

fn parse_pattern_primary_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Pattern>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Ident -> {
            use name <- result::try(take_state(state));
            if name.value.lit == "_" {
                Ok(combinator::Parsed {
                    value: ast::Pattern { span: name.value.span, kind: ast::PatternKind::WildcardPat },
                    state: name.state
                })
            } else {
                use next <- result::try(current(name.state));
                match next.kind {
                    .At -> {
                        use at <- result::try(take_state(name.state));
                        use inner <- result::try(parse_pattern_primary_state(at.state));
                        Ok(combinator::Parsed {
                            value: ast::Pattern {
                                span: span(name.value.span.start, inner.value.span.end),
                                kind: ast::PatternKind::AsPat { name: name.value.lit, pat: inner.value }
                            },
                            state: inner.state
                        })
                    },
                    .Dot -> parse_con_pattern_state(state),
                    _ -> Ok(combinator::Parsed {
                        value: ast::Pattern {
                            span: name.value.span,
                            kind: ast::PatternKind::BindPat(name.value.lit)
                        },
                        state: name.state
                    })
                }
            }
        },
        .Dot | .UpperIdent -> parse_con_pattern_state(state),
        .LParen -> parse_tuple_pattern_state(state),
        .LBrace -> parse_record_pattern_state(state),
        .LBracket -> parse_list_pattern_state(state),
        .IntLit | .FloatLit | .StringLit | .ByteLit | .True | .False -> {
            use lit <- result::try(take_state(state));
            Ok(combinator::Parsed {
                value: ast::Pattern {
                    span: lit.value.span,
                    kind: ast::PatternKind::LitPat { kind: lit.value.kind, lit: lit.value.lit }
                },
                state: lit.state
            })
        },
        .Minus -> {
            use minus <- result::try(take_state(state));
            use lit <- result::try(current(minus.state));
            match lit.kind {
                .IntLit | .FloatLit -> {
                    use consumed <- result::try(take_state(minus.state));
                    Ok(combinator::Parsed {
                        value: ast::Pattern {
                            span: span(token.span.start, lit.span.end),
                            kind: ast::PatternKind::LitPat { kind: lit.kind, lit: lit.lit }
                        },
                        state: consumed.state
                    })
                },
                _ -> Err(error_at(lit, "numeric literal"))
            }
        },
        _ -> Err(error_at(token, "pattern"))
    }
}

fn parse_closure_param_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::ClosureParam>, combinator::ParseError> {
    use pat <- result::try(parse_pattern_primary_state(state));
    use next <- result::try(current(pat.state));
    let ty_result = match next.kind {
        .Colon -> match take_state(pat.state) {
            .Err(error) -> Err(error),
            .Ok(colon) -> match parse_type_state(colon.state) {
                .Err(error) -> Err(error),
                .Ok(ty) -> Ok(combinator::Parsed { value: Some(ty.value), state: ty.state })
            }
        },
        _ -> Ok(combinator::Parsed { value: None, state: pat.state })
    };
    use ty <- result::try(ty_result);
    Ok(combinator::Parsed {
        value: ast::ClosureParam {
            span: span(pat.value.span.start, match ty.value {
                .Some(t) -> t.span.end,
                .None -> pat.value.span.end
            }),
            pat: pat.value,
            ty: ty.value
        },
        state: ty.state
    })
}

fn parse_closure_params_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::ClosureParam>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .Pipe -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::ClosureParam>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_closure_param_state(soft.state));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_closure_params_tail_state(comma.state));
                    Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
                },
                .Pipe -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: [first.value], state: close.state })
                },
                _ -> Err(error_at(next, ", or |"))
            }
        }
    }
}

fn parse_closure_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use first <- result::try(current(state));
    let params_result = match first.kind {
        .OrOr -> match take_state(state) {
            .Err(error) -> Err(error),
            .Ok(consumed) -> Ok(combinator::Parsed { value: ([] : Slice<ast::ClosureParam>), state: consumed.state })
        },
        .Pipe -> match take_state(state) {
            .Err(error) -> Err(error),
            .Ok(open) -> parse_closure_params_tail_state(open.state)
        },
        _ -> Err(error_at(first, "closure"))
    };
    use params <- result::try(params_result);
    use next <- result::try(current(params.state));
    let result_type = match next.kind {
        .Arrow -> match take_state(params.state) {
            .Err(error) -> Err(error),
            .Ok(arrow) -> match parse_type_state(arrow.state) {
                .Err(error) -> Err(error),
                .Ok(ty) -> Ok(combinator::Parsed { value: Some(ty.value), state: ty.state })
            }
        },
        _ -> Ok(combinator::Parsed { value: None, state: params.state })
    };
    use result_ty <- result::try(result_type);
    let body_result = match result_ty.value {
        .Some(_) -> match parse_block_state(result_ty.state) {
            .Err(error) -> Err(error),
            .Ok(block) -> Ok(combinator::Parsed {
                value: ast::Expr { span: block.value.span, kind: ast::ExprKind::BlockExpr(block.value) },
                state: block.state
            })
        },
        .None -> parse_expr_state(result_ty.state, 0, false, false)
    };
    use body <- result::try(body_result);
    Ok(combinator::Parsed {
        value: ast::Expr {
            span: span(first.span.start, body.value.span.end),
            kind: ast::ExprKind::ClosureExpr {
                params: params.value,
                result: result_ty.value,
                body: body.value
            }
        },
        state: body.state
    })
}

fn parse_expr_args_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Expr>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RParen -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::Expr>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_expr_state(soft.state, 0, false, false));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_expr_args_tail_state(comma.state));
                    Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
                },
                .RParen -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: [first.value], state: close.state })
                },
                _ -> Err(error_at(next, ", or )"))
            }
        }
    }
}

fn parse_field_inits_tail_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::FieldInit>>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBrace -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::FieldInit>), state: close.state })
        },
        _ -> {
            use name <- result::try(lower_ident_state(soft.state));
            use next <- result::try(current(name.state));
            let value_result = match next.kind {
                .Colon -> match take_state(name.state) {
                    .Err(error) -> Err(error),
                    .Ok(colon) -> match parse_expr_state(colon.state, 0, false, false) {
                        .Err(error) -> Err(error),
                        .Ok(value) -> Ok(combinator::Parsed { value: Some(value.value), state: value.state })
                    }
                },
                _ -> Ok(combinator::Parsed { value: None, state: name.state })
            };
            use value <- result::try(value_result);
            let field = ast::FieldInit {
                span: span(name.value.span.start, match value.value {
                    .Some(x) -> x.span.end,
                    .None -> name.value.span.end
                }),
                name: name.value.lit,
                value: value.value
            };
            use after <- result::try(skip_soft_state(value.state));
            use separator <- result::try(current(after.state));
            match separator.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_field_inits_tail_state(comma.state));
                    Ok(combinator::Parsed { value: [field, ..rest.value], state: rest.state })
                },
                .RBrace -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: [field], state: close.state })
                },
                _ -> Err(error_at(separator, ", or }"))
            }
        }
    }
}

fn parse_constructor_finish_state(con: ast::ConPath, state: combinator::ParseState, no_struct: Bool) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .LParen -> {
            use open <- result::try(take_state(state));
            use args <- result::try(parse_expr_args_tail_state(open.state));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: span(con.span.start, if slice::len(args.value) == 0 {
                        con.span.end
                    } else {
                        args.value[slice::len(args.value) - 1].span.end
                    }),
                    kind: ast::ExprKind::ConstructorExpr {
                        con,
                        args: args.value,
                        fields: ([] : Slice<ast::FieldInit>),
                        has_parens: true
                    }
                },
                state: args.state
            })
        },
        .LBrace -> if no_struct {
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: con.span,
                    kind: ast::ExprKind::ConstructorExpr {
                        con,
                        args: ([] : Slice<ast::Expr>),
                        fields: ([] : Slice<ast::FieldInit>),
                        has_parens: false
                    }
                },
                state
            })
        } else {
            use open <- result::try(take_state(state));
            use fields <- result::try(parse_field_inits_tail_state(open.state));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: span(con.span.start, if slice::len(fields.value) == 0 {
                        con.span.end
                    } else {
                        fields.value[slice::len(fields.value) - 1].span.end
                    }),
                    kind: ast::ExprKind::ConstructorExpr {
                        con,
                        args: ([] : Slice<ast::Expr>),
                        fields: fields.value,
                        has_parens: false
                    }
                },
                state: fields.state
            })
        },
        _ -> Ok(combinator::Parsed {
            value: ast::Expr {
                span: con.span,
                kind: ast::ExprKind::ConstructorExpr {
                    con,
                    args: ([] : Slice<ast::Expr>),
                    fields: ([] : Slice<ast::FieldInit>),
                    has_parens: false
                }
            },
            state
        })
    }
}

fn parse_upper_expr_state(state: combinator::ParseState, no_struct: Bool) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use first <- result::try(upper_ident_state(state));
    use next <- result::try(current(first.state));
    match next.kind {
        .LBrace -> if no_struct {
            let con = ast::ConPath {
                span: first.value.span,
                ty: None,
                name: first.value.lit,
                leading: false
            };
            parse_constructor_finish_state(con, first.state, no_struct)
        } else {
            use open <- result::try(take_state(first.state));
            use fields <- result::try(parse_field_inits_tail_state(open.state));
            let ty = ast::TypeName {
                span: first.value.span,
                module: None,
                name: first.value.lit
            };
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: span(first.value.span.start, if slice::len(fields.value) == 0 {
                        first.value.span.end
                    } else {
                        fields.value[slice::len(fields.value) - 1].span.end
                    }),
                    kind: ast::ExprKind::RecordExpr { ty, fields: fields.value }
                },
                state: fields.state
            })
        },
        .Dot -> {
            use dot <- result::try(take_state(first.state));
            use variant <- result::try(upper_ident_state(dot.state));
            let ty = ast::TypeName {
                span: first.value.span,
                module: None,
                name: first.value.lit
            };
            let con = ast::ConPath {
                span: span(first.value.span.start, variant.value.span.end),
                ty: Some(ty),
                name: variant.value.lit,
                leading: false
            };
            parse_constructor_finish_state(con, variant.state, no_struct)
        },
        _ -> {
            let con = ast::ConPath {
                span: first.value.span,
                ty: None,
                name: first.value.lit,
                leading: false
            };
            parse_constructor_finish_state(con, first.state, no_struct)
        }
    }
}

fn parse_ident_expr_state(state: combinator::ParseState, no_struct: Bool) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use first <- result::try(lower_ident_state(state));
    use next <- result::try(current(first.state));
    match next.kind {
        .Dot -> {
            use dot <- result::try(take_state(first.state));
            use owner <- result::try(current(dot.state));
            match owner.kind {
                .UpperIdent -> {
                    use owner_name <- result::try(take_state(dot.state));
                    use after_owner <- result::try(current(owner_name.state));
                    match after_owner.kind {
                        .Dot -> {
                            use dot2 <- result::try(take_state(owner_name.state));
                            use variant <- result::try(upper_ident_state(dot2.state));
                            let ty = ast::TypeName {
                                span: span(first.value.span.start, owner_name.value.span.end),
                                module: Some(first.value.lit),
                                name: owner_name.value.lit
                            };
                            let con = ast::ConPath {
                                span: span(first.value.span.start, variant.value.span.end),
                                ty: Some(ty),
                                name: variant.value.lit,
                                leading: false
                            };
                            parse_constructor_finish_state(con, variant.state, no_struct)
                        },
                        .LBrace -> if no_struct {
                            Err(error_at(after_owner, "expression"))
                        } else {
                            use open <- result::try(take_state(owner_name.state));
                            use fields <- result::try(parse_field_inits_tail_state(open.state));
                            let ty = ast::TypeName {
                                span: span(first.value.span.start, owner_name.value.span.end),
                                module: Some(first.value.lit),
                                name: owner_name.value.lit
                            };
                            Ok(combinator::Parsed {
                                value: ast::Expr {
                                    span: span(first.value.span.start, if slice::len(fields.value) == 0 {
                                        owner_name.value.span.end
                                    } else {
                                        fields.value[slice::len(fields.value) - 1].span.end
                                    }),
                                    kind: ast::ExprKind::RecordExpr { ty, fields: fields.value }
                                },
                                state: fields.state
                            })
                        },
                        _ -> Err(error_at(after_owner, "record literal or constructor"))
                    }
                },
                _ -> Ok(combinator::Parsed {
                    value: ast::Expr {
                        span: first.value.span,
                        kind: ast::ExprKind::IdentExpr(first.value.lit)
                    },
                    state: first.state
                })
            }
        },
        _ -> Ok(combinator::Parsed {
            value: ast::Expr {
                span: first.value.span,
                kind: ast::ExprKind::IdentExpr(first.value.lit)
            },
            state: first.state
        })
    }
}

fn parse_paren_expr_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LParen, state));
    use soft <- result::try(skip_soft_state(open.state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RParen -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: span(open.value.span.start, close.value.span.end),
                    kind: ast::ExprKind::LiteralExpr { kind: ast::TokenKind::LParen, lit: "()" }
                },
                state: close.state
            })
        },
        _ -> {
            use first <- result::try(parse_expr_state(soft.state, 0, false, false));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .RParen -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed {
                        value: ast::Expr {
                            span: span(open.value.span.start, close.value.span.end),
                            kind: ast::ExprKind::ParenExpr(first.value)
                        },
                        state: close.state
                    })
                },
                .Colon -> {
                    use colon <- result::try(take_state(after.state));
                    use ty <- result::try(parse_type_state(colon.state));
                    use close <- result::try(expect_state(ast::TokenKind::RParen, ty.state));
                    Ok(combinator::Parsed {
                        value: ast::Expr {
                            span: span(open.value.span.start, close.value.span.end),
                            kind: ast::ExprKind::AscriptionExpr { x: first.value, ty: ty.value }
                        },
                        state: close.state
                    })
                },
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_expr_args_tail_state(comma.state));
                    Ok(combinator::Parsed {
                        value: ast::Expr {
                            span: span(open.value.span.start, first.value.span.end),
                            kind: ast::ExprKind::TupleExpr([first.value, ..rest.value])
                        },
                        state: rest.state
                    })
                },
                _ -> Err(error_at(next, "), :, or ,"))
            }
        }
    }
}

fn parse_list_items_state(state: combinator::ParseState) -> Result<combinator::Parsed<(Slice<ast::Expr>, Option<ast::Expr>)>, combinator::ParseError> {
    use soft <- result::try(skip_soft_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBracket -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed {
                value: (([] : Slice<ast::Expr>), None),
                state: close.state
            })
        },
        .DotDot -> {
            use dots <- result::try(take_state(soft.state));
            use tail <- result::try(parse_expr_state(dots.state, 0, false, false));
            use close <- result::try(expect_state(ast::TokenKind::RBracket, tail.state));
            Ok(combinator::Parsed {
                value: (([] : Slice<ast::Expr>), Some(tail.value)),
                state: close.state
            })
        },
        _ -> {
            use first <- result::try(parse_expr_state(soft.state, 0, false, false));
            use after <- result::try(skip_soft_state(first.state));
            use next <- result::try(current(after.state));
            match next.kind {
                .Comma -> {
                    use comma <- result::try(take_state(after.state));
                    use rest <- result::try(parse_list_items_state(comma.state));
                    Ok(combinator::Parsed {
                        value: ([first.value, ..rest.value.0], rest.value.1),
                        state: rest.state
                    })
                },
                .RBracket -> {
                    use close <- result::try(take_state(after.state));
                    Ok(combinator::Parsed { value: ([first.value], None), state: close.state })
                },
                _ -> Err(error_at(next, ", or ]"))
            }
        }
    }
}

fn parse_list_expr_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LBracket, state));
    use items <- result::try(parse_list_items_state(open.state));
    Ok(combinator::Parsed {
        value: ast::Expr {
            span: open.value.span,
            kind: ast::ExprKind::ListExpr { elems: items.value.0, tail: items.value.1 }
        },
        state: items.state
    })
}

fn parse_match_arms_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::MatchArm>>, combinator::ParseError> {
    use soft <- result::try(skip_separators_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBrace -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::MatchArm>), state: close.state })
        },
        _ -> {
            use pat <- result::try(parse_pattern_state(soft.state));
            use next <- result::try(current(pat.state));
            let guard_result = match next.kind {
                .If -> match take_state(pat.state) {
                    .Err(error) -> Err(error),
                    .Ok(if_token) -> match parse_expr_state(if_token.state, 0, false, false) {
                        .Err(error) -> Err(error),
                        .Ok(guard) -> Ok(combinator::Parsed { value: Some(guard.value), state: guard.state })
                    }
                },
                _ -> Ok(combinator::Parsed { value: None, state: pat.state })
            };
            use guard <- result::try(guard_result);
            use arrow <- result::try(expect_state(ast::TokenKind::Arrow, guard.state));
            use body <- result::try(parse_expr_state(arrow.state, 0, false, true));
            let arm = ast::MatchArm {
                span: span(pat.value.span.start, body.value.span.end),
                pat: pat.value,
                guard: guard.value,
                body: body.value
            };
            use after <- result::try(skip_separators_state(body.state));
            use separator <- result::try(current(after.state));
            let next_state = match separator.kind {
                .Comma -> match take_state(after.state) {
                    .Ok(comma) -> comma.state,
                    .Err(_) -> after.state
                },
                _ -> after.state
            };
            use rest <- result::try(parse_match_arms_state(next_state));
            Ok(combinator::Parsed { value: [arm, ..rest.value], state: rest.state })
        }
    }
}

fn parse_match_expr_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use keyword <- result::try(expect_state(ast::TokenKind::Match, state));
    use scrutinee <- result::try(parse_expr_state(keyword.state, 0, true, false));
    use open <- result::try(expect_state(ast::TokenKind::LBrace, scrutinee.state));
    use arms <- result::try(parse_match_arms_state(open.state));
    Ok(combinator::Parsed {
        value: ast::Expr {
            span: span(keyword.value.span.start, scrutinee.value.span.end),
            kind: ast::ExprKind::MatchExpr { scrutinee: scrutinee.value, arms: arms.value }
        },
        state: arms.state
    })
}

fn parse_if_expr_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use keyword <- result::try(expect_state(ast::TokenKind::If, state));
    use next <- result::try(current(keyword.state));
    let head_result = match next.kind {
        .Let -> match take_state(keyword.state) {
            .Err(error) -> Err(error),
            .Ok(let_token) -> match parse_pattern_state(let_token.state) {
                .Err(error) -> Err(error),
                .Ok(pat) -> match expect_state(ast::TokenKind::Assign, pat.state) {
                    .Err(error) -> Err(error),
                    .Ok(assign) -> match parse_expr_state(assign.state, 0, true, false) {
                        .Err(error) -> Err(error),
                        .Ok(expr) -> Ok(combinator::Parsed {
                            value: ast::IfHead::IfLet { pat: pat.value, expr: expr.value },
                            state: expr.state
                        })
                    }
                }
            }
        },
        _ -> match parse_expr_state(keyword.state, 0, true, false) {
            .Err(error) -> Err(error),
            .Ok(cond) -> Ok(combinator::Parsed {
                value: ast::IfHead::IfCond(cond.value),
                state: cond.state
            })
        }
    };
    use head <- result::try(head_result);
    use then_block <- result::try(parse_block_state(head.state));
    use after <- result::try(current(then_block.state));
    let else_result = match after.kind {
        .Else -> match take_state(then_block.state) {
            .Err(error) -> Err(error),
            .Ok(else_token) -> match current(else_token.state) {
                .Err(error) -> Err(error),
                .Ok(next_else) -> match next_else.kind {
                    .If -> match parse_if_expr_state(else_token.state) {
                        .Err(error) -> Err(error),
                        .Ok(expr) -> Ok(combinator::Parsed { value: Some(expr.value), state: expr.state })
                    },
                    .LBrace -> match parse_block_state(else_token.state) {
                        .Err(error) -> Err(error),
                        .Ok(block) -> Ok(combinator::Parsed {
                            value: Some(ast::Expr { span: block.value.span, kind: ast::ExprKind::BlockExpr(block.value) }),
                            state: block.state
                        })
                    },
                    _ -> Err(error_at(next_else, "if or block"))
                }
            }
        },
        _ -> Ok(combinator::Parsed { value: None, state: then_block.state })
    };
    use else_expr <- result::try(else_result);
    Ok(combinator::Parsed {
        value: ast::Expr {
            span: span(keyword.value.span.start, then_block.value.span.end),
            kind: ast::ExprKind::IfExpr {
                head: head.value,
                then_: then_block.value,
                else_: else_expr.value
            }
        },
        state: else_expr.state
    })
}

fn parse_atom_state(state: combinator::ParseState, no_struct: Bool) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .IntLit | .FloatLit | .StringLit | .ByteLit | .True | .False -> {
            use lit <- result::try(take_state(state));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: lit.value.span,
                    kind: ast::ExprKind::LiteralExpr { kind: lit.value.kind, lit: lit.value.lit }
                },
                state: lit.state
            })
        },
        .Ident -> parse_ident_expr_state(state, no_struct),
        .SelfKw -> {
            use self_token <- result::try(take_state(state));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: self_token.value.span,
                    kind: ast::ExprKind::IdentExpr("self")
                },
                state: self_token.state
            })
        },
        .UpperIdent -> parse_upper_expr_state(state, no_struct),
        .Dot -> {
            use dot <- result::try(take_state(state));
            use name <- result::try(upper_ident_state(dot.state));
            let con = ast::ConPath {
                span: span(dot.value.span.start, name.value.span.end),
                ty: None,
                name: name.value.lit,
                leading: true
            };
            parse_constructor_finish_state(con, name.state, no_struct)
        },
        .LParen -> parse_paren_expr_state(state),
        .LBracket -> parse_list_expr_state(state),
        .Pipe | .OrOr -> parse_closure_state(state),
        .LBrace -> {
            use block <- result::try(parse_block_state(state));
            Ok(combinator::Parsed {
                value: ast::Expr { span: block.value.span, kind: ast::ExprKind::BlockExpr(block.value) },
                state: block.state
            })
        },
        .If -> parse_if_expr_state(state),
        .Match -> parse_match_expr_state(state),
        .Unsafe -> {
            use unsafe_token <- result::try(take_state(state));
            use block <- result::try(parse_block_state(unsafe_token.state));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: span(unsafe_token.value.span.start, block.value.span.end),
                    kind: ast::ExprKind::UnsafeExpr(block.value)
                },
                state: block.state
            })
        },
        _ -> Err(error_at(token, "expression"))
    }
}

fn parse_prefix_state(state: combinator::ParseState, no_struct: Bool) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Minus | .Bang | .Star -> {
            use op <- result::try(take_state(state));
            use operand <- result::try(parse_prefix_state(op.state, no_struct));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: span(op.value.span.start, operand.value.span.end),
                    kind: ast::ExprKind::UnaryExpr {
                        op: op.value.kind,
                        mutable: false,
                        x: operand.value
                    }
                },
                state: operand.state
            })
        },
        .Amp -> {
            use op <- result::try(take_state(state));
            use next <- result::try(current(op.state));
            let mutable = match next.kind {
                .Mut -> true,
                _ -> false
            };
            let operand_state = if mutable {
                match take_state(op.state) {
                    .Ok(parsed) -> parsed.state,
                    .Err(_) -> op.state
                }
            } else {
                op.state
            };
            use operand <- result::try(parse_prefix_state(operand_state, no_struct));
            Ok(combinator::Parsed {
                value: ast::Expr {
                    span: span(op.value.span.start, operand.value.span.end),
                    kind: ast::ExprKind::UnaryExpr {
                        op: ast::TokenKind::Amp,
                        mutable,
                        x: operand.value
                    }
                },
                state: operand.state
            })
        },
        _ -> parse_atom_state(state, no_struct)
    }
}

fn parse_postfix_state(left: ast::Expr, state: combinator::ParseState, no_struct: Bool) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .LParen -> {
            use open <- result::try(take_state(state));
            use args <- result::try(parse_expr_args_tail_state(open.state));
            let expr = ast::Expr {
                span: span(left.span.start, if slice::len(args.value) == 0 {
                    left.span.end
                } else {
                    args.value[slice::len(args.value) - 1].span.end
                }),
                kind: ast::ExprKind::CallExpr { callee: left, args: args.value }
            };
            parse_postfix_state(expr, args.state, no_struct)
        },
        .LBracket -> {
            use open <- result::try(take_state(state));
            use index <- result::try(parse_expr_state(open.state, 0, false, false));
            use close <- result::try(expect_state(ast::TokenKind::RBracket, index.state));
            let expr = ast::Expr {
                span: span(left.span.start, close.value.span.end),
                kind: ast::ExprKind::IndexExpr { recv: left, index: index.value }
            };
            parse_postfix_state(expr, close.state, no_struct)
        },
        .Dot -> {
            use dot <- result::try(take_state(state));
            use member <- result::try(current(dot.state));
            match member.kind {
                .Ident -> {
                    use name <- result::try(take_state(dot.state));
                    use after <- result::try(current(name.state));
                    match after.kind {
                        .LParen -> {
                            use open <- result::try(take_state(name.state));
                            use args <- result::try(parse_expr_args_tail_state(open.state));
                            let expr = ast::Expr {
                                span: span(left.span.start, name.value.span.end),
                                kind: ast::ExprKind::MethodCallExpr {
                                    recv: left,
                                    name: name.value.lit,
                                    args: args.value
                                }
                            };
                            parse_postfix_state(expr, args.state, no_struct)
                        },
                        _ -> {
                            let expr = ast::Expr {
                                span: span(left.span.start, name.value.span.end),
                                kind: ast::ExprKind::FieldExpr { recv: left, name: name.value.lit }
                            };
                            parse_postfix_state(expr, name.state, no_struct)
                        }
                    }
                },
                .IntLit -> {
                    use index <- result::try(take_state(dot.state));
                    let expr = ast::Expr {
                        span: span(left.span.start, index.value.span.end),
                        kind: ast::ExprKind::TupleFieldExpr { recv: left, index: 0 }
                    };
                    parse_postfix_state(expr, index.state, no_struct)
                },
                _ -> Err(error_at(member, "field or method"))
            }
        },
        _ -> Ok(combinator::Parsed { value: left, state })
    }
}

fn parse_expr_state(
    state: combinator::ParseState,
    min_bp: Int,
    no_struct: Bool,
    newline_ends: Bool,
) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use first <- result::try(parse_prefix_state(state, no_struct));
    use postfix <- result::try(parse_postfix_state(first.value, first.state, no_struct));
    parse_infix_state(postfix.value, postfix.state, min_bp, no_struct, newline_ends, false)
}

fn parse_infix_state(
    left: ast::Expr,
    state: combinator::ParseState,
    min_bp: Int,
    no_struct: Bool,
    newline_ends: Bool,
    compared: Bool,
) -> Result<combinator::Parsed<ast::Expr>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Newline -> if newline_ends {
            Ok(combinator::Parsed { value: left, state })
        } else {
            Ok(combinator::Parsed { value: left, state })
        },
        _ -> {
            let bp = infix_bp(token.kind);
            if bp == 0 || bp <= min_bp {
                Ok(combinator::Parsed { value: left, state })
            } else if compared && is_comparison(token.kind) {
                Err(error_at(token, "parenthesized comparison"))
            } else {
                use op <- result::try(take_state(state));
                use soft <- result::try(skip_soft_state(op.state));
                use right <- result::try(parse_expr_state(soft.state, bp, no_struct, newline_ends));
                let kind = match token.kind {
                    .PipeGt -> ast::ExprKind::PipeExpr { left, right: right.value },
                    _ -> ast::ExprKind::BinaryExpr { op: token.kind, left, right: right.value }
                };
                let combined = ast::Expr {
                    span: span(left.span.start, right.value.span.end),
                    kind
                };
                parse_infix_state(
                    combined,
                    right.state,
                    min_bp,
                    no_struct,
                    newline_ends,
                    is_comparison(token.kind),
                )
            }
        }
    }
}

fn parse_expr() -> combinator::Parser<ast::Expr> {
    |state| parse_expr_state(state, 0, false, false)
}

fn parse_let_stmt_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Stmt>, combinator::ParseError> {
    use keyword <- result::try(expect_state(ast::TokenKind::Let, state));
    use next <- result::try(current(keyword.state));
    let mutable = match next.kind {
        .Mut -> true,
        _ -> false
    };
    let pat_state = if mutable {
        match take_state(keyword.state) {
            .Ok(parsed) -> parsed.state,
            .Err(_) -> keyword.state
        }
    } else {
        keyword.state
    };
    use pat <- result::try(parse_pattern_state(pat_state));
    use after <- result::try(current(pat.state));
    let type_result = match after.kind {
        .Colon -> match take_state(pat.state) {
            .Err(error) -> Err(error),
            .Ok(colon) -> match parse_type_state(colon.state) {
                .Err(error) -> Err(error),
                .Ok(ty) -> Ok(combinator::Parsed { value: Some(ty.value), state: ty.state })
            }
        },
        _ -> Ok(combinator::Parsed { value: None, state: pat.state })
    };
    use ty <- result::try(type_result);
    use assign <- result::try(expect_state(ast::TokenKind::Assign, ty.state));
    use init <- result::try(parse_expr_state(assign.state, 0, false, false));
    Ok(combinator::Parsed {
        value: ast::Stmt {
            span: span(keyword.value.span.start, init.value.span.end),
            kind: ast::StmtKind::LetStmt {
                mutable,
                pat: pat.value,
                ty: ty.value,
                init: init.value
            }
        },
        state: init.state
    })
}

fn parse_use_patterns_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Pattern>>, combinator::ParseError> {
    use first <- result::try(parse_pattern_state(state));
    use token <- result::try(current(first.state));
    match token.kind {
        .Comma -> {
            use comma <- result::try(take_state(first.state));
            use rest <- result::try(parse_use_patterns_state(comma.state));
            Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
        },
        _ -> Ok(combinator::Parsed { value: [first.value], state: first.state })
    }
}

fn parse_use_stmt_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Stmt>, combinator::ParseError> {
    use keyword <- result::try(expect_state(ast::TokenKind::Use, state));
    use pats <- result::try(parse_use_patterns_state(keyword.state));
    use arrow <- result::try(expect_state(ast::TokenKind::LeftArrow, pats.state));
    use call <- result::try(parse_expr_state(arrow.state, 0, false, false));
    Ok(combinator::Parsed {
        value: ast::Stmt {
            span: span(keyword.value.span.start, call.value.span.end),
            kind: ast::StmtKind::UseStmt { pats: pats.value, call: call.value }
        },
        state: call.state
    })
}

fn parse_stmt_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Stmt>, combinator::ParseError> {
    use token <- result::try(current(state));
    match token.kind {
        .Let -> parse_let_stmt_state(state),
        .Use -> parse_use_stmt_state(state),
        .LBrace -> {
            use block <- result::try(parse_block_state(state));
            Ok(combinator::Parsed {
                value: ast::Stmt { span: block.value.span, kind: ast::StmtKind::BlockStmt(block.value) },
                state: block.state
            })
        },
        _ -> {
            use expr <- result::try(parse_expr_state(state, 0, false, false));
            use next <- result::try(current(expr.state));
            if is_assign(next.kind) {
                use op <- result::try(take_state(expr.state));
                use value <- result::try(parse_expr_state(op.state, 0, false, false));
                Ok(combinator::Parsed {
                    value: ast::Stmt {
                        span: span(expr.value.span.start, value.value.span.end),
                        kind: ast::StmtKind::AssignStmt {
                            lvalue: expr.value,
                            op: next.kind,
                            value: value.value
                        }
                    },
                    state: value.state
                })
            } else {
                Ok(combinator::Parsed {
                    value: ast::Stmt { span: expr.value.span, kind: ast::StmtKind::ExprStmt(expr.value) },
                    state: expr.state
                })
            }
        }
    }
}

fn parse_block_stmts_state(state: combinator::ParseState) -> Result<combinator::Parsed<Slice<ast::Stmt>>, combinator::ParseError> {
    use soft <- result::try(skip_separators_state(state));
    use token <- result::try(current(soft.state));
    match token.kind {
        .RBrace -> {
            use close <- result::try(take_state(soft.state));
            Ok(combinator::Parsed { value: ([] : Slice<ast::Stmt>), state: close.state })
        },
        _ -> {
            use first <- result::try(parse_stmt_state(soft.state));
            use after_token <- result::try(current(first.state));
            match after_token.kind {
                .RBrace -> {
                    use close <- result::try(take_state(first.state));
                    Ok(combinator::Parsed { value: [first.value], state: close.state })
                },
                _ -> if is_separator(after_token.kind) {
                    use separated <- result::try(skip_separators_state(first.state));
                    use rest <- result::try(parse_block_stmts_state(separated.state));
                    Ok(combinator::Parsed { value: [first.value, ..rest.value], state: rest.state })
                } else {
                    Err(error_at(after_token, "statement separator or }"))
                }
            }
        }
    }
}

fn parse_block_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Block>, combinator::ParseError> {
    use open <- result::try(expect_state(ast::TokenKind::LBrace, state));
    use stmts <- result::try(parse_block_stmts_state(open.state));
    Ok(combinator::Parsed {
        value: ast::Block {
            span: span(open.value.span.start, if slice::len(stmts.value) == 0 {
                open.value.span.end
            } else {
                stmts.value[slice::len(stmts.value) - 1].span.end
            }),
            stmts: stmts.value
        },
        state: stmts.state
    })
}

fn parse_module_state(state: combinator::ParseState) -> Result<combinator::Parsed<ast::Module>, combinator::ParseError> {
    use start <- result::try(current(state));
    use imports <- result::try(parse_imports_state(state));
    use decls <- result::try(parse_decls_state(imports.state));
    use eof <- result::try(expect_state(ast::TokenKind::Eof, decls.state));
    Ok(combinator::Parsed {
        value: ast::Module {
            span: span(start.span.start, eof.value.span.end),
            imports: imports.value,
            decls: decls.value
        },
        state: eof.state
    })
}

pub fn parse(tokens: Slice<ast::Token>) -> Result<ast::Module, combinator::ParseError> {
    use parsed <- result::try(parse_module_state(combinator::initial(tokens)));
    Ok(parsed.value)
}
