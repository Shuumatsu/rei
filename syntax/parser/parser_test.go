package parser

import (
	"strings"
	"testing"

	"rei.dev/syntax/ast"
)

// parseOK parses src, fails on any diagnostic, and returns the S-expression.
func parseOK(t *testing.T, src string) string {
	t.Helper()
	mod, bag := Parse(src)
	if bag.HasErrors() {
		t.Fatalf("unexpected parse errors for %q:\n%v", src, bag.All())
	}
	return strings.TrimSpace(ast.Print(mod))
}

func TestDeclarations(t *testing.T) {
	cases := []struct{ src, want string }{
		{
			"type Color = Red | Green | Blue",
			"(type Color (sum (variant Red) (variant Green) (variant Blue)))",
		},
		{
			"type Point = { x: Int, y: Int } derive(Eq, Show)",
			"(type Point (record (x Int) (y Int)) (derive Eq Show))",
		},
		{
			"type Id = Int",
			"(type Id (alias Int))",
		},
		{
			"using Pos = Int",
			"(using Pos Int)",
		},
		{
			"pub using Bytes = List<Byte>",
			"(using pub Bytes (List Byte))",
		},
		{
			// Multi-line sum with a niladic FIRST variant (OCaml-style): the
			// leading-`|` continuation lets the variant list span lines.
			"type Tree =\n    Leaf\n  | Branch(Tree)",
			"(type Tree (sum (variant Leaf) (variant Branch Tree)))",
		},
		{
			// Multi-line sum with a leading `|` before every variant.
			"type Color2 =\n  | Red\n  | Green\n  | Blue",
			"(type Color2 (sum (variant Red) (variant Green) (variant Blue)))",
		},
		{
			"pub type Box<a> = { value: a }",
			"(type pub Box (tparams a) (record (value a)))",
		},
		{
			"fn id(x: Int) -> Int { x }",
			"(fn id (params (x Int)) (result Int) (block x))",
		},
		{
			"interface Show { fn show(&self) -> String }",
			"(interface Show (sig show &self (params) (result String)))",
		},
		{
			"interface ReadWriter: Reader + Writer { fn flush(&mut self) -> Unit }",
			"(interface ReadWriter (embeds Reader Writer) (sig flush &mut-self (params) (result Unit)))",
		},
		{
			"impl Point { fn show(&self) -> String { self.name } }",
			"(impl Point (method show &self (params) (result String) (block (field self name))))",
		},
		{
			"impl Box<a> { fn get(&self) -> a { self.value } }",
			"(impl Box (method get &self (params) (result a) (block (field self value))))",
		},
	}
	for _, c := range cases {
		if got := parseOK(t, c.src); got != c.want {
			t.Errorf("parse(%q)\n got: %s\nwant: %s", c.src, got, c.want)
		}
	}
}

// TestAngleSplitting exercises GRAMMAR.md §7a: glued `>>` (and `>>=`) closing
// nested type-argument lists.
func TestAngleSplitting(t *testing.T) {
	got := parseOK(t, "fn f(m: Map<k, List<Option<v>>>) -> Int { 0 }")
	if !strings.Contains(got, "(Map k (List (Option v)))") {
		t.Fatalf("nested generics not split correctly: %s", got)
	}
}

// TestNewlineContinuation exercises GRAMMAR.md §7c.
func TestNewlineContinuation(t *testing.T) {
	// Leading |> continues across lines.
	got := parseOK(t, "fn f() -> Int {\n  x\n  |> g\n  |> h\n}")
	if !strings.Contains(got, "(pipe (pipe x g) h)") {
		t.Errorf("leading |> continuation failed: %s", got)
	}
	// Trailing binary operator continues across lines.
	got = parseOK(t, "fn f() -> Int {\n  1 +\n  2\n}")
	if !strings.Contains(got, "(binary + (int 1) (int 2))") {
		t.Errorf("trailing-operator continuation failed: %s", got)
	}
	// A plain newline separates statements.
	got = parseOK(t, "fn f() -> Int {\n  a\n  b\n}")
	if !strings.Contains(got, "(block a b)") {
		t.Errorf("newline should separate statements: %s", got)
	}
	// Leading . continues a method chain.
	got = parseOK(t, "fn f() -> Int {\n  foo\n  .bar()\n}")
	if !strings.Contains(got, "(method foo bar)") {
		t.Errorf("leading-dot continuation failed: %s", got)
	}
}

// TestClosureVsBitwise exercises GRAMMAR.md §7b.
func TestClosureVsBitwise(t *testing.T) {
	// Leading | opens a closure; its body stops at the separating comma.
	got := parseOK(t, "fn f() -> Int { g(|x| a + b, c) }")
	if !strings.Contains(got, "(call g (closure ((bind x)) (binary + a b)) c)") {
		t.Errorf("closure body should stop at comma: %s", got)
	}
	// Infix | is bitwise-or; || is logical-or.
	got = parseOK(t, "fn f() -> Int { a | b }")
	if !strings.Contains(got, "(binary | a b)") {
		t.Errorf("infix | should be bitwise-or: %s", got)
	}
	got = parseOK(t, "fn f() -> Bool { a || b }")
	if !strings.Contains(got, "(binary || a b)") {
		t.Errorf("infix || should be logical-or: %s", got)
	}
	// Zero-argument closure.
	got = parseOK(t, "fn f() -> Int { || work() }")
	if !strings.Contains(got, "(closure () (call work))") {
		t.Errorf("zero-arg closure failed: %s", got)
	}
}

