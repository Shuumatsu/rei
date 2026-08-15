// Package parser builds a surface surface.Module from a rei token stream by hand-
// written recursive descent (SYNTAX.md §9). Two spec rules get special care:
//
//   - §7c statement termination. Newlines are insignificant whitespace; a
//     statement inside a block is terminated by `;`, and a block's value is its
//     final expression written with no trailing `;`. Top-level declarations are
//     self-delimiting (each opens with a keyword). Match arms are `,`-separated.
//   - §7a `>>` splitting. The lexer leaves `>>` glued; closeAngle consumes one
//     `>` and re-emits the remainder so nested `List<Option<Int>>` closes both
//     argument lists.
//
// M1 parses declarations, types, statements, patterns, and the atom/postfix
// layer of expressions. Infix operators, `|>`, and closures-with-operator bodies
// arrive in M2.
package parser

import (
	"fmt"
	"strings"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/syntax/lexer"
	"rei.dev/compiler/syntax/token"
	"rei.dev/ir/surface"
)

type parser struct {
	src           string // the source the tokens index into, for line-adjacency of doc comments
	toks          []token.Token
	pos           int
	bag           *diag.Bag
	comments      []token.Comment // `///` doc-comment trivia in source order (SYNTAX.md §2)
	commentCursor int             // advanced monotonically as declarations are parsed, so each comment is considered once
	savedNoStruct []bool          // noStruct stack saved/restored by pushSuppress/popSuppress
	noStruct      bool            // when set, a bare `T { … }` record literal is not started
	// (SYNTAX.md §9.4: record literals must be parenthesized in if/match heads;
	// entering any bracket/block scope re-enables them, so pushSuppress clears noStruct)
	panicking bool // panic-mode recovery: an expect failed in the current
	// construct and we have already reported one diagnostic for it; subsequent
	// expect failures are suppressed until the next synchronization point clears
	// the flag (SYNTAX.md error recovery; mirrors recursive-descent panic mode).

	// split is a non-mutating override for one position in toks. When a glued
	// closing token (`>>`/`>=`/`>>=`) is split to consume a single `>` while
	// closing type arguments (SYNTAX.md §7a), closeAngle records the remainder
	// here instead of overwriting the shared toks slice, so the input token
	// stream stays immutable (it may be cached/re-parsed by the LSP layer).
	// splitPos == -1 means no override is pending.
	split    token.Token
	splitPos int
}

// Parse lexes and parses src into a Module, returning the bag of diagnostics
// (lexical and syntactic). A non-nil Module is always returned, possibly partial.
func Parse(src string) (*surface.Module, *diag.Bag) {
	toks, comments, bag := lexer.TokenizeWithComments(src)
	p := &parser{src: src, toks: toks, comments: comments, bag: bag, splitPos: -1}
	return p.parseModule(), bag
}

// ---------------------------------------------------------------------------
// Cursor — record-literal scope and lookahead
// ---------------------------------------------------------------------------

// pushSuppress enters a delimited scope — a bracket (`(`/`[`) or a `{}` block or
// match. A bare `T { … }` record literal is permitted again inside such a scope,
// so the enclosing noStruct constraint (SYNTAX.md §9.4) is saved and cleared
// here and restored by popSuppress.
func (p *parser) pushSuppress() {
	p.savedNoStruct = append(p.savedNoStruct, p.noStruct)
	p.noStruct = false
}

func (p *parser) popSuppress() {
	n := len(p.savedNoStruct) - 1
	p.noStruct = p.savedNoStruct[n]
	p.savedNoStruct = p.savedNoStruct[:n]
}

// tokAt returns the token at index i, honoring a pending closeAngle split
// (an in-place remainder of a glued `>>`/`>=`/`>>=`) without mutating p.toks.
func (p *parser) tokAt(i int) token.Token {
	if i == p.splitPos {
		return p.split
	}
	return p.toks[i]
}

// at returns the current token (honoring a pending closeAngle split).
func (p *parser) at() token.Token {
	return p.tokAt(p.pos)
}

// is reports whether the current token has kind k.
func (p *parser) is(k token.Kind) bool { return p.at().Kind == k }

// advance consumes and returns the current significant token.
func (p *parser) advance() token.Token {
	t := p.at()
	if t.Kind != token.EOF {
		// Consuming the position that holds a pending split clears the override;
		// the next token is a real entry of toks again.
		if p.pos == p.splitPos {
			p.splitPos = -1
		}
		p.pos++
	}
	return t
}

// accept consumes the current token if it has kind k.
func (p *parser) accept(k token.Kind) (token.Token, bool) {
	if p.is(k) {
		return p.advance(), true
	}
	return token.Token{}, false
}

// expect consumes a token of kind k, reporting an error (without advancing) on
// mismatch. It implements panic-mode recovery: only the FIRST mismatch inside a
// construct reports a diagnostic and raises the panicking flag; further
// mismatches stay silent until a synchronization point clears the flag (see
// sync/recover). This collapses the old cascade of 6–7 diagnostics for one stray
// token down to a single, well-anchored report.
//
// When the offending token is token.ILLEGAL the lexer has already reported it, so
// the parser suppresses its own duplicate diagnostic but still enters panic mode
// so the surrounding construct stops building (REVIEW.md Medium).
func (p *parser) expect(k token.Kind) token.Token {
	if p.is(k) {
		return p.advance()
	}
	t := p.at()
	if !p.panicking {
		if t.Kind != token.ILLEGAL {
			p.errorf(t.Pos, "expected %s, found %s", k, desc(t))
		}
		p.panicking = true
	}
	return t
}

