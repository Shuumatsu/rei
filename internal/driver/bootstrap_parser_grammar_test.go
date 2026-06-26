package driver

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rei.dev/shared/token"
	"rei.dev/syntax/lexer"
)

func TestBootstrapParserParsesRepresentativeModule(t *testing.T) {
	const input = `import "fmt"

pub using Mapper<a, b> = fn(a) -> b
pub type Shape<a> = Empty | Rect { width: Int, height: Int, value: a } derive(Eq)
pub interface Sized { fn area(self) -> Int }
impl Shape<a> {
  fn area(self) -> Int {
    match self {
      .Empty -> 0
      .Rect { width, height } -> width * height
    }
  }
}
fn compute(s: Shape<Int>) -> Result<Int, String> {
  let mut n = 1
  n += 2
  use x <- result.try(Ok(n))
  if let .Rect { width, height } = s {
    Ok(width * height + x)
  } else {
    Err("empty")
  }
}`

	tokens, bag := lexer.Tokenize(input)
	if bag.HasErrors() {
		t.Fatalf("fixture lex failed: %v", bag.All())
	}

	root := t.TempDir()
	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	astDir, _ := filepath.Abs(filepath.Join("..", "..", "bootstrap", "ast"))
	parserDir, _ := filepath.Abs(filepath.Join("..", "..", "bootstrap", "parser"))
	mustWrite(t, filepath.Join(root, "go.work"),
		"go 1.26\n\nuse (\n\t"+astDir+"\n\t"+parserDir+"\n\t./app\n)\n")
	mustWrite(t, filepath.Join(app, "go.mod"), "module rei.bootstrap/grammar-smoke\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(app, "main.rei"), grammarSmokeSource(tokens))

	code, pr, err := RunProject(app)
	if err != nil {
		t.Fatalf("grammar smoke setup failed: %v", err)
	}
	if code != 0 || ProjectHasErrors(pr) {
		t.Fatalf("grammar smoke failed with code %d:\n%s", code, RenderProjectDiagnostics(pr))
	}
}

func grammarSmokeSource(tokens []token.Token) string {
	var items []string
	for _, tok := range tokens {
		items = append(items, fmt.Sprintf(
			"ast.Token { kind: ast.TokenKind.%s, lit: %s, span: ast.Span { start: ast.Pos { offset: %d, line: %d, col: %d }, end: ast.Pos { offset: %d, line: %d, col: %d } } }",
			bootstrapTokenKind(tok.Kind), strconv.Quote(tok.Lit),
			tok.Pos.Offset, tok.Pos.Line, tok.Pos.Col,
			tok.End.Offset, tok.End.Line, tok.End.Col,
		))
	}
	return `import "rei.bootstrap/astlib/ast"
import "rei.bootstrap/parserlib/parser"

fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn is_mapper(decl: ast.DeclKind) -> Bool {
  match decl {
    .UsingDecl { name, params } -> name == "Mapper" && list.len(params) == 2
    _ -> false
  }
}

fn is_shape(decl: ast.DeclKind) -> Bool {
  match decl {
    .TypeDecl { name, params } -> name == "Shape" && list.len(params) == 1
    _ -> false
  }
}

fn is_sized(decl: ast.DeclKind) -> Bool {
  match decl {
    .InterfaceDecl { name } -> name == "Sized"
    _ -> false
  }
}

fn is_impl(decl: ast.DeclKind) -> Bool {
  match decl {
    .ImplDecl { methods } -> list.len(methods) == 1
    _ -> false
  }
}

fn is_compute(decl: ast.DeclKind) -> Bool {
  match decl {
    .FnDecl { name } -> name == "compute"
    _ -> false
  }
}

fn verify(m: ast.Module) -> Unit {
  if list.len(m.imports) == 1 &&
    list.len(m.decls) == 5 &&
    is_mapper(m.decls[0].kind) &&
    is_shape(m.decls[1].kind) &&
    is_sized(m.decls[2].kind) &&
    is_impl(m.decls[3].kind) &&
    is_compute(m.decls[4].kind) {
    print_int(42)
  } else {
    bad()
  }
}

fn main() -> Unit {
  let tokens = [
` + "    " + strings.Join(items, ",\n    ") + `,
  ]
  match parser.parse(tokens) {
    .Ok(module) -> verify(module)
    .Err(_) -> bad()
  }
}
`
}

func bootstrapTokenKind(k token.Kind) string {
	names := map[token.Kind]string{
		token.ILLEGAL: "Illegal", token.EOF: "Eof", token.NEWLINE: "Newline",
		token.IDENT: "Ident", token.UIDENT: "UpperIdent", token.INT: "IntLit",
		token.FLOAT: "FloatLit", token.STRING: "StringLit", token.BYTE: "ByteLit",
		token.PUB: "Pub", token.FN: "Fn", token.TYPE: "TypeKw", token.INTERFACE: "Interface",
		token.IMPL: "Impl", token.DERIVE: "Derive", token.WHERE: "Where", token.LET: "Let",
		token.MUT: "Mut", token.USE: "Use", token.USING: "Using", token.MATCH: "Match",
		token.IF: "If", token.ELSE: "Else", token.IMPORT: "Import", token.AS: "As",
		token.SELF: "SelfKw", token.TRUE: "True", token.FALSE: "False", token.UNSAFE: "Unsafe",
		token.UNION: "Union", token.WHILE: "While", token.FOR: "For", token.IN: "In",
		token.BREAK: "Break", token.CONTINUE: "Continue", token.RETURN: "Return",
		token.LOOP: "Loop", token.TRAIT: "Trait", token.MOD: "Mod", token.TEST: "Test",
		token.LPAREN: "LParen", token.RPAREN: "RParen", token.LBRACE: "LBrace",
		token.RBRACE: "RBrace", token.LBRACK: "LBracket", token.RBRACK: "RBracket",
		token.COMMA: "Comma", token.DOT: "Dot", token.COLON: "Colon", token.SEMI: "Semi", token.AT: "At",
		token.PLUS: "Plus", token.MINUS: "Minus", token.STAR: "Star", token.SLASH: "Slash",
		token.PERCENT: "Percent", token.BANG: "Bang", token.AMP: "Amp", token.CARET: "Caret",
		token.PIPE: "Pipe", token.LT: "Lt", token.GT: "Gt", token.ASSIGN: "Assign",
		token.ARROW: "Arrow", token.LARROW: "LeftArrow", token.PIPEGT: "PipeGt",
		token.DOTDOT: "DotDot", token.DOTDOTEQ: "DotDotEq", token.EQ: "EqEq",
		token.NEQ: "NotEq", token.LE: "LessEq", token.GE: "GreaterEq",
		token.ANDAND: "AndAnd", token.OROR: "OrOr", token.SHL: "ShiftLeft",
		token.SHR: "ShiftRight", token.PLUSEQ: "PlusEq", token.MINUSEQ: "MinusEq",
		token.STAREQ: "StarEq", token.SLASHEQ: "SlashEq", token.PERCENTEQ: "PercentEq",
		token.AMPEQ: "AmpEq", token.PIPEEQ: "PipeEq", token.CARETEQ: "CaretEq",
		token.SHLEQ: "ShiftLeftEq", token.SHREQ: "ShiftRightEq",
	}
	return names[k]
}
