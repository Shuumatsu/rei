package typecheck

import (
	"strings"

	"rei.dev/compiler/ffi"
	"rei.dev/compiler/typing/types"
	"rei.dev/surface"
)

// This file handles interfaces, impl blocks, methods, and `derive` (TYPING.md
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
	recv   surface.Receiver
	params []types.Type
	result types.Type
	// tparams are a method's own type parameters — type variables in its signature
	// beyond the owner's (a generic method). They are unbounded rigid vars (a method
	// declares no `where` clause). A call instantiates them with fresh metas; codegen
	// carries them as extra type params on the shared free function and erases them
	// to `any` on the Go method (a Go method cannot declare type parameters).
	tparams []*types.Var
}

// ---------------------------------------------------------------------------
// Collection
// ---------------------------------------------------------------------------

func (c *checker) collectInterface(id *surface.InterfaceDecl) {
	params, byName := varsOf(id.Params)
	c.tvars = byName
	c.xi = nil
	defer func() { c.tvars = nil }()

	def := &ifaceDef{name: id.Name, params: params}
	for _, emb := range id.Embeds {
		def.embeds = append(def.embeds, c.resolveConstraint(emb))
	}
	for _, ms := range id.Methods {
		// An interface method may not introduce its own type parameter (a Go
		// interface method cannot be generic); reject one before building its sig.
		c.rejectMethodTypeVars(byName, ms.Params, ms.Result, ms, id.Name, ms.Name)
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

func (c *checker) collectImpl(id *surface.ImplDecl) {
	owner := id.Type.Name
	// Orphan rule (Go's): methods may be added only to a type declared in this
	// module. A foreign or undeclared owner has no struct/interface to attach to.
	if c.records[owner] == nil && c.adts[owner] == nil {
		c.bag.Errorf(posOf(id), "cannot define methods on %s: methods may be added only to a record or sum type declared in this module", owner)
	}
	vars, byName, bounds := c.implTVars(id)
	// Arity: an impl that names type parameters must name exactly the owner's, like a
	// Go method receiver `func (x Box[A, B])`. Reported here (the single collection
	// pass) so it fires once, not again from checkImpl's implTVars call.
	if n := len(id.Params); n != 0 && n != len(vars) {
		c.bag.Errorf(posOf(id), "impl of %s declares %d type parameter(s), but %s declares %d", owner, n, owner, len(vars))
	}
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
		// A method may introduce its own type parameters (a generic method): the type
		// variables in its signature that are not the owner's. They are in scope while
		// resolving the signature; codegen lowers the method to a free function that
		// carries them (the receiver supplies the owner's, the free function the rest).
		mtparams, mtByName := c.methodTypeParams(byName, m)
		c.tvars = mergeVars(byName, mtByName)
		c.methods[owner][m.Name] = &methodInfo{
			name:    m.Name,
			recv:    m.Recv,
			params:  c.resolveParams(m.Params),
			result:  c.resolveType(m.Result),
			tparams: mtparams,
		}
		c.tvars = byName
	}
}

// methodTypeParams returns a method's own type parameters: the type variables in
// its signature (parameters then result) that are not the owner's, in first-
// occurrence order. They are fresh, unbounded rigid vars — a method declares no
// `where` clause, so a generic method's parameters carry the `any` constraint.
func (c *checker) methodTypeParams(ownerByName map[string]*types.Var, m *surface.Method) ([]*types.Var, map[string]*types.Var) {
	var names []string
	seen := map[string]bool{}
	add := func(n string) {
		if _, ok := ownerByName[n]; ok || seen[n] {
			return
		}
		seen[n] = true
		names = append(names, n)
	}
	for _, p := range m.Params {
		collectTypeVars(p.Type, add)
	}
	collectTypeVars(m.Result, add)
	return varsOf(names)
}

// byNameVars indexes type variables by name.
func byNameVars(vs []*types.Var) map[string]*types.Var {
	m := make(map[string]*types.Var, len(vs))
	for _, v := range vs {
		m[v.Name] = v
	}
	return m
}

// mergeVars combines two type-variable scopes into a fresh map (the second wins on
// a name clash, though callers pass disjoint scopes).
func mergeVars(a, b map[string]*types.Var) map[string]*types.Var {
	out := make(map[string]*types.Var, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// rejectMethodTypeVars forbids an *interface* method from introducing its own type
// parameter: a type variable in its signature that is not one of `allowed` — the
// interface's own parameters. A Go interface method cannot be generic, and rei's
// interface method set must be instantiable at the interface's type arguments, so
// such a signature has no representation. (Methods in an `impl` block, by contrast,
// may be generic — they lower to a free function; see collectImpl / CODEGEN.md
// §3.) The check keeps the error early and specific instead of letting a stray
// rigid variable surface as a confusing downstream mismatch.
func (c *checker) rejectMethodTypeVars(allowed map[string]*types.Var, params []*surface.Param, result surface.Type, node surface.Node, owner, method string) {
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
		return
	}
	c.bag.Errorf(posOf(node), "generic methods are not supported: method %q on interface %s introduces type parameter %s; an interface method may mention only %s's own type parameters",
		method, owner, strings.Join(bad, ", "), owner)
}

func (c *checker) resolveParams(ps []*surface.Param) []types.Type {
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

// implTVars is ownerParams for an impl block, but the name index is keyed by the
// impl header's chosen parameter names rather than the owner's own — so `impl Box<b>`
// renames Box's parameter to b, bound positionally exactly as a Go method receiver
// (`func (x Box[B])`) renames the type's parameter. The positional `vars` (used to
// build the self type) and `bounds` (keyed by those same vars) stay the owner's, so
// only the string→var mapping changes. An impl with no header parameters keeps the
// owner's own names, so a non-generic `impl Point` and the parameter-less form still
// resolve. It is pure — the arity check is reported once by collectImpl (both
// collectImpl and checkImpl call this, so reporting here would double the error).
func (c *checker) implTVars(id *surface.ImplDecl) (vars []*types.Var, byName map[string]*types.Var, bounds map[*types.Var][]*types.Con) {
	vars, byName, bounds = c.ownerParams(id.Type.Name)
	if len(id.Params) == 0 {
		return vars, byName, bounds
	}
	renamed := make(map[string]*types.Var, len(id.Params))
	for i, name := range id.Params {
		if i < len(vars) {
			renamed[name] = vars[i]
		}
	}
	return vars, renamed, bounds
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

// validateDerives checks that every `derive(Ord)` is supported: each field type
// must itself be Ord (a number, Byte, String, an Ord-bounded type parameter, or
// another Ord-deriving type), because codegen emits a lexicographic comparator and
// Go has no generic ordering. derive(Eq)/Show/Hash/Clone have generic runtimes
// (reflect / reiShow), so they impose no field obligation. Run after collect, when
// every type's fields and derives are recorded (a field may be a forward type).
func (c *checker) validateDerives(m *surface.Module) {
	ordCon := &types.Con{Name: capOrd}
	for _, d := range m.Decls {
		td, ok := d.(*surface.TypeDecl)
		if !ok || !derivesName(td, capOrd) {
			continue
		}
		_, _, bounds := c.ownerParams(td.Name) // the owner's where-bounds, for field entailment
		c.xi = bounds
		for _, ft := range c.declFieldTypes(td.Name) {
			if !c.entails(ft, ordCon) {
				c.bag.Errorf(posOf(td), "derive(Ord) requires every field to be Ord, but %s is not — a field must be a number, Byte, String, an Ord-bounded type parameter, or an Ord-deriving type", ft)
			}
		}
		c.xi = nil
	}
}

// derivesName reports whether a type declaration derives capability `name`.
func derivesName(td *surface.TypeDecl, name string) bool {
	for _, d := range td.Derives {
		if d == name {
			return true
		}
	}
	return false
}

// declFieldTypes returns the flat list of every field type of a declared
// record/ADT (across all variants, in order).
func (c *checker) declFieldTypes(name string) (fields []types.Type) {
	if a := c.adts[name]; a != nil {
		for _, v := range a.variants {
			fields = append(fields, v.fields...)
		}
	} else if r := c.records[name]; r != nil {
		for _, f := range r.fields {
			fields = append(fields, f.typ)
		}
	}
	return fields
}

// recordDerives notes a type's derived capabilities (TYPING.md §5 derive table).
func (c *checker) recordDerives(td *surface.TypeDecl) {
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

func (c *checker) checkImpl(id *surface.ImplDecl) {
	owner := id.Type.Name
	params, byName, bounds := c.implTVars(id)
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
		if c.shadowed[m] {
			continue // a reported redeclaration; the first definition was checked
		}
		mi := c.methods[owner][m.Name]
		// A generic method's own (unbounded) type parameters are rigid in scope for
		// its body, alongside the owner's. They carry no bounds, so c.xi is unchanged.
		c.tvars = mergeVars(byName, byNameVars(mi.tparams))
		obligStart := len(c.obligs)
		exhaustStart := len(c.exhaustObligs)
		c.pushScope()
		switch {
		case mi.recv == surface.RecvNone:
			// An associated function has no receiver — bind no `self`.
		case isADT:
			// An ADT compiles to a Go interface, which is already a reference, so
			// `self` is the interface value regardless of the declared receiver.
			c.bind("self", self, false)
		case mi.recv == surface.RecvRef:
			c.bind("self", &types.Ref{Elem: self}, false)
		case mi.recv == surface.RecvRefMut:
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
	// No interface-conformance pass: satisfaction is structural (TYPING.md §5,
	// E-Iface), checked where a value flows into an interface or a bound.
}

// checkInterfaceEmbeds validates an interface's embed list: every embedded name
// must be an interface, and embedding must be acyclic (a cycle has no finite
// method set). The methodSet `seen` guard already prevents nontermination; this
// turns a cycle into a precise error.
func (c *checker) checkInterfaceEmbeds(id *surface.InterfaceDecl) {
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
func (c *checker) resolveConstraint(t surface.Type) *types.Con {
	nt, ok := t.(*surface.NamedType)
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
func (c *checker) resolveWhereConstraint(t surface.Type) *types.Con {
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
// Structural satisfaction (TYPING.md §5, E-Iface)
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

func (c *checker) synthMethodCall(e *surface.MethodCall) types.Type {
	// `Type.fn(ā)` where the receiver is a bare type name is a *static* call — an
	// associated function, or a method called with its receiver as the first
	// argument (uniform function call). The parser builds `Type.fn` as a method call
	// on the bare "constructor" `Type`, so intercept it before the receiver (a
	// non-constructor) is synthesized.
	if con, ok := e.Recv.(*surface.Constructor); ok && con.Con.Type == nil && !con.Con.Leading &&
		len(con.Args) == 0 && len(con.Fields) == 0 &&
		(c.records[con.Con.Name] != nil || c.adts[con.Con.Name] != nil) {
		return c.synthStaticCall(con.Con.Name, e)
	}
	if id, ok := e.Recv.(*surface.Ident); ok {
		_, bound := c.lookup(id.Name)
		if e.Path || !bound {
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

	if mi.recv == surface.RecvRefMut {
		if ref, isRef := recvT.(*types.Ref); isRef {
			if !ref.Mut {
				c.bag.Errorf(posOf(e), "method %q needs `&mut self`, but the receiver is an immutable reference `%s`", e.Name, recvT)
			}
		} else if mutable, isPlace := c.placeMut(e.Recv); !isPlace || !mutable {
			c.bag.Errorf(posOf(e), "method %q needs `&mut self`, but the receiver is not a mutable place", e.Name)
		}
	}

	sub := paramSubVars(c.methodOwnerParams(owner), con.Args)
	// A generic method instantiates its own type parameters with fresh metas. The
	// call lowers to the shared free function (codegen), whose type parameters are
	// the owner's followed by the method's; record that full type-argument vector so
	// codegen can emit an explicit instantiation (Go cannot infer a parameter that
	// occurs only inside the interface-typed receiver).
	if len(mi.tparams) > 0 {
		targs := make([]types.Type, 0, len(con.Args)+len(mi.tparams))
		targs = append(targs, con.Args...)
		for _, tp := range mi.tparams {
			m := c.fresh()
			sub[tp] = m
			targs = append(targs, m)
		}
		c.info.CallTypeArgs[e] = targs
	}
	if len(e.Args) != len(mi.params) {
		c.bag.Errorf(posOf(e), "method %q expects %d argument(s), found %d", e.Name, len(mi.params), len(e.Args))
	}
	c.checkArgs(e.Args, mi.params, sub)
	return c.record(e, types.Substitute(mi.result, sub))
}

// synthStaticCall types a call written on the type itself, `Owner.name(ā)`. The
// member named may be either an associated function (no receiver) or a method —
// a method called statically is uniform function call: its receiver is the first
// argument, so `Owner.m(recv, ā)` is exactly `recv.m(ā)`. Both forms instantiate
// the same scheme — the owner's type parameters (with their bounds) plus the
// member's own — over `fn(receiver?, params) -> result`, with the receiver
// prepended for a method. The owner's parameters are inferred from the arguments
// (the receiver for a method; the surrounding context for an associated function).
func (c *checker) synthStaticCall(owner string, e *surface.MethodCall) types.Type {
	mi := c.methods[owner][e.Name]
	if mi == nil {
		c.bag.Errorf(posOf(e), "type %s has no associated function or method %q", owner, e.Name)
		return c.fresh()
	}
	sch := c.staticMemberScheme(owner, mi)
	inst, targs := c.instantiateArgs(sch, posOf(e))
	if len(targs) > 0 {
		c.info.CallTypeArgs[e] = targs
	}
	ft := types.Force(inst).(*types.Fn)
	if len(e.Args) != len(ft.Params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", owner, e.Name, len(ft.Params), len(e.Args))
	}
	// The receiver argument carries its declared reference-ness (a `&mut self`
	// method's first argument is `&mut C`), so a `&mut` receiver's mutable-place
	// requirement is discharged by S-RefMut on that argument — no special check.
	c.checkArgs(e.Args, ft.Params, nil)
	return c.record(e, ft.Result)
}

// synthStaticMemberValue types `Type.member` used as a *value* (no call): a method
// or associated function as a first-class function (form A — the receiver is the
// first parameter). It is the same scheme synthStaticCall applies; here the call is
// absent, so the function itself is the result, and any unsolved owner/method type
// parameters are fixed by the expected type (Sub) — like any generic value.
func (c *checker) synthStaticMemberValue(owner string, e *surface.FieldAccess) types.Type {
	mi := c.methods[owner][e.Name]
	if mi == nil {
		c.bag.Errorf(posOf(e), "type %s has no method or associated function %q", owner, e.Name)
		return c.fresh()
	}
	inst, targs := c.instantiateArgs(c.staticMemberScheme(owner, mi), posOf(e))
	if len(targs) > 0 {
		c.info.CallTypeArgs[e] = targs
	}
	return c.record(e, inst)
}

// staticMemberScheme is the function type of a member named on its type — the
// unifying rule behind both the static call `D.m(ē)` and the value `D.m`. The
// owner's type parameters (with their bounds) and the method's own quantify a
// `fn(receiver?, params) -> result`. A method prepends its receiver at its declared
// reference-ness: `self`/`&self` take the owner by value (read access), `&mut self`
// takes `&mut Owner` (so a mutation propagates); an associated function has no
// receiver. The receiver-by-reference choice is what makes a `&mut self` method
// value sound — a `fn(Owner)` would mutate a copy.
func (c *checker) staticMemberScheme(owner string, mi *methodInfo) *types.Scheme {
	ownerVars, _, ownerBounds := c.ownerParams(owner)
	params := mi.params
	if mi.recv != surface.RecvNone {
		self := types.Type(&types.Con{Name: owner, Args: varsAsTypes(ownerVars)})
		if mi.recv == surface.RecvRefMut {
			self = &types.Ref{Mut: true, Elem: self}
		}
		params = append([]types.Type{self}, mi.params...)
	}
	vars := append(append([]*types.Var{}, ownerVars...), mi.tparams...)
	return &types.Scheme{Vars: vars, Bounds: ownerBounds, Type: &types.Fn{Params: params, Result: mi.result}}
}

func varsAsTypes(vs []*types.Var) []types.Type {
	out := make([]types.Type, len(vs))
	for i, v := range vs {
		out[i] = v
	}
	return out
}

// synthVarMethodCall types a method call whose receiver is a type variable,
// dispatching through the variable's interface bounds (Ξ). A bound may name a
// generic interface (`where v: Iterator<a>`); its method set is instantiated at
// the bound's type arguments, so the method signature is concrete. The call
// lowers to a Go method call on the constrained type parameter.
func (c *checker) synthVarMethodCall(v *types.Var, e *surface.MethodCall) types.Type {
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
		c.checkRecvMut(e, mi)
		if len(e.Args) != len(mi.params) {
			c.bag.Errorf(posOf(e), "method %q expects %d argument(s), found %d", e.Name, len(mi.params), len(e.Args))
		}
		c.checkArgs(e.Args, mi.params, nil)
		return c.record(e, mi.result)
	}
	c.bag.Errorf(posOf(e), "type variable %s has no method %q (add a `where %s: Interface` bound that provides it)", v.Name, e.Name, v.Name)
	return c.fresh()
}

func (c *checker) checkRecvMut(e *surface.MethodCall, mi *methodInfo) {
	if mi.recv != surface.RecvRefMut {
		return
	}
	recvT := types.Force(c.info.Types[e.Recv])
	if ref, isRef := recvT.(*types.Ref); isRef {
		if !ref.Mut {
			c.bag.Errorf(posOf(e), "method %q needs `&mut self`, but the receiver is an immutable reference `%s`", e.Name, recvT)
		}
		return
	}
	if mutable, isPlace := c.placeMut(e.Recv); !isPlace || !mutable {
		c.bag.Errorf(posOf(e), "method %q needs `&mut self`, but the receiver is not a mutable place", e.Name)
	}
}

// synthIfaceMethodCall types a method call on a value of interface type, using the
// interface's full method set (including embedded interfaces) instantiated at the
// value's type arguments. This is dynamic dispatch — the runtime is a Go method
// call on the boxed interface.
func (c *checker) synthIfaceMethodCall(con *types.Con, e *surface.MethodCall) types.Type {
	for _, mi := range c.methodSet(con.Name, con.Args) {
		if mi.name != e.Name {
			continue
		}
		c.checkRecvMut(e, mi)
		if len(e.Args) != len(mi.params) {
			c.bag.Errorf(posOf(e), "method %q expects %d argument(s), found %d", e.Name, len(mi.params), len(e.Args))
		}
		c.checkArgs(e.Args, mi.params, nil)
		return c.record(e, mi.result)
	}
	c.bag.Errorf(posOf(e), "type %s has no method %q", con.Name, e.Name)
	return c.fresh()
}

// synthForeignMethodCall types a method call on a value of an imported Go type,
// against the surfaced method signature (mirrors synthFFICall; the receiver is
// implicit and Go auto-addresses it). Its result carries the same boundary
// marshaling as a foreign function result (e.g. a (T, error) method → Result).
func (c *checker) synthForeignMethodCall(ft *ffi.ForeignType, e *surface.MethodCall) types.Type {
	sig, ok := ft.Methods[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "type %s has no method %q", ft.Name, e.Name)
		return c.fresh()
	}
	// An opaque method imported but uncallable (a part has no rei form,
	// FFI.md): surface the precise reason rather than "no method".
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
