// Package lexer turns rei source text into a token stream (GRAMMAR.md §1–§6).
//
// It does no layout analysis: rei uses braces and `;` terminators, and newlines
// are insignificant whitespace — trivia, like spaces (GRAMMAR.md §1, §7c). The
// lexer also never splits a glued ">>" (token.SHR) — that is the type parser's
// job (GRAMMAR.md §7a). Comments (including "///" doc comments) are treated as
// trivia in v1; attaching doc comments is deferred.
//
// The lexer is the single authority on literal well-formedness (§5): it validates
// numeric radix/exponent digits, `_` placement, and byte-literal length, and
// reports a rei-anchored diagnostic for a malformed literal. That matters because
// codegen emits a numeric/byte literal's text verbatim into Go — an unchecked
// leading-zero decimal such as `0755` would otherwise become a Go octal constant.
package lexer

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/token"
	"rei.dev/compiler/syntax/strlit"
)

// Lexer scans a single source string.
type Lexer struct {
	src      string
	off      int // current byte offset
	line     int // 1-based
	col      int // 1-based, in bytes
	bag      *diag.Bag
	comments []token.Comment // collected comment trivia, in source order
}

// New returns a Lexer over src reporting into bag.
func New(src string, bag *diag.Bag) *Lexer {
	return &Lexer{src: src, off: 0, line: 1, col: 1, bag: bag}
}

// Tokenize scans the whole input, returning the tokens (always ending in EOF)
// and a bag of any lexical errors.
func Tokenize(src string) ([]token.Token, *diag.Bag) {
	toks, _, bag := TokenizeWithComments(src)
	return toks, bag
}

// TokenizeWithComments is Tokenize plus the collected comment trivia (in source
// order), used by `rei fmt` to restore comments.
func TokenizeWithComments(src string) ([]token.Token, []token.Comment, *diag.Bag) {
	bag := &diag.Bag{}
	l := New(src, bag)
	var toks []token.Token
	for {
		t := l.Next()
		toks = append(toks, t)
		if t.Kind == token.EOF {
			break
		}
	}
	return toks, l.comments, bag
}

func (l *Lexer) pos() token.Pos { return token.Pos{Offset: l.off, Line: l.line, Col: l.col} }

func (l *Lexer) atEnd() bool { return l.off >= len(l.src) }

// peek returns the current byte, or 0 at EOF.
func (l *Lexer) peek() byte {
	if l.atEnd() {
		return 0
	}
	return l.src[l.off]
}

// peek2 returns the byte after the current one, or 0.
func (l *Lexer) peek2() byte {
	if l.off+1 >= len(l.src) {
		return 0
	}
	return l.src[l.off+1]
}

// advance consumes and returns the current byte, tracking line/col. It is used
// only on bytes the lexer has already classified as ASCII (operators, digits,
// the ASCII subset of identifiers, string/byte contents); multibyte runes are
// consumed via advanceRune in the default path of Next.
func (l *Lexer) advance() byte {
	c := l.src[l.off]
	l.off++
	if c == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return c
}

// decodeRune decodes the rune at the cursor, returning it and its byte width.
// At a UTF-8 decode error utf8.RuneError is returned with width 1 (so the lexer
// can resync to the next byte). At EOF it returns (utf8.RuneError, 0).
func (l *Lexer) decodeRune() (rune, int) {
	return utf8.DecodeRuneInString(l.src[l.off:])
}

// advanceRune consumes width bytes of a single rune. Column is advanced by the
// byte width (not by one), preserving the invariant Offset-(Col-1)==lineStart
// that the LSP's byte→UTF-16 conversion (lsp position.go) relies on; the
// canonical span unit is the byte Offset (GRAMMAR.md §1: source is UTF-8). It
// must be called with the width returned by decodeRune at the current cursor.
func (l *Lexer) advanceRune(width int) {
	l.off += width
	l.col += width
}

func (l *Lexer) errorf(start token.Pos, format string, args ...any) {
	l.bag.Add(diag.Diagnostic{Pos: start, End: l.pos(), Severity: diag.Error, Msg: fmt.Sprintf(format, args...)})
}

