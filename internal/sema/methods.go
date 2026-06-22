package sema

import (
	"rei/internal/ast"
	"rei/internal/types"
)

// This file handles interfaces, impl blocks, methods, and `derive` (STATICS.md
// §5, §7 S-Method, §11).

// ifaceDef is a declared interface: its parameters and method signatures.
type ifaceDef struct {
	name    string
	params  []*types.Var
	methods []*methodInfo
}

func (i *ifaceDef) method(name string) (*methodInfo, bool) {
	for _, m := range i.methods {
		if m.name == name {
			return m, true
		}
	}
	return nil, false
}

// methodInfo is a method signature (the receiver kind plus parameter and result
// types, which may mention the owner type's parameters).
type methodInfo struct {
	name   string
	recv   ast.Receiver
	params []types.Type
	result types.Type
}

// ---------------------------------------------------------------------------
// Collection
// ---------------------------------------------------------------------------

func (c *checker) collectInterface(id *ast.InterfaceDecl) {
	params, byName := varsOf(id.Params)
	c.tvars = byName
	c.xi = nil
	defer func() { c.tvars = nil }()

	def := &ifaceDef{name: id.Name, params: params}
	for _, ms := range id.Methods {
		def.methods = append(def.methods, &methodInfo{
			name:   ms.Name,
			recv:   ms.Recv,
			params: c.resolveParams(ms.Params),
			result: c.resolveType(ms.Result),
		})
	}
	if c.typeExists(id.Name) || c.ifaces[id.Name] != nil {
		c.bag.Errorf(posOf(id), "type %q is already declared", id.Name)
	}
	c.ifaces[id.Name] = def
}

func (c *checker) collectImpl(id *ast.ImplDecl) {
	owner := id.Type.Name
	params, byName, bounds := c.ownerParams(owner)
	c.tvars = byName
	c.xi = bounds
	defer func() { c.tvars = nil; c.xi = nil }()
	_ = params

	if c.methods[owner] == nil {
		c.methods[owner] = map[string]*methodInfo{}
	}
	for _, m := range id.Methods {
		if _, dup := c.methods[owner][m.Name]; dup {
			c.bag.Errorf(posOf(m), "method %q is already defined on %s", m.Name, owner)
		}
		c.methods[owner][m.Name] = &methodInfo{
			name:   m.Name,
			recv:   m.Recv,
			params: c.resolveParams(m.Params),
			result: c.resolveType(m.Result),
		}
	}
	if id.Iface != nil {
		if c.implements[owner] == nil {
			c.implements[owner] = map[string]bool{}
		}
		c.implements[owner][id.Iface.Name] = true
	}
}

func (c *checker) resolveParams(ps []*ast.Param) []types.Type {
	out := make([]types.Type, len(ps))
	for i, p := range ps {
		out[i] = c.resolveType(p.Type)
	}
	return out
}

// ownerParams returns the type parameters (and their bounds) of a declared
// record/ADT, so an impl's method signatures and bodies can reference them.
func (c *checker) ownerParams(name string) (vars []*types.Var, byName map[string]*types.Var, bounds map[*types.Var][]string) {
	byName = map[string]*types.Var{}
	bounds = map[*types.Var][]string{}
	var params []*types.Var
	var pb [][]string
	if r, ok := c.records[name]; ok {
		params, pb = r.params, r.paramBounds
	} else if a, ok := c.adts[name]; ok {
		params, pb = a.params, a.paramBounds
	}
	for i, v := range params {
		byName[v.Name] = v
		if i < len(pb) && len(pb[i]) > 0 {
			bounds[v] = pb[i]
		}
	}
	return params, byName, bounds
}

func varsOf(names []string) ([]*types.Var, map[string]*types.Var) {
	vars := make([]*types.Var, len(names))
	byName := map[string]*types.Var{}
	for i, n := range names {
		v := &types.Var{Name: n}
		vars[i] = v
		byName[n] = v
	}
	return vars, byName
}

// recordDerives notes a type's derived capabilities (STATICS.md §5 derive table).
func (c *checker) recordDerives(td *ast.TypeDecl) {
	if len(td.Derives) == 0 {
		return
	}
	caps := map[string]bool{}
	for _, d := range td.Derives {
		caps[d] = true
	}
	c.derives[td.Name] = caps
}

// ---------------------------------------------------------------------------
// Checking (pass 2)
// ---------------------------------------------------------------------------

