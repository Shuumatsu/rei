package types

import irtypes "rei.dev/compiler/ir/types"

// Solved exports a checked type into the solved type language the IRs speak
// (CORE_IR.md §2.2.1), reporting false if any part of it is still an unbound
// unification variable. It follows every bound variable to its representative, so
// the result holds no reference to solver state and cannot change afterwards.
//
// This is the only conversion between the two type languages. Elaboration uses it at
// the surface→core boundary and the checker uses it when publishing a module
// interface; neither has its own copy of the walk.
func Solved(t Type) (irtypes.Type, bool) {
	switch t := Force(t).(type) {
	case *Con:
		if len(t.Args) == 0 {
			// Intern the base types to ir/types' singletons: one value per program.
			if base, ok := irtypes.LookupBase(t.Name); ok {
				return base, true
			}
			return &irtypes.Con{Name: t.Name}, true
		}
		args, ok := SolvedAll(t.Args)
		if !ok {
			return nil, false
		}
		return &irtypes.Con{Name: t.Name, Args: args}, true
	case *Var:
		// A rigid variable keeps only its name, which is all the IRs assign it (§2.2.4).
		return &irtypes.Var{Name: t.Name}, true
	case *Fn:
		params, ok := SolvedAll(t.Params)
		if !ok {
			return nil, false
		}
		result, ok := Solved(t.Result)
		if !ok {
			return nil, false
		}
		return &irtypes.Fn{Params: params, Result: result}, true
	case *Ref:
		elem, ok := Solved(t.Elem)
		if !ok {
			return nil, false
		}
		return &irtypes.Ref{Mut: t.Mut, Elem: elem}, true
	case *Tuple:
		elems, ok := SolvedAll(t.Elems)
		if !ok {
			return nil, false
		}
		return &irtypes.Tuple{Elems: elems}, true
	default:
		// An unbound *Meta (Force yields a bare one only when unsolved), or nil.
		return nil, false
	}
}

// SolvedAll exports a vector of types, failing if any one of them is unsolved.
func SolvedAll(ts []Type) ([]irtypes.Type, bool) {
	out := make([]irtypes.Type, len(ts))
	for i, t := range ts {
		s, ok := Solved(t)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

// SolvedCon exports a constraint, which is always a constructor.
func SolvedCon(c *Con) (*irtypes.Con, bool) {
	s, ok := Solved(c)
	if !ok {
		return nil, false
	}
	sc, ok := s.(*irtypes.Con)
	return sc, ok
}