// Next returns the next token.
func (l *Lexer) Next() token.Token {
	l.skipTrivia()
	start := l.pos()
	if l.atEnd() {
		return token.Token{Kind: token.EOF, Pos: start, End: start}
	}

	c := l.peek()
	switch {
	case isIdentStart(c):
		return l.scanIdent(start)
	case isDigit(c):
		return l.scanNumber(start)
	case c == '"':
		return l.scanString(start)
	case c == '\'':
		return l.scanByte(start)
	default:
		return l.scanOperator(start)
	}
}

// tok finalizes a token from start to the current position.
func (l *Lexer) tok(k token.Kind, lit string, start token.Pos) token.Token {
	return token.Token{Kind: k, Lit: lit, Pos: start, End: l.pos()}
}

// skipTrivia consumes whitespace (spaces, tabs, carriage returns, and newlines)
// and comments. Newlines are insignificant in v1 (GRAMMAR.md §1); statements are
// terminated by `;` (§7c). advance() still tracks line/col off the `\n` byte, so
// positions remain accurate for diagnostics and the LSP.
func (l *Lexer) skipTrivia() {
	for !l.atEnd() {
		switch c := l.peek(); c {
		case ' ', '\t', '\r', '\n':
			l.advance()
		case '/':
			switch l.peek2() {
			case '/':
				l.skipLineComment()
			case '*':
				l.skipBlockComment()
			default:
				return
			}
		default:
			return
		}
	}
}

func (l *Lexer) skipLineComment() {
	start, begin := l.pos(), l.off
	for !l.atEnd() && l.peek() != '\n' {
		l.advance()
	}
	l.comments = append(l.comments, token.Comment{Text: l.src[begin:l.off], Pos: start, End: l.pos()})
}

func (l *Lexer) skipBlockComment() {
	open, begin := l.pos(), l.off
	l.advance() // /
	l.advance() // *
	depth := 1
	for !l.atEnd() && depth > 0 {
		switch {
		case l.peek() == '/' && l.peek2() == '*':
			l.advance()
			l.advance()
			depth++
		case l.peek() == '*' && l.peek2() == '/':
			l.advance()
			l.advance()
			depth--
		default:
			l.advance()
		}
	}
	if depth > 0 {
		l.errorf(open, "unterminated block comment")
	}
	l.comments = append(l.comments, token.Comment{Text: l.src[begin:l.off], Pos: open, End: l.pos()})
}

func (l *Lexer) scanIdent(start token.Pos) token.Token {
	// Raw string: r"…" or r#"…"# — 'r' is an ident start, so disambiguate here.
	if l.peek() == 'r' && (l.peek2() == '"' || l.peek2() == '#') {
		return l.scanRawString(start)
	}
	begin := l.off
	for !l.atEnd() && isIdentPart(l.peek()) {
		l.advance()
	}
	lit := l.src[begin:l.off]
	kind := token.Lookup(lit)
	if kind == token.IDENT || kind == token.UIDENT {
		return l.tok(kind, lit, start)
	}
	return l.tok(kind, "", start) // keyword: no literal text needed
}

func (l *Lexer) scanNumber(start token.Pos) token.Token {
	begin := l.off
	kind := token.INT

	if l.peek() == '0' && (l.peek2() == 'x' || l.peek2() == 'X' ||
		l.peek2() == 'o' || l.peek2() == 'O' || l.peek2() == 'b' || l.peek2() == 'B') {
		// Hex / octal / binary integer. The digit run is scanned loosely (isHex
		// covers every radix); validateNumber then rejects a digit that does not
		// belong to the actual base (GRAMMAR.md §5), keeping the whole malformed
		// span in one token for a clean diagnostic and recovery.
		l.advance() // 0
		l.advance() // x/o/b
		for !l.atEnd() && (isHex(l.peek()) || l.peek() == '_') {
			l.advance()
		}
	} else {
		for !l.atEnd() && (isDigit(l.peek()) || l.peek() == '_') {
			l.advance()
		}
		// Fractional part: only when '.' is directly followed by a digit, so "1..5"
		// is INT DOTDOT INT and tuple access "t.0" stays INT DOT INT.
		if l.peek() == '.' && isDigit(l.peek2()) {
			kind = token.FLOAT
			l.advance() // .
			for !l.atEnd() && (isDigit(l.peek()) || l.peek() == '_') {
				l.advance()
			}
		}
		// Exponent.
		if c := l.peek(); c == 'e' || c == 'E' {
			kind = token.FLOAT
			l.advance()
			if c := l.peek(); c == '+' || c == '-' {
				l.advance()
			}
			for !l.atEnd() && (isDigit(l.peek()) || l.peek() == '_') {
				l.advance()
			}
		}
	}
	lit := l.src[begin:l.off]
	l.validateNumber(kind, lit, start)
	return l.tok(kind, lit, start)
}