// memberList iterates the members of a declaration list terminated by close (or
// EOF), invoking member for each entry. It is the single enforcement point of
// the parser's forward-progress invariant for such lists.
//
// Recovery: when a member's parse trips panic mode (an expect failed), it stops
// half-built and returns with the cursor still on the offending token. memberList
// then syncs to the nearest member terminator — a ';'/',' or the closing
// bracket — and clears the panicking flag, so the next member starts clean and a
// single stray token yields a single diagnostic instead of a cascade. If sync
// could not advance (the offender is itself the terminator/close), one token is
// skipped to guarantee the loop always terminates. member is responsible for
// consuming its own statement terminator (endStmt) on the success path.
func (p *parser) memberList(close token.Kind, member func()) {
	for !p.is(close) && !p.is(token.EOF) {
		before := p.pos
		member()
		if p.panicking {
			p.sync(close)
			// sync stops on the terminator without consuming it; drop the run of
			// separators so the next member starts on a real member token rather
			// than re-failing expect on the ';'/',' itself.
			for p.is(token.SEMI) || p.is(token.COMMA) {
				p.advance()
			}
		}
		if p.pos == before {
			p.advance()
		}
	}
}

// sync is panic-mode synchronization: it advances to the nearest terminator that
// can start a fresh member or statement — a ';', ',', or the given closing
// bracket at the CURRENT nesting depth, or EOF — then clears the panicking flag.
// It is bracket-aware: a nested `(…)`/`[…]`/`{…}` is skipped as a unit so a
// separator or close inside it is not mistaken for the member-list boundary
// (e.g. a stray token between methods must not sync on a method body's `}`). The
// terminator itself is not consumed (the caller's separator handling does that).
// It is the single place that lowers panicking, so suppressed diagnostics resume
// only at a real recovery boundary.
func (p *parser) sync(close token.Kind) {
	depth := 0
	for !p.is(token.EOF) {
		k := p.at().Kind
		if depth == 0 {
			if k == close {
				break
			}
			if k == token.SEMI || k == token.COMMA {
				break
			}
		}
		switch k {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if depth > 0 {
				depth--
			}
		}
		p.advance()
	}
	p.panicking = false
}

func (p *parser) errorf(pos int, format string, args ...any) {
	p.bag.Add(diag.Diagnostic{Pos: pos, Severity: diag.Error, Msg: fmt.Sprintf(format, args...)})
}

// expected reports a recovery-style "expected <what>, found <token>" diagnostic
// for the current token and enters panic mode, exactly as expect does for a
// missing terminal. Sites that synthesize an error node where expect cannot be
// used (parseType, parseAtom, parsePattern, the postfix-`.` arm) route through
// here so they participate in the same single-report panic-mode discipline
// rather than each adding to a cascade. An already-reported token.ILLEGAL is
// suppressed (the lexer named it) but still raises the flag.
func (p *parser) expected(what string) {
	if p.panicking {
		return
	}
	t := p.at()
	if t.Kind != token.ILLEGAL {
		p.errorf(t.Pos, "expected %s, found %s", what, desc(t))
	}
	p.panicking = true
}

func desc(t token.Token) string {
	if t.Lit != "" {
		return fmt.Sprintf("%s %q", t.Kind, t.Lit)
	}
	return t.Kind.String()
}

// ---------------------------------------------------------------------------
// Module and declarations (SYNTAX.md §9.1)
// ---------------------------------------------------------------------------

func (p *parser) parseModule() *surface.Module {
	start := p.at().Pos
	m := &surface.Module{}
	for p.is(token.IMPORT) {
		m.Imports = append(m.Imports, p.parseImport())
		p.endStmt()
	}
	p.memberList(token.EOF, func() {
		if d := p.parseDecl(); d != nil {
			m.Decls = append(m.Decls, d)
		}
		p.endStmt()
	})
	m.NewSpanInto(start, p.at().Pos)
	return m
}

func (p *parser) parseImport() *surface.Import {
	kw := p.expect(token.IMPORT)
	path := p.expect(token.STRING)
	imp := &surface.Import{Path: path.Lit}
	if _, ok := p.accept(token.AS); ok {
		alias := p.expect(token.IDENT)
		imp.Alias = alias.Lit
	}
	imp.NewSpanInto(kw.Pos, p.prevEnd())
	return imp
}

// docFor returns the doc comment attached to a declaration whose first token is at
// declStart: the run of consecutive `///` line comments ending on the line directly
// above the declaration (SYNTAX.md §2). A blank line or a non-doc comment between
// the run and the declaration detaches it, matching Rust. Comments before declStart
// are consumed from the monotonic cursor, so each is considered exactly once — a
// `///` sitting deeper inside a preceding block is skipped, never mis-attached.
func (p *parser) docFor(declStart int) string {
	for p.commentCursor < len(p.comments) && p.comments[p.commentCursor].Pos < declStart {
		p.commentCursor++
	}
	end := p.commentCursor
	if end == 0 || !p.comments[end-1].IsDoc() || !p.onPrecedingLine(p.comments[end-1].End, declStart) {
		return ""
	}
	begin := end - 1
	for begin > 0 && p.comments[begin-1].IsDoc() &&
		p.onPrecedingLine(p.comments[begin-1].End, p.comments[begin].Pos) {
		begin--
	}
	lines := make([]string, 0, end-begin)
	for i := begin; i < end; i++ {
		lines = append(lines, docLine(p.comments[i].Text))
	}
	return strings.Join(lines, "\n")
}

// onPrecedingLine reports whether what ends at end sits on the line directly
// above what starts at start: exactly one line break separates them, so a blank
// line detaches a doc run from its declaration (SYNTAX.md §2).
func (p *parser) onPrecedingLine(end, start int) bool {
	if end < 0 || end > start || start > len(p.src) {
		return false
	}
	return strings.Count(p.src[end:start], "\n") == 1
}

// docLine strips the `///` marker and one optional leading space from one doc line.
func docLine(text string) string {
	s := strings.TrimPrefix(text, "///")
	s = strings.TrimPrefix(s, " ")
	return strings.TrimRight(s, " \t\r")
}

