package typecheck

import (
	"sync"

	"rei.dev/compiler/syntax/strlit"
	"rei.dev/iface"

	"rei.dev/compiler/stdlib"
	"rei.dev/compiler/typing/types"
	"rei.dev/surface"
)

// The prelude (TYPING.md §4, CODEGEN.md §3/§5). Option and Result are built-in
// ADTs with bare constructors (Some/None/Ok/Err). The hybrid standard library
// exposes module functions on `option`, `result`, `slice`, and `map` whose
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
// schemes. slice/map remain compiler primitives (see moduleFn).
type preludeData struct {
	adts    map[string]*iface.ADT               // "Option", "Result"
	schemes map[string]map[string]*iface.Scheme // module -> fn -> scheme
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
		preludeDat = preludeData{adts: map[string]*iface.ADT{}, schemes: map[string]map[string]*iface.Scheme{}}
		for _, m := range stdlib.Modules() {
			_, dep, bag := CheckBootstrap(m.AST, nil)
			if bag.HasErrors() {
				panic("stdlib: type errors in prelude module " + m.Name)
			}
			for name, a := range dep.ADTs {
				preludeDat.adts[name] = a
			}
			preludeDat.schemes[m.Name] = dep.Funcs
		}
	})
	return preludeDat
}

// registerPrelude installs the prelude ADTs (Option, Result), defined in rei in
// internal/stdlib and loaded once, plus the Error interface.
func (c *checker) registerPrelude() {
	for name, a := range loadPrelude().adts {
		// Importing allocates, so each checker owns private definitions with their own
		// parameter Vars rather than aliasing the once-built prelude (M2). The prelude's
		// types are registered under bare names, so nothing is qualified.
		c.adts[name] = preludeImporter().adt(name, a)
	}
	// Error is the prelude's open error interface; its sole method
	// `error(&self) -> String` mirrors Go's `error`, which is also its runtime
	// representation (see codegen — a value of type Error is a Go `error`).
	// Registering it makes Error first-class: a known, validated type usable in
	// signatures and `where` bounds, `impl`-able, and `.error()`-callable, while
	// staying zero-conversion at the Go boundary (FFI.md).
	c.ifaces["Error"] = &ifaceDef{
		name:    "Error",
		methods: []*methodInfo{{name: "error", recv: surface.RecvRef, result: types.String}},
	}
}

