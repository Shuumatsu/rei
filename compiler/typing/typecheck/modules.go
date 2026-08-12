package typecheck

import (
	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/typing/types"
)

// Cross-module references (the rei side of the module system): a rei `import` of
// another rei module surfaces that module's `pub` functions, and `mod.fn(ā)` is
// then a cross-module call resolved against the surfaced schemes — the rei-typed
// analogue of the FFI path in imports.go.

// ModuleIface is the complete `pub` surface of a compiled rei module together
// with the Go binding the driver assigns it. It is the single canonical model of
// a module's interface: it is produced once (exportedIface) and consumed once
// (loadImports), identically whether a dependency is an in-process sibling or an
// external library reconstructed from its `.d.rei`. The `.d.rei` codec
// (EmitDRei/LoadDRei) is a pure, total isomorphism on this struct, so the
// serialized and in-memory interfaces are equal by construction — there is no
// second, lossy projection that could drift from this one.
//
// Funcs/ADTs/Records/Interfaces/Methods are everything a dependent module needs
// to type-check against; GoImportPath/GoPkgName let codegen qualify cross-module
// references and emit the right Go import.
type ModuleIface struct {
	GoImportPath string                            // e.g. "reimain/mathx"
	GoPkgName    string                            // e.g. "mathx" (the Go selector); a sibling file's stem when SamePackage
	SamePackage  bool                              // an in-package sibling file: codegen emits a same-package ref (no import) — MODULES.md §4
	Funcs        map[string]*types.Scheme          // exported function name -> scheme (with bounds)
	ADTs         map[string]*adtDef                // exported sum type -> definition (by bare name)
	Records      map[string]*recordDef             // exported record type -> definition (by bare name)
	Interfaces   map[string]*ifaceDef              // exported interface -> definition (by bare name)
	Methods      map[string]map[string]*methodInfo // exported type -> its method set (from impl blocks)
	Aliases      map[string]*aliasDef              // exported `pub using` alias -> its params + resolved target
	Deps         []string                          // Go import paths of the rei modules this one depends on
}

// newModuleIface allocates an interface with every map initialized, so producers
// (exportedIface) and the loader (LoadDRei) start from the same empty shape.
func newModuleIface() *ModuleIface {
	return &ModuleIface{
		Funcs:      map[string]*types.Scheme{},
		ADTs:       map[string]*adtDef{},
		Records:    map[string]*recordDef{},
		Interfaces: map[string]*ifaceDef{},
		Methods:    map[string]map[string]*methodInfo{},
		Aliases:    map[string]*aliasDef{},
	}
}

// exportedIface gathers a checked module's entire `pub` surface — functions,
// sum/record types (with their parameter bounds and derived capabilities),
// interfaces, and the methods defined on exported types — into its interface.
// The Go binding fields are filled by the driver after checking.
func (c *checker) exportedIface(m *ast.Module) *ModuleIface {
	iface := newModuleIface()
	exported := map[string]bool{} // exported sum/record type names, to gate their methods
	// ownerSub records, per exported owner type, the old→new parameter substitution
	// the clone used, so the owner's methods are cloned with the SAME renaming and
	// their references to the owner's parameters keep lining up (paramSubVars).
	ownerSub := map[string]map[*types.Var]types.Type{}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *ast.FnDecl:
			if d.Pub {
				if sch, ok := c.sigma[d.Name]; ok {
					iface.Funcs[d.Name] = sch
				}
			}
		case *ast.TypeDecl:
			if d.Pub {
				// Deep-copy every published def so the ModuleIface is an immutable
				// snapshot, independent of the producing checker's own (still-mutable)
				// definition tables (M2). Consumers also clone on import; cloning on
				// both sides makes the published surface read-only by construction.
				if a, ok := c.adts[d.Name]; ok {
					cl, sub := cloneADTSub(a)
					iface.ADTs[d.Name] = cl
					ownerSub[d.Name] = sub
					exported[d.Name] = true
				}
				if r, ok := c.records[d.Name]; ok {
					cl, sub := cloneRecordSub(r)
					iface.Records[d.Name] = cl
					ownerSub[d.Name] = sub
					exported[d.Name] = true
				}
			}
		case *ast.InterfaceDecl:
			if d.Pub {
				if def, ok := c.ifaces[d.Name]; ok {
					iface.Interfaces[d.Name] = cloneIface(def)
				}
			}
		case *ast.UsingDecl:
			if d.Pub {
				if d.Value != nil {
					if sch, ok := c.sigma[d.Name]; ok {
						iface.Funcs[d.Name] = sch // a value re-export joins the external API as a function
					}
				} else if a, ok := c.aliases[d.Name]; ok && a.target != nil {
					iface.Aliases[d.Name] = cloneAlias(&aliasDef{params: a.params, target: a.target})
				}
			}
		}
	}
	// Methods of exported types are part of the surface (`value.method(…)` and
	// structural satisfaction). A method on a non-exported type is unreachable
	// across the boundary, since the receiver type itself cannot be named. Each
	// owner's methods are cloned with the same parameter renaming as the owner type.
	for owner, ms := range c.methods {
		if exported[owner] {
			iface.Methods[owner] = cloneMethods(ms, ownerSub[owner])
		}
	}
	// Record the rei modules this one depends on (by Go import path), so a consumer
	// can transitively load their interfaces and inspect a type this module's API
	// exposes from one of them — matching Go/Rust, where a transitively-referenced
	// type is usable (just not nameable without its own import).
	depPaths := map[string]bool{}
	for _, dep := range c.reiModules {
		if dep.GoImportPath != "" {
			depPaths[dep.GoImportPath] = true
		}
	}
	iface.Deps = sortedMapKeys(depPaths)
	return iface
}

