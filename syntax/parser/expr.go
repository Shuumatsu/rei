package parser

import (
	"strconv"

	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
)

// Expression parsing: a Pratt (precedence-climbing) parser over the operator
// table of GRAMMAR.md §8, with the §7b closure rules and the §9.4 `(`-form and
// record-literal disambiguations. Assignment (§8 level 14) is handled at the
// statement level (parser.go), not here.

// parseExpr parses a full expression at the lowest binding power.
func (p *parser) parseExpr() ast.Expr { return p.parseBP(0) }

// parseExprNoStruct parses an expression in a context (an if/match head) where a
// bare record literal `T { … }` would collide with the following block.
func (p *parser) parseExprNoStruct() ast.Expr {
	save := p.noStruct
	p.noStruct = true
	e := p.parseBP(0)
	p.noStruct = save
	return e
}

// Binding powers; higher binds tighter (GRAMMAR.md §8). Postfix (level 2) is
// handled in parsePostfix; prefix (level 3) in parseNud.
const (
	bpPipe    = 10  // |>
	bpOr      = 20  // ||
	bpAnd     = 30  // &&
	bpCompare = 40  // == != < > <= >= (non-associative)
	bpBitOr   = 50  // |
	bpBitXor  = 60  // ^
	bpBitAnd  = 70  // &
	bpShift   = 80  // << >>
	bpAdd     = 90  // + -
	bpMul     = 100 // * / %
	bpPrefix  = 110 // unary - ! * & &mut
)

func infixBP(k token.Kind) int {
	switch k {
	case token.PIPEGT:
		return bpPipe
	case token.OROR:
		return bpOr
	case token.ANDAND:
		return bpAnd
	case token.EQ, token.NEQ, token.LT, token.GT, token.LE, token.GE:
		return bpCompare
	case token.PIPE:
		return bpBitOr
	case token.CARET:
		return bpBitXor
	case token.AMP:
		return bpBitAnd
	case token.SHL, token.SHR:
		return bpShift
	case token.PLUS, token.MINUS:
		return bpAdd
	case token.STAR, token.SLASH, token.PERCENT:
		return bpMul
	default:
		return 0
	}
}

func isComparison(k token.Kind) bool {
	switch k {
	case token.EQ, token.NEQ, token.LT, token.GT, token.LE, token.GE:
		return true
	}
	return false
}

// isLeadingContinuation reports whether a line beginning with k continues the
// previous line's expression (GRAMMAR.md §7c clause 2).
func isLeadingContinuation(k token.Kind) bool {
	if k == token.DOT || k == token.PIPEGT || k == token.ARROW {
		return true
	}
	return infixBP(k) != 0
}

func (p *parser) parseBP(rbp int) ast.Expr {
	left := p.parseNud()
	wasComparison := false
	for {
		// §7c clause 2: a NEWLINE here continues the expression only if the next
		// line opens with a continuation token (and we are not in a match arm).
		if p.is(token.NEWLINE) {
			if p.newlineEndsExpr || !isLeadingContinuation(p.nextAfterNewlines().Kind) {
				break
			}
			p.skipNewlines()
		}

		op := p.at().Kind
		lbp := infixBP(op)
		if lbp == 0 || lbp <= rbp {
			break
		}
		if isComparison(op) && wasComparison {
			p.errorf(p.at().Pos, "comparison operators do not chain; add parentheses")
		}

		opTok := p.advance()
		p.skipNewlines() // operand position (§7c clause 1)
		right := p.parseBP(lbp)
		s, _ := left.Span()
		_, e := right.Span()
		if op == token.PIPEGT {
			n := &ast.Pipe{Left: left, Right: right}
			n.NewSpanInto(s, e)
			left = n
		} else {
			n := &ast.Binary{Op: op, Left: left, Right: right}
			n.NewSpanInto(s, e)
			left = n
		}
		_ = opTok
		wasComparison = isComparison(op)
	}
	return left
}

// parseNud parses prefix operators and closures, then an atom with its postfix
// chain.
func (p *parser) parseNud() ast.Expr {
	start := p.at().Pos
	switch p.at().Kind {
	case token.PIPE, token.OROR:
		return p.parseClosure(start)
	case token.MINUS, token.BANG, token.STAR:
		op := p.advance()
		operand := p.parseNud()
		n := &ast.Unary{Op: op.Kind, X: operand}
		n.NewSpanInto(start, p.prevEnd())
		return n
	case token.AMP:
		p.advance()
		mut := false
		if _, ok := p.accept(token.MUT); ok {
			mut = true
		}
		operand := p.parseNud()
		n := &ast.Unary{Op: token.AMP, Mut: mut, X: operand}
		n.NewSpanInto(start, p.prevEnd())
		return n
	default:
		return p.parsePostfix(p.parseAtom())
	}
}

