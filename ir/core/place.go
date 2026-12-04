package core

import (
	"fmt"
	"iter"

	"rei.dev/types"
)

// This file is the place and mutability judgment of TYPING.md §10 read over core's
// l-value grammar (CORE_IR.md §1.3, §3.4), plus the irrefutability judgment of CORE_IR.md
// §3.5. They are the premises Lint needs that are about a term's *shape* rather than
// its type, so they live apart from the type walk in lint.go.

// binding is a local's entry in Γ. Lint consults only the mutability tier (CORE_IR.md
// §3.2); a term's type is carried on the node itself, so Γ does not restate it.
type binding struct {
	name string
	mut  bool
}

// scope is Γ: one flat stack of bindings plus the index each frame opens at. A frame is one
// binder group (a function's params, a block, a lambda, a match arm); lookup scans backwards,
// so a later binding shadows an earlier one, which is the ⊕ of TYPING.md §8. Most frames bind
// nothing and none bind many, so scanning the flat stack costs less than a map per frame.
type scope struct {
	binds  []binding
	frames []int
}

func (s *scope) push() { s.frames = append(s.frames, len(s.binds)) }

func (s *scope) pop() {
	top := len(s.frames) - 1
	s.binds, s.frames = s.binds[:s.frames[top]], s.frames[:top]
}

func (s *scope) bind(name string, mut bool) {
	s.binds = append(s.binds, binding{name: name, mut: mut})
}

// lookup finds a binding, innermost frame first.
func (s *scope) lookup(name string) (binding, bool) {
	for i := len(s.binds) - 1; i >= 0; i-- {
		if s.binds[i].name == name {
			return s.binds[i], true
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
	case *Slice:
		return s.mutable(e.Recv)
	case *Unary:
		return e.Op == Deref && isMutRef(e.X.Ty())
	default:
		return false
	}
}

// isMutRef reports whether a type is a `&mut τ`, the case K-Unary (CORE_IR.md §3.3)
// guards with mut(·).
func isMutRef(t types.Type) bool {
	r, ok := t.(*types.Ref)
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
// a single variant, which the env decides.
func (l *linter) irrefutable(p Pattern) bool {
	switch p := p.(type) {
	case *WildcardPat, *BindPat:
		return true
	case *AsPat:
		return l.irrefutable(p.Pat)
	case *TuplePat:
		return l.allIrrefutable(p.Elems)
	case *RecordPat:
		for _, f := range p.Fields {
			if f.Pat != nil && !l.irrefutable(f.Pat) {
				return false
			}
		}
		return true
	case *ConPat:
		return l.env.VariantCount(p.Con) == 1 && l.allIrrefutable(p.Args)
	default: // LitPat, SlicePat, OrPat
		return false
	}
}

func (l *linter) allIrrefutable(ps []Pattern) bool {
	for _, p := range ps {
		if !l.irrefutable(p) {
			return false
		}
	}
	return true
}

// Binders yields the names p brings into scope, in binding order. It is the one
// enumeration of a pattern's binding structure: Γ is built from it (CORE_IR.md §3.4), as is
// any consumer asking what a pattern binds.
func Binders(p Pattern) iter.Seq[string] {
	return func(yield func(string) bool) { binders(p, yield) }
}

// binders walks p, reporting whether enumeration should continue.
func binders(p Pattern, yield func(string) bool) bool {
	switch p := p.(type) {
	case *BindPat:
		return yield(p.Name)
	case *AsPat:
		return yield(p.Name) && binders(p.Pat, yield)
	case *ConPat:
		return bindersAll(p.Args, yield)
	case *TuplePat:
		return bindersAll(p.Elems, yield)
	case *RecordPat:
		for _, f := range p.Fields {
			if f.Pat != nil && !binders(f.Pat, yield) {
				return false
			}
		}
	case *SlicePat:
		if !bindersAll(p.Elems, yield) {
			return false
		}
		if p.Rest != nil && *p.Rest != "" {
			return yield(*p.Rest)
		}
	case *OrPat:
		// P-Or requires identical binding sets, so the first alternative suffices.
		if len(p.Alts) > 0 {
			return binders(p.Alts[0], yield)
		}
	}
	return true
}

func bindersAll(ps []Pattern, yield func(string) bool) bool {
	for _, p := range ps {
		if !binders(p, yield) {
			return false
		}
	}
	return true
}

// bindPattern binds the names p introduces at the tier the enclosing statement gives them
// (μ(Γ_p) in CORE_IR.md §3.4).
func (s *scope) bindPattern(p Pattern, mut bool) {
	for name := range Binders(p) {
		s.bind(name, mut)
	}
}
