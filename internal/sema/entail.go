package sema

import (
	"rei/internal/token"
	"rei/internal/types"
)

// Bound entailment Σ;Ξ ⊨ τ : κ (STATICS.md §5): "type τ has capability κ".
// Used to discharge a type constructor's parameter bounds (WF-Con) and a callee's
// bounds at instantiation (S-Var). Entailment consults only the declared rigid
// bounds Ξ and the built-in facts; bounds are never inferred from usage.

// The six built-in capabilities.
const (
	capComparable = "Comparable"
	capOrd        = "Ord"
	capEq         = "Eq"
	capHash       = "Hash"
	capShow       = "Show"
	capClone      = "Clone"
)

// baseCaps lists the capabilities each base type satisfies (E-Builtin). Ord ⊇
// Comparable (E-OrdCmp) is applied in entails, so an Ord type need not list
// Comparable explicitly, but we include it for directness.
var baseCaps = map[string]map[string]bool{
	"Int":    set(capComparable, capOrd, capEq, capHash, capShow, capClone),
	"Float":  set(capComparable, capOrd, capEq, capHash, capShow, capClone),
	"Byte":   set(capComparable, capOrd, capEq, capHash, capShow, capClone),
	"String": set(capComparable, capOrd, capEq, capHash, capShow, capClone),
	"Bool":   set(capComparable, capEq, capHash, capShow, capClone),
	"Unit":   set(capComparable, capEq, capHash, capShow, capClone),
}

func set(caps ...string) map[string]bool {
	m := make(map[string]bool, len(caps))
	for _, c := range caps {
		m[c] = true
	}
	return m
}

// entails reports whether t satisfies capability κ under the current rigid bound
// context Ξ (c.xi). It follows E-Assm, E-Builtin, and E-OrdCmp; user-type
// capabilities provided by derive/impl arrive in M8.
func (c *checker) entails(t types.Type, cap string) bool {
	t = types.Force(t)
	switch t := t.(type) {
	case *types.Var:
		caps := c.xi[t]
		if hasCap(caps, cap) {
			return true
		}
		// E-OrdCmp: Ord ⊇ Comparable.
		return cap == capComparable && hasCap(caps, capOrd)
	case *types.Con:
		if facts, ok := baseCaps[t.Name]; ok {
			if facts[cap] {
				return true
			}
			return cap == capComparable && facts[capOrd]
		}
		// User records/ADTs gain capabilities via derive (E-Builtin/derive table)
		// or by implementing an interface (E-Iface).
		if d := c.derives[t.Name]; d != nil {
			if d[cap] {
				return true
			}
			// derive(Eq) / derive(Hash) / derive(Ord) make the type usable as a
			// Go map key, i.e. Comparable; Ord ⊇ Comparable.
			if cap == capComparable && (d[capEq] || d[capHash] || d[capOrd]) {
				return true
			}
		}
		if impls := c.implements[t.Name]; impls != nil && impls[cap] {
			return true // E-Iface: the type implements interface `cap`
		}
		return false
	case *types.Tuple:
		// A tuple has a structural capability iff all elements do (Go compares and
		// copies structs field-wise). Ordering of tuples is not provided.
		if cap == capOrd {
			return false
		}
		for _, e := range t.Elems {
			if !c.entails(e, cap) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func hasCap(caps []string, cap string) bool {
	for _, k := range caps {
		if k == cap {
			return true
		}
	}
	return false
}

// conParamBounds returns the declared per-parameter capability requirements of a
// type constructor (its Q_D). Map requires its key to be Comparable; user types
// carry the bounds from their `where` clause; everything else is unconstrained.
func (c *checker) conParamBounds(name string) [][]string {
	switch name {
	case "Map":
		return [][]string{{capComparable}, nil}
	}
	if rec, ok := c.records[name]; ok {
		return rec.paramBounds
	}
	if adt, ok := c.adts[name]; ok {
		return adt.paramBounds
	}
	return nil
}

// checkConWF discharges a type constructor's parameter bounds for its arguments
// (WF-Con, STATICS.md §4). A failure names the capability and the offending
// argument so the message points at the missing `where`.
func (c *checker) checkConWF(name string, args []types.Type, pos token.Pos) {
	bounds := c.conParamBounds(name)
	for i, caps := range bounds {
		if i >= len(args) {
			break
		}
		for _, cap := range caps {
			if !c.entails(args[i], cap) {
				c.bag.Errorf(pos, "%s requires its type argument %s to be %s (add a `where` bound)", name, types.Force(args[i]), cap)
			}
		}
	}
}
