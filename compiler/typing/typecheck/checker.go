// Package typecheck is the static-semantics engine (TYPING.md): it builds the
// program signature Σ (pass 1), then bidirectionally checks each declaration
// (pass 2), decorating expressions with their types for code generation.
//
// M3 implements the core of §7 (S-Lit, S-Var, S-App, S-Block, the Sub bridge),
// §8 (Let/LetMut), and §11 (D-Fn) for monomorphic functions over base types,
// plus built-in operator typing. ADTs, records, generics, interfaces, patterns
// beyond simple binders, places, and exhaustiveness arrive in later milestones.
package typecheck

import (
	"slices"

	"rei.dev/iface"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/ffi"
	"rei.dev/compiler/typing/types"
	"rei.dev/surface"
)

// Info carries the results of checking that code generation consumes.
type Info struct {
	// Types is the resolved type of each checked expression.
	Types map[surface.Expr]types.Type
	// FnScheme is the signature of each top-level function, by name (Σ).
	FnScheme map[string]*types.Scheme
	// Cons resolves each constructor expression and constructor pattern to its
	// owning ADT and variant, so codegen can emit the right struct / type-switch
	// case (needed especially for contextual `.C`, whose owner comes from typing).
	Cons map[surface.Node]*ConRef
	// Pipes maps each `x |> f(…)` to its desugared application `f(x, …)`, so
	// codegen emits the call directly (ELABORATION.md).
	Pipes map[*surface.Pipe]surface.Expr
	// Apps maps each `f $ x` to its desugared application `f(x)`, so codegen emits
	// the call directly. `$` is low-precedence right-associative function
	// application (SYNTAX.md §8), typed and lowered through the ordinary Call path.
	Apps map[*surface.Binary]surface.Expr
	// Uses maps each `use p̄ <- f(ā)` to its desugared call `f(ā, |p̄| { rest })`
	// (SYNTAX.md §10), which codegen emits either directly or — for a recognized
	// Result/Option combinator — as an early return (CODEGEN.md §5).
	Uses map[*surface.UseStmt]*UseInfo
	// FFI maps an imported module name to its loaded Go package (FFI.md),
	// so codegen can emit the real call with boundary marshaling.
	FFI map[string]*ffi.Package
	// ReiModules maps an imported rei-module local name to its interface (the Go
	// binding plus exported schemes), so cross-module `mod.fn(…)` calls resolve and
	// codegen can emit the qualified Go call and its import.
	ReiModules map[string]*iface.Module
	// ReiTypeModules contains every surfaced rei module, including transitive
	// dependencies that are available types-only. Codegen uses it to import a
	// dependency type exposed through another module's public signature.
	ReiTypeModules map[string]*iface.Module
	// Idents records how each identifier expression resolved during checking
	// (local/parameter vs top-level function vs built-in). It exists for editor
	// tooling (the LSP semantic-token highlighter) so a use site can be classified
	// without re-deriving scope. Best-effort: only identifiers reached during a
	// successful-enough check appear here.
	Idents map[*surface.Ident]IdentInfo
	// CallTypeArgs records, for a generic call that instantiates a scheme (a
	// function reference, a generic method call, or a prelude combinator call), the
	// type each scheme variable was instantiated to, in scheme-variable order.
	// Codegen forces these (post-check) and may emit them as explicit Go type
	// arguments where Go's own inference would fail — e.g. a type parameter that
	// appears only inside a generic-interface-typed argument (an ADT, Option, or
	// Result), which Go cannot infer from the argument value.
	CallTypeArgs map[surface.Node][]types.Type
}

// IdentKind classifies how an identifier expression resolved (S-Var, TYPING.md §7).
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
	Call    surface.Expr // the desugared call f(ā, |p̄| { rest })
	Module  string       // recognized combinator module ("result"/"option"), or ""
	Fn      string       // recognized combinator name ("try"/"then"), or ""
	Pats    []surface.Pattern
	Rest    *surface.Block // the continuation block
	ArgExpr surface.Expr   // the first call argument (the scrutinee), for early-return
}

// ConRef is the resolved owner/variant of a constructor occurrence.
type ConRef struct {
	ADT     string
	Variant string
}

// LoadConfig is the explicit configuration the checker needs to resolve imports
// without reading any ambient process state. Dir is the absolute directory the Go
// FFI loader resolves import paths from (a project-local Go package is found
// relative to it); leave it empty only for a standalone check with no project
// context. The compiler never consults the process cwd.
type LoadConfig struct {
	Dir string // absolute directory FFI (go/packages) resolves Go imports from
	// Loader caches loaded Go packages across modules/checkers so packages.Load
	// runs once per (path, dir) instead of per import per module (REVIEW.md M4).
	// Optional: nil means each import is loaded uncached (one-off Check).
	Loader *ffi.Loader
}

