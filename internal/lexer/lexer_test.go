package lexer

import (
	"testing"

	"rei/internal/token"
)

// kinds lexes src and returns the token kinds, dropping the trailing EOF.
func kinds(t *testing.T, src string) []token.Kind {
	t.Helper()
	toks, errs := Tokenize(src)
	if len(errs) != 0 {
		t.Fatalf("unexpected lex errors: %v", errs)
	}
	var ks []token.Kind
	for _, tok := range toks {
		if tok.Kind == token.EOF {
			break
		}
		ks = append(ks, tok.Kind)
	}
	return ks
}

func eq(t *testing.T, got, want []token.Kind) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("token count: got %d %v, want %d %v", len(got), got, len(want), want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("token %d: got %s, want %s\n  got:  %v\n  want: %v", i, got[i], want[i], got, want)
		}
	}
}

func TestFunctionDecl(t *testing.T) {
	src := "fn add(a: Int, b: Int) -> Int {\n  let x = a + b\n  x\n}\n"
	want := []token.Kind{
		token.FN, token.IDENT, token.LPAREN,
		token.IDENT, token.COLON, token.UIDENT, token.COMMA,
		token.IDENT, token.COLON, token.UIDENT, token.RPAREN,
		token.ARROW, token.UIDENT, token.LBRACE, token.NEWLINE,
		token.LET, token.IDENT, token.ASSIGN, token.IDENT, token.PLUS, token.IDENT, token.NEWLINE,
		token.IDENT, token.NEWLINE,
		token.RBRACE, token.NEWLINE,
	}
	eq(t, kinds(t, src), want)
}

func TestCaseDistinguishesIdentVsType(t *testing.T) {
	toks, errs := Tokenize("foo Bar _x List")
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	want := []token.Kind{token.IDENT, token.UIDENT, token.IDENT, token.UIDENT, token.EOF}
	for i, k := range want {
		if toks[i].Kind != k {
			t.Fatalf("tok %d: got %s, want %s", i, toks[i].Kind, k)
		}
	}
}

func TestKeywordsAndContextual(t *testing.T) {
	// `where`, `union`, `impl`, `derive` are keywords now.
	eq(t, kinds(t, "pub fn union interface impl derive where let mut use match"),
		[]token.Kind{token.PUB, token.FN, token.UNION, token.INTERFACE, token.IMPL,
			token.DERIVE, token.WHERE, token.LET, token.MUT, token.USE, token.MATCH})
}

func TestOperatorsMaximalMunch(t *testing.T) {
	eq(t, kinds(t, "-> <- |> :: .. ..= == != <= >= && || << >> >>= <<= += &mut"),
		[]token.Kind{
			token.ARROW, token.LARROW, token.PIPEGT, token.COLONCOLON, token.DOTDOT,
			token.DOTDOTEQ, token.EQ, token.NEQ, token.LE, token.GE, token.ANDAND,
			token.OROR, token.SHL, token.SHR, token.SHREQ, token.SHLEQ, token.PLUSEQ,
			token.AMP, token.MUT, // &mut == AMP + `mut` keyword
		})
}

func TestAngleBracketsAreSeparate(t *testing.T) {
	// Map<k, List<v>> — the lexer leaves >> glued (SHR); the parser splits it.
	eq(t, kinds(t, "Map<k, List<v>>"),
		[]token.Kind{token.UIDENT, token.LT, token.IDENT, token.COMMA,
			token.UIDENT, token.LT, token.IDENT, token.SHR})
}

func TestNumbers(t *testing.T) {
	toks, errs := Tokenize("0 42 1_000 0xFF 0b1010 0o755 3.14 6.02e23 1e9")
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	want := []struct {
		k token.Kind
		s string
	}{
		{token.INT, "0"}, {token.INT, "42"}, {token.INT, "1_000"}, {token.INT, "0xFF"},
		{token.INT, "0b1010"}, {token.INT, "0o755"}, {token.FLOAT, "3.14"},
		{token.FLOAT, "6.02e23"}, {token.FLOAT, "1e9"},
	}
	for i, w := range want {
		if toks[i].Kind != w.k || toks[i].Lit != w.s {
			t.Fatalf("tok %d: got %s, want %s(%q)", i, toks[i], w.k, w.s)
		}
	}
}

func TestRangeVsFloat(t *testing.T) {
	// "1..5" must be INT DOTDOT INT, not a float.
	eq(t, kinds(t, "1..5"), []token.Kind{token.INT, token.DOTDOT, token.INT})
	// "t.0" tuple access: IDENT DOT INT.
	eq(t, kinds(t, "t.0"), []token.Kind{token.IDENT, token.DOT, token.INT})
}

func TestStringsAndComments(t *testing.T) {
	src := `let s = "a\"b\n" // trailing
/* block /* nested */ done */ let t = r#"raw"#`
	want := []token.Kind{
		token.LET, token.IDENT, token.ASSIGN, token.STRING, token.NEWLINE,
		token.LET, token.IDENT, token.ASSIGN, token.STRING,
	}
	eq(t, kinds(t, src), want)
}

func TestUnitVsTuple(t *testing.T) {
	// The lexer doesn't decide Unit vs tuple; it just emits parens/commas.
	eq(t, kinds(t, "() (a, b)"),
		[]token.Kind{token.LPAREN, token.RPAREN, token.LPAREN, token.IDENT,
			token.COMMA, token.IDENT, token.RPAREN})
}

func TestPositions(t *testing.T) {
	toks, _ := Tokenize("a\n  b")
	if toks[0].Pos.Line != 1 || toks[0].Pos.Col != 1 {
		t.Fatalf("a at %s, want 1:1", toks[0].Pos)
	}
	// toks: IDENT(a) NEWLINE IDENT(b) EOF
	if toks[2].Kind != token.IDENT || toks[2].Pos.Line != 2 || toks[2].Pos.Col != 3 {
		t.Fatalf("b at %s (%s), want 2:3", toks[2].Pos, toks[2].Kind)
	}
}
