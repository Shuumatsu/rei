package server

import (
	"context"
	"slices"
	"sort"
	"strings"
	"testing"

	"rei.dev/lsp/internal/workspace"
)

// decodedTok is one semantic token after the delta stream is expanded back to
// absolute coordinates.
type decodedTok struct {
	line, char, length uint32
	typ                string
	mods               []string
}

// decodeTokens expands the LSP delta-encoded 5-tuple stream and validates the
// structural invariants every well-formed stream must satisfy.
func decodeTokens(t *testing.T, data []uint32) []decodedTok {
	t.Helper()
	if len(data)%5 != 0 {
		t.Fatalf("token data length %d is not a multiple of 5", len(data))
	}
	var out []decodedTok
	var line, char uint32
	for i := 0; i < len(data); i += 5 {
		dl, dc, length, tIdx, mBits := data[i], data[i+1], data[i+2], data[i+3], data[i+4]
		if dl == 0 {
			char += dc
		} else {
			line += dl
			char = dc
		}
		if int(tIdx) >= len(semanticTokenTypes) {
			t.Fatalf("token type index %d out of range", tIdx)
		}
		if length == 0 {
			t.Fatalf("zero-length token at %d:%d", line, char)
		}
		d := decodedTok{line: line, char: char, length: length, typ: semanticTokenTypes[tIdx]}
		for bit, name := range semanticTokenModifiers {
			if mBits&(1<<uint(bit)) != 0 {
				d.mods = append(d.mods, name)
			}
		}
		out = append(out, d)
	}
	// Stream must be sorted non-decreasing by (line, char) and no two tokens may
	// share a position.
	for i := 1; i < len(out); i++ {
		p, c := out[i-1], out[i]
		if c.line < p.line || (c.line == p.line && c.char <= p.char) {
			t.Fatalf("tokens out of order at index %d: (%d:%d) then (%d:%d)", i, p.line, p.char, c.line, c.char)
		}
	}
	return out
}

// lexemeAt returns the source slice a token covers, assuming ASCII source (so a
// UTF-16 char offset equals a byte column).
func lexemeAt(src string, d decodedTok) string {
	off := 0
	for l := uint32(0); l < d.line; l++ {
		nl := strings.IndexByte(src[off:], '\n')
		if nl < 0 {
			return ""
		}
		off += nl + 1
	}
	off += int(d.char)
	end := off + int(d.length)
	if off > len(src) || end > len(src) {
		return ""
	}
	return src[off:end]
}

func hasModifier(d decodedTok, m string) bool {
	return slices.Contains(d.mods, m)
}

func buildTokens(t *testing.T, src string) (*workspace.Document, []decodedTok) {
	t.Helper()
	doc := workspace.New().Update("file:///test.rei", src, 1)
	res, err := (&Server{}).semanticTokens(context.Background(), doc)
	if err != nil {
		t.Fatalf("semanticTokens returned error: %v", err)
	}
	return doc, decodeTokens(t, res.Data)
}

const cleanSrc = `type Color = Red | Green | Blue

fn pick(c: Color) -> Int {
  match c {
    .Red -> 1,
    .Green -> 2,
    .Blue -> 3
  }
}

fn main() -> Unit {
  let chosen = pick(Color::Red);
  print_int(chosen)
}
`

func TestSemanticTokens_CleanProgram(t *testing.T) {
	doc, toks := buildTokens(t, cleanSrc)
	if doc.Info == nil {
		t.Fatal("expected the clean program to type-check (Info populated); sema layer would be inactive otherwise")
	}

	// want asserts that some token with the given lexeme has the given type and
	// includes every modifier listed.
	want := func(lexeme, typ string, mods ...string) {
		t.Helper()
		for _, d := range toks {
			if lexemeAt(cleanSrc, d) != lexeme || d.typ != typ {
				continue
			}
			ok := true
			for _, m := range mods {
				if !hasModifier(d, m) {
					ok = false
					break
				}
			}
			if ok {
				return
			}
		}
		t.Errorf("no %q token of type %q with modifiers %v", lexeme, typ, mods)
	}

	want("Color", "type")
	want("pick", "function", "declaration") // declaration site
	want("pick", "function")                // call site (sema: Σ function)
	want("main", "function", "declaration")
	want("Int", "type")
	want("Unit", "type")
	want("Red", "enumMember")                       // variant decl / use
	want("chosen", "variable", "readonly")          // immutable let binding
	want("print_int", "function", "defaultLibrary") // built-in
	want("match", "keyword")
	want("c", "parameter", "declaration")

	// Constructor owner type stays a type; the dotted variant is an enumMember.
	want("Color", "type")
}

