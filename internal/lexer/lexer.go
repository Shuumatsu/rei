// Package lexer turns rei source text into a token stream.
//
// It performs no layout/indentation analysis (rei uses braces). Newlines are
// emitted as token.NEWLINE; whether a given newline terminates a statement is
// decided later by the parser (GRAMMAR.md §7c). The lexer never splits `>>`
// for nested generics — that is also a parser concern (GRAMMAR.md §7a).
package lexer

import (
	"fmt"
	"strings"

	"rei/internal/token"
)

// Error is a lexical error with its position.
type Error struct {
	Pos token.Pos
	Msg string
}

func (e Error) String() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

// Lexer scans a single source string.
type Lexer struct {
	src  string
	off  int // current byte offset
	line int
	col  int
	errs []Error
}

// New returns a Lexer over src.
func New(src string) *Lexer {
	return &Lexer{src: src, off: 0, line: 1, col: 1}
}

// Tokenize scans the whole input, returning the tokens (always ending in EOF)
// and any lexical errors encountered.
func Tokenize(src string) ([]token.Token, []Error) {
	l := New(src)
	var toks []token.Token
	for {
		t := l.Next()
		toks = append(toks, t)
		if t.Kind == token.EOF {
			break
		}
	}
	return toks, l.errs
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

func (l *Lexer) errorf(p token.Pos, format string, args ...any) {
	l.errs = append(l.errs, Error{Pos: p, Msg: fmt.Sprintf(format, args...)})
}

// Next returns the next token.
func (l *Lexer) Next() token.Token {
	l.skipTrivia()
	start := l.pos()
	if l.atEnd() {
		return token.Token{Kind: token.EOF, Pos: start}
	}

	c := l.peek()
	switch {
	case c == '\n':
		l.advance()
		return token.Token{Kind: token.NEWLINE, Pos: start}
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

// skipTrivia consumes spaces, tabs, carriage returns, and comments — but not
// newlines, which are significant.
func (l *Lexer) skipTrivia() {
	for !l.atEnd() {
		c := l.peek()
		switch c {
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
	for !l.atEnd() && l.peek() != '\n' {
		l.advance()
	}
}

func (l *Lexer) skipBlockComment() {
	open := l.pos()
	l.advance() // /
	l.advance() // *
	depth := 1
	for !l.atEnd() && depth > 0 {
		if l.peek() == '/' && l.peek2() == '*' {
			l.advance()
			l.advance()
			depth++
		} else if l.peek() == '*' && l.peek2() == '/' {
			l.advance()
			l.advance()
			depth--
		} else {
			l.advance()
		}
	}
	if depth > 0 {
		l.errorf(open, "unterminated block comment")
	}
}

func (l *Lexer) scanIdent(start token.Pos) token.Token {
	// Raw string: r"..." or r#"..."#  (r is an ident start, so check here).
	if l.peek() == 'r' && (l.peek2() == '"' || l.peek2() == '#') {
		return l.scanRawString(start)
	}
	begin := l.off
	for !l.atEnd() && isIdentPart(l.peek()) {
		l.advance()
	}
	lit := l.src[begin:l.off]
	kind := token.Lookup(lit)
	t := token.Token{Kind: kind, Pos: start}
	if kind == token.IDENT || kind == token.UIDENT {
		t.Lit = lit
	}
	return t
}

func (l *Lexer) scanNumber(start token.Pos) token.Token {
	begin := l.off
	kind := token.INT
	if l.peek() == '0' && (l.peek2() == 'x' || l.peek2() == 'o' || l.peek2() == 'b') {
		l.advance() // 0
		l.advance() // x/o/b
		for !l.atEnd() && (isHex(l.peek()) || l.peek() == '_') {
			l.advance()
		}
		return token.Token{Kind: token.INT, Lit: l.src[begin:l.off], Pos: start}
	}
	for !l.atEnd() && (isDigit(l.peek()) || l.peek() == '_') {
		l.advance()
	}
	// Fractional part: only if '.' is directly followed by a digit (so "1..5"
	// is INT then DOTDOT, and "x.0" tuple access stays separate).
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
	return token.Token{Kind: kind, Lit: l.src[begin:l.off], Pos: start}
}

func (l *Lexer) scanString(start token.Pos) token.Token {
	begin := l.off
	l.advance() // opening "
	for !l.atEnd() {
		c := l.peek()
		if c == '"' {
			l.advance()
			return token.Token{Kind: token.STRING, Lit: l.src[begin:l.off], Pos: start}
		}
		if c == '\n' {
			break
		}
		if c == '\\' {
			l.advance() // backslash
			if !l.atEnd() {
				l.advance() // escaped char (validation deferred to a later pass)
			}
			continue
		}
		l.advance()
	}
	l.errorf(start, "unterminated string literal")
	return token.Token{Kind: token.STRING, Lit: l.src[begin:l.off], Pos: start}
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
		return token.Token{Kind: token.ILLEGAL, Lit: l.src[begin:l.off], Pos: start}
	}
	l.advance() // opening "
	closer := `"` + strings.Repeat("#", hashes)
	for !l.atEnd() {
		if l.peek() == '"' && strings.HasPrefix(l.src[l.off:], closer) {
			for range closer {
				l.advance()
			}
			return token.Token{Kind: token.STRING, Lit: l.src[begin:l.off], Pos: start}
		}
		l.advance()
	}
	l.errorf(start, "unterminated raw string literal")
	return token.Token{Kind: token.STRING, Lit: l.src[begin:l.off], Pos: start}
}

func (l *Lexer) scanByte(start token.Pos) token.Token {
	begin := l.off
	l.advance() // opening '
	for !l.atEnd() {
		c := l.peek()
		if c == '\'' {
			l.advance()
			return token.Token{Kind: token.BYTE, Lit: l.src[begin:l.off], Pos: start}
		}
		if c == '\n' {
			break
		}
		if c == '\\' {
			l.advance()
			if !l.atEnd() {
				l.advance()
			}
			continue
		}
		l.advance()
	}
	l.errorf(start, "unterminated byte literal")
	return token.Token{Kind: token.BYTE, Lit: l.src[begin:l.off], Pos: start}
}

// scanOperator does maximal munch over 3-, 2-, then 1-character operators.
func (l *Lexer) scanOperator(start token.Pos) token.Token {
	three := l.slice(3)
	switch three {
	case "..=":
		return l.op(token.DOTDOTEQ, 3, start)
	case "<<=":
		return l.op(token.SHLEQ, 3, start)
	case ">>=":
		return l.op(token.SHREQ, 3, start)
	}
	two := l.slice(2)
	switch two {
	case "->":
		return l.op(token.ARROW, 2, start)
	case "<-":
		return l.op(token.LARROW, 2, start)
	case "|>":
		return l.op(token.PIPEGT, 2, start)
	case "::":
		return l.op(token.COLONCOLON, 2, start)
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
	c := l.peek()
	if k, ok := singleOps[c]; ok {
		return l.op(k, 1, start)
	}
	l.advance()
	l.errorf(start, "unexpected character %q", c)
	return token.Token{Kind: token.ILLEGAL, Lit: string(c), Pos: start}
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
	return token.Token{Kind: k, Pos: start}
}

func isDigit(c byte) bool      { return c >= '0' && c <= '9' }
func isHex(c byte) bool        { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }
func isIdentStart(c byte) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isIdentPart(c byte) bool  { return isIdentStart(c) || isDigit(c) }