func (p *parser) parseDecl() surface.Decl {
	start := p.at().Pos
	doc := p.docFor(start)
	pub := false
	if _, ok := p.accept(token.PUB); ok {
		pub = true
	}
	switch p.at().Kind {
	case token.FN:
		return p.parseFnDecl(pub, start, doc)
	case token.TYPE:
		return p.parseTypeDecl(pub, start, doc)
	case token.USING:
		return p.parseUsingDecl(pub, start, doc)
	case token.INTERFACE:
		return p.parseInterfaceDecl(pub, start, doc)
	case token.IMPL:
		return p.parseImplDecl(pub, start, doc)
	default:
		t := p.at()
		if t.Kind.IsReserved() {
			p.errorf(t.Pos, "%q is reserved for a future version of rei", t.Kind.String())
		} else {
			p.errorf(t.Pos, "expected a declaration (fn, type, interface, impl), found %s", desc(t))
		}
		p.syncDecl()
		return nil
	}
}

func (p *parser) parseFnDecl(pub bool, start int, doc string) *surface.FnDecl {
	p.expect(token.FN)
	name := p.expect(token.IDENT)
	fn := &surface.FnDecl{Doc: doc, Pub: pub, Name: name.Lit}
	_, fn.Params = p.parseParams(noReceiver)
	p.expect(token.ARROW)
	fn.Result = p.parseType()
	fn.Where = p.parseOptWhere()
	fn.Body = p.parseBlock()
	fn.NewSpanInto(start, p.prevEnd())
	return fn
}

// receiverMode says whether a parameter list may begin with a `self` receiver.
type receiverMode int

const (
	noReceiver       receiverMode = iota // free function: parameters only (FnDecl)
	optionalReceiver                     // impl method: a receiver, else an associated function
	requiredReceiver                     // interface method: a receiver is mandatory
)

// parseParams parses a parenthesized parameter list `( [receiver ,] name: T, … )`,
// trailing comma allowed. It is the single parser for every parameter list — free
// function, interface method, and impl method — so the `name: Type` grammar, the
// receiver placement, and the bracket/recovery handling live in exactly one place
// (SYNTAX.md §9.1). The returned receiver is RecvNone unless one was parsed.
func (p *parser) parseParams(mode receiverMode) (surface.Receiver, []*surface.Param) {
	p.expect(token.LPAREN)
	p.pushSuppress()
	defer p.popSuppress()
	recv := surface.RecvNone
	switch mode {
	case requiredReceiver:
		recv = p.parseReceiver()
	case optionalReceiver:
		recv = p.parseReceiverOpt()
	}
	var params []*surface.Param
	needComma := recv != surface.RecvNone // a receiver already occupies the first slot
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		if needComma {
			if _, ok := p.accept(token.COMMA); !ok {
				break
			}
			if p.is(token.RPAREN) {
				break // trailing comma
			}
		}
		needComma = true
		params = append(params, p.parseParam())
	}
	p.expect(token.RPAREN)
	return recv, params
}

// parseParam parses one annotated parameter `name: Type` (SYNTAX.md §9.1).
func (p *parser) parseParam() *surface.Param {
	ps := p.at().Pos
	name := p.expect(token.IDENT)
	p.expect(token.COLON)
	ty := p.parseType()
	prm := &surface.Param{Name: name.Lit, Type: ty}
	prm.NewSpanInto(ps, p.prevEnd())
	return prm
}

