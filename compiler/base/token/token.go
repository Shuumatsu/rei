// Package token defines the lexical tokens of the rei language.
//
// Capitalization is semantically significant (GRAMMAR.md §3): an identifier
// whose first rune is upper-case denotes a type or constructor (UIDENT);
// anything else, including a leading underscore, denotes a value, variable, or
// type variable (IDENT). The lexer records the distinction in the token Kind so
// the parser never has to re-inspect spelling.
package token

import (
	"fmt"
	"strings"
)

// Kind classifies a token.
type Kind int

const (
	ILLEGAL Kind = iota
	EOF
	NEWLINE // retained for tooling stability but NEVER emitted: newlines are insignificant whitespace; statements are terminated by `;` (GRAMMAR.md §1, §7c)

	// Identifiers & literals.
	IDENT  // lower-case-leading or "_": values, variables, type variables, modules, fields
	UIDENT // upper-case-leading: types and constructors
	INT
	FLOAT
	STRING // both normal "…" and raw r"…"/r#"…"# strings; the literal text is kept verbatim
	BYTE   // 'a', '\n' — a Byte literal

	// Keywords with syntax and semantics in rei v1 (GRAMMAR.md §4).
	keywordsStart
	PUB
	FN
	TYPE
	INTERFACE
	IMPL
	DERIVE
	WHERE
	LET
	MUT
	USE
	USING
	MATCH
	IF
	ELSE
	IMPORT
	AS
	SELF
	TRUE
	FALSE
	UNSAFE
	keywordsEnd

	// Reserved keywords: recognized by the lexer and illegal as identifiers, but
	// with no syntax or semantics in rei v1 (GRAMMAR.md §4). The parser rejects
	// them with a "reserved for a future version" diagnostic.
	reservedStart
	UNION
	WHILE
	FOR
	IN
	BREAK
	CONTINUE
	RETURN
	LOOP
	TRAIT
	MOD
	TEST
	reservedEnd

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
	DOLLAR  // $

	// Multi-character operators (lexed greedily as one token, GRAMMAR.md §6).
	ARROW     // ->
	LARROW    // <-
	PIPEGT    // |>
	DOTDOT    // ..
	DOTDOTEQ  // ..=
	EQ        // ==
	NEQ       // !=
	LE        // <=
	GE        // >=
	ANDAND    // &&
	OROR      // ||
	SHL       // <<
	SHR       // >>  (left glued; the type parser splits it, GRAMMAR.md §7a)
	PLUSEQ    // +=
	MINUSEQ   // -=
	STAREQ    // *=
	SLASHEQ   // /=
	PERCENTEQ // %=
	AMPEQ     // &=
	PIPEEQ    // |=
	CARETEQ   // ^=
	SHLEQ     // <<=
	SHREQ     // >>=

	// The path operator (GRAMMAR.md §7d), distinct from single COLON.
	COLONCOLON // ::
)

var kindName = map[Kind]string{
	ILLEGAL: "ILLEGAL", EOF: "EOF", NEWLINE: "NEWLINE",
	IDENT: "IDENT", UIDENT: "UIDENT", INT: "INT", FLOAT: "FLOAT",
	STRING: "STRING", BYTE: "BYTE",

	PUB: "pub", FN: "fn", TYPE: "type", INTERFACE: "interface", IMPL: "impl",
	DERIVE: "derive", WHERE: "where", LET: "let", MUT: "mut", USE: "use",
	USING: "using",
	MATCH: "match", IF: "if", ELSE: "else", IMPORT: "import", AS: "as",
	SELF: "self", TRUE: "true", FALSE: "false", UNSAFE: "unsafe",

	UNION: "union", WHILE: "while", FOR: "for", IN: "in", BREAK: "break",
	CONTINUE: "continue", RETURN: "return", LOOP: "loop", TRAIT: "trait",
	MOD: "mod", TEST: "test",

	LPAREN: "(", RPAREN: ")", LBRACE: "{", RBRACE: "}", LBRACK: "[", RBRACK: "]",
	COMMA: ",", DOT: ".", COLON: ":", SEMI: ";", AT: "@",

	PLUS: "+", MINUS: "-", STAR: "*", SLASH: "/", PERCENT: "%", BANG: "!",
	AMP: "&", CARET: "^", PIPE: "|", LT: "<", GT: ">", ASSIGN: "=", DOLLAR: "$",

	ARROW: "->", LARROW: "<-", PIPEGT: "|>", DOTDOT: "..", DOTDOTEQ: "..=",
	EQ: "==", NEQ: "!=", LE: "<=", GE: ">=", ANDAND: "&&", OROR: "||",
	SHL: "<<", SHR: ">>", PLUSEQ: "+=", MINUSEQ: "-=", STAREQ: "*=",
	SLASHEQ: "/=", PERCENTEQ: "%=", AMPEQ: "&=", PIPEEQ: "|=", CARETEQ: "^=",
	SHLEQ: "<<=", SHREQ: ">>=",
	COLONCOLON: "::",
}

func (k Kind) String() string {
	if s, ok := kindName[k]; ok {
		return s
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// IsKeyword reports whether k is a keyword with v1 semantics.
func (k Kind) IsKeyword() bool { return k > keywordsStart && k < keywordsEnd }

// IsReserved reports whether k is a reserved-but-unimplemented keyword.
func (k Kind) IsReserved() bool { return k > reservedStart && k < reservedEnd }

var keywords = func() map[string]Kind {
	m := make(map[string]Kind)
	for k := keywordsStart + 1; k < keywordsEnd; k++ {
		m[kindName[k]] = k
	}
	for k := reservedStart + 1; k < reservedEnd; k++ {
		m[kindName[k]] = k
	}
	return m
}()

// Lookup maps an identifier spelling to its keyword Kind, or — if it is not a
// keyword — to IDENT/UIDENT by the case of its leading rune.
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

// Pos is a source position. Offset is the canonical span unit: a 0-based byte
// index into the source (the LSP converts it to a UTF-16 column in position.go,
// and the spans of the lexer/parser are compared by Offset). Line and Col are
// 1-based and counted in bytes; the byte Col preserves the invariant
// Offset-(Col-1)==lineStart that position.go relies on. (GRAMMAR.md §1: UTF-8.)
type Pos struct {
	Offset int
	Line   int
	Col    int
}

func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

// Comment is a `//`, `///`, or `/* */` comment. Comments are trivia (not part
// of the token stream); the lexer collects them so the formatter can restore
// them. Text is the verbatim comment, including its `//` or `/* */` delimiters.
type Comment struct {
	Text string
	Pos  Pos // start (the leading `/`)
	End  Pos // one past the last byte
}

// IsDoc reports whether this is a `///` doc comment — the kind the parser attaches
// to the following declaration (GRAMMAR.md §2). As in Rust, a run of four or more
// slashes (`////…`) is an ordinary comment, not documentation.
func (c Comment) IsDoc() bool {
	return strings.HasPrefix(c.Text, "///") && !strings.HasPrefix(c.Text, "////")
}

// Token is a single lexed token.
type Token struct {
	Kind Kind
	Lit  string // exact source text for IDENT/UIDENT/INT/FLOAT/STRING/BYTE; empty otherwise
	Pos  Pos    // start of the token
	End  Pos    // one past the last byte of the token
}

func (t Token) String() string {
	if t.Lit != "" && t.Kind != NEWLINE {
		return fmt.Sprintf("%s(%q)", t.Kind, t.Lit)
	}
	return t.Kind.String()
}
