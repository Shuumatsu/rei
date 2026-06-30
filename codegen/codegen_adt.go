package codegen

import (
	goast "go/ast"
	gotoken "go/token"
	"strconv"
	"strings"

	"rei.dev/sema"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/typesys"
)

// This file emits constructors and control-flow expressions (match, if, block).
// Because Go statements are not expressions, a match/if/block used as a value is
// lowered to an immediately-invoked function literal (IIFE) whose body uses
// result-placement (DYNAMICS.md §4). The expression/statement emitters return
// go/ast nodes, so no output buffer is threaded through them.

// constructor emits `Struct[args]{field0, …}` for a constructor application
// (DYNAMICS.md §3). Arguments are positional, in field order.
func (e *bodyCtx) constructor(x *ast.Constructor) goast.Expr {
	ref := e.info.Cons[x]
	if ref == nil {
		panic(unsupportedErr("internal: unresolved constructor"))
	}
	e.noteADT(ref.ADT)
	// A constructor used as a VALUE (form A) has a function type: η-expand it to
	// `func(fields…) D { return DCtor[…]{fields} }`.
	if ft, ok := types.Force(e.info.Types[x]).(*types.Fn); ok {
		return e.constructorValue(ref, ft)
	}
	lit := &goast.CompositeLit{Type: instantiate(e.variantType(ref.ADT, ref.Variant), e.typeArgsOf(x))}
	if x.Fields != nil {
		// Record-form `C { f: e, … }`: a keyed composite literal (a record variant
		// has named Go fields).
		for _, fi := range x.Fields {
			lit.Elts = append(lit.Elts, &goast.KeyValueExpr{Key: ident(exported(fi.Name)), Value: e.fieldValue(fi)})
		}
		return lit
	}
	lit.Elts = e.exprs(x.Args) // positional, in field order
	return lit
}

// constructorValue η-expands a constructor used as a value into a closure that
// builds the variant: `func(__a0 T0, …) D[…] { return DCtor[…]{__a0, …} }`. Both
// positional and record variants build a positional Go struct literal (the Go
// struct's fields are in declaration order).
func (e *bodyCtx) constructorValue(ref *sema.ConRef, ft *types.Fn) goast.Expr {
	var targs []goast.Expr
	if con, ok := types.Force(ft.Result).(*types.Con); ok {
		targs = e.goTypeArgs(con.Args)
	}
	params := &goast.FieldList{}
	args := make([]goast.Expr, len(ft.Params))
	for i, pt := range ft.Params {
		name := "__a" + strconv.Itoa(i)
		params.List = append(params.List, field(name, e.goType(pt)))
		args[i] = ident(name)
	}
	lit := &goast.CompositeLit{Type: instantiate(e.variantType(ref.ADT, ref.Variant), targs), Elts: args}
	fnType := &goast.FuncType{Params: params, Results: results(e.goType(ft.Result))}
	return &goast.FuncLit{Type: fnType, Body: &goast.BlockStmt{List: []goast.Stmt{ret(lit)}}}
}

// noteADT records runtime/import requirements whenever an ADT is constructed or
// inspected. Matching a Result/Option returned by another module may never route
// through goType, but still needs the local aliases for the shared stdlib types.
func (e *bodyCtx) noteADT(adt string) {
	switch adt {
	case "Option":
		e.usedOption = true
	case "Result":
		e.usedResult = true
	}
	e.noteForeign(adt)
}

// variantType builds the Go type for an ADT variant struct, handling a possibly
// module-qualified ADT name (e.g. "geom.Shape" + "Circle" -> geom.ShapeCircle).
func (e *bodyCtx) variantType(adt, variant string) goast.Expr {
	if i := strings.IndexByte(adt, '.'); i > 0 {
		if e.samePkg[adt[:i]] {
			// Same Go package (sibling file): bare struct name, but route the type
			// through the package-wide table so a file-qualified type stays consistent.
			return ident(e.goTypeName(adt[:i], adt[i+1:]) + variant)
		}
		return qualified(adt[:i], adt[i+1:]+variant)
	}
	return ident(e.goTypeName(e.curStem, adt) + variant)
}

