// Package parser builds a surface ast.Module from a rei token stream by hand-
// written recursive descent (GRAMMAR.md §9). Two spec rules get special care:
//
//   - §7c significant newlines. NEWLINE tokens are insignificant inside ( ) and
//     [ ] but significant inside { } and at top level. A NEWLINE separates
//     statements unless it is a continuation: the previous line ended with a
//     token that cannot end an expression (handled by skipping newlines in
//     operand position after such tokens), or the next line begins with a
//     continuation token `.`/`|>`/binary-op/`->` (handled in the postfix/infix
//     loop). This is realized by a bracket-suppression stack plus those two
//     skip points.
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

	"rei.dev/shared/diag"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/syntax/lexer"
)

type parser struct {
	toks          []token.Token
	pos           int
	bag           *diag.Bag
	suppress      []bool // stack; top == true means NEWLINEs are insignificant here
	savedNoStruct []bool // noStruct values saved by pushSuppress, parallel to suppress
	noStruct      bool   // when set, a bare `T { … }` record literal is not started
	// (GRAMMAR.md §9.4: record literals must be parenthesized in if/match heads;
	// entering any bracket scope re-enables them, so pushSuppress clears noStruct)
	newlineEndsExpr bool // when set, a NEWLINE always terminates the expression
	// (used for match-arm bodies, where the next line's leading `.C` is a new arm
	// rather than a field-access continuation under GRAMMAR.md §7c clause 2)
	panicking bool // panic-mode recovery: an expect failed in the current
	// construct and we have already reported one diagnostic for it; subsequent
	// expect failures are suppressed until the next synchronization point clears
	// the flag (GRAMMAR.md error recovery; mirrors recursive-descent panic mode).

	// split is a non-mutating override for one position in toks. When a glued
	// closing token (`>>`/`>=`/`>>=`) is split to consume a single `>` while
	// closing type arguments (GRAMMAR.md §7a), closeAngle records the remainder
	// here instead of overwriting the shared toks slice, so the input token
	// stream stays immutable (it may be cached/re-parsed by the LSP layer).
	// splitPos == -1 means no override is pending.
	split    token.Token
	splitPos int
}

// Parse lexes and parses src into a Module, returning the bag of diagnostics
// (lexical and syntactic). A non-nil Module is always returned, possibly partial.
func Parse(src string) (*ast.Module, *diag.Bag) {
	toks, bag := lexer.Tokenize(src)
	p := &parser{toks: toks, bag: bag, splitPos: -1}
	return p.parseModule(), bag
}

// ParseWithComments is Parse plus the source's comment trivia (in source order),
// for tools like `rei fmt` that restore comments.
func ParseWithComments(src string) (*ast.Module, []token.Comment, *diag.Bag) {
	toks, comments, bag := lexer.TokenizeWithComments(src)
	p := &parser{toks: toks, bag: bag, splitPos: -1}
	return p.parseModule(), comments, bag
}

// ---------------------------------------------------------------------------
// Cursor — newline-suppression and lookahead
// ---------------------------------------------------------------------------

func (p *parser) suppressed() bool {
	return len(p.suppress) > 0 && p.suppress[len(p.suppress)-1]
}

func (p *parser) pushSuppress(b bool) {
	p.suppress = append(p.suppress, b)
	p.savedNoStruct = append(p.savedNoStruct, p.noStruct)
	p.noStruct = false // a record literal is allowed again inside any bracket
}

func (p *parser) popSuppress() {
	n := len(p.savedNoStruct) - 1
	p.noStruct = p.savedNoStruct[n]
	p.savedNoStruct = p.savedNoStruct[:n]
	p.suppress = p.suppress[:len(p.suppress)-1]
}

// tokAt returns the token at index i, honoring a pending closeAngle split
// (an in-place remainder of a glued `>>`/`>=`/`>>=`) without mutating p.toks.
func (p *parser) tokAt(i int) token.Token {
	if i == p.splitPos {
		return p.split
	}
	return p.toks[i]
}

