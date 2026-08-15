package token

import "testing"

// TestLookupKeywords checks every v1 keyword spelling maps to its keyword Kind.
func TestLookupKeywords(t *testing.T) {
	cases := map[string]Kind{
		"pub": PUB, "fn": FN, "type": TYPE, "interface": INTERFACE, "impl": IMPL,
		"derive": DERIVE, "where": WHERE, "let": LET, "mut": MUT, "use": USE,
		"using": USING, "match": MATCH, "if": IF, "else": ELSE, "import": IMPORT,
		"as": AS, "self": SELF, "true": TRUE, "false": FALSE, "unsafe": UNSAFE,
	}
	for spelling, want := range cases {
		t.Run(spelling, func(t *testing.T) {
			if got := Lookup(spelling); got != want {
				t.Errorf("Lookup(%q) = %v, want %v", spelling, got, want)
			}
			if !want.IsKeyword() {
				t.Errorf("%v should report IsKeyword()", want)
			}
			if want.IsReserved() {
				t.Errorf("%v is a v1 keyword, must not report IsReserved()", want)
			}
		})
	}
}

// TestLookupReserved checks the reserved-but-unimplemented keywords map to their
// reserved Kind and classify as reserved (not as a v1 keyword).
func TestLookupReserved(t *testing.T) {
	cases := map[string]Kind{
		"union": UNION, "while": WHILE, "for": FOR, "in": IN, "break": BREAK,
		"continue": CONTINUE, "return": RETURN, "loop": LOOP, "trait": TRAIT,
		"mod": MOD, "test": TEST,
	}
	for spelling, want := range cases {
		t.Run(spelling, func(t *testing.T) {
			if got := Lookup(spelling); got != want {
				t.Errorf("Lookup(%q) = %v, want %v", spelling, got, want)
			}
			if !want.IsReserved() {
				t.Errorf("%v should report IsReserved()", want)
			}
			if want.IsKeyword() {
				t.Errorf("%v is reserved, must not report IsKeyword()", want)
			}
		})
	}
}

// TestLookupIdents checks non-keyword spellings classify by the case of their
// leading rune: upper-case-leading → UIDENT (types/constructors), everything else
// (lower-case, leading underscore, leading digit-after-letter) → IDENT.
func TestLookupIdents(t *testing.T) {
	cases := []struct {
		ident string
		want  Kind
	}{
		{"x", IDENT},
		{"foo", IDENT},
		{"foo_bar", IDENT},
		{"_", IDENT},       // a bare underscore is an IDENT, not a keyword
		{"_hidden", IDENT}, // leading underscore → IDENT
		{"camelCase", IDENT},
		{"a", IDENT},     // a lone type-variable name
		{"List", UIDENT}, // type/constructor
		{"Some", UIDENT}, // constructor
		{"Option", UIDENT},
		{"A", UIDENT},
		{"X123", UIDENT},
		// Keyword-like but not exact: still an identifier.
		{"fnx", IDENT},
		{"Fn", UIDENT},   // capitalized → UIDENT, not the `fn` keyword
		{"Type", UIDENT}, // capitalized → UIDENT, not the `type` keyword
		{"matches", IDENT},
	}
	for _, tc := range cases {
		t.Run(tc.ident, func(t *testing.T) {
			if got := Lookup(tc.ident); got != tc.want {
				t.Errorf("Lookup(%q) = %v, want %v", tc.ident, got, tc.want)
			}
		})
	}
}

// TestLookupEmptyIsIllegal: an empty spelling is ILLEGAL, never IDENT/UIDENT.
func TestLookupEmptyIsIllegal(t *testing.T) {
	if got := Lookup(""); got != ILLEGAL {
		t.Errorf("Lookup(%q) = %v, want ILLEGAL", "", got)
	}
}

// TestKindClassificationDisjoint checks IsKeyword and IsReserved never both hold,
// and that non-keyword kinds (literals, punctuation, operators) report neither.
func TestKindClassificationDisjoint(t *testing.T) {
	for k := ILLEGAL; k <= SHREQ; k++ {
		if k.IsKeyword() && k.IsReserved() {
			t.Errorf("%v reports BOTH IsKeyword and IsReserved", k)
		}
	}
	for _, k := range []Kind{ILLEGAL, EOF, NEWLINE, IDENT, UIDENT, INT, FLOAT,
		STRING, BYTE, LPAREN, RPAREN, PLUS, ARROW, EQ, ASSIGN, AT} {
		if k.IsKeyword() {
			t.Errorf("%v should not be a keyword", k)
		}
		if k.IsReserved() {
			t.Errorf("%v should not be reserved", k)
		}
	}
}

