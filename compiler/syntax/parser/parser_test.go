package parser

import (
	"slices"
	"strings"
	"testing"

	"rei.dev/compiler/base/source"
	"rei.dev/compiler/syntax/lexer"
	"rei.dev/compiler/syntax/token"
	"rei.dev/surface"
)

// parseOK parses src, fails on any diagnostic, and returns the S-expression.
func parseOK(t *testing.T, src string) string {
	t.Helper()
	mod, bag := Parse(src)
	if bag.HasErrors() {
		t.Fatalf("unexpected parse errors for %q:\n%v", src, bag.All())
	}
	return strings.TrimSpace(surface.Print(mod))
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
			// A generic alias whose body ends in a glued `>>` is an alias, not a sum
			// (exercises looksLikeSum's glued-closer depth counting, SYNTAX.md §7a).
			"type Dict = Map<k, Slice<v>>",
			"(type Dict (alias (Map k (Slice v))))",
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
			"(impl Box (tparams a) (method get &self (params) (result a) (block (field self value))))",
		},
	}
	for _, c := range cases {
		if got := parseOK(t, c.src); got != c.want {
			t.Errorf("parse(%q)\n got: %s\nwant: %s", c.src, got, c.want)
		}
	}
}

// TestAngleSplitting exercises SYNTAX.md §7a: glued `>>` (and `>>=`) closing
// nested type-argument lists.
func TestAngleSplitting(t *testing.T) {
	got := parseOK(t, "fn f(m: Map<k, List<Option<v>>>) -> Int { 0 }")
	if !strings.Contains(got, "(Map k (List (Option v)))") {
		t.Fatalf("nested generics not split correctly: %s", got)
	}
}

// TestStatementTermination exercises SYNTAX.md §7c: `;` terminates statements,
// newlines are insignificant whitespace, and a block's value is its final
// expression written with no trailing `;`.
func TestStatementTermination(t *testing.T) {
	// `;` separates statements; the block's value is its final expression.
	if got := parseOK(t, "fn f() -> Int { a; b }"); !strings.Contains(got, "(block a b)") {
		t.Errorf("`;` should separate statements: %s", got)
	}
	// A pipeline / operator expression spans lines within ONE statement, because a
	// statement runs until `;` or `}` (no continuation heuristic needed).
	if got := parseOK(t, "fn f() -> Int {\n  x\n  |> g\n  |> h\n}"); !strings.Contains(got, "(pipe (pipe x g) h)") {
		t.Errorf("pipeline across lines failed: %s", got)
	}
	if got := parseOK(t, "fn f() -> Int {\n  1 +\n  2\n}"); !strings.Contains(got, "(binary + (int 1) (int 2))") {
		t.Errorf("operator continuation across lines failed: %s", got)
	}
	// A method chain spans lines within one statement.
	if got := parseOK(t, "fn f() -> Int {\n  foo\n  .bar()\n}"); !strings.Contains(got, "(method foo bar)") {
		t.Errorf("method chain across lines failed: %s", got)
	}
	// THE BUG (FINDINGS.md): a statement beginning with `&` is a fresh unary
	// reference, NOT infix bitwise-and glued to the previous statement.
	got := parseOK(t, "fn f() -> Int {\n  let x = a;\n  &b\n}")
	if strings.Contains(got, "(binary &") || !strings.Contains(got, "(unary & b)") {
		t.Errorf("leading `&` must start a fresh unary statement, not infix: %s", got)
	}
	// Because `;` is mandatory, two adjacent statements without one are a hard
	// error (newlines no longer separate). Contrast the previous grammar, where a
	// newline silently ended — or mis-continued — the statement.
	if _, bag := Parse("fn f() -> Int { let x = 1\n x }"); !bag.HasErrors() {
		t.Error("a missing `;` between statements must be a parse error")
	}
	// A trailing `;` demotes an expression block to Unit.
	if got := parseOK(t, "fn f() -> Unit { g(); }"); !strings.Contains(got, "(block (call g) (unit))") {
		t.Errorf("trailing `;` should make the block Unit-valued: %s", got)
	}
	// Match arms are comma-separated; a trailing comma is allowed.
	if got := parseOK(t, "fn f(s: Shape) -> Int {\n  match s {\n    .A -> 1,\n    .B -> 2,\n  }\n}"); strings.Count(got, "(arm ") != 2 {
		t.Errorf("comma-separated match arms failed: %s", got)
	}
}

