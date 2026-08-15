package parser

import (
	"strconv"

	"rei.dev/compiler/syntax/token"
	"rei.dev/ir/span"
	"rei.dev/ir/surface"
)

// Expression parsing: a Pratt (precedence-climbing) parser over the operator
// table of SYNTAX.md §8, with the §7b closure rules and the §9.4 `(`-form and
// record-literal disambiguations. Assignment (§8 level 14) is handled at the
// statement level (parser.go), not here.

// parseExpr parses a full expression at the lowest binding power.
func (p *parser) parseExpr() surface.Expr { return p.parseBP(0) }

// parseExprNoStruct parses an expression in a context (an if/match head) where a
// bare record literal `T { … }` would collide with the following block.
func (p *parser) parseExprNoStruct() surface.Expr {
	save := p.noStruct
	p.noStruct = true
	e := p.parseBP(0)
	p.noStruct = save
	return e
}

// Binding powers come from the shared operator-properties table in package ast
// (the single source of truth for precedence/associativity, SYNTAX.md §8).
// Postfix (level 2) is handled in parsePostfix; prefix (level 3) in parseNud.

// infixBP returns the left binding power of k as a binary operator, or 0 if k is
// not a binary operator.
func infixBP(k token.Kind) int {
	if info, ok := binOpInfo(k); ok {
		return info.Prec
	}
	return 0
}

func isComparison(k token.Kind) bool {
	if info, ok := binOpInfo(k); ok {
		return info.Assoc == surface.AssocNone
	}
	return false
}

func (p *parser) parseBP(rbp int) surface.Expr {
	left := p.parseNud()
	wasComparison := false
	for {
		op := p.at().Kind
		lbp := infixBP(op)
		if lbp == 0 || lbp <= rbp {
			break
		}
		if isComparison(op) && wasComparison {
			p.errorf(p.at().Pos, "comparison operators do not chain; add parentheses")
		}

		p.advance()
		// The right operand is parsed at lbp so a same-precedence operator stops it
		// and re-associates left; a right-associative operator instead parses its
		// right operand at lbp-1 so it re-consumes same-precedence ops (`a $ b $ c`
		// ⇝ `a $ (b $ c)`). Levels are spaced by ten, so lbp-1 collides with nothing.
		rbpRight := lbp
		if info, _ := binOpInfo(op); info.Assoc == surface.AssocRight {
			rbpRight = lbp - 1
		}
		right := p.parseBP(rbpRight)
		s, _ := left.Span()
		_, e := right.Span()
		if op == token.PIPEGT {
			n := &surface.Pipe{Left: left, Right: right}
			n.NewSpanInto(s, e)
			left = n
		} else {
			bop, _ := binOp(op)
			n := &surface.Binary{Op: bop, Left: left, Right: right}
			n.NewSpanInto(s, e)
			left = n
		}
		wasComparison = isComparison(op)
	}
	return left
}

// parseNud parses prefix operators and closures, then an atom with its postfix
// chain.
func (p *parser) parseNud() surface.Expr {
	start := p.at().Pos
	switch p.at().Kind {
	case token.PIPE, token.OROR:
		return p.parseClosure(start)
	case token.MINUS, token.BANG, token.STAR:
		op := p.advance()
		operand := p.parseNud()
		uop, _ := unOp(op.Kind)
		n := &surface.Unary{Op: uop, X: operand}
		n.NewSpanInto(start, p.prevEnd())
		return n
	case token.AMP:
		p.advance()
		mut := false
		if _, ok := p.accept(token.MUT); ok {
			mut = true
		}
		operand := p.parseNud()
		n := &surface.Unary{Op: surface.Ref, Mut: mut, X: operand}
		n.NewSpanInto(start, p.prevEnd())
		return n
	default:
		return p.parsePostfix(p.parseAtom())
	}
}

