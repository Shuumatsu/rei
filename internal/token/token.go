// Package token defines the lexical tokens of the rei language.
//
// Capitalization is significant (GRAMMAR.md §3): an identifier whose first
// rune is upper-case is a type or constructor (UIDENT); anything else,
// including a leading underscore, is a value/variable/type-variable (IDENT).
package token

import "fmt"

// Kind classifies a token.
type Kind int

const (
	ILLEGAL Kind = iota
	EOF
	NEWLINE // a significant end-of-line (statement termination is decided in the parser, GRAMMAR.md §7c)

	// Identifiers & literals.
	IDENT  // lower-case-leading or "_": values, variables, type variables
	UIDENT // upper-case-leading: types and constructors
	INT
	FLOAT
	STRING
	BYTE // 'a', '\n' — a Byte/rune literal

	keywordsStart
	PUB
	FN
	TYPE
	UNION
	INTERFACE
	IMPL
	DERIVE
	WHERE
	LET
	MUT
	USE
	MATCH
	IF
	ELSE
	IMPORT
	AS
	SELF
	TRUE
	FALSE
	RETURN
	BREAK
	CONTINUE
	UNSAFE
	WHILE
	FOR
	IN
	keywordsEnd

	// Punctuation.
	LPAREN // (
	RPAREN // )
	LBRACE // {
	RBRACE // }
	LBRACK // [
	RBRACK // ]
	COMMA  // ,
	DOT    // .
	COLON  // :
	SEMI   // ;
	AT     // @

	// Single-character operators.
	PLUS    // +
	MINUS   // -
	STAR    // *
	SLASH   // /
	PERCENT // %
	BANG    // !
	AMP     // &
	CARET   // ^
	PIPE    // |
	LT      // <
	GT      // >
	ASSIGN  // =

	// Multi-character operators.
	ARROW      // ->
	LARROW     // <-
	PIPEGT     // |>
	COLONCOLON // :: (reserved; rei has no turbofish)
	DOTDOT     // ..
	DOTDOTEQ   // ..=
	EQ         // ==
	NEQ        // !=
	LE         // <=
	GE         // >=
	ANDAND     // &&
	OROR       // ||
	SHL        // <<
	SHR        // >>
	PLUSEQ     // +=
	MINUSEQ    // -=
	STAREQ     // *=
	SLASHEQ    // /=
	PERCENTEQ  // %=
	AMPEQ      // &=
	PIPEEQ     // |=
	CARETEQ    // ^=
	SHLEQ      // <<=
	SHREQ      // >>=
)

var kindName = map[Kind]string{
	ILLEGAL: "ILLEGAL", EOF: "EOF", NEWLINE: "NEWLINE",
	IDENT: "IDENT", UIDENT: "UIDENT", INT: "INT", FLOAT: "FLOAT",
	STRING: "STRING", BYTE: "BYTE",

	PUB: "pub", FN: "fn", TYPE: "type", UNION: "union", INTERFACE: "interface",
	IMPL: "impl", DERIVE: "derive", WHERE: "where", LET: "let", MUT: "mut",
	USE: "use", MATCH: "match", IF: "if", ELSE: "else", IMPORT: "import",
	AS: "as", SELF: "self", TRUE: "true", FALSE: "false", RETURN: "return",
	BREAK: "break", CONTINUE: "continue", UNSAFE: "unsafe", WHILE: "while",
	FOR: "for", IN: "in",

	LPAREN: "(", RPAREN: ")", LBRACE: "{", RBRACE: "}", LBRACK: "[", RBRACK: "]",
	COMMA: ",", DOT: ".", COLON: ":", SEMI: ";", AT: "@",

	PLUS: "+", MINUS: "-", STAR: "*", SLASH: "/", PERCENT: "%", BANG: "!",
	AMP: "&", CARET: "^", PIPE: "|", LT: "<", GT: ">", ASSIGN: "=",

	ARROW: "->", LARROW: "<-", PIPEGT: "|>", COLONCOLON: "::", DOTDOT: "..",
	DOTDOTEQ: "..=", EQ: "==", NEQ: "!=", LE: "<=", GE: ">=", ANDAND: "&&",
	OROR: "||", SHL: "<<", SHR: ">>", PLUSEQ: "+=", MINUSEQ: "-=", STAREQ: "*=",
	SLASHEQ: "/=", PERCENTEQ: "%=", AMPEQ: "&=", PIPEEQ: "|=", CARETEQ: "^=",
	SHLEQ: "<<=", SHREQ: ">>=",
}

func (k Kind) String() string {
	if s, ok := kindName[k]; ok {
		return s
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// IsKeyword reports whether k is a reserved keyword.
func (k Kind) IsKeyword() bool { return k > keywordsStart && k < keywordsEnd }

var keywords map[string]Kind

func init() {
	keywords = make(map[string]Kind)
	for k := keywordsStart + 1; k < keywordsEnd; k++ {
		keywords[kindName[k]] = k
	}
}

// Lookup maps an identifier spelling to its keyword Kind, or to IDENT/UIDENT
// by leading-rune case if it is not a keyword.
func Lookup(ident string) Kind {
	if k, ok := keywords[ident]; ok {
		return k
	}
	if ident == "" {
		return ILLEGAL
	}
	if c := ident[0]; c >= 'A' && c <= 'Z' {
		return UIDENT
	}
	return IDENT
}

// Pos is a source position.
type Pos struct {
	Offset int // byte offset, 0-based
	Line   int // 1-based
	Col    int // 1-based, in bytes
}

func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

// Token is a lexed token.
type Token struct {
	Kind Kind
	Lit  string // the exact source text (for IDENT/UIDENT/INT/FLOAT/STRING/BYTE); empty otherwise
	Pos  Pos
}

func (t Token) String() string {
	if t.Lit != "" && t.Kind != NEWLINE {
		return fmt.Sprintf("%s(%q)", t.Kind, t.Lit)
	}
	return t.Kind.String()
}