// TestClosureVsBitwise exercises SYNTAX.md §7b.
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
fn f(s: geom::Shape) -> geom::Point {
  let p = geom::Point { x: 1, y: 2 };
  let r = geom::Shape::Rect { width: 3, height: 4 };
  match s {
    geom::Shape::Rect { width, height } -> p,
    _ -> p
  }
}`)
	for _, want := range []string{
		"(record-lit geom::Point",
		"(con-record geom::Shape::Rect",
		"(pcon-record geom::Shape::Rect",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("qualified syntax missing %q in:\n%s", want, got)
		}
	}
}

// TestModuleQualifiedTypeInValuePosition pins the fix for the upper-atom
// split-brain (#2): a module-qualified type used in value position — a bare
// `pkg::Type`, a static-member call `pkg::Type::method()`, or positional
// `pkg::Type(args)` — is reported once with an accurate "names a type, not a value"
// message. The old greedy `::`-consume produced a misleading "expected UpperIdent,
// found IDENT" instead. The supported qualified construction forms still parse.
func TestModuleQualifiedTypeInValuePosition(t *testing.T) {
	unsupported := []string{
		"fn f()->Int{ http::Client::connect(addr) }", // static member on imported type
		"fn f()->Int{ geom::Shape::area }",           // unapplied static member (function value)
		"fn f()->Int{ geom::Point }",                 // bare type reference
		"fn f()->Int{ pkg::Wrapper(5) }",             // positional construction of a qualified type
	}
	for _, src := range unsupported {
		_, bag := Parse(src)
		ds := bag.All()
		if len(ds) != 1 {
			t.Errorf("Parse(%q): got %d diagnostics, want exactly 1:\n%v", src, len(ds), ds)
			continue
		}
		if !strings.Contains(ds[0].Msg, "names a type, not a value") {
			t.Errorf("Parse(%q): message = %q, want the accurate not-a-value message", src, ds[0].Msg)
		}
		if strings.Contains(ds[0].Msg, "expected") {
			t.Errorf("Parse(%q): message = %q, must not be the misleading `expected …` cascade", src, ds[0].Msg)
		}
	}
	supported := []string{
		"fn f()->Int{ geom::Shape::Circle }",          // qualified niladic constructor
		"fn f()->Int{ geom::Shape::Rect(3, 4) }",      // qualified positional constructor
		"fn f()->Point{ geom::Point { x: 1, y: 2 } }", // qualified record literal
	}
	for _, src := range supported {
		if _, bag := Parse(src); bag.HasErrors() {
			t.Errorf("Parse(%q): unexpected errors: %v", src, bag.All())
		}
	}
}

// TestPathVsProjection checks that `::` (a compile-time path member) and `.` (a
// runtime value projection) parse to distinct nodes, so a package/file and a value
// of the same name never collide (MODULES.md §5).
func TestPathVsProjection(t *testing.T) {
	cases := []struct{ src, want string }{
		{"fn f()->Int{ strconv::atoi(s) }", "(path-call strconv atoi s)"},
		{"fn f()->Int{ strconv::max }", "(path strconv max)"},
		{"fn f()->Int{ p.dist(q) }", "(method p dist q)"},
		{"fn f()->Int{ p.x }", "(field p x)"},
		{"fn f()->Int{ Counter::start(0) }", "(path-call"},
	}
	for _, c := range cases {
		got := parseOK(t, c.src)
		if !strings.Contains(got, c.want) {
			t.Errorf("parse(%q)\n got: %s\nwant substring: %s", c.src, got, c.want)
		}
	}
}

// TestIfLetElseChains pins the Rust-like behavior (SYNTAX.md §9.4): an `if let`
// may be followed by `else if`, `else if let`, or `else { }`, exactly like a plain
// `if`. All parse with no diagnostics.
func TestIfLetElseChains(t *testing.T) {
	cases := []string{
		"fn f()->Int{ if let Some(x)=o { x } else { 0 } }",
		"fn f()->Int{ if let Some(x)=o { x } else if c { 1 } else { 0 } }",
		"fn f()->Int{ if let Some(x)=o { x } else if let Ok(y)=r { y } else { 0 } }",
	}
	for _, src := range cases {
		if _, bag := Parse(src); bag.HasErrors() {
			t.Errorf("Parse(%q): unexpected errors: %v", src, bag.All())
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
		// `$` is right-associative and looser than every other operator.
		{"fn f()->Int{ a $ b $ c }", "(binary $ a (binary $ b c))"},
		{"fn f()->Int{ a |> b $ c }", "(binary $ (pipe a b) c)"},
		{"fn f()->Int{ f $ a + 1 }", "(binary $ f (binary + a (int 1)))"},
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
		{"fn f()->Int{ match x { [h, ..t] -> h } }", "(arm (pslice (bind h) (.. t)) h)"},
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
	got := parseOK(t, "fn f()->Int{ use a, b <- pair();\n a }")
	if !strings.Contains(got, "(use ((bind a) (bind b)) (call pair))") {
		t.Errorf("use parse failed: %s", got)
	}
	got = parseOK(t, "fn f()->Int{ let mut x = 0;\n x += 1;\n x }")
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
	// parenthesized (SYNTAX.md §9.4) — and then it parses fine.
	got = parseOK(t, "fn f()->Int{ if (Foo { ok: true }).ok { 1 } else { 0 } }")
	if !strings.Contains(got, "(field (paren (record-lit Foo (ok (lit true)))) ok)") {
		t.Errorf("parenthesized record in if-head failed: %s", got)
	}
}

// TestDocComments pins the Rust-like `///` doc-comment attachment (SYNTAX.md §2):
// a run of `///` lines directly above a declaration attaches to it; a blank line,
// a plain `//`, or `////` detaches; and a `///` deeper in a preceding block is not
// mis-attached to the following declaration.
func TestDocComments(t *testing.T) {
	docOf := func(t *testing.T, src string) string {
		t.Helper()
		mod, bag := Parse(src)
		if bag.HasErrors() {
			t.Fatalf("parse errors for %q: %v", src, bag.All())
		}
		if len(mod.Decls) == 0 {
			t.Fatalf("no declarations parsed from %q", src)
		}
		switch d := mod.Decls[0].(type) {
		case *surface.FnDecl:
			return d.Doc
		case *surface.TypeDecl:
			return d.Doc
		case *surface.ImplDecl:
			return d.Doc
		case *surface.InterfaceDecl:
			return d.Doc
		case *surface.UsingDecl:
			return d.Doc
		default:
			t.Fatalf("unexpected decl type %T", d)
			return ""
		}
	}
	eqDoc := func(name, src, want string) {
		if got := docOf(t, src); got != want {
			t.Errorf("%s: doc = %q, want %q", name, got, want)
		}
	}
	eqDoc("single-line", "/// Adds two ints.\nfn add(a: Int, b: Int) -> Int { a + b }", "Adds two ints.")
	eqDoc("multi-line", "/// line one\n/// line two\ntype T = Int", "line one\nline two")
	eqDoc("across-pub", "/// exported\npub fn f() -> Int { 0 }", "exported")
	eqDoc("on-impl", "/// documented impl\nimpl Point { fn x(&self) -> Int { 0 } }", "documented impl")
	eqDoc("blank-line-detaches", "/// orphan\n\nfn f() -> Int { 0 }", "")
	eqDoc("four-slashes-not-doc", "//// not a doc\nfn f() -> Int { 0 }", "")
	eqDoc("plain-comment-not-doc", "// plain\nfn f() -> Int { 0 }", "")

	// A `///` inside a preceding block must not leak onto the next declaration.
	mod, bag := Parse("impl Foo {\n  /// inner\n  fn bar(&self) -> Int { 0 }\n}\n/// outer\ntype T = Int")
	if bag.HasErrors() {
		t.Fatalf("parse errors: %v", bag.All())
	}
	if impl, ok := mod.Decls[0].(*surface.ImplDecl); !ok || impl.Doc != "" {
		t.Errorf("impl should have no doc, got %#v", mod.Decls[0])
	}
	if td, ok := mod.Decls[1].(*surface.TypeDecl); !ok || td.Doc != "outer" {
		t.Errorf("type T doc = %q, want %q", td.Doc, "outer")
	}
}