func (p *parser) parseOptWhere() []*surface.Bound {
	if _, ok := p.accept(token.WHERE); !ok {
		return nil
	}
	var bounds []*surface.Bound
	for {
		bs := p.at().Pos
		v := p.expect(token.IDENT)
		p.expect(token.COLON)
		b := &surface.Bound{Var: v.Lit}
		b.Constraints = append(b.Constraints, p.parseConstraintRef())
		for {
			if _, ok := p.accept(token.PLUS); !ok {
				break
			}
			b.Constraints = append(b.Constraints, p.parseConstraintRef())
		}
		b.NewSpanInto(bs, p.prevEnd())
		bounds = append(bounds, b)
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	return bounds
}

// parseUsingDecl parses a transparent type alias `using Name<params> = Type`.
// Like `type`, the name may take type parameters; unlike `type` it has no
// `where` or `derive`.
func (p *parser) parseUsingDecl(pub bool, start int, doc string) *surface.UsingDecl {
	p.expect(token.USING)
	// A lower-case name re-exports a value/function (`using name = path::item`); an
	// upper-case name is a transparent type alias (`using Name<ā> = T`). Case marks
	// value-vs-type, and the `::`/`.` split keeps both forms unambiguous (MODULES.md §6).
	if p.is(token.IDENT) {
		name := p.expect(token.IDENT)
		p.expect(token.ASSIGN)
		u := &surface.UsingDecl{Doc: doc, Pub: pub, Name: name.Lit, Value: p.parseExpr()}
		u.NewSpanInto(start, p.prevEnd())
		return u
	}
	name := p.expect(token.UIDENT)
	params := p.parseOptTypeParams()
	p.expect(token.ASSIGN)
	u := &surface.UsingDecl{Doc: doc, Pub: pub, Name: name.Lit, Params: params, Type: p.parseType()}
	u.NewSpanInto(start, p.prevEnd())
	return u
}

func (p *parser) parseTypeDecl(pub bool, start int, doc string) *surface.TypeDecl {
	p.expect(token.TYPE)
	name := p.expect(token.UIDENT)
	td := &surface.TypeDecl{Doc: doc, Pub: pub, Name: name.Lit}
	td.Params = p.parseOptTypeParams()
	td.Where = p.parseOptWhere()
	p.expect(token.ASSIGN)
	td.Body = p.parseTypeBody()
	if _, ok := p.accept(token.DERIVE); ok {
		p.expect(token.LPAREN)
		p.pushSuppress()
		for !p.is(token.RPAREN) && !p.is(token.EOF) {
			td.Derives = append(td.Derives, p.expect(token.UIDENT).Lit)
			if _, ok := p.accept(token.COMMA); !ok {
				break
			}
		}
		p.popSuppress()
		p.expect(token.RPAREN)
	}
	td.NewSpanInto(start, p.prevEnd())
	return td
}

// parseOptTypeParams parses a type-parameter list `<a, b, …>` — the single parser
// shared by `type`, `using`, and `impl` headers (SYNTAX.md §9.1). Parameters are
// the lowercase type variables a declaration introduces; a concrete type
// (UpperIdent) is not a parameter — it would be a specialization, which rei, like
// Go, has no form for — so it is reported and skipped, and the rest of the header
// still parses. Returns nil when no `<` is present.
func (p *parser) parseOptTypeParams() []string {
	if _, ok := p.accept(token.LT); !ok {
		return nil
	}
	var params []string
	for !p.is(token.GT) && !p.is(token.SHR) && !p.is(token.EOF) {
		switch {
		case p.is(token.IDENT):
			params = append(params, p.advance().Lit)
		case p.is(token.UIDENT):
			t := p.advance()
			p.errorf(t.Pos, "a type parameter must be a type variable (lowercase); %q is a concrete type", t.Lit)
		default:
			p.expected("a type parameter (a lowercase type variable)")
			return params
		}
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.closeAngle()
	return params
}

// parseConstraintRef parses a `where`/embed constraint reference: a name with an
// optional `<…>` type-argument list — a built-in capability (no args) or a
// possibly-generic interface (e.g. `Iterator<a>`).
func (p *parser) parseConstraintRef() surface.Type {
	start := p.at().Pos
	tn := p.parseTypeName()
	args := p.parseOptTypeArgs()
	nt := &surface.NamedType{Module: tn.Module, Name: tn.Name, Args: args}
	nt.NewSpanInto(start, p.prevEnd())
	return nt
}

// parseOptTypeArgs parses a `<T, …>` type-argument list after a name (e.g. an
// interface in an impl head), or returns nil when none is present.
func (p *parser) parseOptTypeArgs() []surface.Type {
	if _, ok := p.accept(token.LT); !ok {
		return nil
	}
	var args []surface.Type
	for {
		args = append(args, p.parseType())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.closeAngle()
	return args
}

func (p *parser) parseTypeBody() surface.TypeBody {
	start := p.at().Pos
	switch {
	case p.is(token.LBRACE):
		return p.parseRecordBody(start)
	case p.is(token.PIPE) || p.is(token.UIDENT) && p.looksLikeSum():
		return p.parseSumBody(start)
	default:
		// A type alias: `type Name = Type`.
		ty := p.parseType()
		body := &surface.AliasBody{Type: ty}
		s, e := ty.Span()
		body.NewSpanInto(s, e)
		return body
	}
}

// looksLikeSum reports whether the upcoming UIDENT begins a variant list rather
// than a bare alias to a named type. A variant is followed by `(` or `|` or the
// end of the declaration; an alias `= Foo<...>` is followed by `<`, `.`, EOF,
// `derive`, or the next declaration keyword. We treat a leading UIDENT as a sum
// only when a `|` appears before the declaration ends or a `(` immediately
// follows.
func (p *parser) looksLikeSum() bool {
	// A leading `Variant(...)` / `Variant { … }` (a variant with a payload) is
	// unambiguously a sum even with a single variant; a bare `Name`/`Name<...>`
	// is an alias.
	if p.tokAt(p.pos).Kind == token.UIDENT && p.pos+1 < len(p.toks) {
		if k := p.tokAt(p.pos + 1).Kind; k == token.LPAREN || k == token.LBRACE {
			return true
		}
	}
	// Otherwise it is a sum only if a `|` separates variants before the end.
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		k := p.tokAt(i).Kind
		switch k {
		case token.LPAREN, token.LBRACK, token.LT, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.GT:
			depth--
		case token.SHR:
			depth -= 2 // a glued `>>` closes two type-argument lists (SYNTAX.md §7a)
		case token.RBRACE:
			// A `}` closing a record-variant payload we opened drops depth; a `}`
			// at the top level ends the type body (so this is not a sum).
			if depth > 0 {
				depth--
			} else {
				return false
			}
		case token.PIPE:
			// depth <= 0 (not == 0) so a glued `>>` that over-closes on malformed
			// input still treats a following top-level `|` as a variant separator,
			// consistently with the fn/`;` cases below.
			if depth <= 0 {
				return true
			}
		case token.FN, token.TYPE, token.INTERFACE, token.IMPL, token.USING, token.IMPORT, token.PUB:
			// A declaration keyword at depth 0 starts the next (self-delimiting)
			// declaration, so the type body ended without a top-level `|`: an alias.
			// (A `fn`-typed alias begins with `fn`, so it never reaches here via a
			// leading UIDENT; a nested `fn(...)` type argument sits at depth > 0.)
			if depth <= 0 {
				return false
			}
		case token.SEMI, token.EOF, token.DERIVE:
			if depth <= 0 {
				return false
			}
		case token.COLONCOLON:
			if depth <= 0 {
				return false // qualified alias like json::Value
			}
		}
	}
	return false
}

func (p *parser) parseSumBody(start int) *surface.SumBody {
	body := &surface.SumBody{}
	p.accept(token.PIPE) // optional leading |
	for {
		body.Variants = append(body.Variants, p.parseVariant())
		// Variants are `|`-separated. Newlines are insignificant, so a multi-line
		// `type T =\n  | A\n  | B` is driven purely by the `|` tokens.
		if _, ok := p.accept(token.PIPE); !ok {
			break
		}
	}
	body.NewSpanInto(start, p.prevEnd())
	return body
}

func (p *parser) parseVariant() *surface.Variant {
	start := p.at().Pos
	name := p.expect(token.UIDENT)
	v := &surface.Variant{Name: name.Lit}
	switch {
	case p.is(token.LPAREN):
		// Positional payload `C(T, …)`.
		v.Fields = p.parseVariantTypes()
	case p.is(token.LBRACE):
		// Record payload `C { f: T, … }` (reuses the record field loop).
		v.Fields = p.parseRecordBody(p.at().Pos).Fields
		v.IsRecord = true
	}
	v.NewSpanInto(start, p.prevEnd())
	return v
}

func (p *parser) parseRecordBody(start int) *surface.RecordBody {
	body := &surface.RecordBody{}
	p.expect(token.LBRACE)
	p.pushSuppress()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		fs := p.at().Pos
		name := p.expect(token.IDENT)
		p.expect(token.COLON)
		ty := p.parseType()
		f := &surface.Field{Name: name.Lit, Type: ty}
		f.NewSpanInto(fs, p.prevEnd())
		body.Fields = append(body.Fields, f)
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.popSuppress()
	p.expect(token.RBRACE)
	body.NewSpanInto(start, p.prevEnd())
	return body
}

// parseVariantTypes parses a positional variant payload `( T, … )`: a
// comma-separated list of types with no field labels.
func (p *parser) parseVariantTypes() []*surface.Field {
	p.expect(token.LPAREN)
	p.pushSuppress()
	defer p.popSuppress()
	var fields []*surface.Field
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		fs := p.at().Pos
		ty := p.parseType()
		f := &surface.Field{Type: ty}
		f.NewSpanInto(fs, p.prevEnd())
		fields = append(fields, f)
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RPAREN)
	return fields
}

func (p *parser) parseInterfaceDecl(pub bool, start int, doc string) *surface.InterfaceDecl {
	p.expect(token.INTERFACE)
	name := p.expect(token.UIDENT)
	id := &surface.InterfaceDecl{Doc: doc, Pub: pub, Name: name.Lit}
	id.Params = p.parseOptTypeParams()
	if _, ok := p.accept(token.COLON); ok {
		id.Embeds = append(id.Embeds, p.parseConstraintRef())
		for {
			if _, ok := p.accept(token.PLUS); !ok {
				break
			}
			id.Embeds = append(id.Embeds, p.parseConstraintRef())
		}
	}
	p.expect(token.LBRACE)
	p.pushSuppress()
	p.memberList(token.RBRACE, func() {
		id.Methods = append(id.Methods, p.parseMethodSig())
		p.endStmt()
	})
	p.popSuppress()
	p.expect(token.RBRACE)
	id.NewSpanInto(start, p.prevEnd())
	return id
}

// parseReceiver parses a mandatory method receiver (`self` / `&self` / `&mut self`),
// reporting an error when one is absent. It is parseReceiverOpt with absence turned
// into an error, so the `&`/`&mut`/`self` decoding lives in exactly one place.
func (p *parser) parseReceiver() surface.Receiver {
	if r := p.parseReceiverOpt(); r != surface.RecvNone {
		return r
	}
	p.expect(token.SELF) // mandatory receiver missing — report it
	return surface.RecvValue
}

// parseReceiverOpt parses a method receiver (`self`/`&self`/`&mut self`) if one is
// present, else returns RecvNone without consuming — the method is an associated
// function. A receiver is unambiguous: a parameter starts with an identifier, never
// `self` (a keyword) or a leading `&`.
func (p *parser) parseReceiverOpt() surface.Receiver {
	if _, ok := p.accept(token.AMP); ok {
		if _, ok := p.accept(token.MUT); ok {
			p.expect(token.SELF)
			return surface.RecvRefMut
		}
		p.expect(token.SELF)
		return surface.RecvRef
	}
	if _, ok := p.accept(token.SELF); ok {
		return surface.RecvValue
	}
	return surface.RecvNone
}

func (p *parser) parseMethodSig() *surface.MethodSig {
	start := p.at().Pos
	p.expect(token.FN)
	name := p.expect(token.IDENT)
	sig := &surface.MethodSig{Name: name.Lit}
	if p.panicking {
		// The `fn name` header failed; stop building rather than parsing a
		// signature off the wrong cursor. memberList will sync past the bad token.
		sig.NewSpanInto(start, p.prevEnd())
		return sig
	}
	sig.Recv, sig.Params = p.parseParams(requiredReceiver)
	p.expect(token.ARROW)
	sig.Result = p.parseType()
	sig.NewSpanInto(start, p.prevEnd())
	return sig
}

// parseImplDecl parses an `impl` block. The pub flag is accepted by the grammar
// (`pub impl`) but carries no meaning, so the parameter is intentionally unnamed.
func (p *parser) parseImplDecl(_ bool, start int, doc string) *surface.ImplDecl {
	p.expect(token.IMPL)
	id := &surface.ImplDecl{Doc: doc}
	tn := p.parseTypeName()
	id.Params = p.parseOptTypeParams() // lowerIdent parameters that rename the owner's, bound positionally
	id.Type = &tn
	p.expect(token.LBRACE)
	p.pushSuppress()
	p.memberList(token.RBRACE, func() {
		id.Methods = append(id.Methods, p.parseMethod())
		p.endStmt()
	})
	p.popSuppress()
	p.expect(token.RBRACE)
	id.NewSpanInto(start, p.prevEnd())
	return id
}

func (p *parser) parseMethod() *surface.Method {
	start := p.at().Pos
	pub := false
	if _, ok := p.accept(token.PUB); ok {
		pub = true
	}
	p.expect(token.FN)
	name := p.expect(token.IDENT)
	m := &surface.Method{Pub: pub, Name: name.Lit}
	if p.panicking {
		// The `fn name` header failed; stop building (no params, no body) so we do
		// not parse a method off the wrong cursor. memberList syncs past the token.
		m.NewSpanInto(start, p.prevEnd())
		return m
	}
	// A method's first parameter may be a receiver (`self`/`&self`/`&mut self`); if it
	// is not, this is an associated function (RecvNone) whose first list item is an
	// ordinary parameter with no leading comma — parseParams handles both.
	m.Recv, m.Params = p.parseParams(optionalReceiver)
	p.expect(token.ARROW)
	m.Result = p.parseType()
	m.Body = p.parseBlock()
	m.NewSpanInto(start, p.prevEnd())
	return m
}

// ---------------------------------------------------------------------------
// Types (SYNTAX.md §9.2), including §7a closeAngle
// ---------------------------------------------------------------------------

func (p *parser) parseType() surface.Type {
	start := p.at().Pos
	switch p.at().Kind {
	case token.AMP:
		p.advance()
		mut := false
		if _, ok := p.accept(token.MUT); ok {
			mut = true
		}
		elem := p.parseType()
		t := &surface.RefType{Mut: mut, Elem: elem}
		t.NewSpanInto(start, p.prevEnd())
		return t
	case token.FN:
		return p.parseFnType(start)
	case token.LPAREN:
		return p.parseParenType(start)
	case token.IDENT:
		// A lowerIdent is either a type variable or a module qualifier `mod::Name`.
		id := p.advance()
		if p.is(token.COLONCOLON) {
			p.advance()
			name := p.expect(token.UIDENT)
			return p.parseNamedTail(start, id.Lit, name.Lit)
		}
		t := &surface.VarType{Name: id.Lit}
		t.NewSpanInto(start, id.End)
		return t
	case token.UIDENT:
		name := p.advance()
		return p.parseNamedTail(start, "", name.Lit)
	default:
		t := p.at()
		p.expected("a type")
		bad := &surface.NamedType{Name: "?"}
		bad.NewSpanInto(start, t.End)
		return bad
	}
}

func (p *parser) parseNamedTail(start int, module, name string) surface.Type {
	nt := &surface.NamedType{Module: module, Name: name}
	if _, ok := p.accept(token.LT); ok {
		for {
			nt.Args = append(nt.Args, p.parseType())
			if _, ok := p.accept(token.COMMA); !ok {
				break
			}
		}
		p.closeAngle()
	}
	nt.NewSpanInto(start, p.prevEnd())
	return nt
}

func (p *parser) parseFnType(start int) surface.Type {
	p.expect(token.FN)
	p.expect(token.LPAREN)
	p.pushSuppress()
	ft := &surface.FnType{}
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		ft.Params = append(ft.Params, p.parseType())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.popSuppress()
	p.expect(token.RPAREN)
	p.expect(token.ARROW)
	ft.Result = p.parseType()
	ft.NewSpanInto(start, p.prevEnd())
	return ft
}

// parseParenType handles `( T )` grouping and `( T1, T2, … )` tuples.
func (p *parser) parseParenType(start int) surface.Type {
	p.expect(token.LPAREN)
	p.pushSuppress()
	defer p.popSuppress()
	first := p.parseType()
	if _, ok := p.accept(token.COMMA); !ok {
		p.expect(token.RPAREN)
		return first // grouping
	}
	tt := &surface.TupleType{Elems: []surface.Type{first}}
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		tt.Elems = append(tt.Elems, p.parseType())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RPAREN)
	tt.NewSpanInto(start, p.prevEnd())
	return tt
}