// validateNumber reports a diagnostic when a scanned numeric literal is not
// well-formed per GRAMMAR.md §5 — a radix prefix with wrong or missing digits, a
// missing exponent, a misplaced `_`, or an octal-looking leading zero. The token
// keeps its INT/FLOAT kind so the parser recovers; reporting here (rather than
// leaving it to the Go backend, which sees the literal text verbatim) makes the
// rei front end the single authority on literal validity.
func (l *Lexer) validateNumber(kind token.Kind, lit string, start token.Pos) {
	if kind == token.FLOAT {
		l.validateFloat(lit, start)
		return
	}
	// Radix-prefixed integer: 0x / 0o / 0b (case-insensitive), each with its digits.
	if len(lit) >= 2 && lit[0] == '0' {
		switch lit[1] {
		case 'x', 'X':
			l.checkDigits(lit[2:], isHex, "hexadecimal", start)
			return
		case 'o', 'O':
			l.checkDigits(lit[2:], isOctal, "octal", start)
			return
		case 'b', 'B':
			l.checkDigits(lit[2:], isBinary, "binary", start)
			return
		}
	}
	// Plain decimal. A leading zero has no v1 production (§5 spells octal `0o…`), and
	// Go would read it as an octal constant, so reject it rather than let codegen
	// emit a silently different value.
	if len(lit) > 1 && lit[0] == '0' {
		l.errorf(start, "leading zeros are not allowed in a decimal integer literal; write 0o%s for octal", lit[1:])
		return
	}
	l.checkDigits(lit, isDigit, "decimal", start)
}

// validateFloat checks a float literal's mantissa and exponent (GRAMMAR.md §5:
// dec "." dec exp? | dec exp). A leading zero is harmless in a float, so only the
// digit runs and a present-but-empty exponent are checked.
func (l *Lexer) validateFloat(lit string, start token.Pos) {
	mantissa := lit
	if i := strings.IndexAny(lit, "eE"); i >= 0 {
		mantissa = lit[:i]
		exp := lit[i+1:]
		if len(exp) > 0 && (exp[0] == '+' || exp[0] == '-') {
			exp = exp[1:]
		}
		if exp == "" {
			l.errorf(start, "missing digits in the exponent of a float literal")
			return
		}
		if !l.checkDigits(exp, isDigit, "decimal", start) {
			return
		}
	}
	if dot := strings.IndexByte(mantissa, '.'); dot >= 0 {
		if !l.checkDigits(mantissa[:dot], isDigit, "decimal", start) {
			return
		}
		l.checkDigits(mantissa[dot+1:], isDigit, "decimal", start)
		return
	}
	l.checkDigits(mantissa, isDigit, "decimal", start)
}

// checkDigits reports the first malformed element of a digit run: no digits at
// all, a digit outside the radix, or a `_` not sitting between two digits
// (GRAMMAR.md §5: `1_000_000`). It returns false when it reported an error.
func (l *Lexer) checkDigits(body string, valid func(byte) bool, radix string, start token.Pos) bool {
	if body == "" {
		l.errorf(start, "%s literal has no digits", radix)
		return false
	}
	sawDigit := false
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '_' {
			if i == 0 || i == len(body)-1 || body[i-1] == '_' {
				l.errorf(start, "'_' may appear only between digits in a numeric literal")
				return false
			}
			continue
		}
		if !valid(c) {
			l.errorf(start, "invalid digit %q in a %s literal", string(c), radix)
			return false
		}
		sawDigit = true
	}
	if !sawDigit {
		l.errorf(start, "%s literal has no digits", radix)
		return false
	}
	return true
}