// TestImplTypeParams pins impl-header type-parameter handling (SYNTAX.md §9.1,
// matching Go): the parameters are lowercase type variables, captured on the AST
// (positional, so typecheck can rename them onto the owner's); a concrete type
// (UpperIdent) is a specialization, which is rejected with one clear diagnostic
// while the impl body still parses.
func TestImplTypeParams(t *testing.T) {
	implOf := func(t *testing.T, mod *surface.Module) *surface.ImplDecl {
		t.Helper()
		for _, d := range mod.Decls {
			if impl, ok := d.(*surface.ImplDecl); ok {
				return impl
			}
		}
		t.Fatal("no impl decl parsed")
		return nil
	}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"impl Box<a> { fn g(&self) -> a { self.value } }", []string{"a"}},
		{"impl Box<b> { fn g(&self) -> b { self.value } }", []string{"b"}},
		{"impl Box<k, v> { fn g(&self) -> k { self.key } }", []string{"k", "v"}},
		{"impl Point { fn g(&self) -> Int { self.x } }", nil},
	} {
		mod, bag := Parse(tc.src)
		if bag.HasErrors() {
			t.Errorf("Parse(%q): unexpected errors: %v", tc.src, bag.All())
		}
		if impl := implOf(t, mod); !slices.Equal(impl.Params, tc.want) {
			t.Errorf("Parse(%q): Params = %v, want %v", tc.src, impl.Params, tc.want)
		}
	}
	// A concrete type in the header is a rejected specialization: one clear error,
	// and the impl body still parses (recovery does not eat the `{ … }`).
	_, bag := Parse("impl Box<Int> { fn g(&self) -> Int { self.value } }")
	ds := bag.All()
	if len(ds) != 1 {
		t.Fatalf("impl Box<Int>: got %d diagnostics, want 1: %v", len(ds), ds)
	}
	if !strings.Contains(ds[0].Msg, "concrete type") {
		t.Errorf("impl Box<Int>: message = %q, want it to flag the concrete type", ds[0].Msg)
	}
}

