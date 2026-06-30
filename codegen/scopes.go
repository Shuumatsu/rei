package codegen

import "slices"

import "fmt"

// Shadow-renaming (DYNAMICS.md §5). rei permits re-binding a name in the same
// block (`let x = …; let x = …`), but Go rejects re-declaration in one block. So
// codegen tracks a stack of scopes mirroring rei's block/closure/arm structure;
// a binding that collides within its own scope gets a fresh Go name (`x__2`),
// and references resolve to the binding currently in scope (the spec's x̂).

func (e *bodyCtx) pushScope() { e.scopes = append(e.scopes, map[string]string{}) }
func (e *bodyCtx) popScope()  { e.scopes = e.scopes[:len(e.scopes)-1] }

// declare introduces rei binding name in the current scope and returns the Go
// identifier to use for it. A clash within the same scope is renamed; clashes
// with an outer scope are fine (Go shadows in a nested block).
func (e *bodyCtx) declare(name string) string {
	if name == "_" {
		return "_"
	}
	if len(e.scopes) == 0 {
		e.pushScope()
	}
	top := e.scopes[len(e.scopes)-1]
	goName := goSafe(name)
	if _, clash := top[name]; clash {
		e.shadowN++
		goName = fmt.Sprintf("%s__%d", goSafe(name), e.shadowN)
	}
	top[name] = goName
	return goName
}

// resolve returns the Go identifier for a referenced name, searching inner to
// outer scopes; an unbound name (a function, module, or builtin) maps directly.
func (e *bodyCtx) resolve(name string) string {
	for _, v := range slices.Backward(e.scopes) {
		if g, ok := v[name]; ok {
			return g
		}
	}
	return goSafe(name)
}