// parsePostfix applies call, index, field, method, and tuple-field operators
// (SYNTAX.md §8 level 2). A method/field chain may span lines: newlines are
// insignificant, so a `.` on the next line continues the chain until a `;` ends
// the statement.
func (p *parser) parsePostfix(e surface.Expr) surface.Expr {
	s, _ := e.Span()
	for {
		switch p.at().Kind {
		case token.DOT:
			p.advance()
			switch p.at().Kind {
			case token.INT: // tuple projection .0
				idx := p.advance()
				n := &surface.TupleField{Recv: e}
				n.Index, _ = strconv.Atoi(idx.Lit)
				n.NewSpanInto(s, idx.End)
				e = n
			case token.FLOAT:
				// Chained tuple projection `t.0.1`: the lexer glues `0.1` into one
				// FLOAT (it cannot know the leading `.` is a projector). Split a
				// FLOAT of the form `INT . INT` into two projections, mirroring the
				// §7a `>>` split in closeAngle. A FLOAT with an exponent or a
				// missing integer part (e.g. `1e9`, `.5`) is not a projection chain
				// and falls through to the diagnostic below.
				if lo, hi, ok := splitTupleFloat(p.at()); ok {
					ft := p.advance()
					first := &surface.TupleField{Recv: e}
					first.Index, _ = strconv.Atoi(lo.Lit)
					first.NewSpanInto(s, lo.End)
					second := &surface.TupleField{Recv: first}
					second.Index, _ = strconv.Atoi(hi.Lit)
					second.NewSpanInto(s, ft.End)
					e = second
					break
				}
				p.expected("a field name or tuple index after '.'")
				return e
			case token.IDENT:
				name := p.advance()
				if p.is(token.LPAREN) {
					args := p.parseArgs()
					n := &surface.MethodCall{Recv: e, Name: name.Lit, Args: args}
					n.NewSpanInto(s, p.prevEnd())
					e = n
				} else {
					n := &surface.FieldAccess{Recv: e, Name: name.Lit}
					n.NewSpanInto(s, name.End)
					e = n
				}
			default:
				p.expected("a field name or tuple index after '.'")
				return e
			}
		case token.COLONCOLON:
			p.advance()
			if p.is(token.IDENT) {
				name := p.advance()
				if p.is(token.LPAREN) {
					args := p.parseArgs()
					n := &surface.MethodCall{Recv: e, Name: name.Lit, Args: args, Path: true}
					n.NewSpanInto(s, p.prevEnd())
					e = n
				} else {
					n := &surface.FieldAccess{Recv: e, Name: name.Lit, Path: true}
					n.NewSpanInto(s, name.End)
					e = n
				}
			} else {
				p.expected("a member name after '::'")
				return e
			}
		case token.LPAREN:
			args := p.parseArgs()
			n := &surface.Call{Fn: e, Args: args}
			n.NewSpanInto(s, p.prevEnd())
			e = n
		case token.LBRACK:
			p.advance()
			p.pushSuppress()
			// `recv[lo]` (element index) vs `recv[lo..hi]` / `recv[lo..=hi]` (range
			// slice). Either bound may be omitted: `[..hi]`, `[lo..]`, `[..]`.
			var low surface.Expr
			if !p.is(token.DOTDOT) && !p.is(token.DOTDOTEQ) {
				low = p.parseExpr()
			}
			if p.is(token.DOTDOT) || p.is(token.DOTDOTEQ) {
				inclusive := p.is(token.DOTDOTEQ)
				p.advance()
				var high surface.Expr
				if !p.is(token.RBRACK) {
					high = p.parseExpr()
				}
				p.popSuppress()
				p.expect(token.RBRACK)
				n := &surface.SliceExpr{Recv: e, Low: low, High: high, Inclusive: inclusive}
				n.NewSpanInto(s, p.prevEnd())
				e = n
			} else {
				p.popSuppress()
				p.expect(token.RBRACK)
				n := &surface.Index{Recv: e, Index: low}
				n.NewSpanInto(s, p.prevEnd())
				e = n
			}
		default:
			return e
		}
	}
}

// parseArgs parses `( e, … )`.
func (p *parser) parseArgs() []surface.Expr {
	p.expect(token.LPAREN)
	p.pushSuppress()
	defer p.popSuppress()
	var args []surface.Expr
	for !p.is(token.RPAREN) && !p.is(token.EOF) {
		args = append(args, p.parseExpr())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RPAREN)
	return args
}

