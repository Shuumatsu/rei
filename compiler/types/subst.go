package types

// Map returns a structural copy of t with f applied bottom-up to every node:
// each node's children are mapped first, then f is applied to the rebuilt node.
// An unsolved Meta and a Var are leaves; a bound Meta is followed to its
// representative before mapping. f returning its argument unchanged is the
// identity at that node. This is the single structural transformer the type-level
// rewrites (qualification, …) are built from, so a new Type kind is handled in
// exactly one place.
func Map(t Type, f func(Type) Type) Type {
	switch t := Force(t).(type) {
	case *Con:
		if len(t.Args) == 0 {
			return f(t)
		}
		args := make([]Type, len(t.Args))
		for i, a := range t.Args {
			args[i] = Map(a, f)
		}
		return f(&Con{Name: t.Name, Args: args})
	case *Fn:
		params := make([]Type, len(t.Params))
		for i, p := range t.Params {
			params[i] = Map(p, f)
		}
		return f(&Fn{Params: params, Result: Map(t.Result, f)})
	case *Ref:
		return f(&Ref{Mut: t.Mut, Elem: Map(t.Elem, f)})
	case *Tuple:
		elems := make([]Type, len(t.Elems))
		for i, e := range t.Elems {
			elems[i] = Map(e, f)
		}
		return f(&Tuple{Elems: elems})
	default: // Var, unsolved Meta
		return f(t)
	}
}

// Substitute replaces rigid variables in t according to sub, returning a new
// type (t is not mutated). Used to instantiate a scheme's quantified variables
// with fresh metas (STATICS.md §12).
func Substitute(t Type, sub map[*Var]Type) Type {
	switch t := t.(type) {
	case *Var:
		if r, ok := sub[t]; ok {
			return r
		}
		return t
	case *Meta:
		if t.bound != nil {
			return Substitute(t.bound, sub)
		}
		return t
	case *Con:
		if len(t.Args) == 0 {
			return t
		}
		args := make([]Type, len(t.Args))
		for i, a := range t.Args {
			args[i] = Substitute(a, sub)
		}
		return &Con{Name: t.Name, Args: args}
	case *Fn:
		params := make([]Type, len(t.Params))
		for i, p := range t.Params {
			params[i] = Substitute(p, sub)
		}
		return &Fn{Params: params, Result: Substitute(t.Result, sub)}
	case *Ref:
		return &Ref{Mut: t.Mut, Elem: Substitute(t.Elem, sub)}
	case *Tuple:
		elems := make([]Type, len(t.Elems))
		for i, e := range t.Elems {
			elems[i] = Substitute(e, sub)
		}
		return &Tuple{Elems: elems}
	default:
		return t
	}
}
