package typecheck

import (
	"rei.dev/compiler/typing/types"
	"rei.dev/ir/surface"
)

// Typing for closures (C-Lam), tuples (S-Tup), list literals (C-List), indexing,
// and tuple projection (TYPING.md §7).

// checkClosure checks a closure against an expected function type (C-Lam).
func (c *checker) checkClosure(e *surface.Closure, expected types.Type) {
	fn, ok := types.Force(expected).(*types.Fn)
	if !ok {
		c.bag.Errorf(posOf(e), "a closure was used where a %s was expected", expected)
		c.synthExprDefault(e)
		return
	}
	if len(e.Params) != len(fn.Params) {
		c.bag.Errorf(posOf(e), "closure takes %d parameter(s), but %d were expected", len(e.Params), len(fn.Params))
	}
	c.pushScope()
	for i, cp := range e.Params {
		var pt types.Type
		if i < len(fn.Params) {
			pt = fn.Params[i]
		} else {
			pt = c.fresh()
		}
		if cp.Type != nil {
			if err := types.Unify(c.resolveType(cp.Type), pt); err != nil {
				c.bag.Errorf(posOf(cp.Pat), "%s", err)
			}
		}
		c.bindParamScope(func() { c.checkPattern(cp.Pat, pt) })
	}
	c.checkExpr(e.Body, fn.Result)
	c.popScope()
	c.record(e, fn)
}

// synthClosure synthesizes a closure type when every parameter is annotated;
// otherwise the closure must be used in checking position (C-Lam).
func (c *checker) synthClosure(e *surface.Closure) types.Type {
	params := make([]types.Type, len(e.Params))
	c.pushScope()
	for i, cp := range e.Params {
		if cp.Type == nil {
			c.popScope()
			c.bag.Errorf(posOf(e), "cannot infer the type of this closure parameter; add an annotation or use it where a function type is expected")
			return c.fresh()
		}
		params[i] = c.resolveType(cp.Type)
		c.bindParamScope(func() { c.checkPattern(cp.Pat, params[i]) })
	}
	var result types.Type
	if e.Result != nil {
		result = c.resolveType(e.Result)
		c.checkExpr(e.Body, result)
	} else {
		result = c.synthExpr(e.Body)
	}
	c.popScope()
	t := &types.Fn{Params: params, Result: result}
	return c.record(e, t)
}

func (c *checker) synthTuple(e *surface.TupleLit) types.Type {
	elems := make([]types.Type, len(e.Elems))
	for i, el := range e.Elems {
		elems[i] = c.synthExpr(el)
	}
	return c.record(e, &types.Tuple{Elems: elems})
}

func (c *checker) synthTupleField(e *surface.TupleField) types.Type {
	t := types.Force(c.synthExpr(e.Recv))
	if ref, ok := t.(*types.Ref); ok {
		t = types.Force(ref.Elem)
	}
	tup, ok := t.(*types.Tuple)
	if !ok || e.Index < 0 || e.Index >= len(tup.Elems) {
		c.bag.Errorf(posOf(e), "tuple index .%d is not valid for type %s", e.Index, t)
		return c.fresh()
	}
	return c.record(e, tup.Elems[e.Index])
}

func (c *checker) synthSliceLit(e *surface.SliceLit) types.Type {
	elem := c.fresh()
	for _, el := range e.Elems {
		c.checkExpr(el, elem)
	}
	if e.HasTail {
		c.checkExpr(e.Tail, &types.Con{Name: "Slice", Args: []types.Type{elem}})
	}
	return c.record(e, &types.Con{Name: "Slice", Args: []types.Type{elem}})
}

// checkSliceLit checks a slice literal against an expected `Slice<elem>`, pushing the
// element type into each element. This lets a heterogeneous slice of concrete types
// be a `Slice<Iface>`: each element coerces to the interface element type
// (TYPING.md §6, C-Slice).
func (c *checker) checkSliceLit(e *surface.SliceLit, elem types.Type) {
	for _, el := range e.Elems {
		c.checkExpr(el, elem)
	}
	if e.HasTail {
		c.checkExpr(e.Tail, &types.Con{Name: "Slice", Args: []types.Type{elem}})
	}
	c.record(e, &types.Con{Name: "Slice", Args: []types.Type{elem}})
}

func (c *checker) synthIndex(e *surface.Index) types.Type {
	recv := types.Force(c.synthExpr(e.Recv))
	if ref, ok := recv.(*types.Ref); ok { // index through a reference auto-derefs
		recv = types.Force(ref.Elem)
	}
	switch con := recv.(type) {
	case *types.Con:
		switch con.Name {
		case "Slice":
			c.checkExpr(e.Index, types.Int)
			return c.record(e, con.Args[0])
		case "Map":
			c.checkExpr(e.Index, con.Args[0])
			return c.record(e, con.Args[1])
		}
	}
	c.bag.Errorf(posOf(e), "cannot index a value of type %s", recv)
	return c.fresh()
}

// synthSlice types a range slice `recv[lo..hi]` (and the `..=`/open-ended forms).
// Only `Slice` supports it; the result is a `Slice` of the same element type (an
// aliasing sub-slice). Both bounds, when present, must be `Int`.
func (c *checker) synthSlice(e *surface.SliceExpr) types.Type {
	recv := types.Force(c.synthExpr(e.Recv))
	if ref, ok := recv.(*types.Ref); ok { // range-slice through a reference auto-derefs
		recv = types.Force(ref.Elem)
	}
	con, ok := recv.(*types.Con)
	if !ok || con.Name != "Slice" {
		c.bag.Errorf(posOf(e), "cannot range-slice a value of type %s (only Slice supports `[a..b]`)", recv)
		return c.fresh()
	}
	if e.Low != nil {
		c.checkExpr(e.Low, types.Int)
	}
	if e.High != nil {
		c.checkExpr(e.High, types.Int)
	}
	return c.record(e, con)
}

// synthExprDefault is used to keep checking after an error by synthesizing the
// node's components for their side effects.
func (c *checker) synthExprDefault(e *surface.Closure) {
	c.pushScope()
	for _, cp := range e.Params {
		c.checkPattern(cp.Pat, c.fresh())
	}
	c.synthExpr(e.Body)
	c.popScope()
}