// parsePostfix applies call, index, field, method, and tuple-field operators
// (GRAMMAR.md §8 level 2), threading the §7c leading-`.` continuation.
func (p *parser) parsePostfix(e ast.Expr) ast.Expr {
	s, _ := e.Span()
	for {
		// A leading `.` on the next line continues a method/field chain.
		if p.is(token.NEWLINE) {
			if p.newlineEndsExpr || p.nextAfterNewlines().Kind != token.DOT {
				break
			}
			p.skipNewlines()
		}
		switch p.at().Kind {
		case token.DOT:
			p.advance()
			switch p.at().Kind {
			case token.INT: // tuple projection .0
				idx := p.advance()
				n := &ast.TupleField{Recv: e}
				n.Index, _ = strconv.Atoi(idx.Lit)
				n.NewSpanInto(s, idx.End)
				e = n
			case token.IDENT:
				name := p.advance()
				if p.is(token.LPAREN) {
					args := p.parseArgs()
					n := &ast.MethodCall{Recv: e, Name: name.Lit, Args: args}
					n.NewSpanInto(s, p.prevEnd())
					e = n
				} else {
					n := &ast.FieldAccess{Recv: e, Name: name.Lit}
					n.NewSpanInto(s, name.End)
					e = n
				}
			default:
				t := p.at()
				p.errorf(t.Pos, "expected a field name or tuple index after '.', found %s", desc(t))
				return e
			}
		case token.LPAREN:
			args := p.parseArgs()
			n := &ast.Call{Fn: e, Args: args}
			n.NewSpanInto(s, p.prevEnd())
			e = n
		case token.LBRACK:
			p.advance()
			p.pushSuppress(true)
			idx := p.parseExpr()
			p.popSuppress()
			p.expect(token.RBRACK)
			n := &ast.Index{Recv: e, Index: idx}
			n.NewSpanInto(s, p.prevEnd())
			e = n
		default:
			return e
		}
	}
	return e
}

