package typecheck

import (
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/typing/types"
)

// `use` — the monadic flattener (SYNTAX.md §10, ELABORATION.md / CODEGEN.md §5).
//
//	use p̄ <- f(ā)
//	rest…            ⇝   f(ā, |p̄| { rest… })
//
// It is typed as that desugaring. A `use` may not be a block's last statement
// (it has no continuation) — a static error.

// recognizedCombinators are the Result/Option combinators whose `use` codegen is
// specialized to an early return (CODEGEN.md §5).
var recognizedCombinators = map[string]bool{
	"result.try":  true,
	"option.then": true,
}

// elaborateUse builds the UseInfo for a `use` with the given continuation
// statements, recording it for codegen. hasValue is the enclosing block's
// value flag: the continuation's value IS the enclosing block's value (they
// share the same final statement), so it carries straight over.
func (c *checker) elaborateUse(u *ast.UseStmt, rest []ast.Stmt, hasValue bool) *UseInfo {
	start, end := u.Span()
	cont := &ast.Block{Stmts: rest, HasValue: hasValue}
	cont.NewSpanInto(start, end)

	cps := make([]*ast.ClosureParam, len(u.Pats))
	for i, p := range u.Pats {
		cp := &ast.ClosureParam{Pat: p}
		ps, pe := p.Span()
		cp.NewSpanInto(ps, pe)
		cps[i] = cp
	}
	closure := &ast.Closure{Params: cps, Body: cont}
	closure.NewSpanInto(start, end)

	info := &UseInfo{Pats: u.Pats, Rest: cont}

	switch call := u.Call.(type) {
	case *ast.Call:
		n := &ast.Call{Fn: call.Fn, Args: append(append([]ast.Expr{}, call.Args...), closure)}
		n.NewSpanInto(start, end)
		info.Call = n
		if len(call.Args) > 0 {
			info.ArgExpr = call.Args[0]
		}
	case *ast.MethodCall:
		n := &ast.MethodCall{Recv: call.Recv, Name: call.Name, Args: append(append([]ast.Expr{}, call.Args...), closure)}
		n.NewSpanInto(start, end)
		info.Call = n
		if id, ok := call.Recv.(*ast.Ident); ok && isModule(id.Name) {
			info.Module, info.Fn = id.Name, call.Name
		}
		if len(call.Args) > 0 {
			info.ArgExpr = call.Args[0]
		}
	default:
		n := &ast.Call{Fn: u.Call, Args: []ast.Expr{closure}}
		n.NewSpanInto(start, end)
		info.Call = n
	}

	// Only specialize to early-return when the combinator is recognized.
	if !recognizedCombinators[info.Module+"."+info.Fn] {
		info.Module, info.Fn = "", ""
	}
	c.info.Uses[u] = info
	return info
}

// checkUseTail types a `use` whose continuation is `rest`, against the expected
// block-result type. Returns the use's (and thus the block's) result type.
func (c *checker) checkUseTail(u *ast.UseStmt, rest []ast.Stmt, hasValue bool, expected types.Type) {
	if len(rest) == 0 {
		c.bag.Errorf(posOf(u), "`use` cannot be the last statement of a block (it has no continuation)")
		return
	}
	info := c.elaborateUse(u, rest, hasValue)
	c.checkExpr(info.Call, expected)
}

func (c *checker) synthUseTail(u *ast.UseStmt, rest []ast.Stmt, hasValue bool) types.Type {
	if len(rest) == 0 {
		c.bag.Errorf(posOf(u), "`use` cannot be the last statement of a block (it has no continuation)")
		return c.fresh()
	}
	info := c.elaborateUse(u, rest, hasValue)
	return c.synthExpr(info.Call)
}