// Check builds Σ and checks a standalone module, returning decorations and
// diagnostics. It is CheckModule with no rei-module dependencies and no project
// directory (FFI imports resolve from the default go/packages context).
func Check(m *surface.Module) (*Info, *diag.Bag) {
	info, _, bag := CheckModule(m, nil)
	return info, bag
}

// CheckModule checks m as one module of a project. reiDeps maps each rei-module
// import path (as written, unquoted) to that module's already-computed interface,
// so cross-module `mod.fn(…)` calls resolve; pass nil for a standalone module. It
// returns the decorations codegen consumes, the module's own exported interface,
// and diagnostics. FFI imports resolve from the default go/packages context; use
// CheckModuleConfig to supply the project directory explicitly.
func CheckModule(m *surface.Module, reiDeps map[string]*iface.Module) (*Info, *iface.Module, *diag.Bag) {
	return CheckModuleConfig(m, reiDeps, LoadConfig{})
}

// CheckModuleConfig is CheckModule with an explicit LoadConfig, so the driver can
// thread the project directory down to the FFI loader (a project-local Go package
// resolves relative to cfg.Dir, never the process cwd).
func CheckModuleConfig(m *surface.Module, reiDeps map[string]*iface.Module, cfg LoadConfig) (*Info, *iface.Module, *diag.Bag) {
	bag := &diag.Bag{}
	c := newChecker(bag, reiDeps)
	c.dir = cfg.Dir
	c.loader = cfg.Loader
	c.registerPrelude()     // built-in Option/Result before user declarations
	c.loadImports(m)        // surface Go packages and rei modules (FFI.md)
	c.collect(m)            // pass 1
	c.validateConstraints() // every interface is now registered; reject unknown where bounds
	c.validateDerives(m)    // derive(Ord) needs every field to be Ord (codegen comparator)
	c.check(m)              // pass 2
	return c.info, c.exportedIface(m), bag
}

func newChecker(bag *diag.Bag, reiDeps map[string]*iface.Module) *checker {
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
		derives:        map[string]map[string]bool{},
		imports:        map[string]*ffi.Package{},
		foreignTypes:   map[string]*ffi.ForeignType{},
		reiDeps:        reiDeps,
		reiModules:     map[string]*iface.Module{},
		shadowed:       map[surface.Node]bool{},
		info: &Info{
			Types:          map[surface.Expr]types.Type{},
			FnScheme:       map[string]*types.Scheme{},
			Cons:           map[surface.Node]*ConRef{},
			Pipes:          map[*surface.Pipe]surface.Expr{},
			Apps:           map[*surface.Binary]surface.Expr{},
			Uses:           map[*surface.UseStmt]*UseInfo{},
			FFI:            map[string]*ffi.Package{},
			ReiModules:     map[string]*iface.Module{},
			ReiTypeModules: map[string]*iface.Module{},
			Idents:         map[*surface.Ident]IdentInfo{},
			CallTypeArgs:   map[surface.Node][]types.Type{},
		},
	}
}

type binding struct {
	typ   types.Type
	mut   bool
	param bool // a function/method parameter (vs a let/match local)
}

type checker struct {
	bag             *diag.Bag
	dir             string                            // explicit FFI resolution directory (never the process cwd)
	loader          *ffi.Loader                       // FFI package cache (REVIEW.md M4); nil ⇒ uncached
	sigma           map[string]*types.Scheme          // top-level function schemes
	records         map[string]*recordDef             // record type definitions, by name
	adts            map[string]*adtDef                // ADT (sum type) definitions, by name
	aliases         map[string]*aliasInfo             // transparent type aliases (`using X<ā> = T`), by name
	aliasResolving  map[string]bool                   // alias names mid-resolution, for cycle detection
	reiAliases      map[string]*aliasDef              // imported alias's Go-qualified name -> its params + target
	ifaces          map[string]*ifaceDef              // interface definitions, by name
	methods         map[string]map[string]*methodInfo // ownerType -> method -> info
	derives         map[string]map[string]bool        // type -> derived capability
	imports         map[string]*ffi.Package           // imported module name -> Go package
	foreignTypes    map[string]*ffi.ForeignType       // qualified "pkg.T" -> surfaced Go named type
	reiDeps         map[string]*iface.Module          // import path -> dependency interface (project build)
	reiModules      map[string]*iface.Module          // local import name -> rei module interface
	siblings        map[string]bool                   // in-package sibling file stems: lenient type resolution in the interface pass (MODULES.md §4)
	info            *Info
	shadowed        map[surface.Node]bool // decls reported as redeclarations; the first wins, the rest are not checked
	metaID          int
	scopes          []map[string]binding
	inParams        bool                        // binding a parameter scope: names bound now are parameters, not locals
	tvars           map[string]*types.Var       // type variables in scope while resolving a decl
	xi              map[*types.Var][]*types.Con // Ξ: declared constraints of the rigid vars in scope
	obligs          []obligation                // pending instantiation bound checks (§7, S-Var)
	exhaustObligs   []exhaustObligation         // pending exhaustiveness checks, drained after a body unifies (M3)
	pendingConstr   []pendingConstraint         // `where`/embed constraint names to validate after collect
	collected       bool                        // set once collect finishes: type references can then be resolved strictly
	pendingTypeRefs []pendingTypeRef            // unqualified nominal type refs seen during collect, checked once every type is known
}

