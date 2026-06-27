// Package sema is the static-semantics engine (STATICS.md): it builds the
// program signature Σ (pass 1), then bidirectionally checks each declaration
// (pass 2), decorating expressions with their types for code generation.
//
// M3 implements the core of §7 (S-Lit, S-Var, S-App, S-Block, the Sub bridge),
// §8 (Let/LetMut), and §11 (D-Fn) for monomorphic functions over base types,
// plus built-in operator typing. ADTs, records, generics, interfaces, patterns
// beyond simple binders, places, and exhaustiveness arrive in later milestones.
package sema

import (
	"rei.dev/ffi"
	"rei.dev/shared/diag"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/typesys"
)

// Info carries the results of checking that code generation consumes.
type Info struct {
	// Types is the resolved type of each checked expression.
	Types map[ast.Expr]types.Type
	// FnScheme is the signature of each top-level function, by name (Σ).
	FnScheme map[string]*types.Scheme
	// Records names the declared record types (so codegen emits a struct).
	Records map[string]bool
	// Cons resolves each constructor expression and constructor pattern to its
	// owning ADT and variant, so codegen can emit the right struct / type-switch
	// case (needed especially for contextual `.C`, whose owner comes from typing).
	Cons map[ast.Node]*ConRef
	// Pipes maps each `x |> f(…)` to its desugared application `f(x, …)`, so
	// codegen emits the call directly (DYNAMICS.md §1).
	Pipes map[*ast.Pipe]ast.Expr
	// Uses maps each `use p̄ <- f(ā)` to its desugared call `f(ā, |p̄| { rest })`
	// (GRAMMAR.md §10), which codegen emits either directly or — for a recognized
	// Result/Option combinator — as an early return (DYNAMICS.md §5).
	Uses map[*ast.UseStmt]*UseInfo
	// FFI maps an imported module name to its loaded Go package (DYNAMICS.md §6),
	// so codegen can emit the real call with boundary marshaling.
	FFI map[string]*ffi.Package
	// ForeignTypes maps a qualified Go type name ("pkg.T") to its surfaced
	// definition (method set + import path), so codegen can resolve method calls
	// on foreign values and import the defining package.
	ForeignTypes map[string]*ffi.ForeignType
	// ReiModules maps an imported rei-module local name to its interface (the Go
	// binding plus exported schemes), so cross-module `mod.fn(…)` calls resolve and
	// codegen can emit the qualified Go call and its import.
	ReiModules map[string]*ModuleIface
	// ReiTypeModules contains every surfaced rei module, including transitive
	// dependencies that are available types-only. Codegen uses it to import a
	// dependency type exposed through another module's public signature.
	ReiTypeModules map[string]*ModuleIface
	// TypeParamBounds gives each declared record/ADT's per-parameter capability
	// bounds (from its `where` clause), so codegen can lower them to Go type
	// constraints on the struct, the sealed interface, and the shared method
	// functions (cmp.Ordered / comparable / a user interface) rather than `any`.
	TypeParamBounds map[string][][]*types.Con
	// Idents records how each identifier expression resolved during checking
	// (local/parameter vs top-level function vs built-in). It exists for editor
	// tooling (the LSP semantic-token highlighter) so a use site can be classified
	// without re-deriving scope. Best-effort: only identifiers reached during a
	// successful-enough check appear here.
	Idents map[*ast.Ident]IdentInfo
}

// IdentKind classifies how an identifier expression resolved (S-Var, STATICS.md §7).
type IdentKind uint8

const (
	IdentUnknown IdentKind = iota
	IdentLocal             // a local binding introduced by `let`/`match`
	IdentParam             // a function or method parameter
	IdentFunc              // a top-level function (Σ)
	IdentBuiltin           // a temporary built-in value (print_int / print_string)
)

// IdentInfo is the resolution recorded for one identifier expression.
type IdentInfo struct {
	Kind IdentKind
	Mut  bool // for IdentLocal: whether the bound place is mutable (`let mut`)
}

// UseInfo is the elaboration of a `use` statement.
type UseInfo struct {
	Call    ast.Expr // the desugared call f(ā, |p̄| { rest })
	Module  string   // recognized combinator module ("result"/"option"), or ""
	Fn      string   // recognized combinator name ("try"/"then"), or ""
	Pats    []ast.Pattern
	Rest    *ast.Block // the continuation block
	ArgExpr ast.Expr   // the first call argument (the scrutinee), for early-return
}

// ConRef is the resolved owner/variant of a constructor occurrence.
type ConRef struct {
	ADT     string
	Variant string
}

// Check builds Σ and checks a standalone module, returning decorations and
// diagnostics. It is CheckModule with no rei-module dependencies.
func Check(m *ast.Module) (*Info, *diag.Bag) {
	info, _, bag := CheckModule(m, nil)
	return info, bag
}

// CheckModule checks m as one module of a project. reiDeps maps each rei-module
// import path (as written, unquoted) to that module's already-computed interface,
// so cross-module `mod.fn(…)` calls resolve; pass nil for a standalone module. It
// returns the decorations codegen consumes, the module's own exported interface,
// and diagnostics.
func CheckModule(m *ast.Module, reiDeps map[string]*ModuleIface) (*Info, *ModuleIface, *diag.Bag) {
	bag := &diag.Bag{}
	c := newChecker(bag, reiDeps)
	c.registerPrelude() // built-in Option/Result before user declarations
	c.loadImports(m)    // surface Go packages and rei modules (DYNAMICS.md §6)
	c.collect(m)        // pass 1
	c.check(m)          // pass 2
	return c.info, c.exportedIface(m), bag
}

