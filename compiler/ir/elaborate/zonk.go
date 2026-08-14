package elaborate

import (
	"rei.dev/compiler/ir/core"
	"rei.dev/compiler/ir/types"
	chk "rei.dev/compiler/typing/types"
)

// This file is the type half of the elaboration boundary (CORE_IR.md §2.2.1,
// ELABORATION.md §6.6). The checker's types are inhabited during inference by
// unification variables the solver fills in place; core's are not. zonk is the
// one-way door: chk.Solved rebuilds the type as a value in ir/types, so no core node
// holds a pointer into checker state. "Is this solved?" is therefore asked once,
// here, instead of at every consumer downstream.
//
// An unsolved variable has no core representation, so meeting one is a failure of
// elaboration. The one place a residual variable is expected is a type-argument
// vector, where it means Go infers that argument at the call site; tyArgs records
// that as core.Elided (§2.3) rather than passing the variable through.

// zonk converts a checked type to core's solved type language, recording a failure if
// it is not fully solved.
func (l *lifter) zonk(t chk.Type) types.Type {
	z, ok := chk.Solved(t)
	if !ok {
		if t == nil {
			l.fail("missing type at the elaboration boundary")
		} else {
			l.fail("type %s is not solved", t)
		}
		return types.Unit
	}
	return z
}

// zonkAll converts a vector of checked types.
func (l *lifter) zonkAll(ts []chk.Type) []types.Type {
	if len(ts) == 0 {
		return nil
	}
	out := make([]types.Type, len(ts))
	for i, t := range ts {
		out[i] = l.zonk(t)
	}
	return out
}

// zonkBounds converts a type parameter's declared bounds. A bound is a Con: a built-in
// capability (no arguments) or a possibly-generic interface.
func (l *lifter) zonkBounds(cs []*chk.Con) []*types.Con {
	if len(cs) == 0 {
		return nil
	}
	out := make([]*types.Con, 0, len(cs))
	for _, c := range cs {
		if z, ok := l.zonk(c).(*types.Con); ok {
			out = append(out, z)
		}
	}
	return out
}

// tyArgs converts a checked instantiation into a core type-argument vector
// (CORE_IR.md §2.3), collapsing one that still holds an unsolved variable to Elided.
func (l *lifter) tyArgs(ts []chk.Type) core.TypeArgs {
	if len(ts) == 0 {
		return core.TypeArgs{}
	}
	args, ok := chk.SolvedAll(ts)
	if !ok {
		return core.Elided
	}
	return core.TypeArgs{Args: args}
}
