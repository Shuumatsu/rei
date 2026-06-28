import "rei.bootstrap/astlib/ast"
import "combinator"

fn pos(n: Int) -> ast.Pos {
  ast.Pos { offset: n, line: 1, col: n + 1 }
}

fn span(start: Int, end: Int) -> ast.Span {
  ast.Span { start: pos(start), end: pos(end) }
}

fn tok(kind: ast.TokenKind, lit: String, n: Int) -> ast.Token {
  ast.Token { kind, lit, span: span(n, n + 1) }
}

fn eof(n: Int) -> ast.Token {
  tok(ast.TokenKind.Eof, "", n)
}

fn ok(cond: Bool, msg: String) -> String {
  if cond { "" } else { msg }
}

fn first_failure(a: String, b: String) -> String {
  if a != "" { a } else { b }
}

fn test_peek_and_take_state() -> String {
  let tokens = [tok(ast.TokenKind.Ident, "x", 0), eof(1)]
  let initial = combinator.initial(tokens)
  let peeked = match combinator.run(combinator.peek(), initial) {
    .Ok(parsed) ->
      parsed.value.lit == "x" &&
        parsed.state.index == 0 &&
        parsed.state.step == 0
    .Err(_) -> false
  }
  let taken = match combinator.run(combinator.take(), initial) {
    .Ok(parsed) ->
      parsed.value.lit == "x" &&
        parsed.state.index == 1 &&
        parsed.state.step == 1
    .Err(_) -> false
  }
  ok(peeked && taken, "peek must not consume; take must consume exactly one token")
}

fn test_choice_optional_and_parse_all() -> String {
  let tokens = [tok(ast.TokenKind.Ident, "name", 0), eof(1)]
  let parser = {
    use token <- combinator.bind(combinator.choice(
      combinator.token(ast.TokenKind.IntLit),
      combinator.token(ast.TokenKind.Ident),
    ))
    combinator.pure(token.lit == "name")
  }
  let choice_ok = match combinator.parse_all(parser, tokens) {
    .Ok(value) -> value
    .Err(_) -> false
  }
  let optional_ok = match combinator.run(
    combinator.optional(combinator.token(ast.TokenKind.IntLit)),
    combinator.initial(tokens),
  ) {
    .Ok(parsed) ->
      parsed.state.index == 0 &&
        match parsed.value {
          .None -> true
          .Some(_) -> false
        }
    .Err(_) -> false
  }
  ok(choice_ok && optional_ok, "choice should retry and optional should not consume on failure")
}

fn test_repetition_and_separated() -> String {
  let tokens = [
    tok(ast.TokenKind.Ident, "a", 0),
    tok(ast.TokenKind.Comma, ",", 1),
    tok(ast.TokenKind.Ident, "b", 2),
    eof(3),
  ]
  let parsed = match combinator.parse_all(
    combinator.separated(
      combinator.token(ast.TokenKind.Ident),
      combinator.token(ast.TokenKind.Comma),
    ),
    tokens,
  ) {
    .Ok(items) ->
      list.len(items) == 2 &&
        items[0].lit == "a" &&
        items[1].lit == "b"
    .Err(_) -> false
  }
  let many1_ok = match combinator.parse_all(
    combinator.many1(combinator.token(ast.TokenKind.Ident)),
    [tok(ast.TokenKind.Ident, "x", 0), tok(ast.TokenKind.Ident, "y", 1), eof(2)],
  ) {
    .Ok(items) -> list.len(items) == 2 && items[1].lit == "y"
    .Err(_) -> false
  }
  ok(parsed && many1_ok, "separated and many1 should collect consumed tokens in order")
}

fn test_many_rejects_zero_progress_parser() -> String {
  match combinator.run(
    combinator.many(combinator.pure(1)),
    combinator.initial([eof(0)]),
  ) {
    .Err(error) -> ok(error.expected == "repeating parser must consume a token", "many should report zero-progress parser")
    .Ok(_) -> "many should reject a parser that succeeds without consuming input"
  }
}

pub fn run_all() -> String {
  let a = test_peek_and_take_state()
  let b = first_failure(a, test_choice_optional_and_parse_all())
  let c = first_failure(b, test_repetition_and_separated())
  first_failure(c, test_many_rejects_zero_progress_parser())
}
