package sema

import (
	"strconv"
	"strings"

	"rei/internal/ast"
	"rei/internal/ffi"
	"rei/internal/types"
)

// Import handling (DYNAMICS.md §6): each `import "pkg"` loads the Go package and
// surfaces its exports; `pkg.fn(ā)` is then a foreign call resolved against the
// surfaced signatures.

func (c *checker) loadImports(m *ast.Module) {
	for _, imp := range m.Imports {
		path, err := strconv.Unquote(imp.Path)
		if err != nil {
			c.bag.Errorf(posOf(imp), "malformed import path %s", imp.Path)
			continue
		}
		name := imp.Alias
		if name == "" {
			name = path
			if i := strings.LastIndexByte(name, '/'); i >= 0 {
				name = name[i+1:]
			}
		}
		// A rei-module import (resolved by the project builder) surfaces that
		// module's exported schemes; everything else is a Go FFI package.
		if iface, ok := c.reiDeps[path]; ok {
			c.reiModules[name] = iface
			c.info.ReiModules[name] = iface
			continue
		}
		pkg, err := ffi.Load(path)
		if err != nil {
			c.bag.Errorf(posOf(imp), "cannot import %q: %v", path, err)
			continue
		}
		c.imports[name] = pkg
		c.info.FFI[name] = pkg
	}
}

// synthFFICall types a foreign call `pkg.fn(ā)` against the surfaced signature.
func (c *checker) synthFFICall(pkg *ffi.Package, e *ast.MethodCall) types.Type {
	sig, ok := pkg.Funcs[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "package %q has no exported function %q (or its signature is unsupported)", pkg.Path, e.Name)
		return c.fresh()
	}
	if len(e.Args) != len(sig.Params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", pkg.Path, e.Name, len(sig.Params), len(e.Args))
	}
	for i, arg := range e.Args {
		if i < len(sig.Params) {
			c.checkExpr(arg, sig.Params[i])
		} else {
			c.synthExpr(arg)
		}
	}
	return c.record(e, sig.Result)
}
