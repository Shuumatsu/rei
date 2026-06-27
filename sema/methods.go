package sema

import (
	"strings"

	"rei.dev/ffi"
	"rei.dev/syntax/ast"
	"rei.dev/typesys"
)

// This file handles interfaces, impl blocks, methods, and `derive` (STATICS.md
// §5, §7 S-Method, §11).

// ifaceDef is a declared interface: its parameters, any embedded interfaces, and
// its own method signatures. Its full method set (methodSet) is the union of its
// own methods and those of the embedded interfaces.
type ifaceDef struct {
	name    string
	params  []*types.Var
	embeds  []*types.Con // embedded interfaces (possibly generic)
	methods []*methodInfo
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
	for _, emb := range id.Embeds {
		def.embeds = append(def.embeds, c.resolveConstraint(emb))
	}
	for _, ms := range id.Methods {
		if c.rejectMethodTypeVars(byName, ms.Params, ms.Result, ms, id.Name, ms.Name) {
			c.markGenericMethod(id.Name, ms.Name)
		}
		def.methods = append(def.methods, &methodInfo{
			name:   ms.Name,
			recv:   ms.Recv,
			params: c.resolveParams(ms.Params),
			result: c.resolveType(ms.Result),
		})
	}
	if c.typeExists(id.Name) || c.ifaces[id.Name] != nil {
		c.bag.Errorf(posOf(id), "type %q is already declared", id.Name)
		c.shadowed[id] = true // the first declaration wins
		return
	}
	c.ifaces[id.Name] = def
}

func (c *checker) collectImpl(id *ast.ImplDecl) {
	owner := id.Type.Name
	// Orphan rule (Go's): methods may be added only to a type declared in this
	// module. A foreign or undeclared owner has no struct/interface to attach to.
	if c.records[owner] == nil && c.adts[owner] == nil {
		c.bag.Errorf(posOf(id), "cannot define methods on %s: methods may be added only to a record or sum type declared in this module", owner)
	}
	_, byName, bounds := c.ownerParams(owner)
	c.tvars = byName
	c.xi = bounds
	defer func() { c.tvars = nil; c.xi = nil }()

	if c.methods[owner] == nil {
		c.methods[owner] = map[string]*methodInfo{}
	}
	for _, m := range id.Methods {
		if _, dup := c.methods[owner][m.Name]; dup {
			c.bag.Errorf(posOf(m), "method %q is already defined on %s", m.Name, owner)
			c.shadowed[m] = true // the first definition wins; do not overwrite it
			continue
		}
		if c.rejectMethodTypeVars(byName, m.Params, m.Result, m, owner, m.Name) {
			c.markGenericMethod(owner, m.Name)
		}
		c.methods[owner][m.Name] = &methodInfo{
			name:   m.Name,
			recv:   m.Recv,
			params: c.resolveParams(m.Params),
			result: c.resolveType(m.Result),
		}
	}
}

// rejectMethodTypeVars forbids a method from introducing its own type parameter:
// a type variable in its signature (parameters, result, or `where`) that is not
// one of `allowed` — the owner type's or the interface's own parameters. rei
// lowers a method to a Go method, and a Go method may not declare type parameters
// of its own (nor may a Go interface method), so a generic *method* has no
// representation; a generic *free function* does. The check keeps the error early
// and specific instead of letting a stray rigid variable surface as a confusing
// downstream mismatch.
func (c *checker) rejectMethodTypeVars(allowed map[string]*types.Var, params []*ast.Param, result ast.Type, node ast.Node, owner, method string) bool {
	seen := map[string]bool{}
	var bad []string
	add := func(name string) {
		if _, ok := allowed[name]; ok || seen[name] {
			return
		}
		seen[name] = true
		bad = append(bad, name)
	}
	for _, p := range params {
		collectTypeVars(p.Type, add)
	}
	collectTypeVars(result, add)
	if len(bad) == 0 {
		return false
	}
	c.bag.Errorf(posOf(node), "generic methods are not supported: method %q on %s introduces type parameter %s; only %s's own type parameters may appear in a method (use a free function for a generic operation)",
		method, owner, strings.Join(bad, ", "), owner)
	return true
}

// markGenericMethod records that owner.method was rejected as a generic method, so
// later passes skip its body and interface-conformance checks (which would only
// produce confusing cascade errors against its unbound type variables).
func (c *checker) markGenericMethod(owner, method string) {
	if c.genericMethods[owner] == nil {
		c.genericMethods[owner] = map[string]bool{}
	}
	c.genericMethods[owner][method] = true
}

