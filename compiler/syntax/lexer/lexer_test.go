package lexer

import (
	"strings"
	"testing"

	"rei.dev/compiler/base/source"
	"rei.dev/compiler/syntax/token"
)

// kinds lexes src and returns the token kinds, dropping the trailing EOF. It
// fails the test on any lexical error.
func kinds(t *testing.T, src string) []token.Kind {
	t.Helper()
	toks, bag := Tokenize(src)
	if bag.HasErrors() {
		t.Fatalf("unexpected lex errors: %v", bag.All())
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
	src := "fn add(a: Int, b: Int) -> Int {\n  let x = a + b;\n  x\n}\n"
	want := []token.Kind{
		token.FN, token.IDENT, token.LPAREN,
		token.IDENT, token.COLON, token.UIDENT, token.COMMA,
		token.IDENT, token.COLON, token.UIDENT, token.RPAREN,
		token.ARROW, token.UIDENT, token.LBRACE,
		token.LET, token.IDENT, token.ASSIGN, token.IDENT, token.PLUS, token.IDENT, token.SEMI,
		token.IDENT,
		token.RBRACE,
	}
	eq(t, kinds(t, src), want)
}

func TestCaseDistinguishesIdentVsType(t *testing.T) {
	eq(t, kinds(t, "foo Bar _x List"),
		[]token.Kind{token.IDENT, token.UIDENT, token.IDENT, token.UIDENT})
}

func TestKeywordsAndReserved(t *testing.T) {
	eq(t, kinds(t, "pub fn type interface impl derive where let mut use match if else import as self unsafe"),
		[]token.Kind{token.PUB, token.FN, token.TYPE, token.INTERFACE, token.IMPL,
			token.DERIVE, token.WHERE, token.LET, token.MUT, token.USE, token.MATCH,
			token.IF, token.ELSE, token.IMPORT, token.AS, token.SELF, token.UNSAFE})

	// Reserved-but-unimplemented words still lex to dedicated kinds so the parser
	// can reject them (SYNTAX.md §4).
	eq(t, kinds(t, "union while for in break continue return loop trait mod test"),
		[]token.Kind{token.UNION, token.WHILE, token.FOR, token.IN, token.BREAK,
			token.CONTINUE, token.RETURN, token.LOOP, token.TRAIT, token.MOD, token.TEST})

	for _, k := range []token.Kind{token.FN, token.MATCH, token.UNSAFE} {
		if !k.IsKeyword() {
			t.Errorf("%s should be a keyword", k)
		}
	}
	for _, k := range []token.Kind{token.LOOP, token.TRAIT, token.MOD, token.TEST} {
		if !k.IsReserved() {
			t.Errorf("%s should be reserved", k)
		}
	}
}

func TestOperatorsMaximalMunch(t *testing.T) {
	eq(t, kinds(t, "-> <- |> .. ..= == != <= >= && || << >> >>= <<= += &mut"),
		[]token.Kind{
			token.ARROW, token.LARROW, token.PIPEGT, token.DOTDOT, token.DOTDOTEQ,
			token.EQ, token.NEQ, token.LE, token.GE, token.ANDAND, token.OROR,
			token.SHL, token.SHR, token.SHREQ, token.SHLEQ, token.PLUSEQ,
			token.AMP, token.MUT, // &mut == AMP + the `mut` keyword
		})
}

func TestDollarLexesAsSingleOp(t *testing.T) {
	eq(t, kinds(t, "f $ x"), []token.Kind{token.IDENT, token.DOLLAR, token.IDENT})
}

func TestAngleBracketsStayGlued(t *testing.T) {
	// Map<k, List<v>> — the lexer leaves ">>" glued (SHR); the parser splits it.
	eq(t, kinds(t, "Map<k, List<v>>"),
		[]token.Kind{token.UIDENT, token.LT, token.IDENT, token.COMMA,
			token.UIDENT, token.LT, token.IDENT, token.SHR})
}

func TestNumbers(t *testing.T) {
	toks, bag := Tokenize("0 42 1_000 0xFF 0b1010 0o755 3.14 6.02e23 1e9")
	if bag.HasErrors() {
		t.Fatalf("errors: %v", bag.All())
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

func TestRangeVsFloatAndTupleAccess(t *testing.T) {
	eq(t, kinds(t, "1..5"), []token.Kind{token.INT, token.DOTDOT, token.INT})
	eq(t, kinds(t, "t.0"), []token.Kind{token.IDENT, token.DOT, token.INT})
}

func TestStringsAndComments(t *testing.T) {
	src := `let s = "a\"b\n" // trailing
/* block /* nested */ done */ let t = r#"raw"#`
	want := []token.Kind{
		token.LET, token.IDENT, token.ASSIGN, token.STRING,
		token.LET, token.IDENT, token.ASSIGN, token.STRING,
	}
	eq(t, kinds(t, src), want)
}

func TestDocCommentIsTrivia(t *testing.T) {
	// /// doc comments are trivia in v1 (attachment deferred). Newlines are also
	// trivia (SYNTAX.md §1), so only the two real tokens remain.
	eq(t, kinds(t, "/// doc\nfn f"), []token.Kind{token.FN, token.IDENT})
}

func TestUnitVsTuple(t *testing.T) {
	eq(t, kinds(t, "() (a, b)"),
		[]token.Kind{token.LPAREN, token.RPAREN, token.LPAREN, token.IDENT,
			token.COMMA, token.IDENT, token.RPAREN})
}

func TestPositionsAndSpans(t *testing.T) {
	const src = "a\n  bb"
	toks, _ := Tokenize(src)
	f := source.New("t.rei", src)
	// A token carries a byte offset; the file's line index is what turns one into
	// a line and column, and it is the only thing that does.
	if l, c := f.Position(toks[0].Pos); l != 1 || c != 1 {
		t.Fatalf("a at %d:%d, want 1:1", l, c)
	}
	// toks: IDENT(a) IDENT(bb) EOF — newlines are trivia, so bb is the second token
	// and sits on line 2.
	if l, c := f.Position(toks[1].Pos); toks[1].Kind != token.IDENT || l != 2 || c != 3 {
		t.Fatalf("bb at %d:%d (%s), want 2:3", l, c, toks[1].Kind)
	}
	if _, c := f.Position(toks[1].End); c != 5 { // "bb" spans cols 3..5
		t.Fatalf("bb end col %d, want 5", c)
	}
}

func TestErrorsReported(t *testing.T) {
	_, bag := Tokenize("let x = `")
	if !bag.HasErrors() {
		t.Fatal("expected a lexical error for the backtick")
	}
	_, bag = Tokenize(`"unterminated`)
	if !bag.HasErrors() {
		t.Fatal("expected an unterminated-string error")
	}
}

// TestNonASCIIIdentPolicy pins the v1 identifier policy (SYNTAX.md §3): letters
// are ASCII, so a multibyte rune is NOT part of an identifier. The lexer scans
// over runes (#10), so `café` lexes as the ASCII ident `caf` followed by exactly
// ONE ILLEGAL token spanning the whole `é` rune (bytes 3..5) — not one mojibake
// ILLEGAL per byte — and reports exactly one diagnostic that names the real rune.
func TestNonASCIIIdentPolicy(t *testing.T) {
	toks, bag := Tokenize("café")
	// Drop EOF.
	if n := len(toks); n == 0 || toks[n-1].Kind != token.EOF {
		t.Fatalf("token stream must end in EOF: %v", toks)
	}
	toks = toks[:len(toks)-1]
	if len(toks) != 2 {
		t.Fatalf("got %d tokens %v, want 2 (IDENT, ILLEGAL)", len(toks), toks)
	}
	if toks[0].Kind != token.IDENT || toks[0].Lit != "caf" {
		t.Errorf("token 0 = %v, want IDENT(%q)", toks[0], "caf")
	}
	il := toks[1]
	if il.Kind != token.ILLEGAL || il.Lit != "é" {
		t.Errorf("token 1 = %v, want ILLEGAL(%q)", il, "é")
	}
	// The ILLEGAL span covers the full 2-byte rune (offsets 3..5), not a half rune.
	if il.Pos != 3 || il.End != 5 {
		t.Errorf("ILLEGAL span = [%d,%d), want [3,5)", il.Pos, il.End)
	}
	ds := bag.All()
	if len(ds) != 1 {
		t.Fatalf("got %d diagnostics %v, want exactly 1", len(ds), ds)
	}
	if !strings.Contains(ds[0].Msg, `"é"`) {
		t.Errorf("diagnostic %q should name the real rune é", ds[0].Msg)
	}
	if ds[0].Pos != 3 || ds[0].End != 5 {
		t.Errorf("diagnostic span = [%d,%d), want [3,5)", ds[0].Pos, ds[0].End)
	}
}

// TestNonASCIIInsideIdentAndMultibyte covers a multibyte rune mid-identifier and
// a 3-byte rune: each yields a single ILLEGAL/diagnostic over the whole rune.
func TestNonASCIIInsideIdentAndMultibyte(t *testing.T) {
	// A 3-byte rune (’ U+2019, the typographic apostrophe) spans 3 bytes.
	toks, bag := Tokenize("a’b")
	toks = toks[:len(toks)-1] // drop EOF
	if len(toks) != 3 || toks[0].Kind != token.IDENT || toks[1].Kind != token.ILLEGAL || toks[2].Kind != token.IDENT {
		t.Fatalf("got %v, want IDENT ILLEGAL IDENT", toks)
	}
	if toks[1].Pos != 1 || toks[1].End != 4 {
		t.Errorf("ILLEGAL span = [%d,%d), want [1,4) (3-byte rune)", toks[1].Pos, toks[1].End)
	}
	if n := len(bag.All()); n != 1 {
		t.Fatalf("got %d diagnostics, want 1", n)
	}
}

// TestInvalidUTF8Resyncs asserts that a raw invalid UTF-8 byte yields one
// single-byte ILLEGAL/diagnostic and the lexer resyncs to the next byte (#10).
func TestInvalidUTF8Resyncs(t *testing.T) {
	toks, bag := Tokenize("x\xffy")
	toks = toks[:len(toks)-1] // drop EOF
	if len(toks) != 3 || toks[1].Kind != token.ILLEGAL {
		t.Fatalf("got %v, want IDENT ILLEGAL IDENT", toks)
	}
	if toks[1].Pos != 1 || toks[1].End != 2 {
		t.Errorf("ILLEGAL span = [%d,%d), want [1,2)", toks[1].Pos, toks[1].End)
	}
	if toks[2].Kind != token.IDENT || toks[2].Lit != "y" {
		t.Errorf("lexer should resync to `y` after the bad byte, got %v", toks[2])
	}
	ds := bag.All()
	if len(ds) != 1 || !strings.Contains(ds[0].Msg, "UTF-8") {
		t.Fatalf("got %v, want one invalid-UTF-8 diagnostic", ds)
	}
}

// hasLexError reports whether Tokenize(src) produced any diagnostic.
func hasLexError(src string) bool {
	_, bag := Tokenize(src)
	return bag.HasErrors()
}

// TestNumericLiteralValidation pins SYNTAX.md §5: the lexer — not the Go backend,
// which sees the literal text verbatim — is the authority on numeric-literal
// well-formedness. Bad radix digits, a missing exponent, a stray `_`, and an
// octal-looking leading zero (which Go would silently read as octal) are rejected;
// well-formed literals lex cleanly.
func TestNumericLiteralValidation(t *testing.T) {
	good := []string{
		"0", "42", "1_000", "1_000_000", "0xFF", "0XFF", "0o755", "0b1010",
		"0x0", "3.14", "6.02e23", "1e9", "1E9", "1.5e-3", "1.5e+3", "0.5", "0.0",
		"1_0.0_1", "0xdead_beef",
	}
	for _, s := range good {
		if hasLexError(s) {
			_, bag := Tokenize(s)
			t.Errorf("Tokenize(%q) reported errors, want none: %v", s, bag.All())
		}
	}
	bad := []string{
		"0755",   // a leading-zero decimal would silently become a Go octal constant
		"00",     // ditto
		"0b1234", // 2,3,4 are not binary digits
		"0o999",  // 8,9 are not octal digits
		"0o8",    // 8 is not an octal digit
		"0x",     // no hexadecimal digits
		"0o",     // no octal digits
		"0b",     // no binary digits
		"0x_",    // `_` with no surrounding digits
		"1e",     // missing exponent digits
		"1e+",    // ditto
		"1_",     // trailing underscore
		"1__0",   // doubled underscore
		"1_.0",   // underscore not between digits
	}
	for _, s := range bad {
		if !hasLexError(s) {
			t.Errorf("Tokenize(%q) reported no error, want a malformed-literal diagnostic", s)
		}
	}
}

// TestByteLiteralValidation pins SYNTAX.md §5: a byte literal holds exactly one
// character or escape. An empty or multi-character literal is a rei error, not a
// deferred Go error on the verbatim-emitted literal.
func TestByteLiteralValidation(t *testing.T) {
	good := []string{`'a'`, `'Z'`, `'0'`, `' '`, `'\n'`, `'\t'`, `'\\'`, `'\''`, `'\0'`}
	for _, s := range good {
		if hasLexError(s) {
			_, bag := Tokenize(s)
			t.Errorf("Tokenize(%q) reported errors, want none: %v", s, bag.All())
		}
	}
	bad := []string{`''`, `'ab'`, `'abc'`}
	for _, s := range bad {
		if !hasLexError(s) {
			t.Errorf("Tokenize(%q) reported no error, want a byte-literal diagnostic", s)
		}
	}
}
