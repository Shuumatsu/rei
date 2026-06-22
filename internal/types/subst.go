package types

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