// matchExpr lowers a match to an IIFE wrapping a Go switch. A scope wraps the
// whole IIFE so arm bindings (each of which also opens its own scope) cannot
// leak into the enclosing function's rename bookkeeping.
func (e *bodyCtx) matchExpr(x *ast.MatchExpr) goast.Expr {
	rt := e.info.Types[x]
	e.pushScope()
	defer e.popScope()
	// Inside the IIFE the tail placement is always `return`, regardless of the
	// outer (nested) expression context that produced this IIFE.
	return e.iife(rt, e.switchStmts(x, rt, placement{}))
}

// iife wraps a statement body in `func() rt { … }()` (or `func() { … }()` for a
// Unit/absent result type).
func (e *bodyCtx) iife(rt types.Type, body []goast.Stmt) goast.Expr {
	ft := &goast.FuncType{Params: &goast.FieldList{}}
	if rt != nil && !types.IsUnit(rt) {
		ft.Results = results(e.goType(rt))
	}
	return call(&goast.FuncLit{Type: ft, Body: &goast.BlockStmt{List: body}})
}

// switchStmts builds the Go switch for a match. ADT scrutinees become a
// type-switch; Bool/literal scrutinees a value switch.
func (e *bodyCtx) switchStmts(x *ast.MatchExpr, rt types.Type, place placement) []goast.Stmt {
	scrutT := types.Force(e.info.Types[x.Scrutinee])
	if matchNeedsIfChain(x) {
		return e.ifChainMatchStmts(x, scrutT, rt, place)
	}
	if con, ok := scrutT.(*types.Con); ok && e.isADT(con) {
		return e.typeSwitchStmts(x, con, rt, place)
	}
	// Records and tuples have no idiomatic Go switch form; they lower to the same
	// if-chain the general path emits. A refutable tuple/record arm (any literal
	// sub-pattern) already routes here via matchNeedsIfChain, so the dedicated
	// emitters only ever handled the all-irrefutable case — route that through
	// ifChainMatchStmts (driven by lowerPattern) too, rather than keeping parallel
	// binders. Behaviour-preserving; removes the System A / System B duplication.
	if con, ok := scrutT.(*types.Con); ok && e.info.Records[con.Name] {
		return e.ifChainMatchStmts(x, scrutT, rt, place)
	}
	if _, ok := scrutT.(*types.Tuple); ok {
		return e.ifChainMatchStmts(x, scrutT, rt, place)
	}
	return e.valueSwitchStmts(x, rt, place)
}

// matchNeedsIfChain reports whether a match uses forms that cannot be represented
// by a plain Go switch/type-switch case without losing semantics: guards, list
// patterns, or nested refutable sub-patterns such as `.Ok(true)`.
func matchNeedsIfChain(x *ast.MatchExpr) bool {
	for _, arm := range x.Arms {
		if arm.Guard != nil || patternNeedsIfChain(arm.Pat, true) {
			return true
		}
	}
	return false
}

func patternNeedsIfChain(p ast.Pattern, top bool) bool {
	switch p := p.(type) {
	case *ast.OrPat:
		for _, alt := range p.Alts {
			if patternNeedsIfChain(alt, top) {
				return true
			}
		}
	case *ast.AsPat:
		return true
	case *ast.SlicePat:
		return true
	case *ast.ConPat:
		if !top {
			return true
		}
		for _, sub := range p.Args {
			if patternNeedsIfChain(sub, false) {
				return true
			}
		}
		for _, fp := range p.Fields {
			if fp.Pat != nil && patternNeedsIfChain(fp.Pat, false) {
				return true
			}
		}
	case *ast.RecordPat:
		if !top {
			return true
		}
		for _, fp := range p.Fields {
			if fp.Pat != nil && patternNeedsIfChain(fp.Pat, false) {
				return true
			}
		}
	case *ast.TuplePat:
		if !top {
			return true
		}
		for _, sub := range p.Elems {
			if patternNeedsIfChain(sub, false) {
				return true
			}
		}
	case *ast.LitPat:
		return !top
	}
	return false
}

type patLowering struct {
	prologue []goast.Stmt
	cond     goast.Expr
	binds    []goast.Stmt
}