func (c *checker) isGenericMethod(owner, method string) bool {
	return c.genericMethods[owner] != nil && c.genericMethods[owner][method]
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
func (c *checker) ownerParams(name string) (vars []*types.Var, byName map[string]*types.Var, bounds map[*types.Var][]*types.Con) {
	byName = map[string]*types.Var{}
	bounds = map[*types.Var][]*types.Con{}
	var params []*types.Var
	var pb [][]*types.Con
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
	// Attach to the type's definition too, so the derived capabilities are a
	// first-class part of the public surface that the module interface carries and
	// the `.d.rei` codec round-trips (rather than a side-channel keyed by name).
	if a := c.adts[td.Name]; a != nil {
		a.derives = caps
	}
	if r := c.records[td.Name]; r != nil {
		r.derives = caps
	}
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
		if c.isGenericMethod(owner, m.Name) {
			continue // already reported; skip body check to avoid cascading errors
		}
		if c.shadowed[m] {
			continue // a reported redeclaration; the first definition was checked
		}
		mi := c.methods[owner][m.Name]
		obligStart := len(c.obligs)
		exhaustStart := len(c.exhaustObligs)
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
		c.bindParamScope(func() {
			// collectImpl built mi from these same params, and a redeclared method
			// is shadowed (skipped) rather than overwriting it, so arities match.
			for i, p := range m.Params {
				c.bind(p.Name, mi.params[i], false)
			}
		})
		c.checkExpr(m.Body, mi.result)
		c.popScope()
		// Discharge the method body's capability obligations (call-site bounds and
		// operator requirements) against the owner's rigid bounds Ξ, symmetric with
		// checkFn — otherwise a generic comparison/arith op in a method would escape.
		c.dischargeObligations(obligStart)
		c.dischargeExhaustive(exhaustStart) // M3: after the body unifies
	}
	// No interface-conformance pass: satisfaction is structural (STATICS.md §5,
	// E-Iface), checked where a value flows into an interface or a bound.
}

// checkInterfaceEmbeds validates an interface's embed list: every embedded name
// must be an interface, and embedding must be acyclic (a cycle has no finite
// method set). The methodSet `seen` guard already prevents nontermination; this
// turns a cycle into a precise error.
func (c *checker) checkInterfaceEmbeds(id *ast.InterfaceDecl) {
	def := c.ifaces[id.Name]
	if def == nil {
		return
	}
	for _, emb := range def.embeds {
		if c.ifaces[emb.Name] == nil {
			c.bag.Errorf(posOf(id), "interface %s cannot embed %s: not an interface", id.Name, emb.Name)
		}
	}
	if c.embedReaches(id.Name, id.Name, map[string]bool{}) {
		c.bag.Errorf(posOf(id), "interface %s has a cyclic embedding", id.Name)
	}
}

// embedReaches reports whether `from` reaches `target` through one or more embed
// edges; called with from == target it detects an embedding cycle.
func (c *checker) embedReaches(from, target string, seen map[string]bool) bool {
	def := c.ifaces[from]
	if def == nil {
		return false
	}
	for _, emb := range def.embeds {
		if emb.Name == target {
			return true
		}
		if seen[emb.Name] {
			continue
		}
		seen[emb.Name] = true
		if c.embedReaches(emb.Name, target, seen) {
			return true
		}
	}
	return false
}

// resolveConstraint turns a `where`/embed constraint reference (a NamedType) into
// a Con: its name plus resolved type arguments (under the current c.tvars). A
// built-in capability (Comparable…Clone) has no arguments; a generic interface
// like Iterator<a> carries them.
func (c *checker) resolveConstraint(t ast.Type) *types.Con {
	nt, ok := t.(*ast.NamedType)
	if !ok {
		c.bag.Errorf(posOf(t), "invalid constraint")
		return &types.Con{Name: "Invalid"}
	}
	name := nt.Name
	if nt.Module != "" {
		// An imported interface is registered under the dependency's Go package
		// selector (e.g. "geom.Drawable"), so translate the local import name the
		// same way resolveType does for `mod.T`.
		pkg := nt.Module
		if iface := c.reiModules[nt.Module]; iface != nil {
			pkg = iface.GoPkgName
		}
		name = pkg + "." + nt.Name
	}
	args := make([]types.Type, len(nt.Args))
	for i, a := range nt.Args {
		args[i] = c.resolveType(a)
	}
	return &types.Con{Name: name, Args: args}
}