// TestKindString checks the human-readable spelling of representative kinds,
// including the unknown-kind fallback.
func TestKindString(t *testing.T) {
	cases := []struct {
		k    Kind
		want string
	}{
		{ILLEGAL, "ILLEGAL"}, {EOF, "EOF"}, {NEWLINE, "NEWLINE"},
		{IDENT, "IDENT"}, {UIDENT, "UIDENT"}, {INT, "INT"},
		{PUB, "pub"}, {FN, "fn"}, {MATCH, "match"},
		{ARROW, "->"}, {EQ, "=="}, {LE, "<="}, {SHR, ">>"}, {ASSIGN, "="},
		{LPAREN, "("}, {AT, "@"}, {PIPEGT, "|>"}, {DOTDOTEQ, "..="},
	}
	for _, tc := range cases {
		if got := tc.k.String(); got != tc.want {
			t.Errorf("Kind(%d).String() = %q, want %q", int(tc.k), got, tc.want)
		}
	}
	// An out-of-range kind falls back to "Kind(N)".
	bogus := Kind(9999)
	if got := bogus.String(); got != "Kind(9999)" {
		t.Errorf("unknown Kind.String() = %q, want %q", got, "Kind(9999)")
	}
}

// TestPosString checks the line:col rendering.
func TestPosString(t *testing.T) {
	cases := []struct {
		pos  Pos
		want string
	}{
		{Pos{Offset: 0, Line: 1, Col: 1}, "1:1"},
		{Pos{Offset: 42, Line: 3, Col: 17}, "3:17"},
		{Pos{Offset: 100, Line: 10, Col: 1}, "10:1"},
	}
	for _, tc := range cases {
		if got := tc.pos.String(); got != tc.want {
			t.Errorf("Pos%+v.String() = %q, want %q", tc.pos, got, tc.want)
		}
	}
}

// TestPosOrderingByOffset documents that Offset is the canonical span unit used
// for ordering: an earlier token has a smaller Offset.
func TestPosOrderingByOffset(t *testing.T) {
	a := Pos{Offset: 5, Line: 1, Col: 6}
	b := Pos{Offset: 12, Line: 2, Col: 3}
	if a.Offset >= b.Offset {
		t.Errorf("expected a (%v) to precede b (%v) by Offset", a, b)
	}
	// Same offset compares equal regardless of line/col bookkeeping.
	c := Pos{Offset: 5, Line: 99, Col: 99}
	if a.Offset != c.Offset {
		t.Errorf("equal-offset positions must compare equal by Offset")
	}
}

// TestTokenString checks the Token renderer: a literal-bearing token shows its
// quoted Lit, a NEWLINE (even with a Lit) and a literal-less token show just the
// kind.
func TestTokenString(t *testing.T) {
	cases := []struct {
		tok  Token
		want string
	}{
		{Token{Kind: IDENT, Lit: "foo"}, `IDENT("foo")`},
		{Token{Kind: INT, Lit: "42"}, `INT("42")`},
		{Token{Kind: STRING, Lit: `"hi"`}, `STRING("\"hi\"")`},
		{Token{Kind: PLUS}, "+"},                     // no Lit → just the kind
		{Token{Kind: NEWLINE, Lit: "\n"}, "NEWLINE"}, // NEWLINE never shows its Lit
		{Token{Kind: EOF}, "EOF"},
		{Token{Kind: UIDENT, Lit: "Option"}, `UIDENT("Option")`},
	}
	for _, tc := range cases {
		if got := tc.tok.String(); got != tc.want {
			t.Errorf("Token%+v.String() = %q, want %q", tc.tok, got, tc.want)
		}
	}
}

// TestKeywordRoundTrip checks every keyword/reserved Kind's String() spelling
// looks itself back up to the same Kind — the spelling table and the lookup table
// agree (single source of truth).
func TestKeywordRoundTrip(t *testing.T) {
	for k := keywordsStart + 1; k < keywordsEnd; k++ {
		if got := Lookup(k.String()); got != k {
			t.Errorf("keyword round-trip: Lookup(%q) = %v, want %v", k.String(), got, k)
		}
	}
	for k := reservedStart + 1; k < reservedEnd; k++ {
		if got := Lookup(k.String()); got != k {
			t.Errorf("reserved round-trip: Lookup(%q) = %v, want %v", k.String(), got, k)
		}
	}
}
