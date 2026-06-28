import "rei.bootstrap/astlib/ast"
import "combinator"
import "parser"

fn pos(n: Int) -> ast.Pos {
  ast.Pos { offset: n, line: 1, col: n + 1 }
}

fn span(start: Int, end: Int) -> ast.Span {
  ast.Span { start: pos(start), end: pos(end) }
}

fn tok(kind: ast.TokenKind, lit: String, n: Int) -> ast.Token {
  ast.Token { kind, lit, span: span(n, n + 1) }
}

fn ident(name: String, n: Int) -> ast.Token {
  tok(ast.TokenKind.Ident, name, n)
}

fn upper(name: String, n: Int) -> ast.Token {
  tok(ast.TokenKind.UpperIdent, name, n)
}

fn int_lit(value: String, n: Int) -> ast.Token {
  tok(ast.TokenKind.IntLit, value, n)
}

fn string_lit(value: String, n: Int) -> ast.Token {
  tok(ast.TokenKind.StringLit, value, n)
}

fn sym(kind: ast.TokenKind, n: Int) -> ast.Token {
  tok(kind, "", n)
}

fn eof(n: Int) -> ast.Token {
  sym(ast.TokenKind.Eof, n)
}

fn ok(cond: Bool, msg: String) -> String {
  if cond { "" } else { msg }
}

fn first_failure(a: String, b: String) -> String {
  if a != "" { a } else { b }
}

fn test_parse_import_and_function() -> String {
  let tokens = [
    sym(ast.TokenKind.Import, 0), string_lit("fmt", 1), sym(ast.TokenKind.As, 2), ident("f", 3),
    sym(ast.TokenKind.Newline, 4),
    sym(ast.TokenKind.Pub, 5), sym(ast.TokenKind.Fn, 6), ident("id", 7),
    sym(ast.TokenKind.LParen, 8), ident("x", 9), sym(ast.TokenKind.Colon, 10), upper("Int", 11), sym(ast.TokenKind.RParen, 12),
    sym(ast.TokenKind.Arrow, 13), upper("Int", 14),
    sym(ast.TokenKind.LBrace, 15), ident("x", 16), sym(ast.TokenKind.RBrace, 17),
    eof(18),
  ]
  match parser.parse(tokens) {
    .Ok(module) ->
      ok(
        list.len(module.imports) == 1 &&
          module.imports[0].path == "fmt" &&
          match module.imports[0].alias {
            .Some(alias) -> alias == "f"
            .None -> false
          } &&
          list.len(module.decls) == 1 &&
          match module.decls[0].kind {
            .FnDecl { is_pub, name, params, result, body } ->
              is_pub &&
                name == "id" &&
                list.len(params) == 1 &&
                params[0].name == "x" &&
                match result.kind {
                  .NamedType { name } -> name == "Int"
                  _ -> false
                } &&
                list.len(body.stmts) == 1
            _ -> false
          },
        "parser should read import aliases and public function declarations",
      )
    .Err(_) -> "parser rejected import/function fixture"
  }
}