// at returns the current significant token, skipping NEWLINEs while suppressed.
func (p *parser) at() token.Token {
	for p.suppressed() && p.tokAt(p.pos).Kind == token.NEWLINE {
		p.pos++
	}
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
// then syncs to the nearest member terminator — a NEWLINE/';'/',' or the closing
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
			// than re-failing expect on the NEWLINE/';'/',' itself.
			for p.is(token.NEWLINE) || p.is(token.SEMI) || p.is(token.COMMA) {
				p.advance()
			}
		}
		if p.pos == before {
			p.advance()
		}
	}
}

// sync is panic-mode synchronization: it advances to the nearest terminator that
// can start a fresh member or statement — a NEWLINE, ';', ',', the given closing
// bracket, or EOF — then clears the panicking flag. The terminator itself is not
// consumed (the caller's separator handling does that). It is the single place
// that lowers panicking, so suppressed diagnostics resume only at a real
// recovery boundary.
func (p *parser) sync(close token.Kind) {
	for !p.is(token.EOF) && !p.is(close) {
		switch p.at().Kind {
		case token.NEWLINE, token.SEMI, token.COMMA:
			p.panicking = false
			return
		}
		p.advance()
	}
	p.panicking = false
}

// skipNewlines drops newlines unconditionally — used in operand position after a
// token that cannot end an expression (GRAMMAR.md §7c clause 1).
func (p *parser) skipNewlines() {
	for p.tokAt(p.pos).Kind == token.NEWLINE {
		p.pos++
	}
}

// nextAfterNewlines returns the first non-NEWLINE token at or after the cursor,
// used to test §7c clause 2 continuation.
func (p *parser) nextAfterNewlines() token.Token {
	i := p.pos
	for i < len(p.toks) && p.tokAt(i).Kind == token.NEWLINE {
		i++
	}
	return p.tokAt(i)
}

