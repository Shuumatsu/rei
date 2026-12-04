package typecheck

import (
	"rei.dev/compiler/typing/types"
	"rei.dev/surface"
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
func (c *checker) elaborateUse(u *surface.UseStmt, rest []surface.Stmt, hasValue bool) *UseInfo {
	start, end := u.Span()
	cont := &surface.Block{Stmts: rest, HasValue: hasValue}
	cont.NewSpanInto(start, end)

	cps := make([]*surface.ClosureParam, len(u.Pats))
	for i, p := range u.Pats {
		cp := &surface.ClosureParam{Pat: p}
		ps, pe := p.Span()
		cp.NewSpanInto(ps, pe)
		cps[i] = cp
	}
	closure := &surface.Closure{Params: cps, Body: cont}
	closure.NewSpanInto(start, end)

	info := &UseInfo{Pats: u.Pats, Rest: cont}

	switch call := u.Call.(type) {
	case *surface.Call:
		n := &surface.Call{Fn: call.Fn, Args: append(append([]surface.Expr{}, call.Args...), closure)}
		n.NewSpanInto(start, end)
		info.Call = n
		if len(call.Args) > 0 {
			info.ArgExpr = call.Args[0]
		}
	case *surface.MethodCall:
		n := &surface.MethodCall{Recv: call.Recv, Name: call.Name, Args: append(append([]surface.Expr{}, call.Args...), closure), Path: call.Path}
		n.NewSpanInto(start, end)
		info.Call = n
		if id, ok := call.Recv.(*surface.Ident); ok && isModule(id.Name) {
			info.Module, info.Fn = id.Name, call.Name
		}
		if len(call.Args) > 0 {
			info.ArgExpr = call.Args[0]
		}
	case *surface.FieldAccess:
		n := &surface.MethodCall{Recv: call.Recv, Name: call.Name, Args: []surface.Expr{closure}, Path: call.Path}
		n.NewSpanInto(start, end)
		info.Call = n
		if id, ok := call.Recv.(*surface.Ident); ok && isModule(id.Name) {
			info.Module, info.Fn = id.Name, call.Name
		}
	default:
		n := &surface.Call{Fn: u.Call, Args: []surface.Expr{closure}}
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
func (c *checker) checkUseTail(u *surface.UseStmt, rest []surface.Stmt, hasValue bool, expected types.Type) {
	if len(rest) == 0 {
		c.bag.Errorf(posOf(u), "`use` cannot be the last statement of a block (it has no continuation)")
		return
	}
	info := c.elaborateUse(u, rest, hasValue)
	c.checkExpr(info.Call, expected)
}

func (c *checker) synthUseTail(u *surface.UseStmt, rest []surface.Stmt, hasValue bool) types.Type {
	if len(rest) == 0 {
		c.bag.Errorf(posOf(u), "`use` cannot be the last statement of a block (it has no continuation)")
		return c.fresh()
	}
	info := c.elaborateUse(u, rest, hasValue)
	return c.synthExpr(info.Call)
}
