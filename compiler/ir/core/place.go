package core

import (
	"fmt"

	"rei.dev/compiler/typing/types"
)

// This file is the place and mutability judgment of TYPING.md §10 read over core's
// l-value grammar (CORE_IR.md §1.3, §3.4), plus the irrefutability judgment of CORE_IR.md
// §3.5. They are the premises Lint needs that are about a term's *shape* rather than
// its type, so they live apart from the type walk in lint.go.

// binding is a local's entry in Γ: its type and its mutability tier (CORE_IR.md §3.2).
type binding struct {
	ty  types.Type
	mut bool
}

// scope is Γ as a stack of frames. A frame is one binder group (a function's params, a
// block, a lambda, a match arm); a later binding in the same frame shadows an earlier
// one, which is the ⊕ of TYPING.md §8.
type scope []map[string]binding

func (s *scope) push()                       { *s = append(*s, map[string]binding{}) }
func (s *scope) pop()                        { *s = (*s)[:len(*s)-1] }
func (s *scope) bind(name string, b binding) { (*s)[len(*s)-1][name] = b }

// lookup finds a binding, innermost frame first.
func (s *scope) lookup(name string) (binding, bool) {
	for i := len(*s) - 1; i >= 0; i-- {
		if b, ok := (*s)[i][name]; ok {
			return b, true
		}
	}
	return binding{}, false
}

// isLValue reports whether e is in the l-value grammar of CORE_IR.md §1.3 — the subset of
// expressions admissible on the left of an assign.
func isLValue(e Expr) bool {
	switch e := e.(type) {
	case *Var:
		return e.Sym.Kind == SymLocal || e.Sym.Kind == SymParam
	case *Select:
		return isLValue(e.Recv)
	case *Index:
		return isLValue(e.Recv)
	case *TupleField:
		return isLValue(e.Recv)
	case *Unary:
		return e.Op == Deref && isLValue(e.X)
	default:
		return false
	}
}

// mutable is mut(lv) of TYPING.md §10: a local declared mut, a projection of a mutable
// place, or a dereference of a `&mut`. Writing through a `&τ` does not satisfy it.
func (s *scope) mutable(e Expr) bool {
	switch e := e.(type) {
	case *Var:
		b, ok := s.lookup(e.Sym.Name)
		return ok && b.mut
	case *Select:
		return s.mutable(e.Recv)
	case *Index:
		return s.mutable(e.Recv)
	case *TupleField:
		return s.mutable(e.Recv)
	case *Unary:
		if e.Op != Deref {
			return false
		}
		r, ok := types.Force(e.X.Ty()).(*types.Ref)
		return ok && r.Mut
	default:
		return false
	}
}

// isMutRef reports whether a type is a `&mut τ`, the case K-Unary (CORE_IR.md §3.3)
// guards with mut(·).
func isMutRef(t types.Type) bool {
	r, ok := types.Force(t).(*types.Ref)
	return ok && r.Mut
}

// describe renders an l-value compactly, for a diagnostic that names the place rather
// than its Go type.
func describe(e Expr) string {
	switch e := e.(type) {
	case *Var:
		return e.Sym.Name
	case *Select:
		return describe(e.Recv) + "." + e.Name
	case *Index:
		return describe(e.Recv) + "[…]"
	case *TupleField:
		return describe(e.Recv) + ".n"
	case *Unary:
		if e.Op == Deref {
			return "*" + describe(e.X)
		}
	}
	return fmt.Sprintf("%T", e)
}

// irrefutable is the judgment of CORE_IR.md §3.5: a pattern that cannot fail, hence the
// only kind admissible in a let. A constructor pattern qualifies only when its type has
// a single variant, which env decides.
func irrefutable(p Pattern, env LintEnv) bool {
	switch p := p.(type) {
	case *WildcardPat, *BindPat:
		return true
	case *AsPat:
		return irrefutable(p.Pat, env)
	case *TuplePat:
		return allIrrefutable(p.Elems, env)
	case *RecordPat:
		for _, f := range p.Fields {
			if f.Pat != nil && !irrefutable(f.Pat, env) {
				return false
			}
		}
		return true
	case *ConPat:
		if env == nil || env.VariantCount(p.Con) != 1 {
			return false
		}
		return allIrrefutable(p.Args, env)
	default: // LitPat, SlicePat, OrPat
		return false
	}
}

func allIrrefutable(ps []Pattern, env LintEnv) bool {
	for _, p := range ps {
		if !irrefutable(p, env) {
			return false
		}
	}
	return true
}

// patBindings collects the names a pattern binds, with the tier the enclosing statement
// gives them (μ(Γ_p) in CORE_IR.md §3.4).
func patBindings(p Pattern, mut bool, out *scope) {
	switch p := p.(type) {
	case *BindPat:
		out.bind(p.Name, binding{ty: p.Ty(), mut: mut})
	case *AsPat:
		out.bind(p.Name, binding{ty: p.Ty(), mut: mut})
		patBindings(p.Pat, mut, out)
	case *ConPat:
		for _, a := range p.Args {
			patBindings(a, mut, out)
		}
	case *RecordPat:
		for _, f := range p.Fields {
			if f.Pat != nil {
				patBindings(f.Pat, mut, out)
			}
		}
	case *TuplePat:
		for _, e := range p.Elems {
			patBindings(e, mut, out)
		}
	case *SlicePat:
		for _, e := range p.Elems {
			patBindings(e, mut, out)
		}
		if p.Rest != nil && *p.Rest != "" {
			out.bind(*p.Rest, binding{ty: p.Ty(), mut: mut}) // the tail has the slice's own type
		}
	case *OrPat:
		// P-Or requires identical binding sets, so the first alternative suffices.
		if len(p.Alts) > 0 {
			patBindings(p.Alts[0], mut, out)
		}
	}
}
