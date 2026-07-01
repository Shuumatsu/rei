import "rei.bootstrap/astlib" as ast

pub type ParseError = {
    span: ast::Span,
    expected: String
}

pub type ParseState = {
    tokens: Slice<ast::Token>,
    index: Int,
    pending: Option<ast::Token>,
    step: Int
}

pub type Parsed<a> = {
    value: a,
    state: ParseState
}

pub using Parser<a> = fn(ParseState) -> Result<Parsed<a>, ParseError>

fn zero_pos() -> ast::Pos {
    ast::Pos { offset: 0, line: 1, col: 1 }
}

fn zero_span() -> ast::Span {
    let p = zero_pos();
    ast::Span { start: p, end: p }
}

pub fn initial(tokens: Slice<ast::Token>) -> ParseState {
    ParseState { tokens, index: 0, pending: None, step: 0 }
}

pub fn run(p: Parser<a>, state: ParseState) -> Result<Parsed<a>, ParseError> {
    p(state)
}

pub fn pure(value: a) -> Parser<a> {
    |state| Ok(Parsed { value, state })
}

pub fn fail(expected: String) -> Parser<a> {
    |state| match peek_state(state) {
        .Ok(token) -> Err(ParseError { span: token.span, expected }),
        .Err(error) -> Err(error)
    }
}

pub fn bind(p: Parser<a>, next: fn(a) -> Parser<b>) -> Parser<b> {
    |state| -> Result<Parsed<b>, ParseError> {
        use parsed <- result::try(run(p, state));
        run(next(parsed.value), parsed.state)
    }
}

pub fn map(p: Parser<a>, f: fn(a) -> b) -> Parser<b> {
    use value <- bind(p);
    pure(f(value))
}

pub fn choice(first: Parser<a>, second: Parser<a>) -> Parser<a> {
    |state| match run(first, state) {
        .Ok(parsed) -> Ok(parsed),
        .Err(_) -> run(second, state)
    }
}

pub fn optional(p: Parser<a>) -> Parser<Option<a>> {
    |state| match run(p, state) {
        .Ok(parsed) -> Ok(Parsed {
            value: Some(parsed.value),
            state: parsed.state
        }),
        .Err(_) -> Ok(Parsed { value: None, state })
    }
}

fn many_from(p: Parser<a>, state: ParseState) -> Result<Parsed<Slice<a>>, ParseError> {
    match run(p, state) {
        .Err(_) -> Ok(Parsed { value: ([] : Slice<a>), state }),
        .Ok(parsed) -> if parsed.state.step == state.step {
            Err(ParseError {
                span: match peek_state(state) {
                    .Ok(token) -> token.span,
                    .Err(error) -> error.span
                },
                expected: "repeating parser must consume a token"
            })
        } else {
            use rest <- result::try(many_from(p, parsed.state));
            Ok(Parsed {
                value: [parsed.value, ..rest.value],
                state: rest.state
            })
        }
    }
}

pub fn many(p: Parser<a>) -> Parser<Slice<a>> {
    |state| many_from(p, state)
}

pub fn many1(p: Parser<a>) -> Parser<Slice<a>> {
    use first <- bind(p);
    use rest <- bind(many(p));
    pure([first, ..rest])
}

pub fn between(open: Parser<a>, body: Parser<b>, close: Parser<c>) -> Parser<b> {
    use _ <- bind(open);
    use value <- bind(body);
    use _ <- bind(close);
    pure(value)
}

fn separated_rest(item: Parser<a>, separator: Parser<b>) -> Parser<Slice<a>> {
    choice(
        {
            use _ <- bind(separator);
            use value <- bind(item);
            use rest <- bind(separated_rest(item, separator));
            pure([value, ..rest])
        },
        pure(([] : Slice<a>)),
    )
}

pub fn separated(item: Parser<a>, separator: Parser<b>) -> Parser<Slice<a>> {
    choice(
        {
            use first <- bind(item);
            use rest <- bind(separated_rest(item, separator));
            pure([first, ..rest])
        },
        pure(([] : Slice<a>)),
    )
}

fn peek_state(state: ParseState) -> Result<ast::Token, ParseError> {
    match state.pending {
        .Some(token) -> Ok(token),
        .None -> if state.index < slice::len(state.tokens) {
            Ok(state.tokens[state.index])
        } else {
            Err(ParseError { span: zero_span(), expected: "token" })
        }
    }
}

pub fn peek() -> Parser<ast::Token> {
    |state| -> Result<Parsed<ast::Token>, ParseError> {
        use token <- result::try(peek_state(state));
        Ok(Parsed { value: token, state })
    }
}

pub fn take() -> Parser<ast::Token> {
    |state| -> Result<Parsed<ast::Token>, ParseError> {
        use token <- result::try(peek_state(state));
        let next = match state.pending {
            .Some(_) -> ParseState {
                tokens: state.tokens,
                index: state.index,
                pending: None,
                step: state.step + 1
            },
            .None -> ParseState {
                tokens: state.tokens,
                index: state.index + 1,
                pending: None,
                step: state.step + 1
            }
        };
        Ok(Parsed { value: token, state: next })
    }
}

pub fn satisfy(predicate: fn(ast::Token) -> Bool, expected: String) -> Parser<ast::Token> {
    |state| -> Result<Parsed<ast::Token>, ParseError> {
        use token <- result::try(peek_state(state));
        if predicate(token) {
            run(take(), state)
        } else {
            Err(ParseError { span: token.span, expected })
        }
    }
}

pub fn token(kind: ast::TokenKind) -> Parser<ast::Token> {
    satisfy(|candidate| candidate.kind == kind, "token")
}

pub fn parse_all(p: Parser<a>, tokens: Slice<ast::Token>) -> Result<a, ParseError> {
    use parsed <- result::try(run(p, initial(tokens)));
    use _ <- result::try(run(token(ast::TokenKind::Eof), parsed.state));
    Ok(parsed.value)
}
