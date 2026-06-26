package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rei.dev/shared/token"
	"rei.dev/syntax/lexer"
)

func TestBootstrapParserAcceptsExistingFixtures(t *testing.T) {
	fixtures := []string{
		repoPath(t, "syntax", "parser", "testdata", "parse", "decls.rei"),
		repoPath(t, "syntax", "parser", "testdata", "parse", "shape.rei"),
		repoPath(t, "syntax", "parser", "testdata", "parse", "tuple1.rei"),
		repoPath(t, "examples", "aliases.rei"),
		repoPath(t, "examples", "generics.rei"),
		repoPath(t, "examples", "showcase", "main.rei"),
	}
	for _, fixture := range fixtures {
		fixture := fixture
		t.Run(filepath.ToSlash(fixture), func(t *testing.T) {
			src, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			tokens, bag := lexer.Tokenize(string(src))
			if bag.HasErrors() {
				t.Fatalf("fixture lex failed: %v", bag.All())
			}
			runBootstrapParserAcceptance(t, filepath.Base(fixture), tokens)
		})
	}
}

func repoPath(t *testing.T, elems ...string) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			return filepath.Join(append([]string{dir}, elems...)...)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root containing go.work")
		}
		dir = parent
	}
}

func runBootstrapParserAcceptance(t *testing.T, name string, tokens []token.Token) {
	t.Helper()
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
	mustWrite(t, filepath.Join(app, "go.mod"), "module rei.bootstrap/conformance-"+strings.TrimSuffix(name, ".rei")+"\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(app, "main.rei"), parserAcceptanceSource(tokens))

	code, pr, runErr := RunProject(app)
	if runErr != nil {
		t.Fatalf("bootstrap parser conformance setup failed: %v", runErr)
	}
	if code != 0 || ProjectHasErrors(pr) {
		t.Fatalf("bootstrap parser rejected fixture with code %d:\n%s", code, RenderProjectDiagnostics(pr))
	}
}

func parserAcceptanceSource(tokens []token.Token) string {
	return `import "rei.bootstrap/astlib/ast"
import "rei.bootstrap/parserlib/parser"

fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn main() -> Unit {
  let tokens = [
` + "    " + strings.Join(bootstrapTokenExprs(tokens), ",\n    ") + `,
  ]
  match parser.parse(tokens) {
    .Ok(_) -> print_int(1)
    .Err(_) -> bad()
  }
}
`
}

func bootstrapTokenExprs(tokens []token.Token) []string {
	items := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		items = append(items, fmt.Sprintf(
			"ast.Token { kind: ast.TokenKind.%s, lit: %s, span: ast.Span { start: ast.Pos { offset: %d, line: %d, col: %d }, end: ast.Pos { offset: %d, line: %d, col: %d } } }",
			bootstrapTokenKind(tok.Kind), strconv.Quote(tok.Lit),
			tok.Pos.Offset, tok.Pos.Line, tok.Pos.Col,
			tok.End.Offset, tok.End.Line, tok.End.Col,
		))
	}
	return items
}