func TestReservedKeywordRejected(t *testing.T) {
	_, bag := Parse("fn f() -> Int { return 0 }")
	if !bag.HasErrors() {
		t.Fatal("expected an error: `return` is reserved in v1")
	}
}

// TestChainedTupleProjection exercises #11: the lexer glues `0.1` into one FLOAT,
// so the postfix-projection parser splits a FLOAT of the form `INT.INT` into two
// tuple projections (mirroring the §7a `>>` split). A plain `.0`, a `.field`
// after a projection, and a deeper chain all keep working.
func TestChainedTupleProjection(t *testing.T) {
	cases := []struct{ src, want string }{
		{"fn f()->Int{ t.0.1 }", "(tfield (tfield t 0) 1)"},
		{"fn f()->Int{ t.0.0 }", "(tfield (tfield t 0) 0)"},
		{"fn f()->Int{ t.0.field }", "(field (tfield t 0) field)"},
		{"fn f()->Int{ t.0 }", "(tfield t 0)"},
		{"fn f()->Int{ t.0.1.2 }", "(tfield (tfield (tfield t 0) 1) 2)"},
		{"fn f()->Float{ 1.5 }", "(float 1.5)"}, // a real float literal is untouched
	}
	for _, c := range cases {
		if got := parseOK(t, c.src); !strings.Contains(got, c.want) {
			t.Errorf("parse(%q)\n got: %s\nwant substring: %s", c.src, got, c.want)
		}
	}
}

