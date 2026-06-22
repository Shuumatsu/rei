package sema

import (
	"strconv"
	"sync"

	"rei/internal/ast"
	"rei/internal/stdlib"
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

// preludeData is the prelude derived once from the rei standard library
// (internal/stdlib): the Option/Result ADTs and the option/result combinator
// schemes. list/map remain compiler primitives (see moduleFn).
type preludeData struct {
	adts    map[string]*adtDef                  // "Option", "Result"
	schemes map[string]map[string]*types.Scheme // module -> fn -> scheme
}

var (
	preludeOnce sync.Once
	preludeDat  preludeData
)

// loadPrelude bootstrap-compiles the stdlib prelude modules once and extracts
// their exported types and schemes. A type error here is a compiler bug (the
// embedded source is part of the toolchain), so it panics.
func loadPrelude() preludeData {
	preludeOnce.Do(func() {
		preludeDat = preludeData{adts: map[string]*adtDef{}, schemes: map[string]map[string]*types.Scheme{}}
		for _, m := range stdlib.Modules() {
			_, iface, bag := CheckBootstrap(m.AST, nil)
			if bag.HasErrors() {
				panic("stdlib: type errors in prelude module " + m.Name)
			}
			for name, a := range iface.ADTs {
				preludeDat.adts[name] = a
			}
			preludeDat.schemes[m.Name] = iface.Funcs
		}
	})
	return preludeDat
}

// registerPrelude installs the prelude ADTs (Option, Result), defined in rei in
// internal/stdlib and loaded once.
func (c *checker) registerPrelude() {
	for name, a := range loadPrelude().adts {
		c.adts[name] = a
	}
}

// moduleFn resolves a prelude module function's scheme. option/result come from
// the rei standard library; list/map are compiler primitives (kept in Go because
// they can't yet be expressed cleanly in rei — see internal/stdlib).
func (c *checker) moduleFn(module, name string) (*types.Scheme, bool) {
	if module == "option" || module == "result" {
		if fns, ok := loadPrelude().schemes[module]; ok {
			if sch, ok := fns[name]; ok {
				return sch, true
			}
		}
		return nil, false
	}

	list := func(t types.Type) types.Type { return &types.Con{Name: "List", Args: []types.Type{t}} }
	fn := func(ps []types.Type, r types.Type) types.Type { return &types.Fn{Params: ps, Result: r} }
	switch module + "." + name {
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