func newChecker(bag *diag.Bag, reiDeps map[string]*ModuleIface) *checker {
	return &checker{
		bag:            bag,
		sigma:          map[string]*types.Scheme{},
		records:        map[string]*recordDef{},
		adts:           map[string]*adtDef{},
		aliases:        map[string]*aliasInfo{},
		aliasResolving: map[string]bool{},
		reiAliases:     map[string]*aliasDef{},
		ifaces:         map[string]*ifaceDef{},
		methods:        map[string]map[string]*methodInfo{},
		genericMethods: map[string]map[string]bool{},
		derives:        map[string]map[string]bool{},
		imports:        map[string]*ffi.Package{},
		foreignTypes:   map[string]*ffi.ForeignType{},
		reiDeps:        reiDeps,
		reiModules:     map[string]*ModuleIface{},
		shadowed:       map[ast.Node]bool{},
		info: &Info{
			Types:           map[ast.Expr]types.Type{},
			FnScheme:        map[string]*types.Scheme{},
			Records:         map[string]bool{},
			Cons:            map[ast.Node]*ConRef{},
			Pipes:           map[*ast.Pipe]ast.Expr{},
			Uses:            map[*ast.UseStmt]*UseInfo{},
			FFI:             map[string]*ffi.Package{},
			ForeignTypes:    map[string]*ffi.ForeignType{},
			ReiModules:      map[string]*ModuleIface{},
			ReiTypeModules:  map[string]*ModuleIface{},
			TypeParamBounds: map[string][][]*types.Con{},
			Idents:          map[*ast.Ident]IdentInfo{},
		},
	}
}

type binding struct {
	typ   types.Type
	mut   bool
	param bool // a function/method parameter (vs a let/match local)
}

type checker struct {
	bag            *diag.Bag
	sigma          map[string]*types.Scheme          // top-level function schemes
	records        map[string]*recordDef             // record type definitions, by name
	adts           map[string]*adtDef                // ADT (sum type) definitions, by name
	aliases        map[string]*aliasInfo             // transparent type aliases (`using X<ā> = T`), by name
	aliasResolving map[string]bool                   // alias names mid-resolution, for cycle detection
	reiAliases     map[string]*aliasDef              // imported alias's Go-qualified name -> its params + target
	ifaces         map[string]*ifaceDef              // interface definitions, by name
	methods        map[string]map[string]*methodInfo // ownerType -> method -> info
	genericMethods map[string]map[string]bool        // ownerType/iface -> method rejected as generic
	derives        map[string]map[string]bool        // type -> derived capability
	imports        map[string]*ffi.Package           // imported module name -> Go package
	foreignTypes   map[string]*ffi.ForeignType       // qualified "pkg.T" -> surfaced Go named type
	reiDeps        map[string]*ModuleIface           // import path -> dependency interface (project build)
	reiModules     map[string]*ModuleIface           // local import name -> rei module interface
	info           *Info
	shadowed       map[ast.Node]bool // decls reported as redeclarations; the first wins, the rest are not checked
	metaID         int
	scopes         []map[string]binding
	inParams       bool                        // binding a parameter scope: names bound now are parameters, not locals
	tvars          map[string]*types.Var       // type variables in scope while resolving a decl
	xi             map[*types.Var][]*types.Con // Ξ: declared constraints of the rigid vars in scope
	obligs         []obligation                // pending instantiation bound checks (§7, S-Var)
}

// obligation records that a (possibly still-unsolved) type must satisfy a
// capability, discharged after a function body is fully checked.
type obligation struct {
	t   types.Type
	cap *types.Con
	pos token.Pos
}

// adtDef is a declared sum type: its parameter variables and ordered variants.
type adtDef struct {
	name        string
	params      []*types.Var
	paramBounds [][]*types.Con  // declared constraints per parameter (from `where`)
	derives     map[string]bool // capabilities granted by `derive(…)` (part of the public surface)
	variants    []*variantDef
}

type variantDef struct {
	name       string
	fields     []types.Type // field types (positional order), referencing the adt's params
	fieldNames []string     // labels for a record-form variant; aligned with fields
	isRecord   bool         // declared in record form `C { f: T, … }`
}

func (a *adtDef) variant(name string) (*variantDef, bool) {
	for _, v := range a.variants {
		if v.name == name {
			return v, true
		}
	}
	return nil, false
}

// recordDef is a declared record type: its parameter variables and ordered fields.
type recordDef struct {
	name        string
	params      []*types.Var
	paramBounds [][]*types.Con  // declared constraints per parameter (from `where`)
	derives     map[string]bool // capabilities granted by `derive(…)` (part of the public surface)
	fields      []fieldDef
}

type fieldDef struct {
	name string
	typ  types.Type
}

func (r *recordDef) field(name string) (fieldDef, bool) {
	for _, f := range r.fields {
		if f.name == name {
			return f, true
		}
	}
	return fieldDef{}, false
}

// builtins is a temporary minimal prelude so M3 programs can produce output.
// It is replaced by the real hybrid prelude in M9.
var builtins = map[string]*types.Scheme{
	"print_int":    types.Monotype(&types.Fn{Params: []types.Type{types.Int}, Result: types.Unit}),
	"print_string": types.Monotype(&types.Fn{Params: []types.Type{types.String}, Result: types.Unit}),
}

// IsBuiltin reports whether name is a temporary built-in function (used by codegen).
func IsBuiltin(name string) bool { _, ok := builtins[name]; return ok }

func (c *checker) fresh() *types.Meta { c.metaID++; return types.Fresh(c.metaID) }

// ---------------------------------------------------------------------------
// Pass 1 — collect Σ
// ---------------------------------------------------------------------------

func (c *checker) collect(m *ast.Module) {
	// Transparent aliases first: their names must be known before any type body,
	// signature, or impl resolves a reference to one. Their RHS is resolved lazily
	// (in resolveType), so referenced types need not be collected yet.
	for _, d := range m.Decls {
		if u, ok := d.(*ast.UsingDecl); ok {
			c.collectUsing(u)
		}
	}
	// Types and interfaces first, so signatures and impls can refer to them.
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.TypeDecl:
			c.collectType(d)
			c.recordDerives(d)
		case *ast.InterfaceDecl:
			c.collectInterface(d)
		}
	}
	// With every type now collected, resolve each alias's RHS once (cycle-guarded)
	// so errors in an unused alias still surface.
	for _, d := range m.Decls {
		if u, ok := d.(*ast.UsingDecl); ok {
			if a, ok := c.aliases[u.Name]; ok {
				c.resolveAlias(u.Name, a, posOf(u))
			}
		}
	}
	// Impls next (they reference types and interfaces).
	for _, d := range m.Decls {
		if id, ok := d.(*ast.ImplDecl); ok {
			c.collectImpl(id)
		}
	}
	// Function signatures last.
	for _, d := range m.Decls {
		if fn, ok := d.(*ast.FnDecl); ok {
			c.collectFn(fn)
		}
	}
}

