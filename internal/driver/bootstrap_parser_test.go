package driver

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapParserCombinatorsBuildAndRun(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	mustMkdir(t, app)

	astDir, err := filepath.Abs(filepath.Join("..", "..", "bootstrap", "ast"))
	if err != nil {
		t.Fatal(err)
	}
	parserDir, err := filepath.Abs(filepath.Join("..", "..", "bootstrap", "parser"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(root, "go.work"),
		"go 1.26\n\nuse (\n\t"+astDir+"\n\t"+parserDir+"\n\t./app\n)\n")
	mustWrite(t, filepath.Join(app, "go.mod"), "module rei.bootstrap/smoke\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(app, "main.rei"), `
import "rei.bootstrap/astlib/ast"
import "rei.bootstrap/parserlib/combinator"

fn pos(n: Int) -> ast.Pos {
  ast.Pos { offset: n, line: 1, col: n + 1 }
}

fn tok(kind: ast.TokenKind, n: Int) -> ast.Token {
  ast.Token {
    kind,
    lit: "",
    span: ast.Span { start: pos(n), end: pos(n + 1) }
  }
}

fn main() -> Unit {
  let tokens = [
    tok(ast.TokenKind.LParen, 0),
    tok(ast.TokenKind.RParen, 1),
    tok(ast.TokenKind.Eof, 2),
  ]
  let pair = {
    use _ <- combinator.bind(combinator.token(ast.TokenKind.LParen))
    use _ <- combinator.bind(combinator.token(ast.TokenKind.RParen))
    combinator.pure(42)
  }
  match combinator.parse_all(pair, tokens) {
    .Ok(n) -> print_int(n)
    .Err(_) -> print_int(-1)
  }
}
`)

	code, pr, runErr := RunProject(app)
	if runErr != nil {
		t.Fatalf("bootstrap combinator run setup failed: %v", runErr)
	}
	if code != 0 || ProjectHasErrors(pr) {
		t.Fatalf("bootstrap combinator run failed with code %d:\n%s", code, RenderProjectDiagnostics(pr))
	}

	parserPR := BuildProject(parserDir)
	if ProjectHasErrors(parserPR) {
		t.Fatalf("parser library failed:\n%s", RenderProjectDiagnostics(parserPR))
	}
	var surface string
	for _, m := range parserPR.Modules {
		if m.Name == "combinator" {
			surface = m.DRei
		}
	}
	for _, want := range []string{"(alias Parser", "(fn bind", "(fn choice", "(fn many", "(fn parse_all"} {
		if !strings.Contains(surface, want) {
			t.Errorf("combinator interface missing %q:\n%s", want, surface)
		}
	}
}
