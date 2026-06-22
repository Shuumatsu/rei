package codegen

import (
	"strings"

	"rei/internal/ast"
	"rei/internal/sema"
	"rei/internal/types"
)

// This file emits constructors and control-flow expressions (match, if, block).
// Because Go statements are not expressions, a match/if/block used as a value is
// lowered to an immediately-invoked function literal (IIFE) whose body uses
// result-placement (DYNAMICS.md §4). go/format re-indents the output, so the raw
// emission here need not be tidy.

// capture runs f with a temporary output buffer and returns what it wrote.
func (e *emitter) capture(f func()) string {
	savedB, savedIndent := e.b, e.indent
	e.b = strings.Builder{}
	e.indent = 0
	f()
	out := e.b.String()
	e.b, e.indent = savedB, savedIndent
	return out
}

// constructor emits `Struct[args]{field0, …}` for a constructor application
// (DYNAMICS.md §3). Arguments are positional, in field order.
func (e *emitter) constructor(x *ast.Constructor) string {
	ref := e.info.Cons[x]
	if ref == nil {
		return "/* unresolved constructor */"
	}
	// A constructor is enough to require its runtime, even when the Option/Result
	// type never flows through goType (e.g. it is only built and then reiShow-n).
	switch ref.ADT {
	case "Option":
		e.usedOption = true
	case "Result":
		e.usedResult = true
	}
	e.noteForeign(ref.ADT) // cross-module constructor: pull in the owning package
	structName := ref.ADT + ref.Variant
	var sb strings.Builder
	sb.WriteString(structName)
	sb.WriteString(e.typeArgsOf(x))
	sb.WriteByte('{')
	for i, a := range x.Args {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(e.expr(a))
	}
	sb.WriteByte('}')
	return sb.String()
}

// matchExpr lowers a match to an IIFE wrapping a Go switch.
func (e *emitter) matchExpr(x *ast.MatchExpr) string {
	rt := e.info.Types[x]
	inner := e.capture(func() { e.emitSwitch(x, rt) })
	return e.iife(rt, inner)
}

func (e *emitter) iife(rt types.Type, body string) string {
	if types.IsUnit(rt) || rt == nil {
		return "func() {\n" + body + "}()"
	}
	return "func() " + e.goType(rt) + " {\n" + body + "}()"
}

// emitSwitch writes the Go switch for a match. ADT scrutinees become a
// type-switch; Bool/literal scrutinees a value switch.
func (e *emitter) emitSwitch(x *ast.MatchExpr, rt types.Type) {
	scrutT := types.Force(e.info.Types[x.Scrutinee])
	if con, ok := scrutT.(*types.Con); ok && e.isADT(con) {
		e.emitTypeSwitch(x, con, rt)
		return
	}
	e.emitValueSwitch(x, rt)
}

func (e *emitter) isADT(con *types.Con) bool {
	for k := range e.variants {
		if strings.HasPrefix(k, con.Name+".") {
			return true
		}
	}
	return false
}

func (e *emitter) emitTypeSwitch(x *ast.MatchExpr, con *types.Con, rt types.Type) {
	tmp := e.freshTmp()
	targs := e.goTypeArgs(con.Args)
	// Go rejects an unused type-switch binding, so use the blank form unless some
	// arm actually binds a field (or the whole value).
	if typeSwitchBinds(x) {
		e.line("switch " + tmp + " := " + e.expr(x.Scrutinee) + ".(type) {")
	} else {
		e.line("switch " + e.expr(x.Scrutinee) + ".(type) {")
	}
	hasDefault := false
	for _, arm := range x.Arms {
		switch p := arm.Pat.(type) {
		case *ast.ConPat:
			ref := e.info.Cons[p]
			if ref == nil {
				continue
			}
			e.noteForeign(ref.ADT) // cross-module match arm
			e.line("case " + ref.ADT + ref.Variant + targs + ":")
			e.indent++
			e.bindConFields(tmp, ref, p)
			e.armBody(arm, rt)
			e.indent--
		case *ast.WildcardPat:
			hasDefault = true
			e.line("default:")
			e.indent++
			e.armBody(arm, rt)
			e.indent--
		case *ast.BindPat:
			hasDefault = true
			e.line("default:")
			e.indent++
			e.line(e.declare(p.Name) + " := " + tmp)
			e.armBody(arm, rt)
			e.indent--
		default:
			e.line("// match: unsupported pattern form (codegen)")
		}
	}
	if !hasDefault {
		e.line("default:")
		e.indent++
		e.line(`panic("unreachable: non-exhaustive match")`)
		e.indent--
	}
	e.line("}")
}

// bindConFields binds a constructor pattern's simple sub-patterns to the matched
// struct's fields (one level; nested destructuring is a later refinement).
func (e *emitter) bindConFields(tmp string, ref *sema.ConRef, p *ast.ConPat) {
	v := e.variants[ref.ADT+"."+ref.Variant]
	if v == nil {
		return
	}
	for i, sub := range p.Args {
		if i >= len(v.Fields) {
			break
		}
		field := exported(v.Fields[i].Name)
		switch sp := sub.(type) {
		case *ast.BindPat:
			e.line(e.declare(sp.Name) + " := " + tmp + "." + field)
		case *ast.WildcardPat:
			// nothing to bind
		default:
			e.line("// match: nested pattern not yet supported (codegen)")
		}
	}
}