// parseDowncast parses `as<T>(e)` — the checked downcast of a Dynamic value to a
// concrete type T, yielding Option<T> (SYNTAX.md §9, FFI.md).
func (p *parser) parseDowncast(start span.Pos) surface.Expr {
	p.expect(token.AS)
	p.expect(token.LT)
	ty := p.parseType()
	p.closeAngle()
	p.expect(token.LPAREN)
	x := p.parseExpr()
	p.expect(token.RPAREN)
	n := &surface.Downcast{Type: ty, X: x}
	n.NewSpanInto(start, p.prevEnd())
	return n
}

func (p *parser) parseAtom() surface.Expr {
	start := p.at().Pos
	switch p.at().Kind {
	case token.INT, token.FLOAT, token.STRING, token.BYTE:
		t := p.advance()
		k, _ := litKind(t.Kind)
		n := &surface.Literal{Kind: k, Lit: t.Lit}
		n.NewSpanInto(start, t.End)
		return n
	case token.TRUE, token.FALSE:
		t := p.advance()
		n := &surface.Literal{Kind: surface.LitBool, Lit: t.Kind.String()}
		n.NewSpanInto(start, t.End)
		return n
	case token.IDENT:
		if p.raw(1).Kind == token.COLONCOLON && p.raw(2).Kind == token.UIDENT {
			module := p.advance() // package / module qualifier
			p.advance()           // ::
			name := p.advance()   // UpperIdent
			return p.parseConstructorAtom(start, module.Lit, name)
		}
		t := p.advance()
		n := &surface.Ident{Name: t.Lit}
		n.NewSpanInto(start, t.End)
		return n
	case token.SELF:
		t := p.advance()
		n := &surface.Ident{Name: "self"}
		n.NewSpanInto(start, t.End)
		return n
	case token.UIDENT:
		return p.parseConstructorAtom(start, "", p.advance())
	case token.DOT:
		return p.parseDotConstructor(start)
	case token.LPAREN:
		return p.parseParenExpr(start)
	case token.LBRACK:
		return p.parseListExpr(start)
	case token.LBRACE:
		return p.parseBraceExpr(start)
	case token.IF:
		return p.parseIf(start)
	case token.MATCH:
		return p.parseMatch(start)
	case token.UNSAFE:
		p.advance()
		body := p.parseBlock()
		n := &surface.UnsafeExpr{Body: body}
		n.NewSpanInto(start, p.prevEnd())
		return n
	case token.AS:
		return p.parseDowncast(start)
	default:
		t := p.at()
		if t.Kind.IsReserved() {
			// A standalone semantic error: the token is well-formed but illegal in
			// v1. Report it even mid-recovery (it is not part of an expect cascade),
			// then enter panic mode so the surrounding construct stops cleanly.
			if !p.panicking {
				p.errorf(t.Pos, "%q is reserved for a future version of rei", t.Kind.String())
				p.panicking = true
			}
			p.advance() // ensure progress
		} else {
			firstDetect := !p.panicking
			p.expected("an expression")
			if firstDetect {
				p.advance() // first detection: consume the bad token for progress
			}
		}
		n := &surface.Ident{Name: "?"}
		n.NewSpanInto(start, t.End)
		return n
	}
}

