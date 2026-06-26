// Package lexer turns rei source text into a token stream (GRAMMAR.md §1–§6).
//
// It does no layout analysis: rei uses braces, and newlines are emitted as
// token.NEWLINE so the parser can apply the statement-termination rule of
// GRAMMAR.md §7c. The lexer also never splits a glued ">>" (token.SHR) — that is
// the type parser's job (GRAMMAR.md §7a). Comments (including "///" doc comments)
// are treated as trivia in v1; attaching doc comments is deferred.
package lexer

import (
	"fmt"
	"strings"

	"rei.dev/shared/diag"
	"rei.dev/shared/token"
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

// advance consumes and returns the current byte, tracking line/col.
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
	case c == '\n':
		l.advance()
		return l.tok(token.NEWLINE, "", start)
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

// skipTrivia consumes spaces, tabs, carriage returns, and comments — but not
// newlines, which are significant.
func (l *Lexer) skipTrivia() {
	for !l.atEnd() {
		switch c := l.peek(); c {
		case ' ', '\t', '\r':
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

	// Hex / octal / binary integer.
	if l.peek() == '0' && (l.peek2() == 'x' || l.peek2() == 'X' ||
		l.peek2() == 'o' || l.peek2() == 'O' || l.peek2() == 'b' || l.peek2() == 'B') {
		l.advance() // 0
		l.advance() // x/o/b
		for !l.atEnd() && (isHex(l.peek()) || l.peek() == '_') {
			l.advance()
		}
		return l.tok(token.INT, l.src[begin:l.off], start)
	}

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
	return l.tok(kind, l.src[begin:l.off], start)
}

func (l *Lexer) scanString(start token.Pos) token.Token {
	begin := l.off
	l.advance() // opening "
	for !l.atEnd() {
		c := l.peek()
		switch c {
		case '"':
			l.advance()
			return l.tok(token.STRING, l.src[begin:l.off], start)
		case '\n':
			l.errorf(start, "unterminated string literal")
			return l.tok(token.STRING, l.src[begin:l.off], start)
		case '\\':
			l.advance() // backslash
			if !l.atEnd() {
				l.advance() // escaped byte; escape validity is checked in a later pass
			}
		default:
			l.advance()
		}
	}
	l.errorf(start, "unterminated string literal")
	return l.tok(token.STRING, l.src[begin:l.off], start)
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

func (l *Lexer) scanByte(start token.Pos) token.Token {
	begin := l.off
	l.advance() // opening '
	for !l.atEnd() {
		c := l.peek()
		switch c {
		case '\'':
			l.advance()
			return l.tok(token.BYTE, l.src[begin:l.off], start)
		case '\n':
			l.errorf(start, "unterminated byte literal")
			return l.tok(token.BYTE, l.src[begin:l.off], start)
		case '\\':
			l.advance()
			if !l.atEnd() {
				l.advance()
			}
		default:
			l.advance()
		}
	}
	l.errorf(start, "unterminated byte literal")
	return l.tok(token.BYTE, l.src[begin:l.off], start)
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
	c := l.peek()
	l.advance()
	l.errorf(start, "unexpected character %q", string(c))
	return l.tok(token.ILLEGAL, string(c), start)
}

var singleOps = map[byte]token.Kind{
	'(': token.LPAREN, ')': token.RPAREN, '{': token.LBRACE, '}': token.RBRACE,
	'[': token.LBRACK, ']': token.RBRACK, ',': token.COMMA, '.': token.DOT,
	':': token.COLON, ';': token.SEMI, '@': token.AT,
	'+': token.PLUS, '-': token.MINUS, '*': token.STAR, '/': token.SLASH,
	'%': token.PERCENT, '!': token.BANG, '&': token.AMP, '^': token.CARET,
	'|': token.PIPE, '<': token.LT, '>': token.GT, '=': token.ASSIGN,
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

func isDigit(c byte) bool      { return c >= '0' && c <= '9' }
func isHex(c byte) bool        { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }
func isIdentStart(c byte) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isIdentPart(c byte) bool  { return isIdentStart(c) || isDigit(c) }