func (e *bodyCtx) ifChainMatchStmts(x *ast.MatchExpr, scrutT, rt types.Type, place placement) []goast.Stmt {
	tmp := e.freshTmp()
	out := []goast.Stmt{define(ident(tmp), e.expr(x.Scrutinee))}
	done := false
	for _, arm := range x.Arms {
		for _, pat := range flattenOr(arm.Pat) {
			e.pushScope()
			lowered := e.lowerPattern(pat, ident(tmp), scrutT)
			body := append([]goast.Stmt{}, lowered.binds...)
			if arm.Guard != nil {
				body = append(body, &goast.IfStmt{
					Cond: e.expr(arm.Guard),
					Body: &goast.BlockStmt{List: e.matchArmExit(arm, rt, place)},
				})
			} else {
				body = append(body, e.matchArmExit(arm, rt, place)...)
			}
			e.popScope()

			// An irrefutable, unguarded arm always matches: it ends the chain. Emit
			// its prologue + body directly (no `if`). When the arm binds Go names it
			// is wrapped in a block so those binders get their own scope — without the
			// IIFE this match is inlined into the enclosing function, where an arm
			// binder reusing a parameter/outer name would otherwise collide.
			if lowered.cond == nil && arm.Guard == nil {
				out = append(out, blockIfBinds(append(lowered.prologue, body...)))
				done = true
				break
			}
			// A refutable or guarded arm: emit `prologue; if cond { body }`. With no
			// pattern condition (a guarded irrefutable arm) skip the redundant
			// `if true` and run the body (which itself guards) inside a block that
			// scopes its bindings away from later arms.
			block := append([]goast.Stmt{}, lowered.prologue...)
			if lowered.cond == nil {
				block = append(block, &goast.BlockStmt{List: body})
			} else {
				block = append(block, &goast.IfStmt{Cond: lowered.cond, Body: &goast.BlockStmt{List: body}})
			}
			out = append(out, block...)
		}
		if done {
			break
		}
	}
	if !done {
		out = append(out, &goast.ExprStmt{X: call(ident("panic"), strLit("unreachable: non-exhaustive match"))})
	}
	return out
}

func (e *bodyCtx) matchArmExit(arm *ast.MatchArm, rt types.Type, place placement) []goast.Stmt {
	body := e.tailStmt(arm.Body, rt, place)
	if rt == nil || types.IsUnit(rt) {
		body = append(body, &goast.ReturnStmt{})
	}
	return body
}

func andCond(left, right goast.Expr) goast.Expr {
	switch {
	case left == nil:
		return right
	case right == nil:
		return left
	default:
		return &goast.BinaryExpr{X: left, Op: gotoken.LAND, Y: right}
	}
}

func (e *bodyCtx) lowerPattern(p ast.Pattern, path goast.Expr, typ types.Type) patLowering {
	switch p := p.(type) {
	case *ast.WildcardPat:
		return patLowering{}
	case *ast.BindPat:
		return patLowering{binds: e.bindPatternName(p.Name, path)}
	case *ast.LitPat:
		return patLowering{cond: binaryExpr(token.EQ, path, litPatGo(p))}
	case *ast.AsPat:
		lowered := e.lowerPattern(p.Pat, path, typ)
		lowered.binds = append(lowered.binds, e.bindPatternName(p.Name, path)...)
		return lowered
	case *ast.TuplePat:
		var out patLowering
		for i, sub := range p.Elems {
			subLower := e.lowerPattern(sub, sel(path, "F"+strconv.Itoa(i)), nil)
			out.prologue = append(out.prologue, subLower.prologue...)
			out.cond = andCond(out.cond, subLower.cond)
			out.binds = append(out.binds, subLower.binds...)
		}
		return out
	case *ast.SlicePat:
		return e.lowerSlicePattern(p, path)
	case *ast.ConPat:
		return e.lowerConPattern(p, path, typ)
	case *ast.RecordPat:
		var out patLowering
		for _, fp := range p.Fields {
			subPath := sel(path, exported(fp.Name))
			if fp.Pat == nil {
				out.binds = append(out.binds, e.bindPatternName(fp.Name, subPath)...)
				continue
			}
			subLower := e.lowerPattern(fp.Pat, subPath, nil)
			out.prologue = append(out.prologue, subLower.prologue...)
			out.cond = andCond(out.cond, subLower.cond)
			out.binds = append(out.binds, subLower.binds...)
		}
		return out
	default:
		return patLowering{}
	}
}