// parseConstructorAtom parses an upper-case-led atom, shared by the unqualified
// (Type…) and module-qualified (mod::Type…) forms so the two never drift apart
// (SYNTAX.md §7d, §9.4). name is the already-consumed UpperIdent and module its
// qualifier ("" when unqualified). A trailing "{" makes it a record literal; a
// trailing "::UpperIdent" a qualified constructor; otherwise an unqualified name is
// a bare/prelude constructor that a following payload or postfix "::member" (a
// static member) completes. A module-qualified name with neither tail denotes a
// type, not a value — including the static-member form mod::Type::method, which rei
// v1 does not support (an imported type has no value-position reference and no
// static member). That is reported once, accurately, below, rather than as the
// misleading "expected UpperIdent" that greedily consuming the "::" produced.
func (p *parser) parseConstructorAtom(start span.Pos, module string, name token.Token) surface.Expr {
	tn := surface.TypeName{Module: module, Name: name.Lit}
	tn.NewSpanInto(start, name.End)

	if p.raw(0).Kind == token.LBRACE && !p.noStruct {
		return p.parseRecordLit(start, tn)
	}
	// Qualified constructor `Type::Variant` — only when `::UpperIdent` follows. A
	// `::lowerIdent` is a static member, left for the postfix layer (unqualified),
	// or diagnosed below (module-qualified).
	if p.raw(0).Kind == token.COLONCOLON && p.raw(1).Kind == token.UIDENT {
		p.advance() // ::
		variant := p.advance()
		con := surface.ConPath{Type: &tn, Name: variant.Lit}
		con.NewSpanInto(start, variant.End)
		return p.finishConstructor(start, con)
	}
	if module == "" {
		// Bare/prelude constructor or a local type reference; a following `(`/`{` is
		// its payload, and a trailing postfix `::member` a static-member access.
		con := surface.ConPath{Name: name.Lit}
		con.NewSpanInto(start, name.End)
		return p.finishConstructor(start, con)
	}
	p.errorf(name.Pos, "`%s::%s` names a type, not a value; construct it with `%s::%s { … }` or `%s::%s::Variant` (an imported type has no value-position reference or static member in v1)",
		module, name.Lit, module, name.Lit, module, name.Lit)
	n := &surface.Ident{Name: "?"}
	n.NewSpanInto(start, name.End)
	return n
}

func (p *parser) parseDotConstructor(start span.Pos) surface.Expr {
	p.advance() // .
	variant := p.expect(token.UIDENT)
	con := surface.ConPath{Leading: true, Name: variant.Lit}
	con.NewSpanInto(start, variant.End)
	return p.finishConstructor(start, con)
}

// finishConstructor attaches an optional payload to a constructor path: a
// positional `(args)` or a record-form `{ f: e, … }`. The brace form is
// suppressed in control-flow heads (like a record literal), where `{` opens a
// block.
func (p *parser) finishConstructor(start span.Pos, con surface.ConPath) surface.Expr {
	n := &surface.Constructor{Con: con}
	if p.is(token.LPAREN) {
		n.HasParens = true
		n.Args = p.parseArgs()
	} else if p.is(token.LBRACE) && !p.noStruct {
		n.Fields = p.parseConFieldInits()
	}
	n.NewSpanInto(start, p.prevEnd())
	return n
}

// parseConFieldInits parses a record-form constructor payload `{ f: e, … }`,
// reusing the record-literal field grammar (so field punning `{ x }` works).
func (p *parser) parseConFieldInits() []*surface.FieldInit {
	var fields []*surface.FieldInit
	p.expect(token.LBRACE)
	p.pushSuppress()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		fields = append(fields, p.parseFieldInit())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.popSuppress()
	p.expect(token.RBRACE)
	return fields
}

func (p *parser) parseRecordLit(start span.Pos, tn surface.TypeName) surface.Expr {
	n := &surface.RecordLit{Type: tn}
	p.expect(token.LBRACE)
	p.pushSuppress()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		n.Fields = append(n.Fields, p.parseFieldInit())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.popSuppress()
	p.expect(token.RBRACE)
	n.NewSpanInto(start, p.prevEnd())
	return n
}

func (p *parser) parseFieldInit() *surface.FieldInit {
	start := p.at().Pos
	name := p.expect(token.IDENT)
	fi := &surface.FieldInit{Name: name.Lit}
	if _, ok := p.accept(token.COLON); ok {
		fi.Value = p.parseExpr()
	}
	fi.NewSpanInto(start, p.prevEnd())
	return fi
}