func (c *checker) checkImpl(id *ast.ImplDecl) {
	owner := id.Type.Name
	params, byName, bounds := c.ownerParams(owner)
	c.tvars = byName
	c.xi = bounds
	defer func() { c.tvars = nil; c.xi = nil }()

	// The self type is the owner instantiated at its own rigid parameters.
	args := make([]types.Type, len(params))
	for i, v := range params {
		args[i] = v
	}
	self := types.Type(&types.Con{Name: owner, Args: args})

	isADT := c.adts[owner] != nil
	for _, m := range id.Methods {
		mi := c.methods[owner][m.Name]
		c.pushScope()
		switch {
		case isADT:
			// An ADT compiles to a Go interface, which is already a reference, so
			// `self` is the interface value regardless of the declared receiver.
			c.bind("self", self, false)
		case mi.recv == ast.RecvRef:
			c.bind("self", &types.Ref{Elem: self}, false)
		case mi.recv == ast.RecvRefMut:
			c.bind("self", &types.Ref{Mut: true, Elem: self}, false)
		default:
			c.bind("self", self, false)
		}
		for i, p := range m.Params {
			c.bind(p.Name, mi.params[i], false)
		}
		c.checkExpr(m.Body, mi.result)
		c.popScope()
	}

	// `impl I for D` must provide exactly the interface's methods, with matching
	// receivers and signatures (STATICS.md §11).
	if id.Iface != nil {
		c.checkImplementsInterface(id, owner)
	}
}

func (c *checker) checkImplementsInterface(id *ast.ImplDecl, owner string) {
	def, ok := c.ifaces[id.Iface.Name]
	if !ok {
		c.bag.Errorf(posOf(id), "unknown interface %q", id.Iface.Name)
		return
	}
	for _, want := range def.methods {
		got, ok := c.methods[owner][want.name]
		if !ok {
			c.bag.Errorf(posOf(id), "%s does not implement %s: missing method %q", owner, def.name, want.name)
			continue
		}
		if got.recv != want.recv || len(got.params) != len(want.params) {
			c.bag.Errorf(posOf(id), "%s.%s does not match the signature required by %s", owner, want.name, def.name)
			continue
		}
		for i := range want.params {
			if types.Unify(got.params[i], want.params[i]) != nil {
				c.bag.Errorf(posOf(id), "%s.%s: parameter %d does not match %s", owner, want.name, i+1, def.name)
			}
		}
		if types.Unify(got.result, want.result) != nil {
			c.bag.Errorf(posOf(id), "%s.%s: result type does not match %s", owner, want.name, def.name)
		}
	}
}

// ---------------------------------------------------------------------------
// Method calls (S-Method, with auto-ref/deref)
// ---------------------------------------------------------------------------

func (c *checker) synthMethodCall(e *ast.MethodCall) types.Type {
	// `mod.fn(ā)` on a prelude module or imported package is a foreign/module
	// call, not a method.
	if id, ok := e.Recv.(*ast.Ident); ok {
		if _, bound := c.lookup(id.Name); !bound {
			if isModule(id.Name) {
				return c.synthModuleCall(id.Name, e)
			}
			if iface := c.reiModules[id.Name]; iface != nil {
				return c.synthReiModuleCall(iface, e)
			}
			if pkg := c.imports[id.Name]; pkg != nil {
				return c.synthFFICall(pkg, e)
			}
		}
	}
	recvT := types.Force(c.synthExpr(e.Recv))
	base := recvT
	if ref, ok := recvT.(*types.Ref); ok {
		base = types.Force(ref.Elem)
	}
	con, ok := base.(*types.Con)
	if !ok {
		c.bag.Errorf(posOf(e), "type %s has no methods", recvT)
		return c.fresh()
	}

	mi, owner := c.lookupMethod(con.Name, e.Name)
	if mi == nil {
		c.bag.Errorf(posOf(e), "type %s has no method %q", con.Name, e.Name)
		return c.fresh()
	}

	// A &mut self method requires the receiver to be a mutable place (auto-&mut).
	if mi.recv == ast.RecvRefMut {
		if _, isRef := recvT.(*types.Ref); !isRef {
			if mutable, isPlace := c.placeMut(e.Recv); !isPlace || !mutable {
				c.bag.Errorf(posOf(e), "method %q needs `&mut self`, but the receiver is not a mutable place", e.Name)
			}
		}
	}

	sub := paramSubVars(c.methodOwnerParams(owner), con.Args)
	if len(e.Args) != len(mi.params) {
		c.bag.Errorf(posOf(e), "method %q expects %d argument(s), found %d", e.Name, len(mi.params), len(e.Args))
	}
	for i, a := range e.Args {
		if i < len(mi.params) {
			c.checkExpr(a, types.Substitute(mi.params[i], sub))
		} else {
			c.synthExpr(a)
		}
	}
	return c.record(e, types.Substitute(mi.result, sub))
}

// lookupMethod finds a method by name on a concrete type or interface.
func (c *checker) lookupMethod(typeName, method string) (*methodInfo, string) {
	if ms, ok := c.methods[typeName]; ok {
		if mi, ok := ms[method]; ok {
			return mi, typeName
		}
	}
	if iface, ok := c.ifaces[typeName]; ok {
		if mi, ok := iface.method(method); ok {
			return mi, typeName
		}
	}
	return nil, ""
}

func (c *checker) methodOwnerParams(name string) []*types.Var {
	if r, ok := c.records[name]; ok {
		return r.params
	}
	if a, ok := c.adts[name]; ok {
		return a.params
	}
	if i, ok := c.ifaces[name]; ok {
		return i.params
	}
	return nil
}