// parseArgs parses `( e, … )`.
func (p *parser) parseArgs() []ast.Expr {
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	defer p.popSuppress()
	var args []ast.Expr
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
// concrete type T, yielding Option<T> (GRAMMAR.md §9, DYNAMICS.md §6).
func (p *parser) parseDowncast(start token.Pos) ast.Expr {
	p.expect(token.AS)
	p.expect(token.LT)
	ty := p.parseType()
	p.closeAngle()
	p.expect(token.LPAREN)
	x := p.parseExpr()
	p.expect(token.RPAREN)
	n := &ast.Downcast{Type: ty, X: x}
	n.NewSpanInto(start, p.prevEnd())
	return n
}

func (p *parser) parseAtom() ast.Expr {
	start := p.at().Pos
	switch p.at().Kind {
	case token.INT, token.FLOAT, token.STRING, token.BYTE:
		t := p.advance()
		n := &ast.Literal{Kind: t.Kind, Lit: t.Lit}
		n.NewSpanInto(start, t.End)
		return n
	case token.TRUE, token.FALSE:
		t := p.advance()
		n := &ast.Literal{Kind: t.Kind, Lit: t.Kind.String()}
		n.NewSpanInto(start, t.End)
		return n
	case token.IDENT:
		if p.raw(1).Kind == token.DOT && p.raw(2).Kind == token.UIDENT {
			return p.parseModuleQualifiedUpperAtom(start)
		}
		t := p.advance()
		n := &ast.Ident{Name: t.Lit}
		n.NewSpanInto(start, t.End)
		return n
	case token.SELF:
		t := p.advance()
		n := &ast.Ident{Name: "self"}
		n.NewSpanInto(start, t.End)
		return n
	case token.UIDENT:
		return p.parseUpperAtom(start)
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
		n := &ast.UnsafeExpr{Body: body}
		n.NewSpanInto(start, p.prevEnd())
		return n
	case token.AS:
		return p.parseDowncast(start)
	default:
		t := p.at()
		if t.Kind.IsReserved() {
			p.errorf(t.Pos, "%q is reserved for a future version of rei", t.Kind.String())
		} else {
			p.errorf(t.Pos, "expected an expression, found %s", desc(t))
		}
		p.advance() // ensure progress
		n := &ast.Ident{Name: "?"}
		n.NewSpanInto(start, t.End)
		return n
	}
}

// parseModuleQualifiedUpperAtom handles `mod.Type { … }` record literals and
// `mod.Type.Variant(…)` / `mod.Type.Variant { … }` constructors. Uppercase
// fields do not exist, so `lowerIdent . UpperIdent` is unambiguous in expression
// position.
func (p *parser) parseModuleQualifiedUpperAtom(start token.Pos) ast.Expr {
	module := p.expect(token.IDENT)
	p.expect(token.DOT)
	name := p.expect(token.UIDENT)
	tn := ast.TypeName{Module: module.Lit, Name: name.Lit}
	tn.NewSpanInto(start, name.End)

	if p.is(token.LBRACE) && !p.noStruct {
		return p.parseRecordLit(start, tn)
	}
	if _, ok := p.accept(token.DOT); ok {
		variant := p.expect(token.UIDENT)
		con := ast.ConPath{Type: &tn, Name: variant.Lit}
		con.NewSpanInto(start, variant.End)
		return p.finishConstructor(start, con)
	}

	p.errorf(name.Pos, "module-qualified type %s.%s is not a value; construct a record or variant", module.Lit, name.Lit)
	n := &ast.Ident{Name: "?"}
	n.NewSpanInto(start, name.End)
	return n
}

// parseUpperAtom handles a leading UpperIdent: a record literal `T { … }`, a
// qualified constructor `T.C(…)`, or a bare type/constructor reference (which
// postfix `.member` may turn into an associated-function access).
func (p *parser) parseUpperAtom(start token.Pos) ast.Expr {
	name := p.advance() // UIDENT

	if p.raw(0).Kind == token.LBRACE && !p.noStruct {
		return p.parseRecordLit(start, ast.TypeName{Name: name.Lit})
	}
	// Qualified constructor T.C — only when `.UIDENT` follows immediately.
	if p.raw(0).Kind == token.DOT && p.raw(1).Kind == token.UIDENT {
		p.advance() // .
		variant := p.advance()
		tn := ast.TypeName{Name: name.Lit}
		tn.NewSpanInto(name.Pos, name.End)
		con := ast.ConPath{Type: &tn, Name: variant.Lit}
		con.NewSpanInto(start, variant.End)
		return p.finishConstructor(start, con)
	}
	// Bare constructor / type reference.
	con := ast.ConPath{Name: name.Lit}
	con.NewSpanInto(start, name.End)
	return p.finishConstructor(start, con)
}

func (p *parser) parseDotConstructor(start token.Pos) ast.Expr {
	p.advance() // .
	variant := p.expect(token.UIDENT)
	con := ast.ConPath{Leading: true, Name: variant.Lit}
	con.NewSpanInto(start, variant.End)
	return p.finishConstructor(start, con)
}

// finishConstructor attaches an optional payload to a constructor path: a
// positional `(args)` or a record-form `{ f: e, … }`. The brace form is
// suppressed in control-flow heads (like a record literal), where `{` opens a
// block.
func (p *parser) finishConstructor(start token.Pos, con ast.ConPath) ast.Expr {
	n := &ast.Constructor{Con: con}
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
func (p *parser) parseConFieldInits() []*ast.FieldInit {
	var fields []*ast.FieldInit
	p.expect(token.LBRACE)
	p.pushSuppress(true)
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

func (p *parser) parseRecordLit(start token.Pos, tn ast.TypeName) ast.Expr {
	n := &ast.RecordLit{Type: tn}
	p.expect(token.LBRACE)
	p.pushSuppress(true)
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

func (p *parser) parseFieldInit() *ast.FieldInit {
	start := p.at().Pos
	name := p.expect(token.IDENT)
	fi := &ast.FieldInit{Name: name.Lit}
	if _, ok := p.accept(token.COLON); ok {
		fi.Value = p.parseExpr()
	}
	fi.NewSpanInto(start, p.prevEnd())
	return fi
}

// parseParenExpr handles `()` unit, `(e)` grouping, `(e: T)` ascription, and
// `(e1, e2, …)` tuples (GRAMMAR.md §9.4).
func (p *parser) parseParenExpr(start token.Pos) ast.Expr {
	p.expect(token.LPAREN)
	p.pushSuppress(true)
	defer p.popSuppress()

	if tok, ok := p.accept(token.RPAREN); ok {
		n := &ast.Literal{Kind: token.LPAREN, Lit: "()"}
		n.NewSpanInto(start, tok.End)
		return n
	}
	first := p.parseExpr()
	switch p.at().Kind {
	case token.COLON:
		p.advance()
		ty := p.parseType()
		p.expect(token.RPAREN)
		n := &ast.Ascription{X: first, Type: ty}
		n.NewSpanInto(start, p.prevEnd())
		return n
	case token.COMMA:
		tup := &ast.TupleLit{Elems: []ast.Expr{first}}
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
		n := &ast.Paren{X: first}
		n.NewSpanInto(start, p.prevEnd())
		return n
	}
}

func (p *parser) parseListExpr(start token.Pos) ast.Expr {
	p.expect(token.LBRACK)
	p.pushSuppress(true)
	defer p.popSuppress()
	n := &ast.ListLit{}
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
func (p *parser) parseBraceExpr(start token.Pos) ast.Expr {
	if p.raw(1).Kind == token.DOTDOT {
		return p.parseRecordUpd(start)
	}
	return p.parseBlock()
}

func (p *parser) parseRecordUpd(start token.Pos) ast.Expr {
	p.expect(token.LBRACE)
	p.pushSuppress(true)
	p.expect(token.DOTDOT)
	n := &ast.RecordUpd{Base: p.parseExpr()}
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

func (p *parser) parseIf(start token.Pos) ast.Expr {
	p.expect(token.IF)
	n := &ast.IfExpr{}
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

func (p *parser) parseMatch(start token.Pos) ast.Expr {
	p.expect(token.MATCH)
	n := &ast.MatchExpr{Scrutinee: p.parseExprNoStruct()}
	p.expect(token.LBRACE)
	p.pushSuppress(false)
	p.skipNewlines()
	for !p.is(token.RBRACE) && !p.is(token.EOF) {
		before := p.pos
		n.Arms = append(n.Arms, p.parseArm())
		if p.is(token.RBRACE) {
			break
		}
		// Arms are separated by NEWLINE, ';', or ','.
		if !p.is(token.NEWLINE) && !p.is(token.SEMI) {
			if _, ok := p.accept(token.COMMA); !ok {
				// fall through to separator consumption / recovery
			}
		}
		for p.is(token.NEWLINE) || p.is(token.SEMI) || p.is(token.COMMA) {
			p.advance()
		}
		if p.pos == before {
			p.advance()
		}
	}
	p.popSuppress()
	p.expect(token.RBRACE)
	n.NewSpanInto(start, p.prevEnd())
	return n
}

func (p *parser) parseArm() *ast.MatchArm {
	start := p.at().Pos
	arm := &ast.MatchArm{Pat: p.parsePattern()}
	if _, ok := p.accept(token.IF); ok {
		arm.Guard = p.parseExprNoStruct()
	}
	p.expect(token.ARROW)
	p.skipNewlines()
	save := p.newlineEndsExpr
	p.newlineEndsExpr = true // the next arm's leading `.C` is not a continuation
	arm.Body = p.parseExpr()
	p.newlineEndsExpr = save
	arm.NewSpanInto(start, p.prevEnd())
	return arm
}

func (p *parser) parseClosure(start token.Pos) ast.Expr {
	n := &ast.Closure{}
	if _, ok := p.accept(token.OROR); !ok {
		p.expect(token.PIPE)
		p.pushSuppress(true)
		for !p.is(token.PIPE) && !p.is(token.EOF) {
			cps := p.at().Pos
			// A closure parameter is a non-or pattern (the `|` closes the list).
			pat := p.parsePatternPrimary()
			cp := &ast.ClosureParam{Pat: pat}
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

// raw returns the token n positions ahead of the cursor, skipping suppressed
// NEWLINEs from the current position but otherwise reading the raw stream. It is
// used for fixed lookahead in disambiguation.
func (p *parser) raw(n int) token.Token {
	i := p.pos
	if p.suppressed() {
		for i < len(p.toks) && p.toks[i].Kind == token.NEWLINE {
			i++
		}
	}
	i += n
	if i >= len(p.toks) {
		return p.toks[len(p.toks)-1] // EOF
	}
	return p.toks[i]
}