// scanQuoted scans a `quote`-delimited literal — a string "…" or a byte '…' — from
// its opening quote through the closing one, consuming a `\`-escape as two bytes and
// reporting an unterminated literal (a bare newline or EOF ends it). It returns the
// verbatim source text (quotes included) and whether the literal closed; escape and
// content validity are the caller's concern.
func (l *Lexer) scanQuoted(start token.Pos, quote byte, what string) (lit string, closed bool) {
	begin := l.off
	l.advance() // opening quote
	for !l.atEnd() {
		switch l.peek() {
		case quote:
			l.advance()
			return l.src[begin:l.off], true
		case '\n':
			l.errorf(start, "unterminated %s", what)
			return l.src[begin:l.off], false
		case '\\':
			l.advance() // backslash
			if !l.atEnd() {
				l.advance() // escaped byte; escape validity is checked in a later pass
			}
		default:
			l.advance()
		}
	}
	l.errorf(start, "unterminated %s", what)
	return l.src[begin:l.off], false
}

func (l *Lexer) scanString(start token.Pos) token.Token {
	lit, _ := l.scanQuoted(start, '"', "string literal")
	return l.tok(token.STRING, lit, start)
}

func (l *Lexer) scanRawString(start token.Pos) token.Token {
	begin := l.off
	l.advance() // r
	hashes := 0
	for l.peek() == '#' {
		hashes++
		l.advance()
	}
	if l.peek() != '"' {
		l.errorf(start, "malformed raw string literal")
		return l.tok(token.ILLEGAL, l.src[begin:l.off], start)
	}
	l.advance() // opening "
	closer := `"` + strings.Repeat("#", hashes)
	for !l.atEnd() {
		if l.peek() == '"' && strings.HasPrefix(l.src[l.off:], closer) {
			for range closer {
				l.advance()
			}
			return l.tok(token.STRING, l.src[begin:l.off], start)
		}
		l.advance()
	}
	l.errorf(start, "unterminated raw string literal")
	return l.tok(token.STRING, l.src[begin:l.off], start)
}

// scanByte scans a byte literal '…'; when it closes properly, validateByte checks it
// holds a single character (§5). Escape decoding is deferred to strlit.
func (l *Lexer) scanByte(start token.Pos) token.Token {
	lit, closed := l.scanQuoted(start, '\'', "byte literal")
	if closed {
		l.validateByte(lit, start)
	}
	return l.tok(token.BYTE, lit, start)
}

// validateByte checks that a (properly closed) byte literal holds exactly one
// character or escape — GRAMMAR.md §5: ByteLit := "'" (char | escape) "'". It
// decodes via strlit, the single source of truth for rei escapes, so an escape
// such as \n counts as one character, and a zero- or multi-character literal is
// rejected here rather than surfacing later as a Go error on the verbatim literal.
func (l *Lexer) validateByte(lit string, start token.Pos) {
	switch utf8.RuneCountInString(strlit.Decode(lit)) {
	case 1:
		// well-formed: exactly one character or escape
	case 0:
		l.errorf(start, "empty byte literal")
	default:
		l.errorf(start, "a byte literal must contain a single character")
	}
}