func TestModuleQualifiedConstructionAndPattern(t *testing.T) {
	got := parseOK(t, `
fn f(s: geom.Shape) -> geom.Point {
  let p = geom.Point { x: 1, y: 2 }
  let r = geom.Shape.Rect { width: 3, height: 4 }
  match s {
    geom.Shape.Rect { width, height } -> p
    _ -> p
  }
}`)
	for _, want := range []string{
		"(record-lit geom.Point",
		"(con-record geom.Shape.Rect",
		"(pcon-record geom.Shape.Rect",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("qualified syntax missing %q in:\n%s", want, got)
		}
	}
}

func TestPrecedence(t *testing.T) {
	cases := []struct{ src, want string }{
		{"fn f()->Int{ 1 + 2 * 3 }", "(binary + (int 1) (binary * (int 2) (int 3)))"},
		{"fn f()->Int{ a * b + c }", "(binary + (binary * a b) c)"},
		{"fn f()->Int{ -a * b }", "(binary * (unary - a) b)"},
		{"fn f()->Int{ x + 1 |> g }", "(pipe (binary + x (int 1)) g)"},
		{"fn f()->Bool{ a && b || c }", "(binary || (binary && a b) c)"},
	}
	for _, c := range cases {
		got := parseOK(t, c.src)
		if !strings.Contains(got, c.want) {
			t.Errorf("parse(%q)\n got: %s\nwant substring: %s", c.src, got, c.want)
		}
	}
}

func TestComparisonDoesNotChain(t *testing.T) {
	_, bag := Parse("fn f() -> Bool { a < b < c }")
	if !bag.HasErrors() {
		t.Fatal("expected an error for chained comparison")
	}
}

func TestPatterns(t *testing.T) {
	cases := []struct{ src, want string }{
		{"fn f()->Int{ match x { Some(y) -> y, None -> 0 } }", "(arm (pcon Some (bind y)) y)"},
		{"fn f()->Int{ match x { .Circle(r) -> r } }", "(arm (pcon .Circle (bind r)) r)"},
		{"fn f()->Int{ match x { (a, b) -> a } }", "(arm (ptuple (bind a) (bind b)) a)"},
		{"fn f()->Int{ match x { [h, ..t] -> h } }", "(arm (plist (bind h) (.. t)) h)"},
		{"fn f()->Int{ match x { 1 | 2 | 3 -> 0, _ -> 1 } }", "(arm (por (plit 1) (plit 2) (plit 3)) (int 0))"},
		{"fn f()->Int{ match x { whole @ Some(y) -> y } }", "(arm (as whole (pcon Some (bind y))) y)"},
	}
	for _, c := range cases {
		got := parseOK(t, c.src)
		if !strings.Contains(got, c.want) {
			t.Errorf("parse(%q)\n got: %s\nwant substring: %s", c.src, got, c.want)
		}
	}
}

func TestUseAndAssign(t *testing.T) {
	got := parseOK(t, "fn f()->Int{ use a, b <- pair()\n a }")
	if !strings.Contains(got, "(use ((bind a) (bind b)) (call pair))") {
		t.Errorf("use parse failed: %s", got)
	}
	got = parseOK(t, "fn f()->Int{ let mut x = 0\n x += 1\n x }")
	if !strings.Contains(got, "(assign += x (int 1))") {
		t.Errorf("compound assign parse failed: %s", got)
	}
}

func TestImports(t *testing.T) {
	got := parseOK(t, "import \"strconv\"\nimport \"net/http\" as http\nfn f()->Int{0}")
	if !strings.Contains(got, `(import "strconv")`) || !strings.Contains(got, `(import "net/http" as http)`) {
		t.Errorf("import parse failed: %s", got)
	}
}

func TestRecordLiterals(t *testing.T) {
	got := parseOK(t, "fn f()->Point{ Point { x: 1, y: 2 } }")
	if !strings.Contains(got, "(record-lit Point (x (int 1)) (y (int 2)))") {
		t.Errorf("record literal failed: %s", got)
	}
	got = parseOK(t, "fn f()->Point{ { ..base, x: 5 } }")
	if !strings.Contains(got, "(record-upd base (x (int 5)))") {
		t.Errorf("record update failed: %s", got)
	}
	// In an if head a bare record literal collides with the block, so it must be
	// parenthesized (GRAMMAR.md §9.4) — and then it parses fine.
	got = parseOK(t, "fn f()->Int{ if (Foo { ok: true }).ok { 1 } else { 0 } }")
	if !strings.Contains(got, "(field (paren (record-lit Foo (ok (lit true)))) ok)") {
		t.Errorf("parenthesized record in if-head failed: %s", got)
	}
}

func TestReservedKeywordRejected(t *testing.T) {
	_, bag := Parse("fn f() -> Int { return 0 }")
	if !bag.HasErrors() {
		t.Fatal("expected an error: `return` is reserved in v1")
	}
}