func (e *bodyCtx) lowerSlicePattern(p *ast.SlicePat, path goast.Expr) patLowering {
	n := len(p.Elems)
	lenCall := call(ident("len"), path)
	op := gotoken.EQL
	if p.HasRest {
		op = gotoken.GEQ
	}
	out := patLowering{cond: &goast.BinaryExpr{
		X:  lenCall,
		Op: op,
		Y:  &goast.BasicLit{Kind: gotoken.INT, Value: strconv.Itoa(n)},
	}}
	for i, sub := range p.Elems {
		elem := &goast.IndexExpr{
			X:     path,
			Index: &goast.BasicLit{Kind: gotoken.INT, Value: strconv.Itoa(i)},
		}
		subLower := e.lowerPattern(sub, elem, nil)
		out.prologue = append(out.prologue, subLower.prologue...)
		out.cond = andCond(out.cond, subLower.cond)
		out.binds = append(out.binds, subLower.binds...)
	}
	if p.HasRest && p.Rest != "" {
		rest := &goast.SliceExpr{
			X:   path,
			Low: &goast.BasicLit{Kind: gotoken.INT, Value: strconv.Itoa(n)},
		}
		out.binds = append(out.binds, e.bindPatternName(p.Rest, rest)...)
	}
	return out
}

func (e *bodyCtx) lowerConPattern(p *ast.ConPat, path goast.Expr, typ types.Type) patLowering {
	ref := e.info.Cons[p]
	if ref == nil {
		return patLowering{}
	}
	e.noteADT(ref.ADT)
	con, _ := types.Force(typ).(*types.Con)
	var targs []goast.Expr
	if con != nil {
		targs = e.goTypeArgs(con.Args)
	}
	valueTmp := e.freshTmp()
	okTmp := e.freshTmp()
	out := patLowering{
		prologue: []goast.Stmt{&goast.AssignStmt{
			Lhs: []goast.Expr{ident(valueTmp), ident(okTmp)},
			Tok: gotoken.DEFINE,
			Rhs: []goast.Expr{&goast.TypeAssertExpr{
				X:    path,
				Type: instantiate(e.variantType(ref.ADT, ref.Variant), targs),
			}},
		}, blank(ident(valueTmp))},
		cond: ident(okTmp),
	}
	v := e.variants[e.typeKey(ref.ADT)+"."+ref.Variant]
	if v == nil {
		return out
	}
	if p.Fields != nil {
		for _, fp := range p.Fields {
			subPath := sel(ident(valueTmp), exported(fp.Name))
			if fp.Pat == nil {
				out.binds = append(out.binds, e.bindPatternName(fp.Name, subPath)...)
				continue
			}
			subLower := e.lowerPattern(fp.Pat, subPath, nil)
			out.prologue = append(out.prologue, subLower.prologue...)
			out.cond = andCond(out.cond, subLower.cond)
			out.binds = append(out.binds, subLower.binds...)
		}
		return out
	}
	for i, sub := range p.Args {
		if i >= len(v.Fields) {
			break
		}
		field := variantFieldName(v.Fields[i], i)
		subLower := e.lowerPattern(sub, sel(ident(valueTmp), field), nil)
		out.prologue = append(out.prologue, subLower.prologue...)
		out.cond = andCond(out.cond, subLower.cond)
		out.binds = append(out.binds, subLower.binds...)
	}
	return out
}

func (e *bodyCtx) bindPatternName(name string, rhs goast.Expr) []goast.Stmt {
	if name == "_" {
		return nil
	}
	goName := e.declare(name)
	id := ident(goName)
	return []goast.Stmt{define(id, rhs), blank(id)}
}