// scanOperator does maximal munch over 3-, 2-, then 1-character operators.
func (l *Lexer) scanOperator(start token.Pos) token.Token {
	switch l.slice(3) {
	case "..=":
		return l.op(token.DOTDOTEQ, 3, start)
	case "<<=":
		return l.op(token.SHLEQ, 3, start)
	case ">>=":
		return l.op(token.SHREQ, 3, start)
	}
	switch l.slice(2) {
	case "->":
		return l.op(token.ARROW, 2, start)
	case "<-":
		return l.op(token.LARROW, 2, start)
	case "|>":
		return l.op(token.PIPEGT, 2, start)
	case "..":
		return l.op(token.DOTDOT, 2, start)
	case "::":
		return l.op(token.COLONCOLON, 2, start)
	case "==":
		return l.op(token.EQ, 2, start)
	case "!=":
		return l.op(token.NEQ, 2, start)
	case "<=":
		return l.op(token.LE, 2, start)
	case ">=":
		return l.op(token.GE, 2, start)
	case "&&":
		return l.op(token.ANDAND, 2, start)
	case "||":
		return l.op(token.OROR, 2, start)
	case "<<":
		return l.op(token.SHL, 2, start)
	case ">>":
		return l.op(token.SHR, 2, start)
	case "+=":
		return l.op(token.PLUSEQ, 2, start)
	case "-=":
		return l.op(token.MINUSEQ, 2, start)
	case "*=":
		return l.op(token.STAREQ, 2, start)
	case "/=":
		return l.op(token.SLASHEQ, 2, start)
	case "%=":
		return l.op(token.PERCENTEQ, 2, start)
	case "&=":
		return l.op(token.AMPEQ, 2, start)
	case "|=":
		return l.op(token.PIPEEQ, 2, start)
	case "^=":
		return l.op(token.CARETEQ, 2, start)
	}
	if k, ok := singleOps[l.peek()]; ok {
		return l.op(k, 1, start)
	}
	// Unrecognized lead byte. Decode a full rune so the diagnostic names the real
	// character and the span covers exactly one rune (GRAMMAR.md §1: source is
	// UTF-8), rather than emitting one mojibake ILLEGAL per byte. On a decode
	// error (utf8.RuneError, width 1) span the single invalid byte and resync to
	// the next byte boundary.
	r, w := l.decodeRune()
	if r == utf8.RuneError && w == 1 {
		l.advanceRune(1)
		l.errorf(start, "invalid UTF-8 byte 0x%02x", l.src[start.Offset])
		return l.tok(token.ILLEGAL, l.src[start.Offset:l.off], start)
	}
	l.advanceRune(w)
	l.errorf(start, "unexpected character %q", string(r))
	return l.tok(token.ILLEGAL, l.src[start.Offset:l.off], start)
}

var singleOps = map[byte]token.Kind{
	'(': token.LPAREN, ')': token.RPAREN, '{': token.LBRACE, '}': token.RBRACE,
	'[': token.LBRACK, ']': token.RBRACK, ',': token.COMMA, '.': token.DOT,
	':': token.COLON, ';': token.SEMI, '@': token.AT,
	'+': token.PLUS, '-': token.MINUS, '*': token.STAR, '/': token.SLASH,
	'%': token.PERCENT, '!': token.BANG, '&': token.AMP, '^': token.CARET,
	'|': token.PIPE, '<': token.LT, '>': token.GT, '=': token.ASSIGN,
	'$': token.DOLLAR,
}

// slice returns up to n bytes from the current offset.
func (l *Lexer) slice(n int) string {
	return l.src[l.off:min(l.off+n, len(l.src))]
}

func (l *Lexer) op(k token.Kind, n int, start token.Pos) token.Token {
	for range n {
		l.advance()
	}
	return l.tok(k, "", start)
}

// Identifier policy (GRAMMAR.md §3). The grammar writes `ident := (letter | "_")
// (letter | digit | "_")*`, and §3 makes the *case* of the leading character
// semantically load-bearing: a lower-case lead is a value/type variable, an
// upper-case lead is a type/constructor (`token.Lookup` decides this on the lead
// byte). rei v1 takes "letter" to mean an ASCII letter — there is no defined
// upper/lower-case mapping for arbitrary Unicode letters that the §3 case rule
// could rest on, and the keyword table is ASCII. So identifiers are ASCII-only.
//
// This is a deliberate restriction, not a byte-counting accident: the lexer
// still scans over runes (Next's default path uses utf8.DecodeRuneInString), so
// a stray non-ASCII character such as `é` yields exactly one diagnostic naming
// the real rune over a one-rune span, and the cursor resyncs on a rune boundary.
// Should a future version admit Unicode identifiers, isIdentStart/Part would
// switch to unicode.IsLetter/IsDigit and the scanIdent loop would decode runes.
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }
func isOctal(c byte) bool      { return c >= '0' && c <= '7' }
func isBinary(c byte) bool     { return c == '0' || c == '1' }
func isHex(c byte) bool        { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }
func isIdentStart(c byte) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isIdentPart(c byte) bool  { return isIdentStart(c) || isDigit(c) }