// pendingTypeRef is an unqualified UpperIdent used as a type before collection
// finished (a forward or recursive reference). It is checked for existence after
// collect, when every declared type is known — so an unknown type is a clean
// source error rather than an invented nominal Con that crashes codegen.
type pendingTypeRef struct {
	name string
	pos  int
}

// exhaustObligation defers a match's exhaustiveness check until after the
// enclosing body's unification has completed (symmetric with obligation /
// dischargeObligations). Exhaustiveness is a property of the scrutinee's *solved*
// type — its constructor set — but the scrutinee's type may be an unsolved meta at
// the point the match is typed, pinned only by a later use (e.g. a subsequent arm,
// or an assignment further down the body). Checking eagerly against the meta would
// treat a finite ADT as an open/infinite type and miss real non-exhaustiveness;
// deferring lets the head resolve first (M3).
type exhaustObligation struct {
	e  *surface.MatchExpr
	st types.Type
}

// pendingConstraint records a resolved `where`/embed constraint reference whose
// name must denote a built-in capability or a known interface. It is validated
// after collect, once every interface (including imported ones) is registered —
// mirroring the deferred alias resolution.
type pendingConstraint struct {
	name string // the resolved (possibly Go-qualified) constraint name
	pos  int
}

// obligation records that a (possibly still-unsolved) type must satisfy a
// capability, discharged after a function body is fully checked.
type obligation struct {
	t   types.Type
	cap *types.Con
	pos int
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

// builtins is the minimal program-output prelude: print_int/print_string write a
// value to stdout (codegen lowers them to fmt.Println). They are distinct from
// the rei-flavored debug.* intrinsics (reiShow, to stderr); an identifier
// resolving here is classified IdentBuiltin (consumed by the LSP to color it as a
// standard-library symbol).
var builtins = map[string]*types.Scheme{
	"print_int":    types.Monotype(&types.Fn{Params: []types.Type{types.Int}, Result: types.Unit}),
	"print_string": types.Monotype(&types.Fn{Params: []types.Type{types.String}, Result: types.Unit}),
}

func (c *checker) fresh() *types.Meta { c.metaID++; return types.Fresh(c.metaID) }

// ---------------------------------------------------------------------------
// Pass 1 — collect Σ
// ---------------------------------------------------------------------------

func (c *checker) collect(m *surface.Module) {
	// Transparent aliases first: their names must be known before any type body,
	// signature, or impl resolves a reference to one. Their RHS is resolved lazily
	// (in resolveType), so referenced types need not be collected yet.
	for _, d := range m.Decls {
		if u, ok := d.(*surface.UsingDecl); ok {
			c.collectUsing(u)
		}
	}
	// Types and interfaces first, so signatures and impls can refer to them.
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *surface.TypeDecl:
			c.collectType(d)
			c.recordDerives(d)
		case *surface.InterfaceDecl:
			c.collectInterface(d)
		}
	}
	// With every type now collected, resolve each alias's RHS once (cycle-guarded)
	// so errors in an unused alias still surface.
	for _, d := range m.Decls {
		if u, ok := d.(*surface.UsingDecl); ok {
			if a, ok := c.aliases[u.Name]; ok {
				c.resolveAlias(u.Name, a, posOf(u))
			}
		}
	}
	// Impls next (they reference types and interfaces).
	for _, d := range m.Decls {
		if id, ok := d.(*surface.ImplDecl); ok {
			c.collectImpl(id)
		}
	}
	// Function signatures last.
	for _, d := range m.Decls {
		if fn, ok := d.(*surface.FnDecl); ok {
			c.collectFn(fn)
		}
	}
	// Value re-exports after signatures: a local target is now in Σ, and sibling /
	// imported modules were surfaced before collect ran.
	for _, d := range m.Decls {
		if u, ok := d.(*surface.UsingDecl); ok && u.Value != nil {
			c.collectValueReexport(u)
		}
	}
	// Every type is now collected: an unqualified nominal reference deferred during
	// collect (a forward or recursive ref) that still names no known type is a real
	// "unknown type" error. Later references (in bodies) are checked eagerly.
	for _, r := range c.pendingTypeRefs {
		if !c.knownTypeName(r.name) {
			c.bag.Errorf(r.pos, "unknown type %q", r.name)
		}
	}
	c.pendingTypeRefs = nil
	c.collected = true
}