// blockIfBinds wraps body in a Go block when it declares a Go name (`x :=` or a
// `var`), so the binding gets its own scope; otherwise it returns body unwrapped
// to avoid a redundant no-op block. Used where an irrefutable match arm is
// inlined directly into the enclosing function rather than an IIFE, so its
// binders must not collide with a parameter/outer binding of the same name.
func blockIfBinds(body []goast.Stmt) goast.Stmt {
	if declaresName(body) {
		return &goast.BlockStmt{List: body}
	}
	// No declarations: emit a block only if needed to keep a single statement; a
	// run of statements is returned via a (transparent) block. Callers expect one
	// goast.Stmt, so wrap, but the common no-bind case is a single return/assign.
	if len(body) == 1 {
		return body[0]
	}
	return &goast.BlockStmt{List: body}
}

// declaresName reports whether any top-level statement in body introduces a Go
// identifier (a `:=` define or a `var` declaration).
func declaresName(body []goast.Stmt) bool {
	for _, s := range body {
		switch s := s.(type) {
		case *goast.AssignStmt:
			if s.Tok == gotoken.DEFINE {
				return true
			}
		case *goast.DeclStmt:
			return true
		}
	}
	return false
}

func (e *bodyCtx) isADT(con *types.Con) bool {
	key := e.typeKey(con.Name)
	for k := range e.variants {
		if strings.HasPrefix(k, key+".") {
			return true
		}
	}
	return false
}

func (e *bodyCtx) typeSwitchStmts(x *ast.MatchExpr, con *types.Con, rt types.Type, place placement) []goast.Stmt {
	e.noteADT(con.Name)
	tmp := e.freshTmp()
	targs := e.goTypeArgs(con.Args)
	// Go rejects an unused type-switch binding, so use the blank form unless some
	// arm actually binds a field (or the whole value).
	var assign goast.Stmt
	if typeSwitchBinds(x) {
		assign = define(ident(tmp), &goast.TypeAssertExpr{X: e.expr(x.Scrutinee)})
	} else {
		assign = &goast.ExprStmt{X: &goast.TypeAssertExpr{X: e.expr(x.Scrutinee)}}
	}
	body := &goast.BlockStmt{}
	hasDefault := false
	for _, arm := range x.Arms {
		// An or-pattern becomes one Go case per alternative, each with its own
		// field bindings and a copy of the arm body (the alternatives bind the
		// same names, so duplicating the body is sound).
		for _, pat := range flattenOr(arm.Pat) {
			cc, isDefault := e.typeSwitchCase(tmp, targs, pat, arm, rt, place)
			if cc == nil {
				continue
			}
			hasDefault = hasDefault || isDefault
			body.List = append(body.List, cc)
		}
	}
	if !hasDefault {
		body.List = append(body.List, e.unreachableDefault())
	}
	return []goast.Stmt{&goast.TypeSwitchStmt{Assign: assign, Body: body}}
}

// typeSwitchCase lowers a single (non-or) pattern of a match arm to one Go
// type-switch case clause; the bool reports whether it is a catch-all (default).
func (e *bodyCtx) typeSwitchCase(tmp string, targs []goast.Expr, pat ast.Pattern, arm *ast.MatchArm, rt types.Type, place placement) (*goast.CaseClause, bool) {
	switch p := pat.(type) {
	case *ast.ConPat:
		ref := e.info.Cons[p]
		if ref == nil {
			return nil, false
		}
		e.noteForeign(ref.ADT) // cross-module match arm
		stmts := e.emitArm(
			func() []goast.Stmt { return e.bindConFields(tmp, ref, p) },
			func() []goast.Stmt { return e.armBody(arm, rt, place) },
		)
		return &goast.CaseClause{
			List: []goast.Expr{instantiate(e.variantType(ref.ADT, ref.Variant), targs)},
			Body: stmts,
		}, false
	case *ast.WildcardPat:
		return &goast.CaseClause{Body: e.emitArm(noBinds, func() []goast.Stmt { return e.armBody(arm, rt, place) })}, true
	case *ast.BindPat:
		stmts := e.emitArm(
			func() []goast.Stmt { return e.bindPatternName(p.Name, ident(tmp)) },
			func() []goast.Stmt { return e.armBody(arm, rt, place) },
		)
		return &goast.CaseClause{Body: stmts}, true
	default:
		panic(unsupportedErr("internal: unexpected pattern %T in type-switch arm", pat))
	}
}