func (c *checker) collectFn(fn *ast.FnDecl) {
	// Type variables are implicit: they are the lowerIdent names appearing in the
	// signature, in order of first appearance; the `where` clause only constrains
	// them (STATICS.md §11).
	vars, byName, bounds := c.signatureVars(fn)
	c.tvars = byName
	c.xi = bounds
	defer func() { c.tvars = nil; c.xi = nil }()

	params := make([]types.Type, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = c.resolveType(p.Type) // WF-Con checks fire here against Ξ
	}
	result := c.resolveType(fn.Result)

	sch := &types.Scheme{Vars: vars, Bounds: varBounds(vars, bounds), Type: &types.Fn{Params: params, Result: result}}
	if _, dup := c.sigma[fn.Name]; dup {
		start, _ := fn.Span()
		c.bag.Errorf(start, "function %q is already declared", fn.Name)
		c.shadowed[fn] = true // the first declaration wins; do not overwrite Σ
		return
	}
	c.sigma[fn.Name] = sch
	c.info.FnScheme[fn.Name] = sch
}

// signatureVars gathers the rigid type variables of a function signature (param
// and result types), with their declared bounds from the `where` clause.
func (c *checker) signatureVars(fn *ast.FnDecl) (vars []*types.Var, byName map[string]*types.Var, bounds map[*types.Var][]*types.Con) {
	byName = map[string]*types.Var{}
	bounds = map[*types.Var][]*types.Con{}
	add := func(name string) {
		if _, seen := byName[name]; seen {
			return
		}
		v := &types.Var{Name: name}
		byName[name] = v
		vars = append(vars, v)
	}
	for _, p := range fn.Params {
		collectTypeVars(p.Type, add)
	}
	collectTypeVars(fn.Result, add)
	for _, b := range fn.Where {
		add(b.Var) // a `where` may be the only place a variable appears
	}
	// Resolve the constraint refs now that every variable is in scope, so a generic
	// bound like `where it: Iterator<a>` can reference its sibling `a`.
	c.tvars = byName
	for _, b := range fn.Where {
		v := byName[b.Var]
		for _, ct := range b.Constraints {
			bounds[v] = append(bounds[v], c.resolveConstraint(ct))
		}
	}
	return vars, byName, bounds
}

// collectTypeVars calls add for each lowerIdent type variable in t.
func collectTypeVars(t ast.Type, add func(string)) {
	switch t := t.(type) {
	case *ast.VarType:
		add(t.Name)
	case *ast.NamedType:
		for _, a := range t.Args {
			collectTypeVars(a, add)
		}
	case *ast.RefType:
		collectTypeVars(t.Elem, add)
	case *ast.FnType:
		for _, p := range t.Params {
			collectTypeVars(p, add)
		}
		collectTypeVars(t.Result, add)
	case *ast.TupleType:
		for _, e := range t.Elems {
			collectTypeVars(e, add)
		}
	}
}

func varBounds(vars []*types.Var, bounds map[*types.Var][]*types.Con) map[*types.Var][]*types.Con {
	out := map[*types.Var][]*types.Con{}
	for _, v := range vars {
		if b := bounds[v]; len(b) > 0 {
			out[v] = b
		}
	}
	return out
}

func (c *checker) collectType(td *ast.TypeDecl) {
	params := make([]*types.Var, len(td.Params))
	c.tvars = map[string]*types.Var{}
	c.xi = map[*types.Var][]*types.Con{}
	for i, p := range td.Params {
		v := &types.Var{Name: p}
		params[i] = v
		c.tvars[p] = v
	}
	// Resolve the constraint refs with every parameter already in scope, so a
	// generic bound (e.g. `where k: Keyed<v>`) can reference its siblings.
	whereCaps := map[string][]*types.Con{}
	for _, b := range td.Where {
		for _, ct := range b.Constraints {
			whereCaps[b.Var] = append(whereCaps[b.Var], c.resolveConstraint(ct))
		}
	}
	paramBounds := make([][]*types.Con, len(td.Params))
	for i, p := range td.Params {
		paramBounds[i] = whereCaps[p]
		if len(whereCaps[p]) > 0 {
			c.xi[params[i]] = whereCaps[p]
		}
	}
	defer func() { c.tvars = nil; c.xi = nil }()
	if len(td.Params) > 0 {
		c.info.TypeParamBounds[td.Name] = paramBounds
	}

	switch body := td.Body.(type) {
	case *ast.RecordBody:
		def := &recordDef{name: td.Name, params: params, paramBounds: paramBounds}
		for _, f := range body.Fields {
			def.fields = append(def.fields, fieldDef{name: f.Name, typ: c.resolveType(f.Type)})
		}
		if c.typeExists(td.Name) {
			start, _ := td.Span()
			c.bag.Errorf(start, "type %q is already declared", td.Name)
			c.shadowed[td] = true // the first declaration wins
			return
		}
		c.records[td.Name] = def
		c.info.Records[td.Name] = true
	case *ast.SumBody:
		def := &adtDef{name: td.Name, params: params, paramBounds: paramBounds}
		for _, v := range body.Variants {
			vd := &variantDef{name: v.Name, isRecord: v.IsRecord}
			for _, f := range v.Fields {
				vd.fields = append(vd.fields, c.resolveType(f.Type))
				vd.fieldNames = append(vd.fieldNames, f.Name)
			}
			if _, dup := def.variant(v.Name); dup {
				c.bag.Errorf(posOf(v), "duplicate variant %q in type %s", v.Name, td.Name)
			}
			def.variants = append(def.variants, vd)
		}
		if c.typeExists(td.Name) {
			start, _ := td.Span()
			c.bag.Errorf(start, "type %q is already declared", td.Name)
			c.shadowed[td] = true // the first declaration wins
			return
		}
		c.adts[td.Name] = def
	}
	// Type aliases are handled in a later milestone.
}

func (c *checker) typeExists(name string) bool {
	_, r := c.records[name]
	_, a := c.adts[name]
	_, al := c.aliases[name]
	return r || a || al
}

// collectUsing registers a transparent type alias `using Name = Type`. The RHS is
// stored unresolved and resolved on demand (resolveType / resolveAlias).
// aliasInfo is a declared transparent alias: its type parameters and (lazily
// resolved) target body, which references those parameters. A monomorphic alias
// has no parameters.
type aliasInfo struct {
	params []*types.Var
	byName map[string]*types.Var // parameter name -> Var, for resolving the body
	rhs    ast.Type              // unresolved body
	target types.Type            // resolved body (cached); references params
}