func (p *parser) parseTypeName() surface.TypeName {
	start := p.at().Pos
	module := ""
	if p.is(token.IDENT) {
		module = p.advance().Lit
		p.expect(token.COLONCOLON)
	}
	name := p.expect(token.UIDENT)
	tn := surface.TypeName{Module: module, Name: name.Lit}
	tn.NewSpanInto(start, name.End)
	return tn
}

// closeAngle consumes one closing `>`, splitting a glued `>>`/`>=`/`>>=` per
// SYNTAX.md §7a. The remainder is recorded as a per-parser override (p.split)
// at the current position rather than written back into p.toks, so the input
// token stream is never mutated (it may be cached or re-parsed by the LSP).
func (p *parser) closeAngle() {
	t := p.at() // leaves p.pos on the closer
	switch t.Kind {
	case token.GT:
		p.advance()
	case token.SHR: // >> → consume one >, leave >
		p.setSplit(splitAngle(t, token.GT))
	case token.GE: // >= → consume >, leave =
		p.setSplit(splitAngle(t, token.ASSIGN))
	case token.SHREQ: // >>= → consume >, leave >=
		p.setSplit(splitAngle(t, token.GE))
	default:
		p.expected("'>' to close type arguments")
	}
}

// setSplit installs tok as the override for the current position, so the next
// read (via tokAt) sees the remainder of a split glued closer. The override is
// cleared when that position is finally advanced past.
func (p *parser) setSplit(tok token.Token) {
	p.split = tok
	p.splitPos = p.pos
}