// flattenOr expands an or-pattern into its alternatives (recursively); any other
// pattern is returned as a single-element slice.
func flattenOr(p ast.Pattern) []ast.Pattern {
	or, ok := p.(*ast.OrPat)
	if !ok {
		return []ast.Pattern{p}
	}
	var out []ast.Pattern
	for _, alt := range or.Alts {
		out = append(out, flattenOr(alt)...)
	}
	return out
}

// unreachableDefault is the `default: panic(...)` clause appended to a switch
// that has no catch-all arm (the checker has proved the match exhaustive).
func (e *bodyCtx) unreachableDefault() *goast.CaseClause {
	return &goast.CaseClause{Body: []goast.Stmt{
		&goast.ExprStmt{X: call(ident("panic"), strLit("unreachable: non-exhaustive match"))},
	}}
}

// irrefutableBinds returns the binding statements for a sub-pattern that a native
// switch case has ALREADY discriminated on, so only its (irrefutable) bindings
// remain. It routes through lowerPattern — the single source of truth for pattern
// binding — so the native-switch paths no longer carry a parallel, weaker binder
// (the System A / System B split-brain). For a well-typed program a residual
// condition cannot occur here: patternNeedsIfChain routes every refutable nested
// pattern to the if-chain path instead, so the only sub-patterns that reach a
// native case are irrefutable. The existing visible marker is kept for that
// unreachable case rather than silently dropping the test. bindPatternName emits
// `name := …; _ = name`, so an unused payload binding never trips Go's "declared
// and not used" (#24).
func (e *bodyCtx) irrefutableBinds(sub ast.Pattern, path goast.Expr) []goast.Stmt {
	lowered := e.lowerPattern(sub, path, nil)
	if lowered.cond != nil {
		panic(unsupportedErr("constructor patterns are not yet supported in let bindings"))
	}
	return append(lowered.prologue, lowered.binds...)
}

// bindConFields binds a constructor pattern's sub-patterns to the matched struct's
// fields, for both positional `.C(p…)` and record-form `.C { f, f: p }` patterns.
// The type-switch case has already discriminated the variant, so each sub-pattern
// is bound via the shared irrefutableBinds rather than a parallel binder.
func (e *bodyCtx) bindConFields(tmp string, ref *sema.ConRef, p *ast.ConPat) []goast.Stmt {
	v := e.variants[e.typeKey(ref.ADT)+"."+ref.Variant]
	if v == nil {
		return nil
	}
	if p.Fields != nil { // record-form: bind by field label
		var stmts []goast.Stmt
		for _, fp := range p.Fields {
			stmts = append(stmts, e.bindFieldPat(fp, sel(ident(tmp), exported(fp.Name)))...)
		}
		return stmts
	}
	var stmts []goast.Stmt
	for i, sub := range p.Args {
		if i >= len(v.Fields) {
			break
		}
		stmts = append(stmts, e.irrefutableBinds(sub, sel(ident(tmp), variantFieldName(v.Fields[i], i)))...)
	}
	return stmts
}

// bindFieldPat binds one record/record-variant field sub-pattern `fp` to the
// already-selected Go field access `path`. Punning `{ f }` binds f; `{ f: p }`
// binds p through the shared irrefutableBinds.
func (e *bodyCtx) bindFieldPat(fp *ast.FieldPat, path goast.Expr) []goast.Stmt {
	if fp.Pat == nil { // punning `{ f }` binds f to the field
		return e.bindPatternName(fp.Name, path)
	}
	return e.irrefutableBinds(fp.Pat, path)
}