fn test_parse_type_interface_and_impl() -> String {
  let tokens = [
    sym(ast.TokenKind.Pub, 0), sym(ast.TokenKind.TypeKw, 1), upper("Box", 2),
    sym(ast.TokenKind.Lt, 3), ident("a", 4), sym(ast.TokenKind.Gt, 5),
    sym(ast.TokenKind.Assign, 6), upper("Some", 7), sym(ast.TokenKind.LParen, 8), ident("a", 9), sym(ast.TokenKind.RParen, 10),
    sym(ast.TokenKind.Pipe, 11), upper("None", 12),
    sym(ast.TokenKind.Derive, 13), sym(ast.TokenKind.LParen, 14), upper("Eq", 15), sym(ast.TokenKind.RParen, 16),
    sym(ast.TokenKind.Newline, 17),
    sym(ast.TokenKind.Pub, 18), sym(ast.TokenKind.Interface, 19), upper("Named", 20),
    sym(ast.TokenKind.LBrace, 21), sym(ast.TokenKind.Fn, 22), ident("name", 23),
    sym(ast.TokenKind.LParen, 24), sym(ast.TokenKind.Amp, 25), sym(ast.TokenKind.SelfKw, 26), sym(ast.TokenKind.RParen, 27),
    sym(ast.TokenKind.Arrow, 28), upper("String", 29), sym(ast.TokenKind.RBrace, 30),
    sym(ast.TokenKind.Newline, 31),
    sym(ast.TokenKind.Impl, 32), upper("Box", 33), sym(ast.TokenKind.Lt, 34), ident("a", 35), sym(ast.TokenKind.Gt, 36),
    sym(ast.TokenKind.LBrace, 37), sym(ast.TokenKind.Fn, 38), ident("is_some", 39),
    sym(ast.TokenKind.LParen, 40), sym(ast.TokenKind.SelfKw, 41), sym(ast.TokenKind.RParen, 42),
    sym(ast.TokenKind.Arrow, 43), upper("Bool", 44),
    sym(ast.TokenKind.LBrace, 45), sym(ast.TokenKind.True, 46), sym(ast.TokenKind.RBrace, 47), sym(ast.TokenKind.RBrace, 48),
    eof(49),
  ]
  match parser.parse(tokens) {
    .Ok(module) ->
      ok(
        list.len(module.decls) == 3 &&
          match module.decls[0].kind {
            .TypeDecl { is_pub, name, params, derives } ->
              is_pub && name == "Box" && list.len(params) == 1 && params[0] == "a" &&
                list.len(derives) == 1 && derives[0] == "Eq"
            _ -> false
          } &&
          match module.decls[1].kind {
            .InterfaceDecl { is_pub, name, methods } ->
              is_pub && name == "Named" && list.len(methods) == 1 && methods[0].name == "name"
            _ -> false
          } &&
          match module.decls[2].kind {
            .ImplDecl { ty, params, methods } ->
              ty.name == "Box" && list.len(params) == 1 && list.len(methods) == 1 && methods[0].name == "is_some"
            _ -> false
          },
        "parser should read type, interface, and impl declarations",
      )
    .Err(_) -> "parser rejected type/interface/impl fixture"
  }
}

fn test_parse_expression_precedence() -> String {
  let tokens = [
    sym(ast.TokenKind.Fn, 0), ident("calc", 1), sym(ast.TokenKind.LParen, 2), sym(ast.TokenKind.RParen, 3),
    sym(ast.TokenKind.Arrow, 4), upper("Int", 5),
    sym(ast.TokenKind.LBrace, 6),
    int_lit("1", 7), sym(ast.TokenKind.Plus, 8), int_lit("2", 9), sym(ast.TokenKind.Star, 10), int_lit("3", 11),
    sym(ast.TokenKind.RBrace, 12),
    eof(13),
  ]
  match parser.parse(tokens) {
    .Ok(module) ->
      ok(
        match module.decls[0].kind {
          .FnDecl { body } ->
            match body.stmts[0].kind {
              .ExprStmt(expr) ->
                match expr.kind {
                  .BinaryExpr { op, left, right } ->
                    op == ast.TokenKind.Plus &&
                      match left.kind {
                        .LiteralExpr { lit } -> lit == "1"
                        _ -> false
                      } &&
                      match right.kind {
                        .BinaryExpr { op } -> op == ast.TokenKind.Star
                        _ -> false
                      }
                  _ -> false
                }
              _ -> false
            }
          _ -> false
        },
        "parser should preserve multiplication precedence under addition",
      )
    .Err(_) -> "parser rejected precedence fixture"
  }
}

fn test_parse_failure_reports_expected_token() -> String {
  let tokens = [
    sym(ast.TokenKind.Fn, 0), ident("bad", 1), sym(ast.TokenKind.LParen, 2), sym(ast.TokenKind.RParen, 3),
    sym(ast.TokenKind.Arrow, 4), upper("Int", 5),
    sym(ast.TokenKind.LBrace, 6), int_lit("1", 7),
    eof(8),
  ]
  match parser.parse(tokens) {
    .Err(error) -> ok(error.expected == "statement separator or }", "parser should report missing block close")
    .Ok(_) -> "parser should reject an unterminated block"
  }
}

pub fn run_all() -> String {
  let a = test_parse_import_and_function()
  let b = first_failure(a, test_parse_type_interface_and_impl())
  let c = first_failure(b, test_parse_expression_precedence())
  first_failure(c, test_parse_failure_reports_expected_token())
}