// splitAngle turns a glued closing token into its remainder after one `>` is
// consumed, advancing the start position by the one byte consumed.
func splitAngle(t token.Token, rest token.Kind) token.Token {
	return token.Token{Kind: rest, Pos: t.Pos + 1, End: t.End}
}

// ---------------------------------------------------------------------------
// Statements and blocks (SYNTAX.md §9.3)
// ---------------------------------------------------------------------------

func (p *parser) parseBlock() *surface.Block {
	start := p.at().Pos
	p.expect(token.LBRACE)
	p.pushSuppress() // clears noStruct: a bare `T { … }` literal is allowed again inside the block
	defer p.popSuppress()
	b := &surface.Block{}
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		before := p.pos
		// parseStmt always returns a non-nil statement (every path returns a
		// concrete node), so no nil guard is needed here.
		b.Stmts = append(b.Stmts, p.parseStmt())
		if p.is(token.RBRACE) {
			// Final statement with no trailing `;`: an expression statement is the
			// block's value (SYNTAX.md §9.3); anything else leaves the block Unit.
			if n := len(b.Stmts); n > 0 {
				_, b.HasValue = b.Stmts[n-1].(*surface.ExprStmt)
			}
			break
		}
		if p.is(token.SEMI) {
			// A `;` terminates the statement; a run of them (or a trailing `;`
			// before `}`) leaves the block value Unit.
			for p.is(token.SEMI) {
				p.advance()
			}
			p.panicking = false
			if p.is(token.RBRACE) {
				break
			}
			continue
		}
		// Neither `;` nor `}`: one diagnostic, then recover to the next `;`/`}`.
		p.expect(token.SEMI)
		p.syncStmt()
		if p.pos == before {
			p.advance()
		}
	}
	p.expect(token.RBRACE)
	b.NewSpanInto(start, p.prevEnd())
	return b
}