// aliasDef is the published view of an alias: its parameters and resolved target.
// `mod.Name<ā>` instantiates target by substituting the parameters with ā.
type aliasDef struct {
	params []*types.Var
	target types.Type
}

func (c *checker) collectUsing(u *ast.UsingDecl) {
	if _, ok := types.LookupBase(u.Name); ok {
		c.bag.Errorf(posOf(u), "cannot redefine built-in type %q", u.Name)
		c.shadowed[u] = true
		return
	}
	if c.typeExists(u.Name) {
		c.bag.Errorf(posOf(u), "type %q is already declared", u.Name)
		c.shadowed[u] = true
		return
	}
	params, byName := varsOf(u.Params)
	c.aliases[u.Name] = &aliasInfo{params: params, byName: byName, rhs: u.Type}
}

// resolveAlias resolves a transparent alias's RHS, guarding against cycles
// (`using A = B`, `using B = A`).
// resolveAlias resolves a transparent alias's body once (cached on the
// aliasInfo), with its type parameters in scope so the body can reference them,
// and guarding against cycles (`using A<a> = B<a>`, `using B<a> = A<a>`). A body
// that mentions a type variable that is not one of the alias's parameters is an
// error (a free variable has no meaning in a transparent alias).
func (c *checker) resolveAlias(name string, a *aliasInfo, pos token.Pos) types.Type {
	if a.target != nil {
		return a.target
	}
	if c.aliasResolving[name] {
		c.bag.Errorf(pos, "type alias %q is recursive", name)
		return c.fresh()
	}
	c.aliasResolving[name] = true
	defer delete(c.aliasResolving, name)

	savedTvars, savedXi := c.tvars, c.xi
	c.tvars, c.xi = a.byName, nil
	target := c.resolveType(a.rhs)
	c.tvars, c.xi = savedTvars, savedXi

	allowed := map[*types.Var]bool{}
	for _, v := range a.params {
		allowed[v] = true
	}
	types.Map(target, func(n types.Type) types.Type {
		if v, ok := n.(*types.Var); ok && !allowed[v] {
			c.bag.Errorf(pos, "type alias %q references undefined type variable %q", name, v.Name)
		}
		return n
	})
	a.target = target
	return target
}

// instantiateAlias expands an alias application `Name<ā>`: it substitutes the
// alias's parameters with the resolved arguments in its target. Arity is checked.
func (c *checker) instantiateAlias(name string, params []*types.Var, target types.Type, args []ast.Type, pos token.Pos) types.Type {
	if len(args) != len(params) {
		c.bag.Errorf(pos, "type alias %s expects %d type argument(s), found %d", name, len(params), len(args))
		return target
	}
	if len(params) == 0 {
		return target
	}
	sub := make(map[*types.Var]types.Type, len(params))
	for i, p := range params {
		sub[p] = c.resolveType(args[i])
	}
	return types.Substitute(target, sub)
}

func posOf(n ast.Node) token.Pos {
	p, _ := n.Span()
	return p
}

// resolveType converts a surface type to a semantic type. M3 covers base types,
// references, function types, and tuples; other named types pass through as a
// Con and unknown type variables become rigid Vars (fully handled in M6).
func (c *checker) resolveType(t ast.Type) types.Type {
	switch t := t.(type) {
	case *ast.NamedType:
		// A module-qualified type `mod.T` from an imported rei module resolves to
		// its Go-qualified name (e.g. "geom.Shape"), which the foreign type was
		// registered under in loadImports.
		if t.Module != "" {
			if iface := c.reiModules[t.Module]; iface != nil {
				name := iface.GoPkgName + "." + t.Name
				// A `pub using` alias is transparent: resolve `mod.Alias<ā>` to the
				// dependency's (already-qualified) target with its parameters
				// substituted.
				if ad, ok := c.reiAliases[name]; ok {
					return c.instantiateAlias(name, ad.params, ad.target, t.Args, posOf(t))
				}
				args := make([]types.Type, len(t.Args))
				for i, a := range t.Args {
					args[i] = c.resolveType(a)
				}
				c.checkConWF(name, args, posOf(t)) // WF-Con: enforce the imported type's own bounds
				return &types.Con{Name: name, Args: args}
			}
			// A Go-package-qualified named type (`time.Duration`): resolve to the
			// foreign type's Go-qualified name — the key it was registered under in
			// loadImports — so method calls and codegen resolve it. Without this the
			// package selector is dropped and the type reads as a bare local Con.
			if pkg := c.imports[t.Module]; pkg != nil {
				args := make([]types.Type, len(t.Args))
				for i, a := range t.Args {
					args[i] = c.resolveType(a)
				}
				return &types.Con{Name: pkg.Name + "." + t.Name, Args: args}
			}
			// The qualifier names a module that is not imported here. The type may be
			// reachable transitively (its value is usable), but naming it requires its
			// own import — mirroring Go's "undefined: <pkg>".
			c.bag.Errorf(posOf(t), "module %q is not imported; add `import` to name %s.%s", t.Module, t.Module, t.Name)
			return c.fresh()
		}
		if t.Module == "" {
			if len(t.Args) == 0 {
				if base, ok := types.LookupBase(t.Name); ok {
					return base
				}
			}
			// A transparent alias resolves to its target (with type arguments
			// substituted), so unification sees the underlying type rather than a
			// fresh nominal Con.
			if a, ok := c.aliases[t.Name]; ok {
				target := c.resolveAlias(t.Name, a, posOf(t))
				return c.instantiateAlias(t.Name, a.params, target, t.Args, posOf(t))
			}
		}
		args := make([]types.Type, len(t.Args))
		for i, a := range t.Args {
			args[i] = c.resolveType(a)
		}
		c.checkConWF(t.Name, args, posOf(t)) // WF-Con: discharge declared bounds
		return &types.Con{Name: t.Name, Args: args}
	case *ast.VarType:
		if v, ok := c.tvars[t.Name]; ok {
			return v
		}
		return &types.Var{Name: t.Name}
	case *ast.RefType:
		return &types.Ref{Mut: t.Mut, Elem: c.resolveType(t.Elem)}
	case *ast.FnType:
		params := make([]types.Type, len(t.Params))
		for i, p := range t.Params {
			params[i] = c.resolveType(p)
		}
		return &types.Fn{Params: params, Result: c.resolveType(t.Result)}
	case *ast.TupleType:
		elems := make([]types.Type, len(t.Elems))
		for i, e := range t.Elems {
			elems[i] = c.resolveType(e)
		}
		return &types.Tuple{Elems: elems}
	default:
		return c.fresh()
	}
}

