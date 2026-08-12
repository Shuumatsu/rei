package typecheck

import (
	"rei.dev/compiler/base/token"
	"rei.dev/compiler/typing/types"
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

// builtinCaps is the set of the six built-in capability names; a `where` bound
// naming one of these is always valid (its arguments are empty).
var builtinCaps = set(capComparable, capOrd, capEq, capHash, capShow, capClone)

// baseCaps lists the capabilities each base type satisfies (E-Builtin). Ord ⊇
// Comparable (E-OrdCmp) is applied in entails, so an Ord type need not list
// Comparable explicitly, but we include it for directness.
var orderedCaps = set(capComparable, capOrd, capEq, capHash, capShow, capClone)

var baseCaps = map[string]map[string]bool{
	"Int": orderedCaps, "Int8": orderedCaps, "Int16": orderedCaps,
	"Int32": orderedCaps, "Int64": orderedCaps,
	"Uint": orderedCaps, "Uint16": orderedCaps, "Uint32": orderedCaps, "Uint64": orderedCaps,
	"Float": orderedCaps, "Float32": orderedCaps,
	"Byte": orderedCaps, "String": orderedCaps,
	"Bool": set(capComparable, capEq, capHash, capShow, capClone),
	"Unit": set(capComparable, capEq, capHash, capShow, capClone),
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
func (c *checker) entails(t types.Type, cap *types.Con) bool {
	t = types.Force(t)
	switch t := t.(type) {
	case *types.Var:
		if c.hasBound(t, cap) {
			return true
		}
		// E-OrdCmp: a variable bounded by Ord is Comparable.
		if cap.Name == capComparable {
			for _, b := range c.xi[t] {
				if b.Name == capOrd {
					return true
				}
			}
		}
		return false
	case *types.Con:
		// A user (or prelude) interface constraint: structural satisfaction (E-Iface).
		if c.ifaces[cap.Name] != nil {
			return c.satisfies(t, cap)
		}
		if facts, ok := baseCaps[t.Name]; ok {
			if facts[cap.Name] {
				return true
			}
			return cap.Name == capComparable && facts[capOrd]
		}
		// User records/ADTs gain built-in capabilities via derive (E-Builtin/derive).
		if d := c.derives[t.Name]; d != nil {
			if d[cap.Name] {
				return true
			}
			// derive(Eq) / derive(Hash) / derive(Ord) make the type usable as a
			// Go map key, i.e. Comparable; Ord ⊇ Comparable.
			if cap.Name == capComparable && (d[capEq] || d[capHash] || d[capOrd]) {
				return true
			}
		}
		return false
	case *types.Tuple:
		if c.ifaces[cap.Name] != nil {
			return false // a tuple has no methods, so it satisfies no interface
		}
		// A tuple has a structural built-in capability iff all elements do (Go
		// compares and copies structs field-wise). Ordering is not provided.
		if cap.Name == capOrd {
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

// hasBound reports whether variable t's declared constraints include cap, matched
// by name and type arguments (so `where it: Iterator<Int>` provides exactly that).
func (c *checker) hasBound(t *types.Var, cap *types.Con) bool {
	for _, b := range c.xi[t] {
		if types.Equal(b, cap) {
			return true
		}
	}
	return false
}

// conParamBounds returns the declared per-parameter capability requirements of a
// type constructor (its Q_D). Map requires its key to be Comparable; user types
// carry the bounds from their `where` clause; everything else is unconstrained.
func (c *checker) conParamBounds(name string) [][]*types.Con {
	switch name {
	case "Map":
		return [][]*types.Con{{{Name: capComparable}}, nil}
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