func TestSemanticTokens_MutBindingHasNoReadonly(t *testing.T) {
	const src = `fn count() -> Int {
  let mut n = 0;
  n = n + 1;
  n
}
`
	doc, toks := buildTokens(t, src)
	if doc.Info == nil {
		t.Fatal("expected the program to type-check")
	}
	var sawN bool
	for _, d := range toks {
		if lexemeAt(src, d) == "n" {
			sawN = true
			if hasModifier(d, "readonly") {
				t.Errorf("a `let mut` binding `n` should not be readonly at %d:%d", d.line, d.char)
			}
		}
	}
	if !sawN {
		t.Fatal("expected to find tokens for the binding `n`")
	}
}

func TestSemanticTokens_BrokenFileDegradesGracefully(t *testing.T) {
	// Deliberate syntax errors: unbalanced paren and a dangling `=`. The parser
	// recovers a partial AST and sema is skipped, so only lexer (+ partial AST)
	// layers apply. Highlighting must still work and never panic.
	const src = `fn broken( {
  let x =
  print_int(42
}
`
	_, toks := buildTokens(t, src)
	if len(toks) == 0 {
		t.Fatal("expected lexer-layer tokens even on a broken file")
	}
	// Keywords and the integer literal must still be colored from the lexer layer.
	foundKeyword, foundNumber := false, false
	for _, d := range toks {
		switch {
		case d.typ == "keyword" && lexemeAt(src, d) == "fn":
			foundKeyword = true
		case d.typ == "number" && lexemeAt(src, d) == "42":
			foundNumber = true
		}
	}
	if !foundKeyword {
		t.Error("expected the `fn` keyword to be colored even on a broken file")
	}
	if !foundNumber {
		t.Error("expected the numeric literal `42` to be colored even on a broken file")
	}
}

func TestSemanticTokens_CommentsAndMultiline(t *testing.T) {
	const src = "// a line comment\nfn f() -> Int { 1 } /* a\nmultiline */\n"
	_, toks := buildTokens(t, src)
	var commentTokens int
	for _, d := range toks {
		if d.typ == "comment" {
			commentTokens++
		}
	}
	// One line comment + a block comment split across two source lines = 3.
	if commentTokens != 3 {
		t.Errorf("expected 3 comment tokens (1 line + 2-line block split), got %d", commentTokens)
	}
}

func TestSemanticTokens_CRLF(t *testing.T) {
	// The lexer keeps the trailing CR in a line comment's text; the emitted token
	// length must still cover only the visible characters, not the CR.
	const src = "// a comment\r\nfn f() -> Int { 1 }\r\n"
	_, toks := buildTokens(t, src)
	var sawComment bool
	for _, d := range toks {
		if d.typ != "comment" {
			continue
		}
		sawComment = true
		if want := utf16Len("// a comment"); d.length != want {
			t.Errorf("comment length = %d, want %d (CR must be excluded)", d.length, want)
		}
	}
	if !sawComment {
		t.Fatal("expected a comment token")
	}
}

func TestSemanticTokens_NonASCIIColumn(t *testing.T) {
	// `"é"` is 4 UTF-8 bytes but 3 UTF-16 code units, so a token after it on the
	// same line must use the UTF-16 column (4), not the byte column (5). This
	// exercises the full lexer->emitter path, independent of parse/check success.
	const src = "\"é\" abc\n"
	_, toks := buildTokens(t, src)
	var str, ident *decodedTok
	for i := range toks {
		switch toks[i].typ {
		case "string":
			str = &toks[i]
		case "variable":
			ident = &toks[i]
		}
	}
	if str == nil || ident == nil {
		t.Fatalf("expected a string and a variable token, got %+v", toks)
	}
	if str.char != 0 || str.length != 3 {
		t.Errorf(`string "é" token = char %d len %d, want char 0 len 3`, str.char, str.length)
	}
	if ident.char != 4 || ident.length != 3 {
		t.Errorf("ident after multibyte char = char %d len %d, want char 4 len 3 (UTF-16, not byte)", ident.char, ident.length)
	}
}