func (p *parser) parseStmt() surface.Stmt {
	start := p.at().Pos
	switch p.at().Kind {
	case token.LET:
		return p.parseLet(start)
	case token.USE:
		return p.parseUse(start)
	default:
		e := p.parseExpr()
		// Assignment: an l-value followed by an assignment operator.
		if op := p.at().Kind; isAssignOp(op) {
			p.advance()
			val := p.parseExpr()
			// SYNTAX.md §9.3: the assignment target must be a syntactic LValue
			// (`"*"? lowerIdent (("." lowerIdent) | ("[" Expr "]"))*`). Reject
			// arbitrary expressions (e.g. `1 + 2 = 3`, `f() = x`) with a precise
			// diagnostic anchored at the left span.
			if !isLValue(e) {
				ls, _ := e.Span()
				p.errorf(ls, "the left side of `=` must be an assignable place")
			}
			aop, _ := assignOp(op)
			as := &surface.AssignStmt{LValue: e, Op: aop, Value: val}
			as.NewSpanInto(start, p.prevEnd())
			return as
		}
		es := &surface.ExprStmt{X: e}
		s, en := e.Span()
		es.NewSpanInto(s, en)
		return es
	}
}

// isLValue reports whether e is a syntactic assignment target per SYNTAX.md
// §9.3: `"*"? lowerIdent (("." lowerIdent) | ("[" Expr "]"))*`. The optional
// leading `*` (deref through a `&mut`) may appear only once, at the outermost
// position; the remainder is an identifier with field/index suffixes.
func isLValue(e surface.Expr) bool {
	if u, ok := e.(*surface.Unary); ok && u.Op == surface.Deref {
		return isLValueChain(u.X) // `*place`
	}
	return isLValueChain(e)
}

// isLValueChain validates the `lowerIdent (("." lowerIdent) | ("[" Expr "]"))*`
// part of an LValue: an identifier base with any number of field-access or index
// suffixes, and no leading deref (tuple-field `.0`, calls, and operators are not
// assignable places).
func isLValueChain(e surface.Expr) bool {
	switch x := e.(type) {
	case *surface.Ident:
		return true
	case *surface.FieldAccess:
		return isLValueChain(x.Recv)
	case *surface.Index:
		return isLValueChain(x.Recv)
	default:
		return false
	}
}

func (p *parser) parseLet(start int) surface.Stmt {
	p.expect(token.LET)
	mut := false
	if _, ok := p.accept(token.MUT); ok {
		mut = true
	}
	pat := p.parsePattern()
	ls := &surface.LetStmt{Mut: mut, Pat: pat}
	if _, ok := p.accept(token.COLON); ok {
		ls.Type = p.parseType()
	}
	p.expect(token.ASSIGN)
	ls.Init = p.parseExpr()
	ls.NewSpanInto(start, p.prevEnd())
	return ls
}

func (p *parser) parseUse(start int) surface.Stmt {
	p.expect(token.USE)
	us := &surface.UseStmt{}
	us.Pats = append(us.Pats, p.parsePattern())
	for {
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
		us.Pats = append(us.Pats, p.parsePattern())
	}
	p.expect(token.LARROW)
	us.Call = p.parseExpr()
	us.NewSpanInto(start, p.prevEnd())
	return us
}

// endStmt is called after each top-level declaration. Declarations are
// self-delimiting (each opens with a keyword — SYNTAX.md §7c), so no separator
// is required between them, though a stray `;` is tolerated. A consumed `;` is a
// recovery boundary and clears panic mode; otherwise panic mode is left for
// memberList to synchronize (so a broken declaration yields one diagnostic).
func (p *parser) endStmt() {
	if p.is(token.SEMI) {
		p.panicking = false
	}
	for p.is(token.SEMI) {
		p.advance()
	}
}

// ---------------------------------------------------------------------------
// Patterns (SYNTAX.md §9.5)
// ---------------------------------------------------------------------------

func (p *parser) parsePattern() surface.Pattern {
	left := p.parsePatternPrimary()
	if !p.is(token.PIPE) {
		return left
	}
	or := &surface.OrPat{Alts: []surface.Pattern{left}}
	s, _ := left.Span()
	for {
		if _, ok := p.accept(token.PIPE); !ok {
			break
		}
		or.Alts = append(or.Alts, p.parsePatternPrimary())
	}
	or.NewSpanInto(s, p.prevEnd())
	return or
}

func (p *parser) parsePatternPrimary() surface.Pattern {
	start := p.at().Pos
	switch p.at().Kind {
	case token.IDENT:
		if p.raw(1).Kind == token.COLONCOLON && p.raw(2).Kind == token.UIDENT &&
			p.raw(3).Kind == token.COLONCOLON && p.raw(4).Kind == token.UIDENT {
			return p.parseConPattern(start)
		}
		id := p.advance()
		if id.Lit == "_" {
			w := &surface.WildcardPat{}
			w.NewSpanInto(start, id.End)
			return w
		}
		// as-pattern: name @ pat
		if _, ok := p.accept(token.AT); ok {
			inner := p.parsePatternPrimary()
			as := &surface.AsPat{Name: id.Lit, Pat: inner}
			as.NewSpanInto(start, p.prevEnd())
			return as
		}
		b := &surface.BindPat{Name: id.Lit}
		b.NewSpanInto(start, id.End)
		return b
	case token.INT, token.FLOAT, token.STRING, token.BYTE, token.TRUE, token.FALSE:
		return p.parseLitPattern(start)
	case token.MINUS:
		// negative numeric literal pattern
		p.advance()
		t := p.at()
		if t.Kind == token.INT || t.Kind == token.FLOAT {
			p.advance()
			k, _ := litKind(t.Kind)
			lp := &surface.LitPat{Kind: k, Lit: "-" + t.Lit}
			lp.NewSpanInto(start, t.End)
			return lp
		}
		p.expected("a numeric literal after '-' in a pattern")
		bad := &surface.WildcardPat{}
		bad.NewSpanInto(start, t.End)
		return bad
	case token.DOT, token.UIDENT:
		return p.parseConPattern(start)
	case token.LPAREN:
		return p.parseTuplePattern(start)
	case token.LBRACE:
		return p.parseRecordPattern(start)
	case token.LBRACK:
		return p.parseSlicePattern(start)
	default:
		t := p.at()
		p.expected("a pattern")
		w := &surface.WildcardPat{}
		w.NewSpanInto(start, t.End)
		return w
	}
}