// ---------------------------------------------------------------------------
// Pass 2 — check declarations
// ---------------------------------------------------------------------------

func (c *checker) check(m *ast.Module) {
	for _, d := range m.Decls {
		if c.shadowed[d] {
			continue // a reported redeclaration; the first definition was checked in its place
		}
		switch d := d.(type) {
		case *ast.FnDecl:
			c.checkFn(d)
		case *ast.ImplDecl:
			c.checkImpl(d)
		case *ast.InterfaceDecl:
			c.checkInterfaceEmbeds(d)
		}
	}
}

func (c *checker) checkFn(fn *ast.FnDecl) {
	sch := c.sigma[fn.Name]
	ft := sch.Type.(*types.Fn)
	// Restore Ξ and the rigid type variables for the body.
	c.xi = sch.Bounds
	c.tvars = map[string]*types.Var{}
	for _, v := range sch.Vars {
		c.tvars[v.Name] = v
	}
	obligStart := len(c.obligs)

	c.pushScope()
	c.bindParamScope(func() {
		// collectFn built sch from these same params, and a redeclared fn is
		// shadowed (skipped) rather than overwriting Σ, so the arities always match.
		for i, p := range fn.Params {
			c.bind(p.Name, ft.Params[i], false)
		}
	})
	c.checkExpr(fn.Body, ft.Result)
	c.popScope()

	c.dischargeObligations(obligStart)
	c.xi = nil
	c.tvars = nil
}

// dischargeObligations checks the bound obligations collected while typing a body
// (from call-site instantiations) now that unification has solved the metas.
func (c *checker) dischargeObligations(start int) {
	for _, o := range c.obligs[start:] {
		t := types.Force(o.t)
		if _, unsolved := t.(*types.Meta); unsolved {
			c.bag.Errorf(o.pos, "cannot infer a type satisfying %s here", o.cap)
			continue
		}
		if !c.entails(t, o.cap) {
			c.bag.Errorf(o.pos, "type %s does not satisfy %s", t, o.cap)
		}
	}
	c.obligs = c.obligs[:start]
}

// ---------------------------------------------------------------------------
// Scopes
// ---------------------------------------------------------------------------

func (c *checker) pushScope() { c.scopes = append(c.scopes, map[string]binding{}) }
func (c *checker) popScope()  { c.scopes = c.scopes[:len(c.scopes)-1] }

// bind introduces name into the innermost scope. While c.inParams is set (during
// function/method/closure parameter binding) the name is recorded as a parameter
// rather than a local, so editor tooling can color a parameter use-site as such.
func (c *checker) bind(name string, t types.Type, mut bool) {
	c.scopes[len(c.scopes)-1][name] = binding{typ: t, mut: mut, param: c.inParams}
}

// bindParamScope runs bindParams with c.inParams set, so every name bound inside
// (including the binders of a destructuring closure parameter) is a parameter.
func (c *checker) bindParamScope(bindParams func()) {
	saved := c.inParams
	c.inParams = true
	bindParams()
	c.inParams = saved
}

func (c *checker) lookup(name string) (binding, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if b, ok := c.scopes[i][name]; ok {
			return b, true
		}
	}
	return binding{}, false
}

// ---------------------------------------------------------------------------
// Statements
// ---------------------------------------------------------------------------

func (c *checker) threadStmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.LetStmt:
		var t types.Type
		if s.Type != nil {
			t = c.resolveType(s.Type)
			c.checkExpr(s.Init, t)
		} else {
			t = c.synthExpr(s.Init)
		}
		c.bindPattern(s.Pat, t, s.Mut)
	case *ast.ExprStmt:
		c.synthExpr(s.X) // value discarded
	case *ast.AssignStmt:
		c.checkAssign(s)
	case *ast.UseStmt:
		start, _ := s.Span()
		c.bag.Errorf(start, "`use` is not yet supported (arrives in M10)")
	default:
		start, _ := s.Span()
		c.bag.Errorf(start, "unsupported statement")
	}
}

// bindPattern binds the names introduced by a pattern. M3 supports the simple
// binder and wildcard; richer patterns arrive with their milestones.
func (c *checker) bindPattern(p ast.Pattern, t types.Type, mut bool) {
	switch p := p.(type) {
	case *ast.BindPat:
		c.bind(p.Name, t, mut)
	case *ast.WildcardPat:
		// binds nothing
	default:
		// Tuple / constructor / list patterns in a `let` bind their sub-patterns
		// (mutability does not propagate through a destructuring bind in v1).
		c.checkPattern(p, t)
	}
}

func (c *checker) checkAssign(s *ast.AssignStmt) {
	lt := c.synthExpr(s.LValue)
	mutable, isPlace := c.placeMut(s.LValue)
	start, _ := s.Span()
	if !isPlace {
		c.bag.Errorf(start, "the left-hand side of an assignment must be an assignable place")
	} else if !mutable {
		c.bag.Errorf(start, "cannot assign to an immutable location (declare the binding `let mut`, or assign through a `&mut`)")
	}
	c.checkExpr(s.Value, lt) // `lv op= e` is checked as `lv = lv op e` (DYNAMICS.md §1)
}

// placeMut reports whether lv denotes an l-value place and, if so, whether that
// place is mutable (STATICS.md §10). Mutability flows through field/index
// projections and is granted by deref of a &mut.
func (c *checker) placeMut(lv ast.Expr) (mutable, isPlace bool) {
	switch lv := lv.(type) {
	case *ast.Ident:
		if b, ok := c.lookup(lv.Name); ok {
			return b.mut, true // Pl-Var
		}
		return false, false
	case *ast.Paren:
		return c.placeMut(lv.X)
	case *ast.FieldAccess:
		return c.projMut(lv.Recv) // Pl-Fld (with auto-deref through a reference)
	case *ast.TupleField:
		return c.projMut(lv.Recv)
	case *ast.Index:
		return c.projMut(lv.Recv)
	case *ast.Unary:
		if lv.Op == token.STAR { // *lv: mutable iff ty(lv) = &mut τ (Pl-Deref)
			if ref, ok := types.Force(c.info.Types[lv.X]).(*types.Ref); ok {
				return ref.Mut, true
			}
			return false, true
		}
	}
	return false, false
}

