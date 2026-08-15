package typecheck

import (
	"rei.dev/compiler/ffi"
	"rei.dev/compiler/typing/types"
)

// Structural satisfaction across the FFI (FFI.md: a Go interface is
// surfaced as a rei interface). A concrete foreign type — or a reference to one —
// is usable where a foreign interface is expected exactly when its surfaced
// method set covers the interface's, the same structural rule (E-Iface, STATICS
// §5) rei applies to its own interfaces. This is what lets a `*bytes.Buffer` be
// passed as an `io.Writer`, and a concrete go/ast node be stored in an
// `surface.Expr`/`surface.Stmt`/`surface.Decl` field.

// foreignSatisfies reports whether `got` structurally satisfies foreign interface
// `ift`. rei observes only EXPORTED methods, so it cannot see Go's unexported
// interface discriminators (e.g. surface.Expr.exprNode()); a false positive therefore
// fails safe — the emitted Go assignment is rejected by `go build`, never
// miscompiled.
func (c *checker) foreignSatisfies(got types.Type, ift *ffi.ForeignType) bool {
	g := types.Force(got)
	if ref, ok := g.(*types.Ref); ok { // a Go pointer carries the pointer method set
		g = types.Force(ref.Elem)
	}
	con, ok := g.(*types.Con)
	if !ok {
		return false
	}
	if con.Name == ift.Name {
		return true // already this interface
	}
	provider := c.foreignTypes[con.Name]
	if provider == nil {
		return false
	}
	return types.Trial(func() bool {
		for name, want := range ift.Methods {
			have, ok := provider.Methods[name]
			if !ok || !fnSigMatches(want, have) {
				return false
			}
		}
		return true
	})
}

// fnSigMatches reports whether two surfaced signatures have the same parameter
// and result types (the receiver is implicit on both). An opaque method — one
// with an unrepresentable part — matches nothing.
func fnSigMatches(want, have *ffi.FnSig) bool {
	if want.Opaque != "" || have.Opaque != "" || want.Variadic != have.Variadic {
		return false
	}
	if len(want.Params) != len(have.Params) {
		return false
	}
	for i := range want.Params {
		if types.Unify(want.Params[i], have.Params[i]) != nil {
			return false
		}
	}
	return types.Unify(want.Result, have.Result) == nil
}