func (p *parser) parseLitPattern(start int) surface.Pattern {
	t := p.advance()
	k, _ := litKind(t.Kind)
	lp := &surface.LitPat{Kind: k, Lit: litText(t)}
	lp.NewSpanInto(start, t.End)
	return lp
}

func (p *parser) parseConPattern(start int) surface.Pattern {
	con := p.parseConPath(start)
	cp := &surface.ConPat{Con: con}
	if p.is(token.LPAREN) {
		p.expect(token.LPAREN)
		p.pushSuppress()
		for !p.is(token.RPAREN) && !p.is(token.EOF) {
			cp.Args = append(cp.Args, p.parsePattern())
			if _, ok := p.accept(token.COMMA); !ok {
				break
			}
		}
		p.popSuppress()
		p.expect(token.RPAREN)
	} else if p.is(token.LBRACE) {
		// Record-form constructor pattern `.C { f, f: p, … }`.
		cp.Fields = p.parseFieldPats()
	}
	cp.NewSpanInto(start, p.prevEnd())
	return cp
}

// parseFieldPats parses `{ name, name: pat, … }` for record and record-variant
// patterns. A bare `name` (no `:`) is field-punning, binding `name`.
func (p *parser) parseFieldPats() []*surface.FieldPat {
	var fields []*surface.FieldPat
	p.expect(token.LBRACE)
	p.pushSuppress()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		fs := p.at().Pos
		name := p.expect(token.IDENT)
		fp := &surface.FieldPat{Name: name.Lit}
		if _, ok := p.accept(token.COLON); ok {
			fp.Pat = p.parsePattern()
		}
		fp.NewSpanInto(fs, p.prevEnd())
		fields = append(fields, fp)
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.popSuppress()
	p.expect(token.RBRACE)
	return fields
}

func (p *parser) parseRecordPattern(start int) surface.Pattern {
	rp := &surface.RecordPat{Fields: p.parseFieldPats()}
	rp.NewSpanInto(start, p.prevEnd())
	return rp
}

func (p *parser) parseConPath(start int) surface.ConPath {
	cp := surface.ConPath{}
	if _, ok := p.accept(token.DOT); ok {
		cp.Leading = true
		cp.Name = p.expect(token.UIDENT).Lit
		cp.NewSpanInto(start, p.prevEnd())
		return cp
	}
	if p.is(token.IDENT) {
		module := p.advance()
		p.expect(token.COLONCOLON)
		owner := p.expect(token.UIDENT)
		p.expect(token.COLONCOLON)
		variant := p.expect(token.UIDENT)
		tn := surface.TypeName{Module: module.Lit, Name: owner.Lit}
		tn.NewSpanInto(module.Pos, owner.End)
		cp.Type = &tn
		cp.Name = variant.Lit
		cp.NewSpanInto(start, variant.End)
		return cp
	}
	first := p.expect(token.UIDENT)
	if _, ok := p.accept(token.COLONCOLON); ok {
		// Qualified: Type::Variant (Type may itself be module-qualified via a
		// leading `mod::`; here the common case is Type::C).
		tn := surface.TypeName{Name: first.Lit}
		tn.NewSpanInto(first.Pos, first.End)
		cp.Type = &tn
		cp.Name = p.expect(token.UIDENT).Lit
	} else {
		cp.Name = first.Lit // bare (prelude) constructor
	}
	cp.NewSpanInto(start, p.prevEnd())
	return cp
}

func (p *parser) parseTuplePattern(start int) surface.Pattern {
	p.expect(token.LPAREN)
	p.pushSuppress()
	defer p.popSuppress()
	first := p.parsePattern()
	if _, ok := p.accept(token.COMMA); !ok {
		p.expect(token.RPAREN)
		return first // grouping
	}
	tp := &surface.TuplePat{Elems: []surface.Pattern{first}}
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		tp.Elems = append(tp.Elems, p.parsePattern())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RPAREN)
	tp.NewSpanInto(start, p.prevEnd())
	return tp
}

func (p *parser) parseSlicePattern(start int) surface.Pattern {
	p.expect(token.LBRACK)
	p.pushSuppress()
	defer p.popSuppress()
	lp := &surface.SlicePat{}
	for !p.is(token.RBRACK) && !p.is(token.EOF) {
		if _, ok := p.accept(token.DOTDOT); ok {
			lp.HasRest = true
			if p.is(token.IDENT) {
				lp.Rest = p.advance().Lit
			}
			break
		}
		lp.Elems = append(lp.Elems, p.parsePattern())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RBRACK)
	lp.NewSpanInto(start, p.prevEnd())
	return lp
}

// ---------------------------------------------------------------------------
// Recovery helpers
// ---------------------------------------------------------------------------

func (p *parser) syncDecl() {
	p.panicking = false
	for !p.is(token.EOF) {
		switch p.at().Kind {
		case token.PUB, token.FN, token.TYPE, token.INTERFACE, token.IMPL, token.IMPORT:
			return
		}
		p.advance()
	}
}

func (p *parser) syncStmt() {
	p.panicking = false
	for !p.is(token.EOF) && !p.is(token.RBRACE) {
		if p.is(token.SEMI) {
			return
		}
		p.advance()
	}
}

// prevEnd returns the end position of the most recently consumed token.
func (p *parser) prevEnd() int {
	if p.pos == 0 {
		return p.tokAt(0).Pos
	}
	return p.tokAt(p.pos - 1).End
}

func isAssignOp(k token.Kind) bool {
	switch k {
	case token.ASSIGN, token.PLUSEQ, token.MINUSEQ, token.STAREQ, token.SLASHEQ,
		token.PERCENTEQ, token.AMPEQ, token.PIPEEQ, token.CARETEQ, token.SHLEQ, token.SHREQ:
		return true
	}
	return false
}

func litText(t token.Token) string {
	if t.Kind == token.TRUE {
		return "true"
	}
	if t.Kind == token.FALSE {
		return "false"
	}
	return t.Lit
}