// projMut gives the mutability of a projection's receiver, accounting for the
// implicit deref of a reference: a field/index reached through a &mut is mutable,
// through a shared & is not, and otherwise it inherits the receiver's mutability.
func (c *checker) projMut(recv ast.Expr) (mutable, isPlace bool) {
	if ref, ok := types.Force(c.info.Types[recv]).(*types.Ref); ok {
		return ref.Mut, true
	}
	return c.placeMut(recv)
}

// ---------------------------------------------------------------------------
// Expressions — synthesis (⇒) and checking (⇐)
// ---------------------------------------------------------------------------

func (c *checker) record(e ast.Expr, t types.Type) types.Type {
	c.info.Types[e] = t
	return t
}

func (c *checker) checkExpr(e ast.Expr, expected types.Type) {
	switch e := e.(type) {
	case *ast.Block:
		c.checkBlock(e, expected)
		return
	case *ast.MatchExpr:
		c.checkMatch(e, expected)
		return
	case *ast.IfExpr:
		c.checkIf(e, expected)
		return
	case *ast.Closure:
		c.checkClosure(e, expected)
		return
	case *ast.ListLit:
		if con, ok := types.Force(expected).(*types.Con); ok && con.Name == "List" && len(con.Args) == 1 {
			c.checkList(e, con.Args[0])
			return
		}
	case *ast.Literal:
		// A numeric literal adapts to any expected numeric width: Go emits int/float
		// literals as untyped constants, so `f(3)` targets an Int64 parameter
		// directly. Genuine (non-literal) width mismatches still fail to unify below.
		if numericLitFits(e, expected) {
			c.record(e, types.Force(expected))
			return
		}
	case *ast.Constructor:
		if e.Con.Leading { // contextual .C resolves its owner from `expected` (C-DotCon)
			c.checkConstructorDot(e, expected)
			return
		}
	}
	got := c.synthExpr(e)
	if c.coercesToInterface(got, expected) {
		return // a concrete value used where an interface it implements is expected
	}
	if err := types.Unify(expected, got); err != nil {
		start, _ := e.Span()
		c.bag.Errorf(start, "%s", err)
	}
}

// coercesToInterface reports whether a value of type `got` may be used where an
// interface type `expected` is wanted: `got` is a concrete type that implements
// the interface at the same instantiation (interface subsumption). The lowering
// needs nothing extra — a Go value implicitly converts to any interface it
// satisfies — so this is purely an admissibility check.
func (c *checker) coercesToInterface(got, expected types.Type) bool {
	exp, ok := types.Force(expected).(*types.Con)
	if !ok || c.ifaces[exp.Name] == nil {
		return false
	}
	g, ok := types.Force(got).(*types.Con)
	if !ok || g.Name == exp.Name {
		return false // not concrete, or already the interface itself (let Unify decide)
	}
	return c.satisfies(got, exp)
}

func (c *checker) synthExpr(e ast.Expr) types.Type {
	switch e := e.(type) {
	case *ast.Literal:
		return c.record(e, litType(e))
	case *ast.Ident:
		return c.record(e, c.synthIdent(e))
	case *ast.Paren:
		return c.record(e, c.synthExpr(e.X))
	case *ast.Ascription:
		t := c.resolveType(e.Type)
		c.checkExpr(e.X, t)
		return c.record(e, t)
	case *ast.Downcast:
		// `as<T>(d)` recovers a concrete T from a Dynamic value, yielding Option<T>.
		c.checkExpr(e.X, types.Dynamic)
		t := c.resolveType(e.Type)
		return c.record(e, &types.Con{Name: "Option", Args: []types.Type{t}})
	case *ast.Call:
		return c.record(e, c.synthCall(e))
	case *ast.Binary:
		return c.record(e, c.synthBinary(e))
	case *ast.Unary:
		return c.record(e, c.synthUnary(e))
	case *ast.Block:
		return c.record(e, c.synthBlock(e))
	case *ast.FieldAccess:
		return c.record(e, c.synthField(e))
	case *ast.RecordLit:
		return c.record(e, c.synthRecordLit(e))
	case *ast.RecordUpd:
		return c.record(e, c.synthRecordUpd(e))
	case *ast.Constructor:
		return c.synthConstructor(e)
	case *ast.MatchExpr:
		return c.synthMatch(e)
	case *ast.IfExpr:
		return c.synthIf(e)
	case *ast.Pipe:
		return c.synthPipe(e)
	case *ast.MethodCall:
		return c.synthMethodCall(e)
	case *ast.Closure:
		return c.synthClosure(e)
	case *ast.TupleLit:
		return c.synthTuple(e)
	case *ast.TupleField:
		return c.synthTupleField(e)
	case *ast.ListLit:
		return c.synthList(e)
	case *ast.Index:
		return c.synthIndex(e)
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "this expression form is not yet supported")
		return c.fresh()
	}
}

// synthField types `e.f` against a record type (STATICS.md §7, S-Field).
func (c *checker) synthField(e *ast.FieldAccess) types.Type {
	// `pkg.name` where pkg is an imported Go package and name is a surfaced
	// constant or var is a foreign value reference, not a record field.
	if id, ok := e.Recv.(*ast.Ident); ok {
		if _, bound := c.lookup(id.Name); !bound {
			if pkg := c.imports[id.Name]; pkg != nil {
				if v, ok := pkg.Values[e.Name]; ok {
					return v.Type
				}
				c.bag.Errorf(posOf(e), "package %q has no exported value %q (or its type is unsupported)", pkg.Path, e.Name)
				return c.fresh()
			}
		}
	}
	rt := types.Force(c.synthExpr(e.Recv))
	// Look through a reference: field access auto-derefs (STATICS.md §10).
	if ref, ok := rt.(*types.Ref); ok {
		rt = types.Force(ref.Elem)
	}
	con, ok := rt.(*types.Con)
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "cannot access field %q on non-record type %s", e.Name, rt)
		return c.fresh()
	}
	def, ok := c.records[con.Name]
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "type %s has no fields", con.Name)
		return c.fresh()
	}
	fd, ok := def.field(e.Name)
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "record %s has no field %q", con.Name, e.Name)
		return c.fresh()
	}
	return types.Substitute(fd.typ, paramSub(def, con.Args))
}