func (p *parser) errorf(pos token.Pos, format string, args ...any) {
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
// Module and declarations (GRAMMAR.md §9.1)
// ---------------------------------------------------------------------------

func (p *parser) parseModule() *ast.Module {
	start := p.at().Pos
	m := &ast.Module{}
	p.skipNewlines()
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

func (p *parser) parseImport() *ast.Import {
	kw := p.expect(token.IMPORT)
	path := p.expect(token.STRING)
	imp := &ast.Import{Path: path.Lit}
	if _, ok := p.accept(token.AS); ok {
		alias := p.expect(token.IDENT)
		imp.Alias = alias.Lit
	}
	imp.NewSpanInto(kw.Pos, p.prevEnd())
	return imp
}

func (p *parser) parseDecl() ast.Decl {
	start := p.at().Pos
	pub := false
	if _, ok := p.accept(token.PUB); ok {
		pub = true
	}
	switch p.at().Kind {
	case token.FN:
		return p.parseFnDecl(pub, start)
	case token.TYPE:
		return p.parseTypeDecl(pub, start)
	case token.USING:
		return p.parseUsingDecl(pub, start)
	case token.INTERFACE:
		return p.parseInterfaceDecl(pub, start)
	case token.IMPL:
		return p.parseImplDecl(pub, start)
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

func (p *parser) parseFnDecl(pub bool, start token.Pos) *ast.FnDecl {
	p.expect(token.FN)
	name := p.expect(token.IDENT)
	fn := &ast.FnDecl{Pub: pub, Name: name.Lit}
	fn.Params = p.parseParamList()
	p.expect(token.ARROW)
	p.skipNewlines()
	fn.Result = p.parseType()
	fn.Where = p.parseOptWhere()
	fn.Body = p.parseBlock()
	fn.NewSpanInto(start, p.prevEnd())
	return fn
}

// parseParamList parses `( name: T, … )`.
func (p *parser) parseParamList() []*ast.Param {
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	defer p.popSuppress()
	var params []*ast.Param
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		ps := p.at().Pos
		name := p.expect(token.IDENT)
		p.expect(token.COLON)
		ty := p.parseType()
		prm := &ast.Param{Name: name.Lit, Type: ty}
		prm.NewSpanInto(ps, p.prevEnd())
		params = append(params, prm)
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RPAREN)
	return params
}

func (p *parser) parseOptWhere() []*ast.Bound {
	if _, ok := p.accept(token.WHERE); !ok {
		return nil
	}
	var bounds []*ast.Bound
	for {
		bs := p.at().Pos
		v := p.expect(token.IDENT)
		p.expect(token.COLON)
		b := &ast.Bound{Var: v.Lit}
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
func (p *parser) parseUsingDecl(pub bool, start token.Pos) *ast.UsingDecl {
	p.expect(token.USING)
	// A lower-case name re-exports a value/function (`using name = path::item`); an
	// upper-case name is a transparent type alias (`using Name<ā> = T`). Case marks
	// value-vs-type, and the `::`/`.` split keeps both forms unambiguous (MODULES.md §6).
	if p.is(token.IDENT) {
		name := p.expect(token.IDENT)
		p.expect(token.ASSIGN)
		p.skipNewlines()
		u := &ast.UsingDecl{Pub: pub, Name: name.Lit, Value: p.parseExpr()}
		u.NewSpanInto(start, p.prevEnd())
		return u
	}
	name := p.expect(token.UIDENT)
	params := p.parseOptTypeParams()
	p.expect(token.ASSIGN)
	p.skipNewlines()
	u := &ast.UsingDecl{Pub: pub, Name: name.Lit, Params: params, Type: p.parseType()}
	u.NewSpanInto(start, p.prevEnd())
	return u
}

func (p *parser) parseTypeDecl(pub bool, start token.Pos) *ast.TypeDecl {
	p.expect(token.TYPE)
	name := p.expect(token.UIDENT)
	td := &ast.TypeDecl{Pub: pub, Name: name.Lit}
	td.Params = p.parseOptTypeParams()
	td.Where = p.parseOptWhere()
	p.expect(token.ASSIGN)
	p.skipNewlines()
	td.Body = p.parseTypeBody()
	if _, ok := p.accept(token.DERIVE); ok {
		p.expect(token.LPAREN)
		p.pushSuppress(true)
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

func (p *parser) parseOptTypeParams() []string {
	if _, ok := p.accept(token.LT); !ok {
		return nil
	}
	var params []string
	for {
		params = append(params, p.expect(token.IDENT).Lit)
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
func (p *parser) parseConstraintRef() ast.Type {
	start := p.at().Pos
	tn := p.parseTypeName()
	args := p.parseOptTypeArgs()
	nt := &ast.NamedType{Module: tn.Module, Name: tn.Name, Args: args}
	nt.NewSpanInto(start, p.prevEnd())
	return nt
}

// parseOptTypeArgs parses a `<T, …>` type-argument list after a name (e.g. an
// interface in an impl head), or returns nil when none is present.
func (p *parser) parseOptTypeArgs() []ast.Type {
	if _, ok := p.accept(token.LT); !ok {
		return nil
	}
	var args []ast.Type
	for {
		args = append(args, p.parseType())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.closeAngle()
	return args
}

func (p *parser) parseTypeBody() ast.TypeBody {
	start := p.at().Pos
	switch {
	case p.is(token.LBRACE):
		return p.parseRecordBody(start)
	case p.is(token.PIPE) || p.is(token.UIDENT) && p.looksLikeSum():
		return p.parseSumBody(start)
	default:
		// A type alias: `type Name = Type`.
		ty := p.parseType()
		body := &ast.AliasBody{Type: ty}
		s, e := ty.Span()
		body.NewSpanInto(s, e)
		return body
	}
}

// looksLikeSum reports whether the upcoming UIDENT begins a variant list rather
// than a bare alias to a named type. A variant is followed by `(` or `|` or the
// end of the declaration; an alias `= Foo<...>` is followed by `<`, `.`, EOF, a
// newline, or `derive`. We treat a leading UIDENT as a sum only when a `|`
// appears before the statement ends or a `(` immediately follows.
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
		case token.RPAREN, token.RBRACK, token.GT, token.SHR:
			depth--
		case token.RBRACE:
			// A `}` closing a record-variant payload we opened drops depth; a `}`
			// at the top level ends the type body (so this is not a sum).
			if depth > 0 {
				depth--
			} else {
				return false
			}
		case token.PIPE:
			if depth == 0 {
				return true
			}
		case token.NEWLINE:
			if depth <= 0 {
				// A multi-line sum continues only when the next line opens with `|`
				// (mirrors parseSumBody, so an OCaml-style variant list parses even
				// when the first variant is niladic). Otherwise the type body has
				// ended and this is an alias.
				j := i + 1
				for j < len(p.toks) && p.tokAt(j).Kind == token.NEWLINE {
					j++
				}
				return j < len(p.toks) && p.tokAt(j).Kind == token.PIPE
			}
		case token.SEMI, token.EOF, token.DERIVE:
			if depth <= 0 {
				return false
			}
		case token.COLONCOLON:
			if depth == 0 {
				return false // qualified alias like json::Value
			}
		}
	}
	return false
}

func (p *parser) parseSumBody(start token.Pos) *ast.SumBody {
	body := &ast.SumBody{}
	p.accept(token.PIPE) // optional leading |
	for {
		body.Variants = append(body.Variants, p.parseVariant())
		// A `|` may continue across a newline.
		if p.is(token.NEWLINE) && p.nextAfterNewlines().Kind == token.PIPE {
			p.skipNewlines()
		}
		if _, ok := p.accept(token.PIPE); !ok {
			break
		}
	}
	body.NewSpanInto(start, p.prevEnd())
	return body
}

func (p *parser) parseVariant() *ast.Variant {
	start := p.at().Pos
	name := p.expect(token.UIDENT)
	v := &ast.Variant{Name: name.Lit}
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

func (p *parser) parseRecordBody(start token.Pos) *ast.RecordBody {
	body := &ast.RecordBody{}
	p.expect(token.LBRACE)
	p.pushSuppress(true)
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		fs := p.at().Pos
		name := p.expect(token.IDENT)
		p.expect(token.COLON)
		ty := p.parseType()
		f := &ast.Field{Name: name.Lit, Type: ty}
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
func (p *parser) parseVariantTypes() []*ast.Field {
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	defer p.popSuppress()
	var fields []*ast.Field
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		fs := p.at().Pos
		ty := p.parseType()
		f := &ast.Field{Type: ty}
		f.NewSpanInto(fs, p.prevEnd())
		fields = append(fields, f)
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RPAREN)
	return fields
}

func (p *parser) parseInterfaceDecl(pub bool, start token.Pos) *ast.InterfaceDecl {
	p.expect(token.INTERFACE)
	name := p.expect(token.UIDENT)
	id := &ast.InterfaceDecl{Pub: pub, Name: name.Lit}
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
	p.pushSuppress(false)
	p.skipNewlines()
	p.memberList(token.RBRACE, func() {
		id.Methods = append(id.Methods, p.parseMethodSig())
		p.endStmt()
	})
	p.popSuppress()
	p.expect(token.RBRACE)
	id.NewSpanInto(start, p.prevEnd())
	return id
}

func (p *parser) parseReceiver() ast.Receiver {
	if _, ok := p.accept(token.AMP); ok {
		if _, ok := p.accept(token.MUT); ok {
			p.expect(token.SELF)
			return ast.RecvRefMut
		}
		p.expect(token.SELF)
		return ast.RecvRef
	}
	p.expect(token.SELF)
	return ast.RecvValue
}

// parseReceiverOpt parses a method receiver (`self`/`&self`/`&mut self`) if one is
// present, else returns RecvNone without consuming — the method is an associated
// function. A receiver is unambiguous: a parameter starts with an identifier, never
// `self` (a keyword) or a leading `&`.
func (p *parser) parseReceiverOpt() ast.Receiver {
	if _, ok := p.accept(token.AMP); ok {
		if _, ok := p.accept(token.MUT); ok {
			p.expect(token.SELF)
			return ast.RecvRefMut
		}
		p.expect(token.SELF)
		return ast.RecvRef
	}
	if _, ok := p.accept(token.SELF); ok {
		return ast.RecvValue
	}
	return ast.RecvNone
}

func (p *parser) parseMethodSig() *ast.MethodSig {
	start := p.at().Pos
	p.expect(token.FN)
	name := p.expect(token.IDENT)
	sig := &ast.MethodSig{Name: name.Lit}
	if p.panicking {
		// The `fn name` header failed; stop building rather than parsing a
		// signature off the wrong cursor. memberList will sync past the bad token.
		sig.NewSpanInto(start, p.prevEnd())
		return sig
	}
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	sig.Recv = p.parseReceiver()
	for {
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
		if p.is(token.RPAREN) {
			break
		}
		ps := p.at().Pos
		pname := p.expect(token.IDENT)
		p.expect(token.COLON)
		ty := p.parseType()
		prm := &ast.Param{Name: pname.Lit, Type: ty}
		prm.NewSpanInto(ps, p.prevEnd())
		sig.Params = append(sig.Params, prm)
	}
	p.popSuppress()
	p.expect(token.RPAREN)
	p.expect(token.ARROW)
	p.skipNewlines()
	sig.Result = p.parseType()
	sig.NewSpanInto(start, p.prevEnd())
	return sig
}

// parseImplDecl parses an `impl` block. The pub flag is accepted by the grammar
// (`pub impl`) but carries no meaning, so the parameter is intentionally unnamed.
func (p *parser) parseImplDecl(_ bool, start token.Pos) *ast.ImplDecl {
	p.expect(token.IMPL)
	id := &ast.ImplDecl{}
	tn := p.parseTypeName()
	p.parseOptTypeArgs() // the type's parameters come from its declaration (bound positionally)
	id.Type = &tn
	p.expect(token.LBRACE)
	p.pushSuppress(false)
	p.skipNewlines()
	p.memberList(token.RBRACE, func() {
		id.Methods = append(id.Methods, p.parseMethod())
		p.endStmt()
	})
	p.popSuppress()
	p.expect(token.RBRACE)
	id.NewSpanInto(start, p.prevEnd())
	return id
}

func (p *parser) parseMethod() *ast.Method {
	start := p.at().Pos
	pub := false
	if _, ok := p.accept(token.PUB); ok {
		pub = true
	}
	p.expect(token.FN)
	name := p.expect(token.IDENT)
	m := &ast.Method{Pub: pub, Name: name.Lit}
	if p.panicking {
		// The `fn name` header failed; stop building (no params, no body) so we do
		// not parse a method off the wrong cursor. memberList syncs past the token.
		m.NewSpanInto(start, p.prevEnd())
		return m
	}
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	// A method's first parameter may be a receiver (`self`/`&self`/`&mut self`); if
	// it is not, this is an *associated function* (no receiver, RecvNone), and the
	// first item in the list is an ordinary parameter with no leading comma.
	m.Recv = p.parseReceiverOpt()
	needComma := m.Recv != ast.RecvNone
	for !p.is(token.RPAREN) {
		if needComma {
			if _, ok := p.accept(token.COMMA); !ok {
				break
			}
			if p.is(token.RPAREN) {
				break // trailing comma
			}
		}
		needComma = true
		ps := p.at().Pos
		pname := p.expect(token.IDENT)
		p.expect(token.COLON)
		ty := p.parseType()
		prm := &ast.Param{Name: pname.Lit, Type: ty}
		prm.NewSpanInto(ps, p.prevEnd())
		m.Params = append(m.Params, prm)
	}
	p.popSuppress()
	p.expect(token.RPAREN)
	p.expect(token.ARROW)
	p.skipNewlines()
	m.Result = p.parseType()
	m.Body = p.parseBlock()
	m.NewSpanInto(start, p.prevEnd())
	return m
}

// ---------------------------------------------------------------------------
// Types (GRAMMAR.md §9.2), including §7a closeAngle
// ---------------------------------------------------------------------------

func (p *parser) parseType() ast.Type {
	start := p.at().Pos
	switch p.at().Kind {
	case token.AMP:
		p.advance()
		mut := false
		if _, ok := p.accept(token.MUT); ok {
			mut = true
		}
		elem := p.parseType()
		t := &ast.RefType{Mut: mut, Elem: elem}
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
		t := &ast.VarType{Name: id.Lit}
		t.NewSpanInto(start, id.End)
		return t
	case token.UIDENT:
		name := p.advance()
		return p.parseNamedTail(start, "", name.Lit)
	default:
		t := p.at()
		p.expected("a type")
		bad := &ast.NamedType{Name: "?"}
		bad.NewSpanInto(start, t.End)
		return bad
	}
}

func (p *parser) parseNamedTail(start token.Pos, module, name string) ast.Type {
	nt := &ast.NamedType{Module: module, Name: name}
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

func (p *parser) parseFnType(start token.Pos) ast.Type {
	p.expect(token.FN)
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	ft := &ast.FnType{}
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
func (p *parser) parseParenType(start token.Pos) ast.Type {
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	defer p.popSuppress()
	first := p.parseType()
	if _, ok := p.accept(token.COMMA); !ok {
		p.expect(token.RPAREN)
		return first // grouping
	}
	tt := &ast.TupleType{Elems: []ast.Type{first}}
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

func (p *parser) parseTypeName() ast.TypeName {
	start := p.at().Pos
	module := ""
	if p.is(token.IDENT) {
		module = p.advance().Lit
		p.expect(token.COLONCOLON)
	}
	name := p.expect(token.UIDENT)
	tn := ast.TypeName{Module: module, Name: name.Lit}
	tn.NewSpanInto(start, name.End)
	return tn
}

// closeAngle consumes one closing `>`, splitting a glued `>>`/`>=`/`>>=` per
// GRAMMAR.md §7a. The remainder is recorded as a per-parser override (p.split)
// at the current position rather than written back into p.toks, so the input
// token stream is never mutated (it may be cached or re-parsed by the LSP).
func (p *parser) closeAngle() {
	t := p.at() // skips any suppressed NEWLINEs, leaving p.pos on the closer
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
// consumed, advancing the start position by one column.
func splitAngle(t token.Token, rest token.Kind) token.Token {
	np := t.Pos
	np.Offset++
	np.Col++
	return token.Token{Kind: rest, Pos: np, End: t.End}
}

// ---------------------------------------------------------------------------
// Statements and blocks (GRAMMAR.md §9.3)
// ---------------------------------------------------------------------------

func (p *parser) parseBlock() *ast.Block {
	start := p.at().Pos
	p.expect(token.LBRACE)
	p.pushSuppress(false) // newlines are significant inside a block
	defer p.popSuppress()
	saveNL := p.newlineEndsExpr // statements continue per §7c regardless of any
	p.newlineEndsExpr = false   // enclosing match-arm context
	defer func() { p.newlineEndsExpr = saveNL }()
	b := &ast.Block{}
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		before := p.pos
		// parseStmt always returns a non-nil statement (every path returns a
		// concrete node), so no nil guard is needed here.
		b.Stmts = append(b.Stmts, p.parseStmt())
		if p.is(token.RBRACE) {
			break
		}
		if !p.endStmtIn() {
			// No separator and not a close: recover to the next newline/} so we
			// do not loop.
			p.syncStmt()
		}
		if p.pos == before {
			p.advance()
		}
	}
	p.expect(token.RBRACE)
	b.NewSpanInto(start, p.prevEnd())
	return b
}

func (p *parser) parseStmt() ast.Stmt {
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
			p.skipNewlines()
			val := p.parseExpr()
			// GRAMMAR.md §9.3: the assignment target must be a syntactic LValue
			// (`"*"? lowerIdent (("." lowerIdent) | ("[" Expr "]"))*`). Reject
			// arbitrary expressions (e.g. `1 + 2 = 3`, `f() = x`) with a precise
			// diagnostic anchored at the left span.
			if !isLValue(e) {
				ls, _ := e.Span()
				p.errorf(ls, "the left side of `=` must be an assignable place")
			}
			as := &ast.AssignStmt{LValue: e, Op: op, Value: val}
			as.NewSpanInto(start, p.prevEnd())
			return as
		}
		es := &ast.ExprStmt{X: e}
		s, en := e.Span()
		es.NewSpanInto(s, en)
		return es
	}
}

// isLValue reports whether e is a syntactic assignment target per GRAMMAR.md
// §9.3: `"*"? lowerIdent (("." lowerIdent) | ("[" Expr "]"))*`. The optional
// leading `*` (deref through a `&mut`) may appear only once, at the outermost
// position; the remainder is an identifier with field/index suffixes.
func isLValue(e ast.Expr) bool {
	if u, ok := e.(*ast.Unary); ok && u.Op == token.STAR {
		return isLValueChain(u.X) // `*place`
	}
	return isLValueChain(e)
}

// isLValueChain validates the `lowerIdent (("." lowerIdent) | ("[" Expr "]"))*`
// part of an LValue: an identifier base with any number of field-access or index
// suffixes, and no leading deref (tuple-field `.0`, calls, and operators are not
// assignable places).
func isLValueChain(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return true
	case *ast.FieldAccess:
		return isLValueChain(x.Recv)
	case *ast.Index:
		return isLValueChain(x.Recv)
	default:
		return false
	}
}

func (p *parser) parseLet(start token.Pos) ast.Stmt {
	p.expect(token.LET)
	mut := false
	if _, ok := p.accept(token.MUT); ok {
		mut = true
	}
	pat := p.parsePattern()
	ls := &ast.LetStmt{Mut: mut, Pat: pat}
	if _, ok := p.accept(token.COLON); ok {
		ls.Type = p.parseType()
	}
	p.expect(token.ASSIGN)
	p.skipNewlines()
	ls.Init = p.parseExpr()
	ls.NewSpanInto(start, p.prevEnd())
	return ls
}

func (p *parser) parseUse(start token.Pos) ast.Stmt {
	p.expect(token.USE)
	us := &ast.UseStmt{}
	us.Pats = append(us.Pats, p.parsePattern())
	for {
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
		us.Pats = append(us.Pats, p.parsePattern())
	}
	p.expect(token.LARROW)
	p.skipNewlines()
	us.Call = p.parseExpr()
	us.NewSpanInto(start, p.prevEnd())
	return us
}

// endStmt consumes a run of separators (NEWLINE/;) at top level or after a decl.
// A separator is a recovery boundary, so it clears panic mode.
func (p *parser) endStmt() {
	if p.is(token.NEWLINE) || p.is(token.SEMI) {
		p.panicking = false
	}
	for p.is(token.NEWLINE) || p.is(token.SEMI) {
		p.advance()
	}
}

// endStmtIn consumes at least one separator inside a block, reporting whether
// one was present. A separator is a recovery boundary, so it clears panic mode.
func (p *parser) endStmtIn() bool {
	if !p.is(token.NEWLINE) && !p.is(token.SEMI) {
		return false
	}
	p.panicking = false
	for p.is(token.NEWLINE) || p.is(token.SEMI) {
		p.advance()
	}
	return true
}

// ---------------------------------------------------------------------------
// Patterns (GRAMMAR.md §9.5)
// ---------------------------------------------------------------------------

func (p *parser) parsePattern() ast.Pattern {
	left := p.parsePatternPrimary()
	if !p.is(token.PIPE) {
		return left
	}
	or := &ast.OrPat{Alts: []ast.Pattern{left}}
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

func (p *parser) parsePatternPrimary() ast.Pattern {
	start := p.at().Pos
	switch p.at().Kind {
	case token.IDENT:
		if p.raw(1).Kind == token.COLONCOLON && p.raw(2).Kind == token.UIDENT &&
			p.raw(3).Kind == token.COLONCOLON && p.raw(4).Kind == token.UIDENT {
			return p.parseConPattern(start)
		}
		id := p.advance()
		if id.Lit == "_" {
			w := &ast.WildcardPat{}
			w.NewSpanInto(start, id.End)
			return w
		}
		// as-pattern: name @ pat
		if _, ok := p.accept(token.AT); ok {
			inner := p.parsePatternPrimary()
			as := &ast.AsPat{Name: id.Lit, Pat: inner}
			as.NewSpanInto(start, p.prevEnd())
			return as
		}
		b := &ast.BindPat{Name: id.Lit}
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
			lp := &ast.LitPat{Kind: t.Kind, Lit: "-" + t.Lit}
			lp.NewSpanInto(start, t.End)
			return lp
		}
		p.expected("a numeric literal after '-' in a pattern")
		bad := &ast.WildcardPat{}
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
		w := &ast.WildcardPat{}
		w.NewSpanInto(start, t.End)
		return w
	}
}

func (p *parser) parseLitPattern(start token.Pos) ast.Pattern {
	t := p.advance()
	lp := &ast.LitPat{Kind: t.Kind, Lit: litText(t)}
	lp.NewSpanInto(start, t.End)
	return lp
}

func (p *parser) parseConPattern(start token.Pos) ast.Pattern {
	con := p.parseConPath(start)
	cp := &ast.ConPat{Con: con}
	if p.is(token.LPAREN) {
		p.expect(token.LPAREN)
		p.pushSuppress(true)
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
func (p *parser) parseFieldPats() []*ast.FieldPat {
	var fields []*ast.FieldPat
	p.expect(token.LBRACE)
	p.pushSuppress(true)
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		fs := p.at().Pos
		name := p.expect(token.IDENT)
		fp := &ast.FieldPat{Name: name.Lit}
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

func (p *parser) parseRecordPattern(start token.Pos) ast.Pattern {
	rp := &ast.RecordPat{Fields: p.parseFieldPats()}
	rp.NewSpanInto(start, p.prevEnd())
	return rp
}

func (p *parser) parseConPath(start token.Pos) ast.ConPath {
	cp := ast.ConPath{}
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
		tn := ast.TypeName{Module: module.Lit, Name: owner.Lit}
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
		tn := ast.TypeName{Name: first.Lit}
		tn.NewSpanInto(first.Pos, first.End)
		cp.Type = &tn
		cp.Name = p.expect(token.UIDENT).Lit
	} else {
		cp.Name = first.Lit // bare (prelude) constructor
	}
	cp.NewSpanInto(start, p.prevEnd())
	return cp
}

func (p *parser) parseTuplePattern(start token.Pos) ast.Pattern {
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	defer p.popSuppress()
	first := p.parsePattern()
	if _, ok := p.accept(token.COMMA); !ok {
		p.expect(token.RPAREN)
		return first // grouping
	}
	tp := &ast.TuplePat{Elems: []ast.Pattern{first}}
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

func (p *parser) parseSlicePattern(start token.Pos) ast.Pattern {
	p.expect(token.LBRACK)
	p.pushSuppress(true)
	defer p.popSuppress()
	lp := &ast.SlicePat{}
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
		if p.is(token.NEWLINE) || p.is(token.SEMI) {
			return
		}
		p.advance()
	}
}

// prevEnd returns the end position of the most recently consumed token.
func (p *parser) prevEnd() token.Pos {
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
