package sema

import (
	"strconv"

	"rei/internal/ast"
	"rei/internal/token"
	"rei/internal/types"
)

// The prelude (STATICS.md §4, DYNAMICS.md §3/§5). Option and Result are built-in
// ADTs with bare constructors (Some/None/Ok/Err). The hybrid standard library
// exposes module functions on `option`, `result`, `list`, and `map` whose
// signatures live here; their Go runtime is emitted by codegen. The recognized
// combinators option.then and result.try are what M10's `use` specializes.

// bareCtor maps a prelude bare constructor to its owning ADT and variant.
type bareCtor struct{ adt, variant string }

var bareConstructors = map[string]bareCtor{
	"Some": {"Option", "Some"},
	"None": {"Option", "None"},
	"Ok":   {"Result", "Ok"},
	"Err":  {"Result", "Err"},
}

// registerPrelude installs the built-in ADTs and module-function schemes.
func (c *checker) registerPrelude() {
	a := &types.Var{Name: "a"}
	c.adts["Option"] = &adtDef{
		name:   "Option",
		params: []*types.Var{a},
		variants: []*variantDef{
			{name: "Some", fields: []types.Type{a}},
			{name: "None"},
		},
	}
	ra, re := &types.Var{Name: "a"}, &types.Var{Name: "e"}
	c.adts["Result"] = &adtDef{
		name:   "Result",
		params: []*types.Var{ra, re},
		variants: []*variantDef{
			{name: "Ok", fields: []types.Type{ra}},
			{name: "Err", fields: []types.Type{re}},
		},
	}
}

// option/result/list/map module-function schemes. Each is built fresh so its
// quantified variables are distinct.
func (c *checker) moduleFn(module, name string) (*types.Scheme, bool) {
	opt := func(t types.Type) types.Type { return &types.Con{Name: "Option", Args: []types.Type{t}} }
	res := func(t, e types.Type) types.Type { return &types.Con{Name: "Result", Args: []types.Type{t, e}} }
	list := func(t types.Type) types.Type { return &types.Con{Name: "List", Args: []types.Type{t}} }
	fn := func(ps []types.Type, r types.Type) types.Type { return &types.Fn{Params: ps, Result: r} }

	switch module + "." + name {
	case "option.map":
		a, b := &types.Var{Name: "a"}, &types.Var{Name: "b"}
		return &types.Scheme{Vars: []*types.Var{a, b}, Type: fn([]types.Type{opt(a), fn([]types.Type{a}, b)}, opt(b))}, true
	case "option.then":
		a, b := &types.Var{Name: "a"}, &types.Var{Name: "b"}
		return &types.Scheme{Vars: []*types.Var{a, b}, Type: fn([]types.Type{opt(a), fn([]types.Type{a}, opt(b))}, opt(b))}, true
	case "option.or":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{opt(a), a}, a)}, true
	case "result.map":
		a, b, e := &types.Var{Name: "a"}, &types.Var{Name: "b"}, &types.Var{Name: "e"}
		return &types.Scheme{Vars: []*types.Var{a, b, e}, Type: fn([]types.Type{res(a, e), fn([]types.Type{a}, b)}, res(b, e))}, true
	case "result.try":
		a, b, e := &types.Var{Name: "a"}, &types.Var{Name: "b"}, &types.Var{Name: "e"}
		return &types.Scheme{Vars: []*types.Var{a, b, e}, Type: fn([]types.Type{res(a, e), fn([]types.Type{a}, res(b, e))}, res(b, e))}, true
	case "result.map_err":
		a, e, f := &types.Var{Name: "a"}, &types.Var{Name: "e"}, &types.Var{Name: "f"}
		return &types.Scheme{Vars: []*types.Var{a, e, f}, Type: fn([]types.Type{res(a, e), fn([]types.Type{e}, f)}, res(a, f))}, true
	case "list.map":
		a, b := &types.Var{Name: "a"}, &types.Var{Name: "b"}
		return &types.Scheme{Vars: []*types.Var{a, b}, Type: fn([]types.Type{list(a), fn([]types.Type{a}, b)}, list(b))}, true
	case "list.filter":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{list(a), fn([]types.Type{a}, types.Bool)}, list(a))}, true
	case "list.len":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{list(a)}, types.Int)}, true
	}
	return nil, false
}

var preludeModules = map[string]bool{"option": true, "result": true, "list": true, "map": true, "debug": true}

// isModule reports whether name is a prelude module (so `name.fn(...)` is a
// module-function call rather than a method call).
func isModule(name string) bool { return preludeModules[name] }

// synthModuleCall types a call `mod.fn(ā)` to a prelude module function.
func (c *checker) synthModuleCall(mod string, e *ast.MethodCall) types.Type {
	if mod == "debug" {
		return c.synthDebugCall(e)
	}
	sch, ok := c.moduleFn(mod, e.Name)
	if !ok {
		c.bag.Errorf(posOf(e), "module %s has no function %q", mod, e.Name)
		return c.fresh()
	}
	ft := types.Force(c.instantiate(sch, posOf(e))).(*types.Fn)
	if len(e.Args) != len(ft.Params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", mod, e.Name, len(ft.Params), len(e.Args))
	}
	for i, arg := range e.Args {
		if i < len(ft.Params) {
			c.checkExpr(arg, ft.Params[i])
		} else {
			c.synthExpr(arg)
		}
	}
	return c.record(e, ft.Result)
}

// synthDebugCall types the `debug` intrinsics. Both render values via codegen's
// total reiShow, so any argument type is accepted (no Show bound), and both
// return Unit. printf's format must be a string literal so the `{}` hole count
// is verified here, at compile time, rather than failing at runtime.
func (c *checker) synthDebugCall(e *ast.MethodCall) types.Type {
	switch e.Name {
	case "print":
		if len(e.Args) != 1 {
			c.bag.Errorf(posOf(e), "debug.print expects 1 argument, found %d", len(e.Args))
		}
	case "printf":
		if len(e.Args) == 0 {
			c.bag.Errorf(posOf(e), "debug.printf expects a format string")
			break
		}
		if lit, ok := e.Args[0].(*ast.Literal); !ok || lit.Kind != token.STRING {
			c.bag.Errorf(posOf(e.Args[0]), "debug.printf format must be a string literal")
		} else if holes, ok := formatHoles(lit.Lit); ok && holes != len(e.Args)-1 {
			c.bag.Errorf(posOf(e), "debug.printf format has %d `{}` placeholder(s) but %d argument(s) were given", holes, len(e.Args)-1)
		}
	default:
		c.bag.Errorf(posOf(e), "module debug has no function %q", e.Name)
	}
	for _, arg := range e.Args {
		c.synthExpr(arg) // decorate every argument so codegen can emit it
	}
	return c.record(e, types.Unit)
}

// formatHoles counts the `{}` interpolation holes in a quoted format literal,
// treating `{{`/`}}` as escapes for literal braces. ok is false when the literal
// cannot be unquoted (e.g. a raw string), in which case the count is not checked.
func formatHoles(quoted string) (n int, ok bool) {
	s, err := strconv.Unquote(quoted)
	if err != nil {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			if i+1 < len(s) && s[i+1] == '{' {
				i++ // escaped {{
			} else if i+1 < len(s) && s[i+1] == '}' {
				n++
				i++
			}
		case '}':
			if i+1 < len(s) && s[i+1] == '}' {
				i++ // escaped }}
			}
		}
	}
	return n, true
}