// TestErrorRecoverySingleDiagnostic pins #12: a single stray token inside a
// structured construct yields exactly ONE diagnostic (anchored to the offender),
// not the old 6–7-deep cascade, and the parser recovers to parse the next member.
func TestErrorRecoverySingleDiagnostic(t *testing.T) {
	cases := []struct {
		name, src, msg string
		line, col      int
	}{
		{
			name: "interface-member",
			src:  "interface I {\n  fn a(&self) -> Int\n  @\n  fn b(&self) -> Int\n}",
			msg:  "expected fn, found @", line: 3, col: 3,
		},
		{
			name: "record-field",
			src:  "type R = { x: Int, @ y: Int }",
			msg:  "expected IDENT, found @", line: 1, col: 20,
		},
		{
			name: "param-list",
			src:  "fn f(x: Int, @ y: Int) -> Int { 0 }",
			msg:  "expected IDENT, found @", line: 1, col: 14,
		},
		{
			name: "block-statement",
			src:  "fn f() -> Int {\n  let x = 1;\n  @\n  x\n}",
			msg:  "expected an expression, found @", line: 3, col: 3,
		},
		{
			name: "impl-method",
			src:  "impl P {\n  fn a(&self) -> Int { 1 }\n  @\n  fn b(&self) -> Int { 2 }\n}",
			msg:  "expected fn, found @", line: 3, col: 3,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, bag := Parse(c.src)
			ds := bag.All()
			if len(ds) != 1 {
				t.Fatalf("got %d diagnostics, want exactly 1:\n%v", len(ds), ds)
			}
			if ds[0].Msg != c.msg {
				t.Errorf("message = %q, want %q", ds[0].Msg, c.msg)
			}
			if l, col := source.New("t.rei", c.src).Position(ds[0].Pos); l != c.line || col != c.col {
				t.Errorf("position = %d:%d, want %d:%d", l, col, c.line, c.col)
			}
		})
	}
}