// CheckBootstrap checks a standard-library module. The std modules *define* the
// prelude types (Option, Result) themselves, so they are checked WITHOUT the
// built-in prelude registered (which would otherwise collide). Otherwise it is
// identical to CheckModule.
func CheckBootstrap(m *ast.Module, reiDeps map[string]*ModuleIface) (*Info, *ModuleIface, *diag.Bag) {
	bag := &diag.Bag{}
	c := newChecker(bag, reiDeps)
	c.loadImports(m)
	c.collect(m)
	c.check(m)
	return c.info, c.exportedIface(m), bag
}

// localTypeNames is the set of a module's own exported type names (sum, record,
// and interface) — references to them inside its schemes/defs/method signatures
// are bare and must be qualified for the importer.
func (m *ModuleIface) localTypeNames() map[string]bool {
	s := map[string]bool{}
	for tn := range m.ADTs {
		s[tn] = true
	}
	for tn := range m.Records {
		s[tn] = true
	}
	for tn := range m.Interfaces {
		s[tn] = true
	}
	return s
}

// qualifyType rewrites references to a module's own types (`Con{"Shape"}`) into
// the Go-qualified names the importer registered them under (`Con{"geom.Shape"}`),
// recursing through compound types. Type variables and metas are left untouched.
// It is one application of the structural type transformer (types.Map): the only
// type-kind-specific logic is the leaf rename, so a new type kind needs no change
// here.
func qualifyType(t types.Type, local map[string]bool, prefix string) types.Type {
	return types.Map(t, func(n types.Type) types.Type {
		if c, ok := n.(*types.Con); ok && local[c.Name] {
			return &types.Con{Name: prefix + "." + c.Name, Args: c.Args}
		}
		return n
	})
}

// CodegenType and CodegenVariant are the codegen-facing view of one exported
// declared type. They expose only what code generation must recover for imported
// types — sum variants for construction/pattern matching and derived capabilities
// for method-based lowering such as Eq — so codegen consumes this single
// canonical interface rather than a parallel copy of the source AST.
type CodegenType struct {
	Name     string
	IsSum    bool
	Derives  map[string]bool
	Variants []CodegenVariant
}

// CodegenVariant is one variant's codegen view: its name, its field labels
// (aligned with the variant's fields; "" for a positional field), and whether it
// was declared in record form.
type CodegenVariant struct {
	Name       string
	FieldNames []string
	IsRecord   bool
}

// CodegenTypes returns the codegen view of this interface's exported declared
// types, in name order per kind. Records carry no variant structure, but their
// derived capabilities still affect expression lowering.
func (m *ModuleIface) CodegenTypes() []CodegenType {
	out := make([]CodegenType, 0, len(m.ADTs)+len(m.Records))
	for _, name := range sortedMapKeys(m.ADTs) {
		a := m.ADTs[name]
		ct := CodegenType{Name: name, IsSum: true, Derives: cloneCaps(a.derives)}
		for _, v := range a.variants {
			ct.Variants = append(ct.Variants, CodegenVariant{
				Name:       v.name,
				FieldNames: v.fieldNames,
				IsRecord:   v.isRecord,
			})
		}
		out = append(out, ct)
	}
	for _, name := range sortedMapKeys(m.Records) {
		r := m.Records[name]
		out = append(out, CodegenType{Name: name, Derives: cloneCaps(r.derives)})
	}
	return out
}

// qualifyScheme rewrites a scheme's references to a module's own types (in both
// its body type and its declared bounds) into the importer's Go-qualified names,
// preserving the quantified variables' identity so instantiation still works.
func qualifyScheme(sch *types.Scheme, local map[string]bool, prefix string) *types.Scheme {
	q := &types.Scheme{Vars: sch.Vars, Type: qualifyType(sch.Type, local, prefix)}
	if len(sch.Bounds) > 0 {
		q.Bounds = make(map[*types.Var][]*types.Con, len(sch.Bounds))
		for v, caps := range sch.Bounds {
			qc := make([]*types.Con, len(caps))
			for i, cc := range caps {
				qc[i] = qualifyType(cc, local, prefix).(*types.Con)
			}
			q.Bounds[v] = qc
		}
	}
	return q
}

// synthReiModuleCall types a cross-module call `mod.fn(ā)` against the exported
// scheme surfaced by the imported rei module (mirrors synthFFICall). The scheme's
// references to the module's own types — and its declared bounds — are qualified
// for this importer, so the call's capability obligations discharge against the
// dependency's interfaces/derived types registered under their qualified names.
func (c *checker) synthReiModuleCall(iface *ModuleIface, e *ast.MethodCall) types.Type {
	sch, ok := iface.Funcs[e.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "module %q has no exported function %q", iface.GoPkgName, e.Name)
		return c.fresh()
	}
	qsch := qualifyScheme(sch, iface.localTypeNames(), iface.GoPkgName)
	inst, targs := c.instantiateArgs(qsch, posOf(e))
	if len(targs) > 0 {
		// Record the instantiation so codegen emits explicit Go type arguments on the
		// cross-package call (e.g. `list.Reverse[int](xs)`). Go cannot infer a type
		// parameter that occurs only inside an interface-typed (ADT) argument.
		c.info.CallTypeArgs[e] = targs
	}
	ft, ok := types.Force(inst).(*types.Fn)
	if !ok {
		return c.fresh()
	}
	if len(e.Args) != len(ft.Params) {
		c.bag.Errorf(posOf(e), "%s.%s expects %d argument(s), found %d", iface.GoPkgName, e.Name, len(ft.Params), len(e.Args))
	}
	c.checkArgs(e.Args, ft.Params, nil)
	return c.record(e, ft.Result)
}