// parseParenExpr handles `()` unit, `(e)` grouping, `(e: T)` ascription, and
// `(e1, e2, …)` tuples (SYNTAX.md §9.4).
func (p *parser) parseParenExpr(start span.Pos) surface.Expr {
	p.expect(token.LPAREN)
	p.pushSuppress()
	defer p.popSuppress()

	if tok, ok := p.accept(token.RPAREN); ok {
		n := &surface.Literal{Kind: surface.LitUnit, Lit: "()"}
		n.NewSpanInto(start, tok.End)
		return n
	}
	first := p.parseExpr()
	switch p.at().Kind {
	case token.COLON:
		p.advance()
		ty := p.parseType()
		p.expect(token.RPAREN)
		n := &surface.Ascription{X: first, Type: ty}
		n.NewSpanInto(start, p.prevEnd())
		return n
	case token.COMMA:
		tup := &surface.TupleLit{Elems: []surface.Expr{first}}
		for {
			if _, ok := p.accept(token.COMMA); !ok {
				break
			}
			if p.is(token.RPAREN) {
				break
			}
			tup.Elems = append(tup.Elems, p.parseExpr())
		}
		p.expect(token.RPAREN)
		tup.NewSpanInto(start, p.prevEnd())
		return tup
	default:
		p.expect(token.RPAREN)
		n := &surface.Paren{X: first}
		n.NewSpanInto(start, p.prevEnd())
		return n
	}
}

func (p *parser) parseListExpr(start span.Pos) surface.Expr {
	p.expect(token.LBRACK)
	p.pushSuppress()
	defer p.popSuppress()
	n := &surface.SliceLit{}
	for !p.is(token.RBRACK) && !p.is(token.EOF) {
		if _, ok := p.accept(token.DOTDOT); ok {
			n.HasTail = true
			n.Tail = p.parseExpr()
			break
		}
		n.Elems = append(n.Elems, p.parseExpr())
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	p.expect(token.RBRACK)
	n.NewSpanInto(start, p.prevEnd())
	return n
}

// parseBraceExpr distinguishes a block `{ … }` from a record update `{ ..base }`.
func (p *parser) parseBraceExpr(start span.Pos) surface.Expr {
	if p.raw(1).Kind == token.DOTDOT {
		return p.parseRecordUpd(start)
	}
	return p.parseBlock()
}

func (p *parser) parseRecordUpd(start span.Pos) surface.Expr {
	p.expect(token.LBRACE)
	p.pushSuppress()
	p.expect(token.DOTDOT)
	n := &surface.RecordUpd{Base: p.parseExpr()}
	for {
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
		if p.is(token.RBRACE) {
			break
		}
		n.Fields = append(n.Fields, p.parseFieldInit())
	}
	p.popSuppress()
	p.expect(token.RBRACE)
	n.NewSpanInto(start, p.prevEnd())
	return n
}

func (p *parser) parseIf(start span.Pos) surface.Expr {
	p.expect(token.IF)
	n := &surface.IfExpr{}
	if _, ok := p.accept(token.LET); ok {
		n.LetPat = p.parsePattern()
		p.expect(token.ASSIGN)
		n.LetExpr = p.parseExprNoStruct()
	} else {
		n.Cond = p.parseExprNoStruct()
	}
	n.Then = p.parseBlock()
	if _, ok := p.accept(token.ELSE); ok {
		if p.is(token.IF) {
			n.Else = p.parseIf(p.at().Pos)
		} else {
			n.Else = p.parseBlock()
		}
	}
	n.NewSpanInto(start, p.prevEnd())
	return n
}

func (p *parser) parseMatch(start span.Pos) surface.Expr {
	p.expect(token.MATCH)
	n := &surface.MatchExpr{Scrutinee: p.parseExprNoStruct()}
	p.expect(token.LBRACE)
	p.pushSuppress()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		before := p.pos
		n.Arms = append(n.Arms, p.parseArm())
		// A panicking arm bailed half-built: sync to the arm separator so the next
		// arm starts clean (single diagnostic, no cascade).
		if p.panicking {
			p.sync(token.RBRACE)
		}
		if p.is(token.RBRACE) {
			break
		}
		// Arms are comma-separated; a trailing comma is allowed (SYNTAX.md §9.4).
		if _, ok := p.accept(token.COMMA); ok {
			p.panicking = false
			continue
		}
		p.expect(token.COMMA)
		p.sync(token.RBRACE)
		if p.pos == before {
			p.advance()
		}
	}
	p.popSuppress()
	p.expect(token.RBRACE)
	n.NewSpanInto(start, p.prevEnd())
	return n
}