func (e *emitter) emitValueSwitch(x *ast.MatchExpr, rt types.Type) {
	tmp := e.freshTmp()
	e.line("switch " + tmp + " := " + e.expr(x.Scrutinee) + "; " + tmp + " {")
	hasDefault := false
	for _, arm := range x.Arms {
		switch p := arm.Pat.(type) {
		case *ast.LitPat:
			e.line("case " + literalGoText(p) + ":")
			e.indent++
			e.armBody(arm, rt)
			e.indent--
		case *ast.WildcardPat:
			hasDefault = true
			e.line("default:")
			e.indent++
			e.armBody(arm, rt)
			e.indent--
		case *ast.BindPat:
			hasDefault = true
			e.line("default:")
			e.indent++
			e.line(e.declare(p.Name) + " := " + tmp)
			e.armBody(arm, rt)
			e.indent--
		default:
			e.line("// match: unsupported value pattern (codegen)")
		}
	}
	if !hasDefault {
		e.line("default:")
		e.indent++
		e.line(`panic("unreachable: non-exhaustive match")`)
		e.indent--
	}
	e.line("}")
}

// armBody emits an arm's body as a `return` (or a bare statement for a Unit match).
func (e *emitter) armBody(arm *ast.MatchArm, rt types.Type) {
	if types.IsUnit(rt) || rt == nil {
		e.line(e.expr(arm.Body))
	} else {
		e.line("return " + e.expr(arm.Body))
	}
}

// ifExpr lowers an if/else to an IIFE.
func (e *emitter) ifExpr(x *ast.IfExpr) string {
	rt := e.info.Types[x]
	inner := e.capture(func() { e.emitIf(x, rt) })
	return e.iife(rt, inner)
}

func (e *emitter) emitIf(x *ast.IfExpr, rt types.Type) {
	if x.LetExpr != nil {
		e.emitIfLet(x, rt)
		return
	}
	cond := "true"
	if x.Cond != nil {
		cond = e.expr(x.Cond)
	}
	e.line("if " + cond + " {")
	e.indent++
	e.block(x.Then, rt)
	e.indent--
	switch els := x.Else.(type) {
	case *ast.Block:
		e.line("} else {")
		e.indent++
		e.block(els, rt)
		e.indent--
		e.line("}")
	case *ast.IfExpr:
		e.line("} else {")
		e.indent++
		e.armReturn(els, rt)
		e.indent--
		e.line("}")
	default:
		e.line("}")
	}
}

// emitIfLet lowers `if let p = e { … } else { … }` to a switch (DYNAMICS.md §1).
func (e *emitter) emitIfLet(x *ast.IfExpr, rt types.Type) {
	scrut := e.expr(x.LetExpr)
	switch p := x.LetPat.(type) {
	case *ast.ConPat:
		ref := e.info.Cons[p]
		if ref == nil {
			e.line("// if let: unresolved constructor")
			return
		}
		con, _ := types.Force(e.info.Types[x.LetExpr]).(*types.Con)
		targs := ""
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
		if binds {
			e.line("switch " + tmp + " := " + scrut + ".(type) {")
		} else {
			e.line("switch " + scrut + ".(type) {")
		}
		e.noteForeign(ref.ADT) // cross-module `if let` arm
		e.line("case " + ref.ADT + ref.Variant + targs + ":")
		e.indent++
		if binds {
			e.bindConFields(tmp, ref, p)
		}
		e.block(x.Then, rt)
		e.indent--
		e.line("default:")
		e.indent++
		e.emitElse(x.Else, rt)
		e.indent--
		e.line("}")
	case *ast.BindPat:
		// A plain binder always matches; the else branch is unreachable.
		e.line(e.declare(p.Name) + " := " + scrut)
		e.block(x.Then, rt)
	default:
		// Value (literal) pattern: compare directly.
		e.line("if " + scrut + " == " + e.expr(litPatExpr(p)) + " {")
		e.indent++
		e.block(x.Then, rt)
		e.indent--
		e.line("} else {")
		e.indent++
		e.emitElse(x.Else, rt)
		e.indent--
		e.line("}")
	}
}

// emitElse emits the else branch of an if/if-let (a block, a nested if, or
// nothing for a Unit-typed if without else).
func (e *emitter) emitElse(els ast.Expr, rt types.Type) {
	switch els := els.(type) {
	case *ast.Block:
		e.block(els, rt)
	case nil:
		// no else: Unit-typed, nothing to emit
	default:
		e.armReturn(els, rt)
	}
}

func litPatExpr(p ast.Pattern) ast.Expr {
	if lp, ok := p.(*ast.LitPat); ok {
		return &ast.Literal{Kind: lp.Kind, Lit: lp.Lit}
	}
	return &ast.Literal{Lit: "nil"}
}

func (e *emitter) armReturn(x ast.Expr, rt types.Type) {
	if types.IsUnit(rt) || rt == nil {
		e.line(e.expr(x))
	} else {
		e.line("return " + e.expr(x))
	}
}

// blockValue lowers a block used as a value to an IIFE.
func (e *emitter) blockValue(x *ast.Block) string {
	rt := e.info.Types[x]
	inner := e.capture(func() { e.block(x, rt) })
	return e.iife(rt, inner)
}

// goTypeArgs renders `[T, …]` from a slice of type arguments, or "".
func (e *emitter) goTypeArgs(args []types.Type) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = e.goType(a)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// literalGoText renders a literal pattern's value as Go.
func literalGoText(p *ast.LitPat) string {
	return p.Lit
}

// typeSwitchBinds reports whether any arm binds the scrutinee or one of its
// fields, which decides whether the type-switch needs a `v :=` binding (Go
// rejects an unused one).
func typeSwitchBinds(x *ast.MatchExpr) bool {
	for _, arm := range x.Arms {
		switch p := arm.Pat.(type) {
		case *ast.BindPat:
			return true
		case *ast.ConPat:
			for _, sub := range p.Args {
				if _, ok := sub.(*ast.BindPat); ok {
					return true
				}
			}
		}
	}
	return false
}