func TestUTF16Helpers(t *testing.T) {
	cases := []struct {
		s    string
		want uint32
	}{
		{"", 0},
		{"abc", 3},
		{"héllo", 5}, // é is one UTF-16 unit
		{"a𝟙b", 4},   // 𝟙 (U+1D7D9) is a surrogate pair => 2 units
		{"😀", 2},     // emoji outside the BMP => 2 units
	}
	for _, c := range cases {
		if got := utf16Len(c.s); got != c.want {
			t.Errorf("utf16Len(%q) = %d, want %d", c.s, got, c.want)
		}
	}

	// On a line with a non-ASCII char, an LSP char offset must map past the right
	// number of bytes. "é" is 2 bytes but 1 UTF-16 unit.
	text := "lét = 1\n"
	if got := utf16ToByteOffset(text, 0, 2); got != 3 {
		t.Errorf("utf16ToByteOffset past 'lé' = %d, want 3 (byte offset)", got)
	}
	if got := utf16ToByteOffset(text, 0, 0); got != 0 {
		t.Errorf("utf16ToByteOffset at line start = %d, want 0", got)
	}
	if got := utf16ToByteOffset(text, 5, 0); got != -1 {
		t.Errorf("utf16ToByteOffset on out-of-range line = %d, want -1", got)
	}
	// A position targeting the low surrogate of a supplementary character clamps
	// to the character's start (𝟙 = U+1D7D9: 4 bytes, 2 UTF-16 units), it must not
	// advance past the whole character.
	if got := utf16ToByteOffset("𝟙x\n", 0, 1); got != 0 {
		t.Errorf("utf16ToByteOffset at low surrogate = %d, want 0 (clamp to char start)", got)
	}
}

func TestSemanticTokens_ClosureParameterUseSite(t *testing.T) {
	// A closure parameter (and the binders of a destructuring one) and their uses
	// are all colored "parameter", not "variable" — exercising the sema inParams
	// path through checkPattern.
	const src = "fn apply() -> Int {\n  let f = |x: Int| x + 1;\n  let g = |(a, b): (Int, Int)| a + b;\n  f(2) + g((3, 4))\n}\n"
	doc := workspace.New().Update("file:///cl.rei", src, 1)
	if doc.Info == nil {
		t.Fatal("expected the program to type-check")
	}
	toks := decodeTokens(t, mustTokens(t, doc))
	for _, name := range []string{"x", "a", "b"} {
		var seen int
		for _, d := range toks {
			if lexemeAt(src, d) != name {
				continue
			}
			seen++
			if d.typ != "parameter" {
				t.Errorf("closure binder %q at %d:%d is %q, want parameter", name, d.line, d.char, d.typ)
			}
		}
		if seen < 2 {
			t.Errorf("expected a declaration and a use of %q, saw %d token(s)", name, seen)
		}
	}
}

func mustTokens(t *testing.T, doc *workspace.Document) []uint32 {
	t.Helper()
	res, err := (&Server{}).semanticTokens(context.Background(), doc)
	if err != nil {
		t.Fatalf("semanticTokens error: %v", err)
	}
	return res.Data
}

func TestSemanticTokens_ParameterUseSite(t *testing.T) {
	// Both the declaration AND the use of a parameter are colored "parameter"
	// (use-sites were previously downgraded to "variable").
	const src = "fn pick(c: Int) -> Int { c }\n"
	doc := workspace.New().Update("file:///p.rei", src, 1)
	if doc.Info == nil {
		t.Fatal("expected the program to type-check")
	}
	res, err := (&Server{}).semanticTokens(context.Background(), doc)
	if err != nil {
		t.Fatal(err)
	}
	var sawC bool
	for _, d := range decodeTokens(t, res.Data) {
		if lexemeAt(src, d) != "c" {
			continue
		}
		sawC = true
		if d.typ != "parameter" {
			t.Errorf("expected `c` to be a parameter token, got %q at %d:%d", d.typ, d.line, d.char)
		}
	}
	if !sawC {
		t.Fatal("expected to find `c` tokens")
	}
}

// Guard against accidental legend drift between the type list and modifier list.
func TestLegendConsistency(t *testing.T) {
	if len(semanticTokenTypes) == 0 || len(semanticTokenModifiers) == 0 {
		t.Fatal("legend must be non-empty")
	}
	// The st* constants must index into the type slice without going out of range.
	if int(stOperator) != len(semanticTokenTypes)-1 {
		t.Errorf("stOperator index %d != last type index %d", stOperator, len(semanticTokenTypes)-1)
	}
	// Sanity: types are unique.
	seen := map[string]bool{}
	sorted := append([]string(nil), semanticTokenTypes...)
	sort.Strings(sorted)
	for _, s := range sorted {
		if seen[s] {
			t.Errorf("duplicate token type %q", s)
		}
		seen[s] = true
	}
}
