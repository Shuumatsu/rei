package codegen

import (
	"slices"

	"rei.dev/core"
)

func present(xs ...core.Expr) []core.Expr {
	return slices.DeleteFunc(xs, func(x core.Expr) bool { return x == nil })
}

func fieldValues(fields []core.FieldInit) []core.Expr {
	values := make([]core.Expr, len(fields))
	for i, f := range fields {
		values[i] = f.Value
	}
	return values
}

func stmtExprs(s core.Stmt) []core.Expr {
	switch s := s.(type) {
	case *core.Let:
		return present(s.Init)
	case *core.Assign:
		return present(s.LValue, s.Value)
	case *core.ExprStmt:
		return present(s.X)
	}
	return nil
}

func subExprs(e core.Expr) []core.Expr {
	switch e := e.(type) {
	case *core.Tuple:
		return present(slices.Clone(e.Elems)...)
	case *core.SliceLit:
		return present(append(slices.Clone(e.Elems), e.Tail)...)
	case *core.Slice:
		return present(e.Recv, e.Lo, e.Hi)
	case *core.Unary:
		return present(e.X)
	case *core.Binary:
		return present(e.L, e.R)
	case *core.App:
		return present(append([]core.Expr{e.Fn}, e.Args...)...)
	case *core.Dispatch:
		return present(append([]core.Expr{e.Recv}, e.Args...)...)
	case *core.Index:
		return present(e.Recv, e.Index)
	case *core.Select:
		return present(e.Recv)
	case *core.TupleField:
		return present(e.Recv)
	case *core.Lam:
		return present(e.Body)
	case *core.Match:
		out := []core.Expr{e.Scrutinee}
		for _, arm := range e.Arms {
			out = append(out, arm.Guard, arm.Body)
		}
		return present(out...)
	case *core.If:
		return present(e.Cond, e.Then, e.Else)
	case *core.Con:
		return present(slices.Clone(e.Args)...)
	case *core.Record:
		return present(fieldValues(e.Fields)...)
	case *core.RecordUpd:
		return present(append([]core.Expr{e.Base}, fieldValues(e.Fields)...)...)
	case *core.Downcast:
		return present(e.X)
	case *core.Coerce:
		return present(e.X)
	case *core.ForeignCall:
		return present(append([]core.Expr{e.Recv}, e.Args...)...)
	case *core.Block:
		var out []core.Expr
		for _, s := range e.Stmts {
			out = append(out, stmtExprs(s)...)
		}
		return present(append(out, e.Result)...)
	}
	return nil
}

func isLocalSym(s core.Symbol) bool {
	return s.Kind == core.SymLocal || s.Kind == core.SymParam
}

func binds(p core.Pattern, name string) bool {
	for bound := range core.Binders(p) {
		if bound == name {
			return true
		}
	}
	return false
}

func anyOccursFree(name string, es []core.Expr) bool {
	return slices.ContainsFunc(es, func(e core.Expr) bool { return occursFree(name, e) })
}

func occursFree(name string, e core.Expr) bool {
	switch e := e.(type) {
	case *core.Var:
		return isLocalSym(e.Sym) && e.Sym.Name == name
	case *core.Lam:
		if slices.ContainsFunc(e.Params, func(p core.Param) bool { return p.Name == name }) {
			return false
		}
	case *core.Match:
		if occursFree(name, e.Scrutinee) {
			return true
		}
		for _, arm := range e.Arms {
			if !binds(arm.Pat, name) && anyOccursFree(name, present(arm.Guard, arm.Body)) {
				return true
			}
		}
		return false
	case *core.Block:
		return occursFreeIn(name, e.Stmts, e.Result)
	}
	return anyOccursFree(name, subExprs(e))
}

func occursFreeIn(name string, stmts []core.Stmt, result core.Expr) bool {
	for _, s := range stmts {
		if anyOccursFree(name, stmtExprs(s)) {
			return true
		}
		if let, ok := s.(*core.Let); ok && binds(let.Pat, name) {
			return false
		}
	}
	return result != nil && occursFree(name, result)
}
