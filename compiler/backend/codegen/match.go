package codegen

import (
	goast "go/ast"
	gotoken "go/token"
)

// This file emits constructors and control-flow expressions (match, if, block).
// Because Go statements are not expressions, a match/if/block used as a value is
// lowered to an immediately-invoked function literal (IIFE) whose body uses
// result-placement (DYNAMICS.md §4). The expression/statement emitters return
// go/ast nodes, so no output buffer is threaded through them.

type patLowering struct {
	prologue []goast.Stmt
	cond     goast.Expr
	binds    []goast.Stmt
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
