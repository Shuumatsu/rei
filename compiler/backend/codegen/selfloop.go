package codegen

import (
	goast "go/ast"
	gotoken "go/token"

	"rei.dev/core"
	typesys "rei.dev/types"
)

type loopVar struct {
	name    string
	bound   string
	carried string
	field   *goast.Field
}

type selfLoop struct {
	fnGoName    string
	method      *core.Method
	recvPointer bool
	recvErased  bool
	params      []core.Param
	result      typesys.Type
	recv        *loopVar
	vars        []loopVar
	used        bool
}

func (t *transCtx) newLoopVar(name string, goType goast.Expr) loopVar {
	bound := t.declare(name)
	return loopVar{name: name, bound: bound, field: field(bound, goType)}
}

func (t *transCtx) newSelfLoop(params []core.Param, result typesys.Type) *selfLoop {
	loop := &selfLoop{params: params, result: result}
	for _, p := range params {
		loop.vars = append(loop.vars, t.newLoopVar(p.Name, t.goType(p.Ty)))
	}
	return loop
}

func (t *transCtx) fnLoop(goName string, fn *core.FnDecl) *selfLoop {
	loop := t.newSelfLoop(fn.Params, fn.Result)
	loop.fnGoName = goName
	return loop
}

func (t *transCtx) methodLoop(m *core.Method, recvType goast.Expr) *selfLoop {
	recv := t.newLoopVar("self", recvType)
	loop := t.newSelfLoop(m.Params, m.Result)
	loop.method, loop.recv = m, &recv
	return loop
}

func (loop *selfLoop) paramFields() []*goast.Field {
	fields := make([]*goast.Field, len(loop.vars))
	for i := range loop.vars {
		fields[i] = loop.vars[i].field
	}
	return fields
}

func (loop *selfLoop) all() []*loopVar {
	var vars []*loopVar
	if loop.recv != nil {
		vars = append(vars, loop.recv)
	}
	for i := range loop.vars {
		vars = append(vars, &loop.vars[i])
	}
	return vars
}

func (t *transCtx) carry(v *loopVar) string {
	if v.carried == "" {
		v.carried = "_"
		if v.bound != "_" {
			v.carried = t.freshName(v.name)
		}
	}
	return v.carried
}

func (loop *selfLoop) selfCall(t *transCtx, e core.Expr) (recv core.Expr, args []core.Expr, ok bool) {
	switch e := e.(type) {
	case *core.App:
		callee, isVar := e.Fn.(*core.Var)
		if loop.method != nil || !isVar || callee.Sym.Kind != core.SymTopFn || callee.Sym.Module != "" || t.goName(callee.Sym) != loop.fnGoName {
			return nil, nil, false
		}
		args = e.Args
	case *core.Dispatch:
		if loop.method == nil || e.Method != loop.method.Name || !typesys.Equal(derefType(e.Recv.Ty()), loop.method.RecvType) {
			return nil, nil, false
		}
		if loop.recvErased && isRefType(e.Recv.Ty()) && !isSelfVar(e.Recv) {
			return nil, nil, false
		}
		recv, args = e.Recv, e.Args
	default:
		return nil, nil, false
	}
	if len(args) != len(loop.params) || !typesys.Equal(e.Ty(), loop.result) {
		return nil, nil, false
	}
	for i, a := range args {
		if !typesys.Equal(a.Ty(), loop.params[i].Ty) {
			return nil, nil, false
		}
	}
	return recv, args, true
}

func derefType(ty typesys.Type) typesys.Type {
	if ref, ok := ty.(*typesys.Ref); ok {
		return ref.Elem
	}
	return ty
}

func isRefType(ty typesys.Type) bool {
	_, ok := ty.(*typesys.Ref)
	return ok
}

func isSelfVar(e core.Expr) bool {
	v, ok := e.(*core.Var)
	return ok && isLocalSym(v.Sym) && v.Sym.Name == "self"
}

func (t *transCtx) carriedRecv(loop *selfLoop, recv core.Expr) goast.Expr {
	value := t.expr(recv)
	switch isRef := isRefType(recv.Ty()); {
	case loop.recvPointer && !isRef:
		return &goast.UnaryExpr{Op: gotoken.AND, X: value}
	case !loop.recvPointer && isRef:
		return &goast.StarExpr{X: value}
	}
	return value
}

func (t *transCtx) selfTailCall(e core.Expr, place placement) ([]goast.Stmt, bool) {
	loop := place.self
	if loop == nil {
		return nil, false
	}
	recv, args, ok := loop.selfCall(t, e)
	if !ok {
		return nil, false
	}
	var lhs, rhs []goast.Expr
	if recv != nil && !isSelfVar(recv) {
		lhs = append(lhs, ident(t.carry(loop.recv)))
		rhs = append(rhs, t.carriedRecv(loop, recv))
	}
	for i, a := range args {
		lhs = append(lhs, ident(t.carry(&loop.vars[i])))
		rhs = append(rhs, t.expr(a))
	}
	loop.used = true
	next := &goast.BranchStmt{Tok: gotoken.CONTINUE}
	if len(lhs) == 0 {
		return []goast.Stmt{next}, true
	}
	return []goast.Stmt{&goast.AssignStmt{Lhs: lhs, Tok: gotoken.ASSIGN, Rhs: rhs}, next}, true
}

func (t *transCtx) loopBody(loop *selfLoop, body *core.Block, place placement) []goast.Stmt {
	stmts := t.blockStmts(body, place)
	if !loop.used {
		return stmts
	}
	var lhs, rhs []goast.Expr
	for _, v := range loop.all() {
		if v.carried == "" || v.carried == "_" {
			continue
		}
		v.field.Names[0] = ident(v.carried)
		if occursFree(v.name, body) {
			lhs = append(lhs, ident(v.bound))
			rhs = append(rhs, ident(v.carried))
		}
	}
	var iteration []goast.Stmt
	if len(lhs) > 0 {
		iteration = append(iteration, &goast.AssignStmt{Lhs: lhs, Tok: gotoken.DEFINE, Rhs: rhs})
	}
	iteration = append(iteration, stmts...)
	if place.bare && !endsInJump(iteration) {
		iteration = append(iteration, &goast.ReturnStmt{})
	}
	return []goast.Stmt{&goast.ForStmt{Body: &goast.BlockStmt{List: iteration}}}
}

func endsInJump(stmts []goast.Stmt) bool {
	if len(stmts) == 0 {
		return false
	}
	switch last := stmts[len(stmts)-1].(type) {
	case *goast.BranchStmt, *goast.ReturnStmt:
		return true
	case *goast.BlockStmt:
		return endsInJump(last.List)
	}
	return false
}