func (p *parser) parseArm() *surface.MatchArm {
	start := p.at().Pos
	arm := &surface.MatchArm{Pat: p.parsePattern()}
	if _, ok := p.accept(token.IF); ok {
		arm.Guard = p.parseExprNoStruct()
	}
	p.expect(token.ARROW)
	// The body is parsed at the lowest binding power; the separating `,` (or the
	// closing `}`) ends it, so the next arm's leading `.C` starts a fresh arm.
	arm.Body = p.parseExpr()
	arm.NewSpanInto(start, p.prevEnd())
	return arm
}

func (p *parser) parseClosure(start span.Pos) surface.Expr {
	n := &surface.Closure{}
	if _, ok := p.accept(token.OROR); !ok {
		p.expect(token.PIPE)
		p.pushSuppress()
		for !p.is(token.PIPE) && !p.is(token.EOF) {
			cps := p.at().Pos
			// A closure parameter is a non-or pattern (the `|` closes the list).
			pat := p.parsePatternPrimary()
			cp := &surface.ClosureParam{Pat: pat}
			if _, ok := p.accept(token.COLON); ok {
				cp.Type = p.parseType()
			}
			cp.NewSpanInto(cps, p.prevEnd())
			n.Params = append(n.Params, cp)
			if _, ok := p.accept(token.COMMA); !ok {
				break
			}
		}
		p.popSuppress()
		p.expect(token.PIPE)
	}
	if _, ok := p.accept(token.ARROW); ok {
		n.Result = p.parseType()
		n.Body = p.parseBlock()
	} else {
		// Bare-expression body extends right at the lowest binding power.
		n.Body = p.parseBP(0)
	}
	n.NewSpanInto(start, p.prevEnd())
	return n
}

// splitTupleFloat splits a FLOAT token of the exact form `digits "." digits`
// (no exponent, no underscores, both parts present) into its two integer halves,
// for the chained tuple-projection case `t.0.1` where the lexer glued `0.1` into
// one FLOAT. lo carries the integer part and a span over it; hi carries the
// fractional digits and a span starting just past the dot. ok is false for any
// FLOAT that is not such a simple `INT.INT` (e.g. `1e9`, `1.0e3`, `1_0.0`).
func splitTupleFloat(t token.Token) (lo, hi token.Token, ok bool) {
	lit := t.Lit
	dot := -1
	for i := 0; i < len(lit); i++ {
		c := lit[i]
		switch {
		case c >= '0' && c <= '9':
		case c == '.' && dot < 0:
			dot = i
		default:
			return token.Token{}, token.Token{}, false // exponent, '_', or a second '.'
		}
	}
	if dot <= 0 || dot >= len(lit)-1 {
		return token.Token{}, token.Token{}, false // no dot, or an empty integer/fraction part
	}
	loPos := t.Pos
	loEnd := t.Pos
	loEnd.Offset += dot
	loEnd.Col += dot
	hiPos := t.Pos
	hiPos.Offset += dot + 1
	hiPos.Col += dot + 1
	lo = token.Token{Kind: token.INT, Lit: lit[:dot], Pos: loPos, End: loEnd}
	hi = token.Token{Kind: token.INT, Lit: lit[dot+1:], Pos: hiPos, End: t.End}
	return lo, hi, true
}

// raw returns the token n positions ahead of the cursor, reading the raw stream
// (no closeAngle split handling). It is used for fixed lookahead in
// disambiguation.
func (p *parser) raw(n int) token.Token {
	i := p.pos + n
	if i >= len(p.toks) {
		return p.toks[len(p.toks)-1] // EOF
	}
	return p.toks[i]
}