// moduleFn resolves a prelude module function's scheme. option/result come from
// the rei standard library; slice/map are compiler primitives (kept in Go because
// they can't yet be expressed cleanly in rei — see internal/stdlib).
func (c *checker) moduleFn(module, name string) (*types.Scheme, bool) {
	// FFI bridge primitives (Go-implemented, namespaced under result/option): the
	// explicit, opt-in folds of the compiler's nil-safe FFI shapes into Result/Option
	// per the relevant Go convention (FFI.md). They are not authored in the
	// stdlib rei source because they need both Option and Result, which the prelude
	// modules cannot cross-import during bootstrap.
	if sch, ok := bridgeScheme(module, name); ok {
		return sch, true
	}
	if module == "option" || module == "result" {
		if fns, ok := loadPrelude().schemes[module]; ok {
			if sch, ok := fns[name]; ok {
				return preludeImporter().scheme(sch), true
			}
		}
		return nil, false
	}

	slice := func(t types.Type) types.Type { return &types.Con{Name: "Slice", Args: []types.Type{t}} }
	chanT := func(t types.Type) types.Type { return &types.Con{Name: "Chan", Args: []types.Type{t}} }
	mapT := func(k, v types.Type) types.Type { return &types.Con{Name: "Map", Args: []types.Type{k, v}} }
	opt := func(t types.Type) types.Type { return &types.Con{Name: "Option", Args: []types.Type{t}} }
	fn := func(ps []types.Type, r types.Type) types.Type { return &types.Fn{Params: ps, Result: r} }
	// keyVal builds a (k, v) scheme with k: Comparable — the Map key bound. The Go
	// runtime constrains K to `comparable`, so the call site needs only the bound.
	keyVal := func(params func(k, v *types.Var) []types.Type, result func(k, v *types.Var) types.Type) *types.Scheme {
		k, v := &types.Var{Name: "k"}, &types.Var{Name: "v"}
		return &types.Scheme{
			Vars:   []*types.Var{k, v},
			Bounds: map[*types.Var][]*types.Con{k: {{Name: "Comparable"}}},
			Type:   fn(params(k, v), result(k, v)),
		}
	}
	switch module + "." + name {
	case "map.empty": // build an empty map: () -> Map<k, v>
		return keyVal(func(k, v *types.Var) []types.Type { return nil }, func(k, v *types.Var) types.Type { return mapT(k, v) }), true
	case "map.set": // insert/update, returning the map: (Map<k,v>, k, v) -> Map<k,v>
		return keyVal(func(k, v *types.Var) []types.Type { return []types.Type{mapT(k, v), k, v} }, func(k, v *types.Var) types.Type { return mapT(k, v) }), true
	case "map.get": // look up a key: (Map<k,v>, k) -> Option<v>
		return keyVal(func(k, v *types.Var) []types.Type { return []types.Type{mapT(k, v), k} }, func(k, v *types.Var) types.Type { return opt(v) }), true
	case "map.len": // number of entries: (Map<k,v>) -> Int
		return keyVal(func(k, v *types.Var) []types.Type { return []types.Type{mapT(k, v)} }, func(k, v *types.Var) types.Type { return types.Int }), true
	case "map.contains": // key membership: (Map<k,v>, k) -> Bool
		return keyVal(func(k, v *types.Var) []types.Type { return []types.Type{mapT(k, v), k} }, func(k, v *types.Var) types.Type { return types.Bool }), true
	}
	switch module + "." + name {
	case "slice.map":
		a, b := &types.Var{Name: "a"}, &types.Var{Name: "b"}
		return &types.Scheme{Vars: []*types.Var{a, b}, Type: fn([]types.Type{slice(a), fn([]types.Type{a}, b)}, slice(b))}, true
	case "slice.filter":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{slice(a), fn([]types.Type{a}, types.Bool)}, slice(a))}, true
	case "slice.len":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{slice(a)}, types.Int)}, true
	case "slice.empty":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn(nil, slice(a))}, true
	case "slice.append":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{slice(a), a}, slice(a))}, true
	case "slice.concat":
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{slice(a), slice(a)}, slice(a))}, true
	case "slice.fold":
		a, b := &types.Var{Name: "a"}, &types.Var{Name: "b"}
		return &types.Scheme{Vars: []*types.Var{a, b}, Type: fn([]types.Type{slice(a), b, fn([]types.Type{b, a}, b)}, b)}, true
	case "string.len":
		return &types.Scheme{Type: fn([]types.Type{types.String}, types.Int)}, true
	case "string.as_bytes":
		return &types.Scheme{Type: fn([]types.Type{types.String}, slice(types.Byte))}, true
	case "string.from_bytes":
		return &types.Scheme{Type: fn([]types.Type{slice(types.Byte)}, types.String)}, true
	case "string.concat":
		return &types.Scheme{Type: fn([]types.Type{types.String, types.String}, types.String)}, true
	case "string.join":
		return &types.Scheme{Type: fn([]types.Type{slice(types.String), types.String}, types.String)}, true
	case "string.byte_to_int":
		return &types.Scheme{Type: fn([]types.Type{types.Byte}, types.Int)}, true
	case "string.int_to_byte":
		return &types.Scheme{Type: fn([]types.Type{types.Int}, types.Byte)}, true
	case "chan.recv": // recv blocks for a value: Chan<a> -> a
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{chanT(a)}, a)}, true
	case "chan.send": // send a value: (Chan<a>, a) -> Unit
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{chanT(a), a}, types.Unit)}, true
	case "chan.try_recv": // non-blocking recv: Chan<a> -> Option<a>
		a := &types.Var{Name: "a"}
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{chanT(a)}, &types.Con{Name: "Option", Args: []types.Type{a}})}, true
	}
	return nil, false
}

// bridgeScheme resolves an FFI bridge primitive — a Go-implemented stdlib function
// that folds a nil-safe FFI shape into a Result/Option per a Go convention:
//
//	result.from_go  : (a, Option<Error>) -> Result<a, Error>   // (value, error)
//	result.from_err : Option<Error>      -> Result<Unit, Error> // bare error
//	option.from_ok  : (a, Bool)          -> Option<a>           // comma-ok
func bridgeScheme(module, name string) (*types.Scheme, bool) {
	a := &types.Var{Name: "a"}
	errT := &types.Con{Name: "Error"}
	opt := func(t types.Type) types.Type { return &types.Con{Name: "Option", Args: []types.Type{t}} }
	res := func(v, e types.Type) types.Type { return &types.Con{Name: "Result", Args: []types.Type{v, e}} }
	fn := func(ps []types.Type, r types.Type) types.Type { return &types.Fn{Params: ps, Result: r} }
	tup := func(es ...types.Type) types.Type { return &types.Tuple{Elems: es} }
	switch module + "." + name {
	case "result.from_go":
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{tup(a, opt(errT))}, res(a, errT))}, true
	case "result.from_err":
		return &types.Scheme{Type: fn([]types.Type{opt(errT)}, res(types.Unit, errT))}, true
	case "option.from_ok":
		return &types.Scheme{Vars: []*types.Var{a}, Type: fn([]types.Type{tup(a, types.Bool)}, opt(a))}, true
	}
	return nil, false
}