// resolveWhereConstraint resolves a `where` bound and, in addition to
// resolveConstraint, defers validation of its name: a `where` bound must name a
// built-in capability or a known interface (interface embeds are validated
// separately by checkInterfaceEmbeds, so they do not flow through here). The
// existence half is deferred to validateConstraints (run after collect, once every
// interface — local, imported, or qualified — is registered), mirroring the
// deferred alias resolution.
func (c *checker) resolveWhereConstraint(t ast.Type) *types.Con {
	con := c.resolveConstraint(t)
	c.pendingConstr = append(c.pendingConstr, pendingConstraint{name: con.Name, pos: posOf(t)})
	return con
}

// validateConstraints checks every recorded `where` bound name: it must be one of
// the six built-in capabilities (Comparable…Clone) or resolve to a known interface
// (local, imported, or qualified). A name that is none of these — e.g. an undefined
// name or a record/ADT type — silently degrades to `any` in codegen and so guts the
// declared-bounds guarantee (STATICS §5/§11); reject it precisely.
func (c *checker) validateConstraints() {
	for _, pc := range c.pendingConstr {
		if builtinCaps[pc.name] {
			continue
		}
		if c.ifaces[pc.name] != nil {
			continue
		}
		c.bag.Errorf(pc.pos, "unknown capability or interface %q in a where bound", pc.name)
	}
}

// ---------------------------------------------------------------------------
// Structural satisfaction (STATICS.md §5, E-Iface)
// ---------------------------------------------------------------------------

// methodSet returns interface `name`'s full method set — its own signatures plus
// those of every interface it embeds — each instantiated at `args` (substituting
// the interface's parameters). It returns nil if `name` is not an interface. A
// method seen earlier wins on a name clash, and `seen` guards cyclic embedding.
func (c *checker) methodSet(name string, args []types.Type) []*methodInfo {
	return c.collectMethodSet(name, args, map[string]bool{})
}

func (c *checker) collectMethodSet(name string, args []types.Type, seen map[string]bool) []*methodInfo {
	def, ok := c.ifaces[name]
	if !ok || seen[name] {
		return nil
	}
	seen[name] = true
	sub := paramSubVars(def.params, args)
	var out []*methodInfo
	add := func(m *methodInfo) {
		for _, e := range out {
			if e.name == m.name {
				return
			}
		}
		out = append(out, m)
	}
	for _, m := range def.methods {
		add(&methodInfo{name: m.name, recv: m.recv, params: substTypes(m.params, sub), result: types.Substitute(m.result, sub)})
	}
	for _, emb := range def.embeds {
		for _, m := range c.collectMethodSet(emb.Name, substTypes(emb.Args, sub), seen) {
			add(m)
		}
	}
	return out
}

// satisfies reports whether `concrete` structurally satisfies interface `iface`
// (a Con naming an interface, with its type arguments): every method in the
// interface's instantiated method set is present on `concrete` with a matching
// receiver and signature. The provider is a record/ADT (methods from its `impl`
// blocks) or another interface (width/embedding subsumption).
//
// This is a PURE admissibility check. The signature comparison may need to bind
// metavariables in `iface`'s (or `concrete`'s) arguments — that is how an
// interface's type parameters are inferred from the concrete type — so the work
// runs inside a types.Trial: if every method matches, the inferred bindings are
// committed (the coercion witness); on ANY failure every binding made during the
// probe is rolled back, so a partial match never leaves a live inference meta
// half-solved. Separating "does it satisfy" (the trial) from "commit the inferred
// interface args" (the trial succeeding) is the whole point.
func (c *checker) satisfies(concrete types.Type, iface *types.Con) bool {
	want := c.methodSet(iface.Name, iface.Args)
	if want == nil {
		return false // not an interface
	}
	g, ok := types.Force(concrete).(*types.Con)
	if !ok {
		return false
	}
	var have func(string) (*methodInfo, bool)
	if _, isIface := c.ifaces[g.Name]; isIface {
		provided := c.methodSet(g.Name, g.Args)
		have = func(name string) (*methodInfo, bool) {
			for _, m := range provided {
				if m.name == name {
					return m, true
				}
			}
			return nil, false
		}
	} else {
		ms := c.methods[g.Name]
		sub := paramSubVars(c.methodOwnerParams(g.Name), g.Args)
		have = func(name string) (*methodInfo, bool) {
			m, ok := ms[name]
			if !ok {
				return nil, false
			}
			return &methodInfo{name: m.name, recv: m.recv, params: substTypes(m.params, sub), result: types.Substitute(m.result, sub)}, true
		}
	}
	return types.Trial(func() bool {
		for _, w := range want {
			got, ok := have(w.name)
			if !ok || got.recv != w.recv || len(got.params) != len(w.params) {
				return false
			}
			for i := range w.params {
				if types.Unify(got.params[i], w.params[i]) != nil {
					return false
				}
			}
			if types.Unify(got.result, w.result) != nil {
				return false
			}
		}
		return true
	})
}