// TestLValueValidation pins the Low finding on §9.3: the left side of an
// assignment must be a syntactic LValue
// (`"*"? lowerIdent (("." lowerIdent) | ("[" Expr "]"))*`). Non-place targets
// are rejected with a precise diagnostic anchored at the left span; real places
// parse cleanly.
func TestLValueValidation(t *testing.T) {
	// Rejected: the target is not an assignable place.
	bad := []struct {
		name, src string
		line, col int // expected anchor of the diagnostic (the left span start)
	}{
		{"arith", "fn f()->Int{ 1 + 2 = 3\n 0 }", 1, 14},
		{"call", "fn f()->Int{ g() = x\n 0 }", 1, 14},
		{"literal", "fn f()->Int{ 5 = 3\n 0 }", 1, 14},
		{"tuple-field", "fn f()->Int{ t.0 = 3\n 0 }", 1, 14},
		{"deref-call", "fn f()->Int{ *g() = 3\n 0 }", 1, 14},
	}
	for _, c := range bad {
		t.Run("reject/"+c.name, func(t *testing.T) {
			_, bag := Parse(c.src)
			ds := bag.All()
			found := false
			for _, d := range ds {
				if d.Msg == "the left side of `=` must be an assignable place" {
					found = true
					if l, col := source.New("t.rei", c.src).Position(d.Pos); l != c.line || col != c.col {
						t.Errorf("anchor = %d:%d, want %d:%d", l, col, c.line, c.col)
					}
				}
			}
			if !found {
				t.Fatalf("expected the assignable-place diagnostic, got:\n%v", ds)
			}
		})
	}

	// Accepted: each is a valid place, parses with no diagnostics.
	good := []struct{ name, src string }{
		{"ident", "fn f()->Int{ let mut x = 0;\n x = 1;\n x }"},
		{"field", "fn f()->Int{ p.x = 1;\n 0 }"},
		{"index", "fn f()->Int{ xs[0] = 1;\n 0 }"},
		{"deref", "fn f()->Int{ *r = 1;\n 0 }"},
		{"field-chain", "fn f()->Int{ p.q.x = 1;\n 0 }"},
		{"index-field", "fn f()->Int{ xs[0].x = 1;\n 0 }"},
		{"deref-field-index", "fn f()->Int{ *p.x[0] = 1;\n 0 }"},
		{"compound-index", "fn f()->Int{ xs[0] += 1;\n 0 }"},
	}
	for _, c := range good {
		t.Run("accept/"+c.name, func(t *testing.T) {
			if _, bag := Parse(c.src); bag.HasErrors() {
				t.Fatalf("valid l-value rejected for %q:\n%v", c.src, bag.All())
			}
		})
	}
}

// TestParseDoesNotMutateTokens pins the Low finding that closeAngle/splitAngle
// must not mutate the shared input token slice (an LSP layer may lex once and
// re-parse the same stream). Parsing a program with glued closers (`>>`, `>>>`,
// `>>=`-style closes) must leave the token slice byte-for-byte unchanged.
func TestParseDoesNotMutateTokens(t *testing.T) {
	srcs := []string{
		"fn f(m: Map<k, List<Option<v>>>) -> Int { 0 }", // >>> closing run
		"fn f(m: Map<k, Vec<v>>) -> Int { 0 }",          // >> closing run
		"fn g() -> Map<Int, Vec<Vec<Int>>> { x }",       // nested >>>
	}
	for _, src := range srcs {
		toks, bag := lexer.Tokenize(src)
		// Snapshot the slice contents before parsing.
		before := make([]token.Token, len(toks))
		copy(before, toks)

		// Parse over the very same slice (as a caching LSP layer would).
		p := &parser{toks: toks, bag: bag, splitPos: -1}
		_ = p.parseModule()

		if len(toks) != len(before) {
			t.Fatalf("token slice length changed for %q: %d -> %d", src, len(before), len(toks))
		}
		for i := range before {
			if toks[i] != before[i] {
				t.Errorf("parsing mutated token[%d] for %q:\n before %v\n after  %v", i, src, before[i], toks[i])
			}
		}
	}
}

// TestIllegalTokenNotDoubleReported pins the Medium follow-on: when the offender
// is a token.ILLEGAL the lexer already reported it, so the parser suppresses its
// own duplicate diagnostic but still recovers (one diagnostic total, from the
// lexer).
func TestIllegalTokenNotDoubleReported(t *testing.T) {
	// A backtick is ILLEGAL; placed where a parameter name is expected.
	src := "fn f(x: Int, ` y: Int) -> Int { 0 }"
	_, bag := Parse(src)
	ds := bag.All()
	if len(ds) != 1 {
		t.Fatalf("got %d diagnostics, want exactly 1 (lexer's, not a parser duplicate):\n%v", len(ds), ds)
	}
	// The single diagnostic is the lexer's, naming the bad character.
	if !strings.Contains(ds[0].Msg, "`") {
		t.Errorf("diagnostic %q should be the lexer's report of the backtick", ds[0].Msg)
	}
}