func (e *bodyCtx) valueSwitchStmts(x *ast.MatchExpr, rt types.Type, place placement) []goast.Stmt {
	tmp := e.freshTmp()
	body := &goast.BlockStmt{}
	hasDefault := false
	for _, arm := range x.Arms {
		// Collect the literal alternatives of an or-pattern into one `case a, b:`;
		// a wildcard/bind alternative makes the arm a default.
		var lits []goast.Expr
		for _, pat := range flattenOr(arm.Pat) {
			switch p := pat.(type) {
			case *ast.LitPat:
				lits = append(lits, litPatGo(p))
			case *ast.WildcardPat:
				hasDefault = true
				body.List = append(body.List, &goast.CaseClause{Body: e.emitArm(noBinds, func() []goast.Stmt { return e.armBody(arm, rt, place) })})
			case *ast.BindPat:
				hasDefault = true
				stmts := e.emitArm(
					func() []goast.Stmt { return e.bindPatternName(p.Name, ident(tmp)) },
					func() []goast.Stmt { return e.armBody(arm, rt, place) },
				)
				body.List = append(body.List, &goast.CaseClause{Body: stmts})
			default:
				panic(unsupportedErr("internal: unexpected pattern %T in value-switch arm", pat))
			}
		}
		if len(lits) > 0 {
			body.List = append(body.List, &goast.CaseClause{
				List: lits,
				Body: e.emitArm(noBinds, func() []goast.Stmt { return e.armBody(arm, rt, place) }),
			})
		}
	}
	if !hasDefault {
		body.List = append(body.List, e.unreachableDefault())
	}
	return []goast.Stmt{&goast.SwitchStmt{
		Init: define(ident(tmp), e.expr(x.Scrutinee)),
		Tag:  ident(tmp),
		Body: body,
	}}
}

// armBody emits an arm's body as a `return` (or a bare statement for a Unit match).
func (e *bodyCtx) armBody(arm *ast.MatchArm, rt types.Type, place placement) []goast.Stmt {
	return e.tailStmt(arm.Body, rt, place)
}

// emitArm is the single arm-emission routine shared by every switch/if-let path.
// It opens a fresh bodyCtx scope so an arm's pattern bindings (which may rename a
// name that shadows an outer binding, e.g. `x` -> `x__1`) are confined to that
// arm and never leak into a sibling arm's rename bookkeeping. bind produces the
// arm's binding statements (calling e.declare for each binder); body is appended
// after them. Centralizing the pushScope/popScope discipline here is what keeps
// the switch paths consistent with the if-chain path.
func (e *bodyCtx) emitArm(bind func() []goast.Stmt, body func() []goast.Stmt) []goast.Stmt {
	e.pushScope()
	defer e.popScope()
	out := bind()
	return append(out, body()...)
}

// noBinds is the bind closure for an arm whose pattern introduces no bindings.
func noBinds() []goast.Stmt { return nil }

// ifExpr lowers an if/else to an IIFE. A scope wraps the whole IIFE so an
// if-let's per-branch bindings cannot leak into the enclosing function's rename
// bookkeeping.
func (e *bodyCtx) ifExpr(x *ast.IfExpr) goast.Expr {
	rt := e.info.Types[x]
	e.pushScope()
	defer e.popScope()
	return e.iife(rt, e.ifStmts(x, rt, placement{}))
}

func (e *bodyCtx) ifStmts(x *ast.IfExpr, rt types.Type, place placement) []goast.Stmt {
	if x.LetExpr != nil {
		return e.ifLetStmts(x, rt, place)
	}
	var cond goast.Expr = ident("true")
	if x.Cond != nil {
		cond = e.expr(x.Cond)
	}
	stmt := &goast.IfStmt{Cond: cond, Body: &goast.BlockStmt{List: e.block(x.Then, rt, place)}}
	switch els := x.Else.(type) {
	case *ast.Block:
		stmt.Else = &goast.BlockStmt{List: e.block(els, rt, place)}
	case *ast.IfExpr:
		stmt.Else = &goast.BlockStmt{List: e.tailStmt(els, rt, place)}
	}
	return []goast.Stmt{stmt}
}