// substTypes applies a substitution to each type in a slice.
func substTypes(ts []types.Type, sub map[*types.Var]types.Type) []types.Type {
	out := make([]types.Type, len(ts))
	for i, t := range ts {
		out[i] = types.Substitute(t, sub)
	}
	return out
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
	if v, isVar := base.(*types.Var); isVar {
		return c.synthVarMethodCall(v, e) // dispatch through the variable's interface bounds
	}
	con, ok := base.(*types.Con)
	if !ok {
		c.bag.Errorf(posOf(e), "type %s has no methods", recvT)
		return c.fresh()
	}
	if _, isIface := c.ifaces[con.Name]; isIface {
		return c.synthIfaceMethodCall(con, e) // dynamic dispatch on an interface value
	}
	if ft := c.foreignTypes[con.Name]; ft != nil {
		return c.synthForeignMethodCall(ft, e) // a method on an imported Go type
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

// synthVarMethodCall types a method call whose receiver is a type variable,
// dispatching through the variable's interface bounds (Ξ). A bound may name a
// generic interface (`where v: Iterator<a>`); its method set is instantiated at
// the bound's type arguments, so the method signature is concrete. The call
// lowers to a Go method call on the constrained type parameter.
func (c *checker) synthVarMethodCall(v *types.Var, e *ast.MethodCall) types.Type {
	for _, cap := range c.xi[v] {
		ms := c.methodSet(cap.Name, cap.Args)
		if ms == nil {
			continue // a built-in capability (Ord/Show/…), not a method-bearing interface
		}
		var mi *methodInfo
		for _, m := range ms {
			if m.name == e.Name {
				mi = m
				break
			}
		}
		if mi == nil {
			continue
		}
		if len(e.Args) != len(mi.params) {
			c.bag.Errorf(posOf(e), "method %q expects %d argument(s), found %d", e.Name, len(mi.params), len(e.Args))
		}
		for i, a := range e.Args {
			if i < len(mi.params) {
				c.checkExpr(a, mi.params[i])
			} else {
				c.synthExpr(a)
			}
		}
		return c.record(e, mi.result)
	}
	c.bag.Errorf(posOf(e), "type variable %s has no method %q (add a `where %s: Interface` bound that provides it)", v.Name, e.Name, v.Name)
	return c.fresh()
}

// synthIfaceMethodCall types a method call on a value of interface type, using the
// interface's full method set (including embedded interfaces) instantiated at the
// value's type arguments. This is dynamic dispatch — the runtime is a Go method
// call on the boxed interface.
func (c *checker) synthIfaceMethodCall(con *types.Con, e *ast.MethodCall) types.Type {
	for _, mi := range c.methodSet(con.Name, con.Args) {
		if mi.name != e.Name {
			continue
		}
		if len(e.Args) != len(mi.params) {
			c.bag.Errorf(posOf(e), "method %q expects %d argument(s), found %d", e.Name, len(mi.params), len(e.Args))
		}
		for i, a := range e.Args {
			if i < len(mi.params) {
				c.checkExpr(a, mi.params[i])
			} else {
				c.synthExpr(a)
			}
		}
		return c.record(e, mi.result)
	}
	c.bag.Errorf(posOf(e), "type %s has no method %q", con.Name, e.Name)
	return c.fresh()
}

// synthForeignMethodCall types a method call on a value of an imported Go type,
// against the surfaced method signature (mirrors synthFFICall; the receiver is
// implicit and Go auto-addresses it). Its result carries the same boundary
// marshaling as a foreign function result (e.g. a (T, error) method → Result).
func (c *checker) synthForeignMethodCall(ft *ffi.ForeignType, e *ast.MethodCall) types.Type {
	sig, ok := ft.Methods[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "type %s has no method %q", ft.Name, e.Name)
		return c.fresh()
	}
	// An opaque method imported but uncallable (a part has no rei form,
	// DYNAMICS.md §6): surface the precise reason rather than "no method".
	if sig.Opaque != "" {
		c.bag.Errorf(posOf(e), "cannot call %s.%s: %s", ft.Name, e.Name, sig.Opaque)
		return c.fresh()
	}
	c.checkFFIArgs(e, ft.Name+"."+e.Name, sig.Params, sig.Variadic)
	return c.record(e, sig.Result)
}

// lookupMethod finds a method by name on a concrete (record/ADT) type. Interface
// receivers go through synthIfaceMethodCall, and `ifaceDef.method` is unused.
func (c *checker) lookupMethod(typeName, method string) (*methodInfo, string) {
	if ms, ok := c.methods[typeName]; ok {
		if mi, ok := ms[method]; ok {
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