func (c *checker) collectFn(fn *surface.FnDecl) {
	// Type variables are implicit: they are the lowerIdent names appearing in the
	// signature, in order of first appearance; the `where` clause only constrains
	// them (TYPING.md §11).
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
func (c *checker) signatureVars(fn *surface.FnDecl) (vars []*types.Var, byName map[string]*types.Var, bounds map[*types.Var][]*types.Con) {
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
			bounds[v] = append(bounds[v], c.resolveWhereConstraint(ct))
		}
	}
	return vars, byName, bounds
}

// collectTypeVars calls add for each lowerIdent type variable in t.
func collectTypeVars(t surface.Type, add func(string)) {
	switch t := t.(type) {
	case *surface.VarType:
		add(t.Name)
	case *surface.NamedType:
		for _, a := range t.Args {
			collectTypeVars(a, add)
		}
	case *surface.RefType:
		collectTypeVars(t.Elem, add)
	case *surface.FnType:
		for _, p := range t.Params {
			collectTypeVars(p, add)
		}
		collectTypeVars(t.Result, add)
	case *surface.TupleType:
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

func (c *checker) collectType(td *surface.TypeDecl) {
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
			whereCaps[b.Var] = append(whereCaps[b.Var], c.resolveWhereConstraint(ct))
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

	switch body := td.Body.(type) {
	case *surface.RecordBody:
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
	case *surface.SumBody:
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

// knownTypeName reports whether an unqualified UpperIdent names a type that exists:
// a base type, a declared record/ADT/alias/interface, or a built-in type
// constructor. An unknown name is a source error (caught here rather than as a
// codegen crash on the invented nominal Con).
func (c *checker) knownTypeName(name string) bool {
	if _, ok := types.LookupBase(name); ok {
		return true
	}
	if c.typeExists(name) || c.ifaces[name] != nil {
		return true
	}
	switch name {
	case "Option", "Result", "Slice", "Map", "Chan", "Error", "List":
		return true // built-in / prelude type constructors
	}
	return false
}

// collectUsing registers a transparent type alias `using Name = Type`. The RHS is
// stored unresolved and resolved on demand (resolveType / resolveAlias).
// aliasInfo is a declared transparent alias: its type parameters and (lazily
// resolved) target body, which references those parameters. A monomorphic alias
// has no parameters.
type aliasInfo struct {
	params []*types.Var
	byName map[string]*types.Var // parameter name -> Var, for resolving the body
	rhs    surface.Type          // unresolved body
	target types.Type            // resolved body (cached); references params
}

// aliasDef is the published view of an alias: its parameters and resolved target.
// `mod.Name<ā>` instantiates target by substituting the parameters with ā.
type aliasDef struct {
	params []*types.Var
	target types.Type
}

func (c *checker) collectUsing(u *surface.UsingDecl) {
	if u.Value != nil {
		return // a value re-export; resolved after function signatures (collectValueReexport)
	}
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

// collectValueReexport resolves a value re-export `using f = path::item` (MODULES.md
// §6): f becomes a top-level name whose scheme is the re-exported function's. It runs
// after function signatures so a local target is already in Σ; a sibling/imported
// target resolves through the surfaced module interface (its scheme qualified for this
// package, mirroring synthReiModuleCall).
func (c *checker) collectValueReexport(u *surface.UsingDecl) {
	sch := c.reexportScheme(u.Value)
	if sch == nil {
		c.bag.Errorf(posOf(u), "re-exported value in `using %s` is not a function or value in scope", u.Name)
		c.shadowed[u] = true
		return
	}
	if _, dup := c.sigma[u.Name]; dup {
		c.bag.Errorf(posOf(u), "%q is already declared", u.Name)
		c.shadowed[u] = true
		return
	}
	c.sigma[u.Name] = sch
	c.info.FnScheme[u.Name] = sch
}

// reexportScheme resolves the scheme of a value re-export's target — a local function
// (`item`) or a sibling/imported one (`mod::item`). Returns nil if it does not name a
// known function.
func (c *checker) reexportScheme(e surface.Expr) *types.Scheme {
	switch e := e.(type) {
	case *surface.Ident:
		return c.sigma[e.Name]
	case *surface.FieldAccess:
		if id, ok := e.Recv.(*surface.Ident); ok {
			if dep := c.reiModules[id.Name]; dep != nil {
				if sch, ok := dep.Funcs[e.Name]; ok {
					return newImporter(dep.LocalTypeNames(), dep.GoPkgName).scheme(sch)
				}
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Pass 2 — check declarations
// ---------------------------------------------------------------------------

func (c *checker) check(m *surface.Module) {
	for _, d := range m.Decls {
		if c.shadowed[d] {
			continue // a reported redeclaration; the first definition was checked in its place
		}
		switch d := d.(type) {
		case *surface.FnDecl:
			c.checkFn(d)
		case *surface.ImplDecl:
			c.checkImpl(d)
		case *surface.InterfaceDecl:
			c.checkInterfaceEmbeds(d)
		}
	}
}

func (c *checker) checkFn(fn *surface.FnDecl) {
	sch := c.sigma[fn.Name]
	ft := sch.Type.(*types.Fn)
	// Restore Ξ and the rigid type variables for the body.
	c.xi = sch.Bounds
	c.tvars = map[string]*types.Var{}
	for _, v := range sch.Vars {
		c.tvars[v.Name] = v
	}
	obligStart := len(c.obligs)
	exhaustStart := len(c.exhaustObligs)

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
	c.dischargeExhaustive(exhaustStart)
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
	for _, v := range slices.Backward(c.scopes) {
		if b, ok := v[name]; ok {
			return b, true
		}
	}
	return binding{}, false
}

// ---------------------------------------------------------------------------
// Statements
// ---------------------------------------------------------------------------

func (c *checker) threadStmt(s surface.Stmt) {
	switch s := s.(type) {
	case *surface.LetStmt:
		var t types.Type
		if s.Type != nil {
			t = c.resolveType(s.Type)
			c.checkExpr(s.Init, t)
		} else {
			t = c.synthExpr(s.Init)
		}
		c.bindPattern(s.Pat, t, s.Mut)
	case *surface.ExprStmt:
		c.synthExpr(s.X) // value discarded
	case *surface.AssignStmt:
		c.checkAssign(s)
	case *surface.UseStmt:
		start, _ := s.Span()
		c.bag.Errorf(start, "`use` is not yet supported (arrives in M10)")
	default:
		start, _ := s.Span()
		c.bag.Errorf(start, "unsupported statement")
	}
}

// bindPattern binds the names introduced by a pattern. M3 supports the simple
// binder and wildcard; richer patterns arrive with their milestones.
func (c *checker) bindPattern(p surface.Pattern, t types.Type, mut bool) {
	switch p := p.(type) {
	case *surface.BindPat:
		c.bind(p.Name, t, mut)
	case *surface.WildcardPat:
		// binds nothing
	default:
		// Tuple / constructor / list patterns in a `let` bind their sub-patterns
		// (mutability does not propagate through a destructuring bind in v1).
		c.checkPattern(p, t)
	}
}

// ---------------------------------------------------------------------------
// Expressions — synthesis (⇒) and checking (⇐)
// ---------------------------------------------------------------------------

func (c *checker) record(e surface.Expr, t types.Type) types.Type {
	c.info.Types[e] = t
	return t
}

func (c *checker) checkExpr(e surface.Expr, expected types.Type) {
	switch e := e.(type) {
	case *surface.Block:
		c.checkBlock(e, expected)
		return
	case *surface.MatchExpr:
		c.checkMatch(e, expected)
		return
	case *surface.IfExpr:
		c.checkIf(e, expected)
		return
	case *surface.Closure:
		c.checkClosure(e, expected)
		return
	case *surface.UnsafeExpr:
		// Transparent to its block, in checking mode too — so an `unsafe { None }`
		// in a checking position type-checks like the bare block would.
		c.checkBlock(e.Body, expected)
		c.record(e, c.info.Types[e.Body])
		return
	case *surface.SliceLit:
		if con, ok := types.Force(expected).(*types.Con); ok && con.Name == "Slice" && len(con.Args) == 1 {
			c.checkSliceLit(e, con.Args[0])
			return
		}
	case *surface.Literal:
		// A numeric literal adapts to any expected numeric width: Go emits int/float
		// literals as untyped constants, so `f(3)` targets an Int64 parameter
		// directly. Genuine (non-literal) width mismatches still fail to unify below.
		if c.numericLitFits(e, expected) {
			c.record(e, types.Force(expected))
			return
		}
	case *surface.Constructor:
		if e.Con.Leading { // contextual .C resolves its owner from `expected` (C-DotCon)
			c.checkConstructorDot(e, expected)
			return
		}
		if e.Con.Type == nil {
			if bc, ok := bareConstructors[e.Con.Name]; ok {
				if con, ok := types.Force(expected).(*types.Con); ok && con.Name == bc.adt {
					adt := c.adts[bc.adt]
					vd, _ := adt.variant(bc.variant)
					if e.HasParens || len(e.Args) > 0 || e.Fields != nil || len(vd.fields) == 0 {
						c.applyConstructor(e, adt, vd, con.Args)
						return
					}
				}
			}
		} else {
			key := c.adtKey(e.Con.Type)
			if adt, ok := c.adts[key]; ok {
				if vd, ok := adt.variant(e.Con.Name); ok {
					if con, ok := types.Force(expected).(*types.Con); ok && con.Name == adt.name {
						if e.HasParens || len(e.Args) > 0 || e.Fields != nil || len(vd.fields) == 0 {
							c.applyConstructor(e, adt, vd, con.Args)
							return
						}
					}
				}
			}
		}
	}
	got := c.synthExpr(e)
	if c.coercesToSharedRef(got, expected) || c.coercesToInterface(got, expected) {
		return
	}
	if err := types.Unify(expected, got); err != nil {
		start, _ := e.Span()
		c.bag.Errorf(start, "%s", err)
	}
}

func (c *checker) coercesToSharedRef(got, expected types.Type) bool {
	gRef, ok1 := types.Force(got).(*types.Ref)
	eRef, ok2 := types.Force(expected).(*types.Ref)
	if !ok1 || !ok2 || !gRef.Mut || eRef.Mut {
		return false
	}
	return types.Unify(eRef.Elem, gRef.Elem) == nil
}

// coercesToInterface reports whether a value of type `got` may be used where an
// interface type `expected` is wanted, with no extra lowering. Two admissible
// cases (each a no-op at the Go level):
//
//   - `expected` is Dynamic (Go `any`/`interface{}`): EVERY rei type coerces to
//     it, since in Go every value is assignable to `any` (Go auto-boxes). Dynamic
//     is the universal top of the FFI boundary (DYNAMICS §6). The reverse
//     (Dynamic → T) is NOT implicit — it still requires the checked `as<T>` hatch.
//   - `expected` is a rei interface that the concrete `got` implements (interface
//     subsumption) — a Go value implicitly converts to any interface it satisfies.
func (c *checker) coercesToInterface(got, expected types.Type) bool {
	exp, ok := types.Force(expected).(*types.Con)
	if !ok {
		return false
	}
	if exp.Name == "Dynamic" {
		// Dynamic is a top type: any resolved type coerces into it. An unsolved
		// metavariable (or a rigid type variable) is left to Unify so it can still be
		// constrained rather than silently absorbed.
		switch types.Force(got).(type) {
		case *types.Meta, *types.Var:
			return false
		}
		return true
	}
	// A foreign Go interface: structural satisfaction across the FFI (E-Iface).
	if ift := c.foreignTypes[exp.Name]; ift != nil && ift.IsInterface {
		return c.foreignSatisfies(got, ift)
	}
	if c.ifaces[exp.Name] == nil {
		return false
	}
	g, ok := types.Force(got).(*types.Con)
	if !ok || g.Name == exp.Name {
		return false // not concrete, or already the interface itself (let Unify decide)
	}
	return c.satisfies(got, exp)
}

func (c *checker) synthExpr(e surface.Expr) types.Type {
	switch e := e.(type) {
	case *surface.Literal:
		return c.record(e, litType(e))
	case *surface.Ident:
		return c.record(e, c.synthIdent(e))
	case *surface.Paren:
		return c.record(e, c.synthExpr(e.X))
	case *surface.Ascription:
		t := c.resolveType(e.Type)
		c.checkExpr(e.X, t)
		return c.record(e, t)
	case *surface.Downcast:
		// `as<T>(d)` recovers a concrete T from a Dynamic value, yielding Option<T>.
		c.checkExpr(e.X, types.Dynamic)
		t := c.resolveType(e.Type)
		return c.record(e, &types.Con{Name: "Option", Args: []types.Type{t}})
	case *surface.Call:
		return c.record(e, c.synthCall(e))
	case *surface.Binary:
		return c.record(e, c.synthBinary(e))
	case *surface.Unary:
		return c.record(e, c.synthUnary(e))
	case *surface.Block:
		return c.record(e, c.synthBlock(e))
	case *surface.FieldAccess:
		return c.record(e, c.synthField(e))
	case *surface.RecordLit:
		return c.record(e, c.synthRecordLit(e))
	case *surface.RecordUpd:
		return c.record(e, c.synthRecordUpd(e))
	case *surface.Constructor:
		return c.synthConstructor(e)
	case *surface.MatchExpr:
		return c.synthMatch(e)
	case *surface.IfExpr:
		return c.synthIf(e)
	case *surface.Pipe:
		return c.synthPipe(e)
	case *surface.MethodCall:
		return c.synthMethodCall(e)
	case *surface.Closure:
		return c.synthClosure(e)
	case *surface.TupleLit:
		return c.synthTuple(e)
	case *surface.TupleField:
		return c.synthTupleField(e)
	case *surface.SliceLit:
		return c.synthSliceLit(e)
	case *surface.Index:
		return c.synthIndex(e)
	case *surface.SliceExpr:
		return c.synthSlice(e)
	case *surface.UnsafeExpr:
		// `unsafe { … }` has no typing rule of its own: it is its block, evaluated
		// (the marker only relaxes the unsafe-operation restrictions). Type the body
		// and record the unsafe node at the block's type.
		return c.record(e, c.synthBlock(e.Body))
	default:
		start, _ := e.Span()
		c.bag.Errorf(start, "this expression form is not yet supported")
		return c.fresh()
	}
}

// synthField types `e.f` against a record type (TYPING.md §7, S-Field).
func (c *checker) synthField(e *surface.FieldAccess) types.Type {
	// `Type.member` where the receiver is a bare type name is a first-class static
	// member — a method or associated function as a function value (form A, the
	// receiver first). The parser builds the bare type as a `constructor`, so detect
	// it before synthesizing the receiver (which is not a value).
	if con, ok := e.Recv.(*surface.Constructor); ok && con.Con.Type == nil && !con.Con.Leading &&
		len(con.Args) == 0 && len(con.Fields) == 0 &&
		(c.records[con.Con.Name] != nil || c.adts[con.Con.Name] != nil) {
		return c.synthStaticMemberValue(con.Con.Name, e)
	}
	if e.Path {
		if id, ok := e.Recv.(*surface.Ident); ok {
			if dep := c.reiModules[id.Name]; dep != nil {
				if sch, ok := dep.Funcs[e.Name]; ok {
					qsch := newImporter(dep.LocalTypeNames(), dep.GoPkgName).scheme(sch)
					inst, targs := c.instantiateArgs(qsch, posOf(e))
					if len(targs) > 0 {
						c.info.CallTypeArgs[e] = targs
					}
					return inst
				}
				c.bag.Errorf(posOf(e), "module %q has no exported function %q", dep.GoPkgName, e.Name)
				return c.fresh()
			}
			if isModule(id.Name) {
				if sch, ok := c.moduleFn(id.Name, e.Name); ok {
					inst, targs := c.instantiateArgs(sch, posOf(e))
					if len(targs) > 0 {
						c.info.CallTypeArgs[e] = targs
					}
					return inst
				}
			}
			if pkg := c.imports[id.Name]; pkg != nil {
				if v, ok := pkg.Values[e.Name]; ok {
					return v.Type
				}
				c.bag.Errorf(posOf(e), "package %q has no exported value %q (or its type is unsupported)", pkg.Path, e.Name)
				return c.fresh()
			}
		}
	}
	// `pkg.name` where pkg is an imported Go package and name is a surfaced
	// constant or var is a foreign value reference, not a record field.
	if id, ok := e.Recv.(*surface.Ident); ok {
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
	// Look through a reference: field access auto-derefs (TYPING.md §10).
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
		if ft := c.foreignTypes[con.Name]; ft != nil && ft.IsStruct {
			if ff := foreignField(ft, e.Name); ff != nil {
				return ff.Type
			}
			start, _ := e.Span()
			c.bag.Errorf(start, "%s has no field %q", con.Name, e.Name)
			return c.fresh()
		}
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
	return types.Substitute(fd.typ, paramSubVars(def.params, con.Args))
}

func (c *checker) recordKey(tn surface.TypeName) string {
	if tn.Module != "" {
		if iface := c.reiModules[tn.Module]; iface != nil {
			return iface.GoPkgName + "." + tn.Name
		}
	}
	return tn.Name
}

// synthRecordLit types `T { f: e, … }` (TYPING.md §7, record literal).
func (c *checker) synthRecordLit(e *surface.RecordLit) types.Type {
	key := c.recordKey(e.Type)
	def, ok := c.records[key]
	if !ok {
		if ft := c.foreignStruct(e.Type); ft != nil {
			return c.synthForeignRecordLit(e, ft)
		}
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
func (c *checker) synthRecordUpd(e *surface.RecordUpd) types.Type {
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
	sub := paramSubVars(def.params, con.Args)
	for _, fi := range e.Fields {
		c.checkOneFieldInit(fi, def, sub)
	}
	return bt
}

func (c *checker) checkFieldInits(inits []*surface.FieldInit, def *recordDef, sub map[*types.Var]types.Type, e surface.Expr) {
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

func (c *checker) checkOneFieldInit(fi *surface.FieldInit, def *recordDef, sub map[*types.Var]types.Type) {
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
		if !c.coercesToSharedRef(b.typ, want) && !c.coercesToInterface(b.typ, want) {
			if err := types.Unify(want, b.typ); err != nil {
				start, _ := fi.Span()
				c.bag.Errorf(start, "%s", err)
			}
		}
	} else {
		start, _ := fi.Span()
		c.bag.Errorf(start, "undefined name %q in field shorthand", fi.Name)
	}
}

func (c *checker) synthIdent(e *surface.Ident) types.Type {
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
		t, args := c.instantiateArgs(sch, start)
		if len(args) > 0 {
			c.info.CallTypeArgs[e] = args
		}
		return t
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
// solved (TYPING.md §7, S-Var: Σ;Ξ ⊨ θQ).
func (c *checker) instantiate(sch *types.Scheme, pos int) types.Type {
	t, _ := c.instantiateArgs(sch, pos)
	return t
}

// instantiateArgs is instantiate that additionally returns the fresh meta chosen
// for each scheme variable, in scheme-variable order. The metas resolve as
// checking proceeds, so a caller can record them (Info.CallTypeArgs) for codegen
// to force and emit as explicit Go type arguments. The order matches the Go
// type-parameter order codegen emits from the same scheme (typeParams).
func (c *checker) instantiateArgs(sch *types.Scheme, pos int) (types.Type, []types.Type) {
	if len(sch.Vars) == 0 {
		return sch.Type, nil
	}
	sub := map[*types.Var]types.Type{}
	args := make([]types.Type, len(sch.Vars))
	for i, v := range sch.Vars {
		m := c.fresh()
		sub[v] = m
		args[i] = m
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
	return types.Substitute(sch.Type, sub), args
}

func (c *checker) synthCall(e *surface.Call) types.Type {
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
	c.checkArgs(e.Args, fn.Params, nil)
	return fn.Result
}

// checkArgs type-checks each positional argument against its corresponding
// parameter type, synthesizing any surplus arguments. Arity is reported by the
// caller (with a context-specific message), so a mismatched count still has its
// overlapping prefix checked. When sub is non-nil each parameter is instantiated
// through it, matching the lazy per-argument substitution the call sites used.
func (c *checker) checkArgs(args []surface.Expr, params []types.Type, sub map[*types.Var]types.Type) {
	for i, a := range args {
		if i >= len(params) {
			c.synthExpr(a)
			continue
		}
		p := params[i]
		if sub != nil {
			p = types.Substitute(p, sub)
		}
		c.checkExpr(a, p)
	}
}

// pipeDesugar rewrites `x |> rhs` into a plain application with x prepended
// (ELABORATION.md): `x |> f(ā) ⇝ f(x, ā)`, `x |> r.m(ā) ⇝ r.m(x, ā)`,
// `x |> f ⇝ f(x)`.
func pipeDesugar(p *surface.Pipe) surface.Expr {
	start, end := p.Span()
	prepend := func(args []surface.Expr) []surface.Expr {
		return append([]surface.Expr{p.Left}, args...)
	}
	switch r := p.Right.(type) {
	case *surface.Call:
		n := &surface.Call{Fn: r.Fn, Args: prepend(r.Args)}
		n.NewSpanInto(start, end)
		return n
	case *surface.MethodCall:
		n := &surface.MethodCall{Recv: r.Recv, Name: r.Name, Args: prepend(r.Args), Path: r.Path}
		n.NewSpanInto(start, end)
		return n
	case *surface.FieldAccess:
		// `x |> recv.name` (point-free) ⇝ `recv.name(x)`.
		n := &surface.MethodCall{Recv: r.Recv, Name: r.Name, Args: []surface.Expr{p.Left}, Path: r.Path}
		n.NewSpanInto(start, end)
		return n
	default:
		n := &surface.Call{Fn: r, Args: []surface.Expr{p.Left}}
		n.NewSpanInto(start, end)
		return n
	}
}

// synthPipe types `x |> f(ā)` as its desugaring `f(x, ā)`.
func (c *checker) synthPipe(p *surface.Pipe) types.Type {
	eff := pipeDesugar(p)
	c.info.Pipes[p] = eff
	return c.record(p, c.synthExpr(eff))
}

// ---------------------------------------------------------------------------
// Blocks (TYPING.md §8, S-Block) — value is the trailing expression
// ---------------------------------------------------------------------------

func (c *checker) checkBlock(b *surface.Block, expected types.Type) {
	c.pushScope()
	defer c.popScope()
	last := len(b.Stmts) - 1
	hasValue := b.HasValue
	for i, s := range b.Stmts {
		if u, ok := s.(*surface.UseStmt); ok {
			c.checkUseTail(u, b.Stmts[i+1:], hasValue, expected) // the use + its continuation is the block's value
			c.record(b, expected)
			return
		}
		if i == last && hasValue {
			c.checkExpr(s.(*surface.ExprStmt).X, expected)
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

func (c *checker) synthBlock(b *surface.Block) types.Type {
	c.pushScope()
	defer c.popScope()
	last := len(b.Stmts) - 1
	hasValue := b.HasValue
	var result types.Type = types.Unit
	for i, s := range b.Stmts {
		if u, ok := s.(*surface.UseStmt); ok {
			result = c.synthUseTail(u, b.Stmts[i+1:], hasValue)
			return c.record(b, result)
		}
		if i == last && hasValue {
			result = c.synthExpr(s.(*surface.ExprStmt).X)
		} else {
			c.threadStmt(s)
		}
	}
	return c.record(b, result)
}