var preludeModules = map[string]bool{"option": true, "result": true, "slice": true, "string": true, "map": true, "debug": true, "chan": true}

// isModule reports whether name is a prelude module (so `name.fn(...)` is a
// module-function call rather than a method call).
func isModule(name string) bool { return preludeModules[name] }

// IsPreludeModule reports whether name is a built-in prelude module
// (option/result/slice/map/debug/chan). Exported for editor tooling (the LSP
// highlighter) to mark a module qualifier as a default-library namespace.
func IsPreludeModule(name string) bool { return preludeModules[name] }

// IsPreludeConstructor reports whether name is a bare prelude constructor
// (Some/None/Ok/Err). Exported for editor tooling.
func IsPreludeConstructor(name string) bool { _, ok := bareConstructors[name]; return ok }

// synthModuleCall types a call `mod.fn(ā)` to a prelude module function.
func (c *checker) synthModuleCall(mod string, e *surface.MethodCall) types.Type {
	if mod == "debug" {
		return c.synthDebugCall(e)
	}
	sch, ok := c.moduleFn(mod, e.Name)
	if !ok {
		c.bag.Errorf(posOf(e), "module %s has no function %q", mod, e.Name)
		return c.fresh()
	}
	inst, targs := c.instantiateArgs(sch, posOf(e))
	if len(targs) > 0 {
		// Record the instantiation so codegen can emit explicit Go type arguments on
		// the combinator call (e.g. result.Map[A, B, E]). Go cannot infer a parameter
		// that occurs only inside the interface-typed Result/Option argument.
		c.info.CallTypeArgs[e] = targs
	}
	ft := types.Force(inst).(*types.Fn)
	if len(e.Args) != len(ft.Params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", mod, e.Name, len(ft.Params), len(e.Args))
	}
	c.checkArgs(e.Args, ft.Params, nil)
	return c.record(e, ft.Result)
}

// synthDebugCall types the `debug` intrinsics. Both render values via codegen's
// total reiShow, so any argument type is accepted (no Show bound), and both
// return Unit. printf's format must be a string literal so the `{}` hole count
// is verified here, at compile time, rather than failing at runtime.
func (c *checker) synthDebugCall(e *surface.MethodCall) types.Type {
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
		if lit, ok := e.Args[0].(*surface.Literal); !ok || lit.Kind != surface.LitString {
			c.bag.Errorf(posOf(e.Args[0]), "debug.printf format must be a string literal")
		} else if holes := formatHoles(lit.Lit); holes != len(e.Args)-1 {
			c.bag.Errorf(posOf(e), "debug.printf format has %d `{}` placeholder(s) but %d argument(s) were given", holes, len(e.Args)-1)
		}
	case "abort":
		if len(e.Args) != 1 {
			c.bag.Errorf(posOf(e), "debug.abort expects 1 argument, found %d", len(e.Args))
		} else {
			c.checkExpr(e.Args[0], types.String)
		}
		return c.record(e, c.fresh())
	default:
		c.bag.Errorf(posOf(e), "module debug has no function %q", e.Name)
	}
	for _, arg := range e.Args {
		c.synthExpr(arg) // decorate every argument so codegen can emit it
	}
	return c.record(e, types.Unit)
}

// formatHoles counts the `{}` interpolation holes in a format literal (source
// text). It shares strlit.FormatSegments with codegen — the single source of truth
// for hole parsing and string decoding — so a raw string (r"…") is validated the
// same as an interpreted one, and the checked count can never diverge from what
// codegen emits. n holes yield n+1 segments.
func formatHoles(quoted string) int {
	return len(strlit.FormatSegments(quoted)) - 1
}

// preludeImporter imports a prelude definition. The prelude is registered under bare
// names — it is the ambient module, not an import — so there is nothing to qualify.
func preludeImporter() *importer { return newImporter(nil, "") }