// paramSub maps a record's parameter variables to the concrete arguments of a
// particular instance, for field-type substitution.
func paramSub(def *recordDef, args []types.Type) map[*types.Var]types.Type {
	sub := map[*types.Var]types.Type{}
	for i, v := range def.params {
		if i < len(args) {
			sub[v] = args[i]
		}
	}
	return sub
}

func (c *checker) recordKey(tn ast.TypeName) string {
	if tn.Module != "" {
		if iface := c.reiModules[tn.Module]; iface != nil {
			return iface.GoPkgName + "." + tn.Name
		}
	}
	return tn.Name
}

// synthRecordLit types `T { f: e, … }` (STATICS.md §7, record literal).
func (c *checker) synthRecordLit(e *ast.RecordLit) types.Type {
	key := c.recordKey(e.Type)
	def, ok := c.records[key]
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "unknown record type %q", key)
		return c.fresh()
	}
	// Fresh instance: each parameter becomes a metavariable solved by the fields.
	args := make([]types.Type, len(def.params))
	sub := map[*types.Var]types.Type{}
	for i, v := range def.params {
		m := c.fresh()
		args[i] = m
		sub[v] = m
	}
	c.checkFieldInits(e.Fields, def, sub, e)
	return &types.Con{Name: def.name, Args: args}
}

// synthRecordUpd types `{ ..base, f: e, … }`; the type is the base's type.
func (c *checker) synthRecordUpd(e *ast.RecordUpd) types.Type {
	bt := types.Force(c.synthExpr(e.Base))
	con, ok := bt.(*types.Con)
	if !ok {
		start, _ := e.Base.Span()
		c.bag.Errorf(start, "record update requires a record, found %s", bt)
		return bt
	}
	def, ok := c.records[con.Name]
	if !ok {
		start, _ := e.Span()
		c.bag.Errorf(start, "type %s is not a record", con.Name)
		return bt
	}
	sub := paramSub(def, con.Args)
	for _, fi := range e.Fields {
		c.checkOneFieldInit(fi, def, sub)
	}
	return bt
}

func (c *checker) checkFieldInits(inits []*ast.FieldInit, def *recordDef, sub map[*types.Var]types.Type, e ast.Expr) {
	seen := map[string]bool{}
	for _, fi := range inits {
		seen[fi.Name] = true
		c.checkOneFieldInit(fi, def, sub)
	}
	for _, f := range def.fields {
		if !seen[f.name] {
			start, _ := e.Span()
			c.bag.Errorf(start, "missing field %q in %s literal", f.name, def.name)
		}
	}
}

func (c *checker) checkOneFieldInit(fi *ast.FieldInit, def *recordDef, sub map[*types.Var]types.Type) {
	fd, ok := def.field(fi.Name)
	if !ok {
		start, _ := fi.Span()
		c.bag.Errorf(start, "record %s has no field %q", def.name, fi.Name)
		return
	}
	want := types.Substitute(fd.typ, sub)
	if fi.Value != nil {
		c.checkExpr(fi.Value, want)
		return
	}
	// Field-punning shorthand `{ x }` ≡ `{ x: x }`.
	if b, found := c.lookup(fi.Name); found {
		if err := types.Unify(want, b.typ); err != nil {
			start, _ := fi.Span()
			c.bag.Errorf(start, "%s", err)
		}
	} else {
		start, _ := fi.Span()
		c.bag.Errorf(start, "undefined name %q in field shorthand", fi.Name)
	}
}

func (c *checker) synthIdent(e *ast.Ident) types.Type {
	if b, ok := c.lookup(e.Name); ok {
		kind := IdentLocal
		if b.param {
			kind = IdentParam
		}
		c.info.Idents[e] = IdentInfo{Kind: kind, Mut: b.mut}
		return b.typ
	}
	start, _ := e.Span()
	if sch, ok := c.sigma[e.Name]; ok {
		c.info.Idents[e] = IdentInfo{Kind: IdentFunc}
		return c.instantiate(sch, start)
	}
	if sch, ok := builtins[e.Name]; ok {
		c.info.Idents[e] = IdentInfo{Kind: IdentBuiltin}
		return c.instantiate(sch, start)
	}
	c.bag.Errorf(start, "undefined name %q", e.Name)
	return c.fresh()
}

// instantiate replaces a scheme's quantified variables with fresh metas and
// records each variable's bound as an obligation to discharge once the metas are
// solved (STATICS.md §7, S-Var: Σ;Ξ ⊨ θQ).
func (c *checker) instantiate(sch *types.Scheme, pos token.Pos) types.Type {
	if len(sch.Vars) == 0 {
		return sch.Type
	}
	sub := map[*types.Var]types.Type{}
	for _, v := range sch.Vars {
		sub[v] = c.fresh()
	}
	for v, caps := range sch.Bounds {
		m := sub[v]
		for _, cap := range caps {
			// A constraint may mention sibling variables (e.g. Iterator<a>); carry the
			// instantiation into it so the obligation is checked at the right args.
			cc := types.Substitute(cap, sub).(*types.Con)
			c.obligs = append(c.obligs, obligation{t: m, cap: cc, pos: pos})
		}
	}
	return types.Substitute(sch.Type, sub)
}

func (c *checker) synthCall(e *ast.Call) types.Type {
	ft := types.Force(c.synthExpr(e.Fn))
	fn, ok := ft.(*types.Fn)
	if !ok {
		start, _ := e.Fn.Span()
		c.bag.Errorf(start, "this value is not callable (type %s)", ft)
		return c.fresh()
	}
	if len(e.Args) != len(fn.Params) {
		start, _ := e.Span()
		c.bag.Errorf(start, "wrong number of arguments: expected %d, found %d", len(fn.Params), len(e.Args))
	}
	for i, arg := range e.Args {
		if i < len(fn.Params) {
			c.checkExpr(arg, fn.Params[i])
		} else {
			c.synthExpr(arg)
		}
	}
	return fn.Result
}