// ifLetStmts lowers `if let p = e { … } else { … }` to a switch (DYNAMICS.md §1).
func (e *bodyCtx) ifLetStmts(x *ast.IfExpr, rt types.Type, place placement) []goast.Stmt {
	scrut := e.expr(x.LetExpr)
	switch p := x.LetPat.(type) {
	case *ast.ConPat:
		ref := e.info.Cons[p]
		if ref == nil {
			panic(unsupportedErr("internal: unresolved constructor in if-let"))
		}
		e.noteADT(ref.ADT)
		con, _ := types.Force(e.info.Types[x.LetExpr]).(*types.Con)
		var targs []goast.Expr
		if con != nil {
			targs = e.goTypeArgs(con.Args)
		}
		binds := false
		for _, a := range p.Args {
			if _, ok := a.(*ast.BindPat); ok {
				binds = true
			}
		}
		tmp := e.freshTmp()
		var assign goast.Stmt
		if binds {
			assign = define(ident(tmp), &goast.TypeAssertExpr{X: scrut})
		} else {
			assign = &goast.ExprStmt{X: &goast.TypeAssertExpr{X: scrut}}
		}
		// The matched branch (its field bindings + then-block) gets its own scope;
		// the else (default) branch is emitted separately so it never sees the
		// matched branch's bindings.
		caseStmts := e.emitArm(
			func() []goast.Stmt {
				if binds {
					return e.bindConFields(tmp, ref, p)
				}
				return nil
			},
			func() []goast.Stmt { return e.block(x.Then, rt, place) },
		)
		body := &goast.BlockStmt{List: []goast.Stmt{
			&goast.CaseClause{List: []goast.Expr{instantiate(e.variantType(ref.ADT, ref.Variant), targs)}, Body: caseStmts},
			&goast.CaseClause{Body: e.emitElse(x.Else, rt, place)}, // default
		}}
		return []goast.Stmt{&goast.TypeSwitchStmt{Assign: assign, Body: body}}
	case *ast.BindPat:
		// A plain binder always matches; the else branch is unreachable. Its binder
		// + then-block get their own scope (a block) so an inlined if-let (no IIFE)
		// cannot collide with a parameter/outer binding of the same name.
		armStmts := e.emitArm(
			func() []goast.Stmt { return e.bindPatternName(p.Name, scrut) },
			func() []goast.Stmt { return e.block(x.Then, rt, place) },
		)
		return []goast.Stmt{blockIfBinds(armStmts)}
	default:
		// Value (literal) pattern: compare directly.
		return []goast.Stmt{&goast.IfStmt{
			Cond: &goast.BinaryExpr{X: scrut, Op: gotoken.EQL, Y: e.expr(litPatExpr(p))},
			Body: &goast.BlockStmt{List: e.block(x.Then, rt, place)},
			Else: &goast.BlockStmt{List: e.emitElse(x.Else, rt, place)},
		}}
	}
}

// emitElse emits the else branch of an if/if-let (a block, a nested if, or
// nothing for a Unit-typed if without else).
func (e *bodyCtx) emitElse(els ast.Expr, rt types.Type, place placement) []goast.Stmt {
	switch els := els.(type) {
	case *ast.Block:
		return e.block(els, rt, place)
	case nil:
		return nil // no else: Unit-typed, nothing to emit
	default:
		return e.tailStmt(els, rt, place)
	}
}

func litPatExpr(p ast.Pattern) ast.Expr {
	if lp, ok := p.(*ast.LitPat); ok {
		return &ast.Literal{Kind: lp.Kind, Lit: lp.Lit}
	}
	return &ast.Literal{Lit: "nil"}
}

// blockValue lowers a block used as a value to an IIFE.
func (e *bodyCtx) blockValue(x *ast.Block) goast.Expr {
	rt := e.info.Types[x]
	return e.iife(rt, e.block(x, rt, placement{}))
}

// litPatGo renders a literal pattern's value as a Go expression.
func litPatGo(p *ast.LitPat) goast.Expr {
	return literalGo(&ast.Literal{Kind: p.Kind, Lit: p.Lit})
}

// typeSwitchBinds reports whether any arm binds the scrutinee or one of its
// fields, which decides whether the type-switch needs a `v :=` binding (Go
// rejects an unused one).
func typeSwitchBinds(x *ast.MatchExpr) bool {
	for _, arm := range x.Arms {
		for _, p := range flattenOr(arm.Pat) {
			switch p := p.(type) {
			case *ast.BindPat:
				return true
			case *ast.ConPat:
				for _, sub := range p.Args {
					if _, ok := sub.(*ast.BindPat); ok {
						return true
					}
				}
				for _, fp := range p.Fields {
					// Record-form: punning `{ f }` binds f; `{ f: x }` binds x.
					if fp.Pat == nil {
						return true
					}
					if _, ok := fp.Pat.(*ast.BindPat); ok {
						return true
					}
				}
			}
		}
	}
	return false
}