// pipeDesugar rewrites `x |> rhs` into a plain application with x prepended
// (DYNAMICS.md §1): `x |> f(ā) ⇝ f(x, ā)`, `x |> r.m(ā) ⇝ r.m(x, ā)`,
// `x |> f ⇝ f(x)`.
func pipeDesugar(p *ast.Pipe) ast.Expr {
	start, end := p.Span()
	prepend := func(args []ast.Expr) []ast.Expr {
		return append([]ast.Expr{p.Left}, args...)
	}
	switch r := p.Right.(type) {
	case *ast.Call:
		n := &ast.Call{Fn: r.Fn, Args: prepend(r.Args)}
		n.NewSpanInto(start, end)
		return n
	case *ast.MethodCall:
		n := &ast.MethodCall{Recv: r.Recv, Name: r.Name, Args: prepend(r.Args)}
		n.NewSpanInto(start, end)
		return n
	case *ast.FieldAccess:
		// `x |> recv.name` (point-free) ⇝ `recv.name(x)`.
		n := &ast.MethodCall{Recv: r.Recv, Name: r.Name, Args: []ast.Expr{p.Left}}
		n.NewSpanInto(start, end)
		return n
	default:
		n := &ast.Call{Fn: r, Args: []ast.Expr{p.Left}}
		n.NewSpanInto(start, end)
		return n
	}
}

// synthPipe types `x |> f(ā)` as its desugaring `f(x, ā)`.
func (c *checker) synthPipe(p *ast.Pipe) types.Type {
	eff := pipeDesugar(p)
	c.info.Pipes[p] = eff
	return c.record(p, c.synthExpr(eff))
}

func (c *checker) synthBinary(e *ast.Binary) types.Type {
	switch e.Op {
	case token.PLUS, token.MINUS, token.STAR, token.SLASH, token.PERCENT:
		lt := c.synthExpr(e.Left)
		c.checkExpr(e.Right, lt)
		c.requireNumeric(e, lt)
		return lt
	case token.AMP, token.PIPE, token.CARET, token.SHL, token.SHR:
		c.checkExpr(e.Left, types.Int)
		c.checkExpr(e.Right, types.Int)
		return types.Int
	case token.EQ, token.NEQ, token.LT, token.GT, token.LE, token.GE:
		lt := c.synthExpr(e.Left)
		c.checkExpr(e.Right, lt)
		return types.Bool
	case token.ANDAND, token.OROR:
		c.checkExpr(e.Left, types.Bool)
		c.checkExpr(e.Right, types.Bool)
		return types.Bool
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "unsupported binary operator %s", e.Op)
		return c.fresh()
	}
}

func (c *checker) requireNumeric(e ast.Expr, t types.Type) {
	if con, ok := types.Force(t).(*types.Con); ok && (con.Name == "Int" || con.Name == "Float") {
		return
	}
	if _, ok := types.Force(t).(*types.Meta); ok {
		return // unconstrained; let a later use pin it
	}
	start, _ := e.Span()
	c.bag.Errorf(start, "arithmetic requires Int or Float, found %s", types.Force(t))
}

func (c *checker) synthUnary(e *ast.Unary) types.Type {
	switch e.Op {
	case token.MINUS:
		t := c.synthExpr(e.X)
		c.requireNumeric(e, t)
		return t
	case token.BANG:
		c.checkExpr(e.X, types.Bool)
		return types.Bool
	case token.STAR: // deref
		t := types.Force(c.synthExpr(e.X))
		if ref, ok := t.(*types.Ref); ok {
			return ref.Elem
		}
		start, _ := e.Span()
		c.bag.Errorf(start, "cannot dereference a non-reference (type %s)", t)
		return c.fresh()
	case token.AMP:
		et := c.synthExpr(e.X)
		if e.Mut { // &mut requires a mutable place (S-RefMut)
			mutable, isPlace := c.placeMut(e.X)
			if !isPlace || !mutable {
				start, _ := e.Span()
				c.bag.Errorf(start, "`&mut` requires a mutable place (a `let mut` binding or a field/deref of one)")
			}
		}
		return &types.Ref{Mut: e.Mut, Elem: et}
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "unsupported unary operator %s", e.Op)
		return c.fresh()
	}
}

// ---------------------------------------------------------------------------
// Blocks (STATICS.md §8, S-Block) — value is the trailing expression
// ---------------------------------------------------------------------------

func (c *checker) checkBlock(b *ast.Block, expected types.Type) {
	c.pushScope()
	defer c.popScope()
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	for i, s := range b.Stmts {
		if u, ok := s.(*ast.UseStmt); ok {
			c.checkUseTail(u, b.Stmts[i+1:], expected) // the use + its continuation is the block's value
			c.record(b, expected)
			return
		}
		if i == last && hasValue {
			c.checkExpr(s.(*ast.ExprStmt).X, expected)
		} else {
			c.threadStmt(s)
		}
	}
	if !hasValue {
		if err := types.Unify(expected, types.Unit); err != nil {
			start, _ := b.Span()
			c.bag.Errorf(start, "block with no final expression has type Unit, but %s was expected", expected)
		}
	}
	c.record(b, expected)
}

func (c *checker) synthBlock(b *ast.Block) types.Type {
	c.pushScope()
	defer c.popScope()
	last := len(b.Stmts) - 1
	hasValue := last >= 0 && isExprStmt(b.Stmts[last])
	var result types.Type = types.Unit
	for i, s := range b.Stmts {
		if u, ok := s.(*ast.UseStmt); ok {
			result = c.synthUseTail(u, b.Stmts[i+1:])
			return c.record(b, result)
		}
		if i == last && hasValue {
			result = c.synthExpr(s.(*ast.ExprStmt).X)
		} else {
			c.threadStmt(s)
		}
	}
	return c.record(b, result)
}

func isExprStmt(s ast.Stmt) bool {
	_, ok := s.(*ast.ExprStmt)
	return ok
}

// numericLitFits reports whether a numeric literal can directly take the expected
// base numeric type. Go renders int/float literals as untyped constants, so a
// literal is valid at any same-class width without an explicit conversion.
func numericLitFits(l *ast.Literal, expected types.Type) bool {
	switch l.Kind {
	case token.INT:
		return types.IsIntegral(expected)
	case token.FLOAT:
		return types.IsFloating(expected)
	}
	return false
}

func litType(l *ast.Literal) types.Type {
	switch l.Kind {
	case token.INT:
		return types.Int
	case token.FLOAT:
		return types.Float
	case token.STRING:
		return types.String
	case token.BYTE:
		return types.Byte
	case token.TRUE, token.FALSE:
		return types.Bool
	default:
		return types.Unit // ()
	}
}
