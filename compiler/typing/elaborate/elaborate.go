// Package elaborate is the surface→core half of the pipeline (ELABORATION.md): it
// lowers a type-checked surface AST to the reified typed core IR. It consumes the
// checker's resolved model only through the typecheck.Resolver interface and the
// elaboration side-table (typecheck.Info) — never the checker's internals — so the
// typecheck ↔ elaborate boundary is a single, explicit contract.
package elaborate

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/syntax/strlit"
	"rei.dev/compiler/typing/typecheck"
	chk "rei.dev/compiler/typing/types"
	"rei.dev/core"
	"rei.dev/iface"
	"rei.dev/surface"
	"rei.dev/types"
)

// Elaborate is the surface→core half of the pipeline (docs/spec/ELABORATION.md):
// it type-checks a module and lowers it to the reified typed core IR. It is fused
// with the checker so it can read the fully-resolved model (record/ADT field
// types, method signatures) directly rather than through a side table, and reads
// each expression's type from what the checker recorded.
//
// It performs the six IR.md §3 jobs: name resolution (→ Symbol/typecheck.ConRef), type
// annotation (→ each node's Ty), sugar removal (pipes/$/use → App/Lam), coercion
// insertion, dispatch resolution, and normalization. It returns the core module,
// an error naming the first construct not yet handled (so coverage grows against
// a real corpus), and the checker's diagnostics.
func Elaborate(m *surface.Module) (*core.Module, error, *diag.Bag) {
	return elaborateFile(m, nil, typecheck.LoadConfig{}, true)
}

// ElaborateConfig is Elaborate with an FFI load configuration (import directory +
// loader), so a standalone file may import Go/rei modules. It is the single-file
// analogue of ElaboratePackage and the core-pipeline replacement for
// CheckModuleConfig on the build path.
func ElaborateConfig(m *surface.Module, cfg typecheck.LoadConfig) (*core.Module, error, *diag.Bag) {
	return elaborateFile(m, nil, cfg, true)
}

// ElaborateBootstrap elaborates a standard-library module — the core-pipeline
// analogue of CheckBootstrap. The std modules *define* the prelude types (Option,
// Result), so the built-in prelude is NOT registered (it would collide); otherwise
// it is identical to Elaborate. reiDeps are cross-module dependency interfaces
// (e.g. list depends on option/slice).
func ElaborateBootstrap(m *surface.Module, reiDeps map[string]*iface.Module) (*core.Module, error, *diag.Bag) {
	return elaborateFile(m, reiDeps, typecheck.LoadConfig{}, false)
}

// elaborateFile is the shared single-file elaborate: type-check the surface tree
// (via typecheck.CheckFile) and lift the resolved model to core. prelude controls whether
// the built-in Option/Result are registered (off for the stdlib module that
// defines them); cfg supplies the FFI import directory + loader.
func elaborateFile(m *surface.Module, reiDeps map[string]*iface.Module, cfg typecheck.LoadConfig, prelude bool) (*core.Module, error, *diag.Bag) {
	cf, bag := typecheck.CheckFile(m, reiDeps, cfg, prelude)
	// A one-file package is its own facade (MODULES.md §6): its whole `pub` surface
	// is external. Keyed by the empty stem, matching the single-file lifter.
	l := &lifter{r: cf.R, info: cf.Info, external: singleFileExternal(m)}
	return l.module(m), l.err, bag
}

// singleFileExternal is the external set for a one-file package: every `pub`
// top-level named declaration, keyed "\x00name" (empty stem). This mirrors the
// facade set packageInterface builds for a multi-file package, so exportOf reads
// its export levels from one uniform source in both modes.
func singleFileExternal(m *surface.Module) map[string]bool {
	ext := map[string]bool{}
	mark := func(name string, pub bool) {
		if pub {
			ext["\x00"+name] = true
		}
	}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *surface.FnDecl:
			mark(d.Name, d.Pub)
		case *surface.TypeDecl:
			mark(d.Name, d.Pub)
		case *surface.InterfaceDecl:
			mark(d.Name, d.Pub)
		case *surface.UsingDecl:
			mark(d.Name, d.Pub)
		}
	}
	return ext
}

// ElaboratePackage elaborates a whole package (all `.rei` files of a directory)
// to one core.Module, reusing typecheck.CheckPackage's two-pass, sibling-aware checking and
// lifting each file with its checker in hand. Every declaration carries its file
// stem (for the Go-name policy). It composes the existing stateless layers rather
// than duplicating multi-file logic.
func ElaboratePackageFiles(files map[string]*surface.Module, externalDeps map[string]*iface.Module, cfg typecheck.LoadConfig) (*core.Module, *iface.Module, error, map[string]*diag.Bag) {
	checked, _ := typecheck.CheckPackage(files, externalDeps, cfg)

	pkg := &core.Module{}
	var firstErr error
	for _, stem := range checked.Stems {
		cf := checked.Files[stem]
		l := &lifter{r: cf.R, info: cf.Info, stem: stem, external: checked.External}
		fm := l.module(files[stem])
		for _, d := range fm.Decls {
			d.SetFileStem(stem)
		}
		pkg.Imports = append(pkg.Imports, fm.Imports...)
		pkg.Foreign = append(pkg.Foreign, fm.Foreign...)
		pkg.Decls = append(pkg.Decls, fm.Decls...)
		if l.err != nil && firstErr == nil {
			firstErr = l.err
		}
	}
	return pkg, checked.Iface, firstErr, checked.Bags
}

func ElaboratePackage(files map[string]*surface.Module, externalDeps map[string]*iface.Module, cfg typecheck.LoadConfig) (*core.Module, *iface.Module, error, *diag.Bag) {
	pkg, pkgIface, firstErr, bags := ElaboratePackageFiles(files, externalDeps, cfg)
	merged := &diag.Bag{}
	for _, stem := range sortedStems(bags) {
		merged.Merge(bags[stem])
	}
	return pkg, pkgIface, firstErr, merged
}

func sortedStems(bags map[string]*diag.Bag) []string {
	stems := make([]string, 0, len(bags))
	for s := range bags {
		stems = append(stems, s)
	}
	sort.Strings(stems)
	return stems
}

func lastSeg(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

func (l *lifter) module(m *surface.Module) *core.Module {
	cm := &core.Module{}
	for _, im := range m.Imports {
		alias := im.Alias
		if alias == "" {
			if unq, err := strconv.Unquote(im.Path); err == nil {
				if pkg, ok := l.info.FFI[lastSeg(unq)]; ok && pkg.Name != "" {
					alias = pkg.Name
				}
			}
		}
		cm.Imports = append(cm.Imports, core.Import{Path: im.Path, Alias: alias})
	}
	ffiNames := make([]string, 0, len(l.info.FFI))
	for name := range l.info.FFI {
		ffiNames = append(ffiNames, name)
	}
	sort.Strings(ffiNames)
	for _, name := range ffiNames {
		pkg := l.info.FFI[name]
		if pkg == nil {
			continue
		}
		typeKeys := make([]string, 0, len(pkg.Types))
		for k := range pkg.Types {
			typeKeys = append(typeKeys, k)
		}
		sort.Strings(typeKeys)
		for _, k := range typeKeys {
			ft := pkg.Types[k]
			if ft != nil && ft.ImportPath != "" && ft.PkgName != "" {
				cm.Imports = append(cm.Imports, core.Import{Path: ft.ImportPath, Alias: ft.PkgName})
			}
			if ft != nil && ft.IsInterface {
				cm.Foreign = append(cm.Foreign, core.ForeignType{Name: ft.Name, IsInterface: true})
			}
		}
	}
	// Every surfaced cross-package rei module — including ones reached only
	// transitively through a dependency's public signature (e.g. an imported
	// function returning a third package's type) — is recorded as a core import
	// keyed by its Go selector, so translate can qualify `sel.Type` references it
	// never saw a surface `import` for. Keyed by GoImportPath so it dedups against
	// the surface imports; siblings (SamePackage) are not Go imports.
	reiModKeys := make([]string, 0, len(l.info.ReiTypeModules))
	for k := range l.info.ReiTypeModules {
		reiModKeys = append(reiModKeys, k)
	}
	sort.Strings(reiModKeys)
	for _, k := range reiModKeys {
		iface := l.info.ReiTypeModules[k]
		if iface == nil || iface.SamePackage || iface.GoImportPath == "" {
			continue
		}
		cm.Imports = append(cm.Imports, core.Import{Path: iface.GoImportPath, Alias: iface.GoPkgName})
		// Carry the imported types' codegen shape so translate can construct, match,
		// and derive over them. Keyed by the Go selector-qualified name the checker
		// puts on a Con (qualifyScheme prefixes with GoPkgName).
		for _, ct := range iface.CodegenTypes() {
			var derives []string
			for cap, on := range ct.Derives {
				if on {
					derives = append(derives, cap)
				}
			}
			sort.Strings(derives)
			ft := core.ForeignType{Name: iface.GoPkgName + "." + ct.Name, IsSum: ct.IsSum, IsInterface: ct.IsInterface, Derives: derives}
			for _, v := range ct.Variants {
				cv := core.Variant{Name: v.Name, IsRecord: v.IsRecord}
				for _, fn := range v.FieldNames {
					cv.Fields = append(cv.Fields, core.Field{Name: fn})
				}
				ft.Variants = append(ft.Variants, cv)
			}
			cm.Foreign = append(cm.Foreign, ft)
		}
	}
	for _, d := range m.Decls {
		cd, err := l.decl(d)
		if err != nil {
			l.fail("%v", err)
			continue
		}
		if cd != nil {
			cm.Decls = append(cm.Decls, cd)
		}
		// An impl block may also emit standalone associated functions.
		cm.Decls = append(cm.Decls, l.extra...)
		l.extra = nil
	}
	cm.Imports = append(cm.Imports, l.foreignImports...)
	return cm
}

type lifter struct {
	r              typecheck.Resolver
	info           *typecheck.Info
	err            error
	stem           string      // current file stem (for file-qualified top-level names)
	extra          []core.Decl // associated functions emitted from impl blocks
	foreignImports []core.Import
	external       map[string]bool // external `(stem\x00name)` decls — the facade set (MODULES.md §6)
}

// exportOf is a declaration's Go export level, read from the package's external
// set — the single source of truth codegen also consults (packageInterface).
// A name is External (Go-exported) only when it is in that set: `pub` in the
// package facade (`package.rei`), or, for a one-file package, `pub` at all. A `pub`
// that is not external is package-Internal (visible to siblings as `stem::item`); a
// non-`pub` is FilePrivate. Internal and FilePrivate both keep a lower-case Go name.
func (l *lifter) exportOf(name string, pub bool) core.ExportLevel {
	if l.external[l.stem+"\x00"+name] {
		return core.External
	}
	if pub {
		return core.Internal
	}
	return core.FilePrivate
}

// assocFnName is the Go/core name of an associated function `Owner::fn`.
func assocFnName(owner, fn string) string { return owner + "_" + fn }

// fail records the first unhandled-construct error and returns a placeholder the
// caller can propagate; Lift surfaces l.err.
func (l *lifter) fail(format string, args ...any) {
	if l.err == nil {
		l.err = fmt.Errorf("lift: "+format, args...)
	}
}

// typeOf returns the checked type of a surface expression, in core's type
// language. It is the busiest crossing of the elaboration boundary — every node
// that carries a type gets it from here — so zonking happens inside it rather
// than at each of its callers (see zonk.go).
func (l *lifter) typeOf(e surface.Expr) types.Type {
	if t, ok := l.info.Types[e]; ok {
		return l.zonk(t)
	}
	l.fail("no recorded type for %T", e)
	return types.Unit
}

func (l *lifter) decl(d surface.Decl) (core.Decl, error) {
	switch d := d.(type) {
	case *surface.FnDecl:
		return l.fnDecl(d), l.err
	case *surface.TypeDecl:
		return l.typeDecl(d), l.err
	case *surface.ImplDecl:
		return l.implDecl(d), l.err
	case *surface.InterfaceDecl:
		return l.interfaceDecl(d), l.err
	case *surface.UsingDecl:
		if d.Value != nil {
			target := l.reexportTarget(d.Value)
			if sch := l.info.FnScheme[d.Name]; sch != nil && len(sch.Vars) > 0 {
				if ft, ok := l.zonk(sch.Type).(*types.Fn); ok {
					tps := l.liftTypeParams(sch)
					params := make([]core.Param, len(ft.Params))
					args := make([]core.Expr, len(ft.Params))
					tyArgs := make([]types.Type, len(tps))
					for i, tp := range tps {
						tyArgs[i] = &types.Var{Name: tp.Name}
					}
					for i, pt := range ft.Params {
						pname := fmt.Sprintf("__a%d", i)
						params[i] = core.Param{Name: pname, Ty: pt}
						args[i] = &core.Var{Typed: core.Typed{T: pt}, Sym: core.Symbol{Name: pname, Kind: core.SymParam}}
					}
					app := &core.App{Typed: core.Typed{T: ft.Result}, Fn: target, Args: args, TyArgs: core.TypeArgs{Args: tyArgs}}
					return &core.FnDecl{
						Export:     l.exportOf(d.Name, d.Pub),
						Name:       d.Name,
						TypeParams: tps,
						Params:     params,
						Result:     ft.Result,
						Body:       &core.Block{Typed: core.Typed{T: ft.Result}, Result: app},
					}, l.err
				}
			}
			// `pub using f = sib::item` — a value re-export: `var F = <target>`.
			return &core.ReexportDecl{Export: l.exportOf(d.Name, d.Pub), Name: d.Name, Target: target}, l.err
		}
		a, ok := l.r.Alias(d.Name)
		if !ok {
			return nil, nil // not a resolved type alias — nothing to emit
		}
		ad := &core.AliasDecl{Export: l.exportOf(d.Name, d.Pub), Name: d.Name, Target: l.zonk(a.Target)}
		for _, v := range a.Params {
			ad.TypeParams = append(ad.TypeParams, core.TypeParam{Name: v.Name})
		}
		return ad, l.err
	default:
		return nil, fmt.Errorf("lift: unsupported declaration %T", d)
	}
}

// reexportTarget lifts the RHS of a value re-export to the resolved function value:
// a sibling `sib::item` is that file's top-level function; an imported `pkg::item`
// is the imported package's function; a bare `item` is a local top-level function.
func (l *lifter) reexportTarget(v surface.Expr) core.Expr {
	// The target is bound as `var Name = target`, so Go infers its type — the core
	// Var carries a placeholder (translate reads only the symbol for these forms).
	switch e := v.(type) {
	case *surface.FieldAccess:
		if id, ok := e.Recv.(*surface.Ident); ok {
			if mod, ok := l.r.ReiModule(id.Name); ok {
				sym := core.Symbol{Name: e.Name, Stem: id.Name, Kind: core.SymTopFn}
				if !mod.SamePackage {
					sym = core.Symbol{Module: mod.GoImportPath, Stem: mod.GoPkgName, Name: e.Name, Kind: core.SymCrossPkg}
				}
				return &core.Var{Typed: core.Typed{T: types.Unit}, Sym: sym}
			}
		}
	case *surface.Ident:
		return &core.Var{Typed: core.Typed{T: types.Unit}, Sym: core.Symbol{Name: e.Name, Stem: l.stem, Kind: core.SymTopFn}}
	}
	return l.expr(v)
}

// methodValue lifts `Type.method` used as a first-class value (not a call). An
// associated function (no receiver) is its free function; an instance method
// η-expands to a closure taking the receiver first, `|self, ā| self.method(ā)`,
// which lowers uniformly for records (a real Go method) and ADTs (the delegating
// method). Returns nil when e is not such a value.
func (l *lifter) methodValue(e *surface.FieldAccess) core.Expr {
	con, ok := e.Recv.(*surface.Constructor)
	if !ok || con.Con.Type != nil || con.Con.Leading || len(con.Args) != 0 || len(con.Fields) != 0 {
		return nil
	}
	owner := con.Con.Name
	_, isADT := l.r.ADT(owner)
	_, isRecord := l.r.Record(owner)
	if !isADT && !isRecord {
		return nil
	}
	mi, ok := l.r.Method(owner, e.Name)
	if !ok {
		return nil
	}
	ft, ok := l.typeOf(e).(*types.Fn)
	if !ok {
		return nil
	}
	if mi.Recv == surface.RecvNone {
		return &core.Var{Typed: core.Typed{T: ft}, Sym: core.Symbol{Name: assocFnName(owner, e.Name), Kind: core.SymTopFn}}
	}
	lam := &core.Lam{Typed: core.Typed{T: ft}}
	var args []core.Expr
	for i, pt := range ft.Params {
		name := fmt.Sprintf("__a%d", i)
		lam.Params = append(lam.Params, core.Param{Name: name, Ty: pt})
		if i > 0 {
			args = append(args, &core.Var{Typed: core.Typed{T: pt}, Sym: core.Symbol{Name: name, Kind: core.SymParam}})
		}
	}
	recv := &core.Var{Typed: core.Typed{T: ft.Params[0]}, Sym: core.Symbol{Name: "__a0", Kind: core.SymParam}}
	lam.Body = &core.Dispatch{Typed: core.Typed{T: ft.Result}, Recv: recv, Method: e.Name, Args: args}
	return lam
}

func (l *lifter) interfaceDecl(id *surface.InterfaceDecl) core.Decl {
	cid := &core.InterfaceDecl{Export: l.exportOf(id.Name, id.Pub), Name: id.Name}
	def, ok := l.r.Iface(id.Name)
	if !ok {
		l.fail("no resolved interface def for %s", id.Name)
		return cid
	}
	for _, em := range def.Embeds {
		cid.Embeds = append(cid.Embeds, l.zonk(em))
	}
	cid.TypeParams = l.liftDefTypeParams(def.Params, nil)
	for _, mi := range def.Methods {
		sig := core.MethodSig{Name: mi.Name, Recv: liftRecv(mi.Recv), Result: l.zonk(mi.Result)}
		for _, pt := range mi.Params {
			sig.Params = append(sig.Params, core.Param{Ty: l.zonk(pt)})
		}
		cid.Methods = append(cid.Methods, sig)
	}
	return cid
}

func (l *lifter) implDecl(id *surface.ImplDecl) core.Decl {
	owner := id.Type.Name
	cid := &core.ImplDecl{Type: owner}
	recvType := l.ownerType(owner)
	for _, m := range id.Methods {
		mi, miOK := l.r.Method(owner, m.Name)
		if m.Recv == surface.RecvNone {
			// Associated function `Owner::fn` — a namespaced free function.
			if !miOK {
				l.fail("no info for associated fn %s::%s", owner, m.Name)
				continue
			}
			resultT := l.zonk(mi.Result)
			fn := &core.FnDecl{Export: core.FilePrivate, Name: assocFnName(owner, m.Name), Result: resultT, Body: l.block(m.Body, resultT)}
			for i, p := range m.Params {
				pt := types.Type(types.Unit)
				if i < len(mi.Params) {
					pt = l.zonk(mi.Params[i])
				}
				fn.Params = append(fn.Params, core.Param{Name: p.Name, Ty: pt})
			}
			l.extra = append(l.extra, fn)
			continue
		}
		if !miOK {
			l.fail("no resolved method info for %s.%s", owner, m.Name)
			continue
		}
		resultT := l.zonk(mi.Result)
		cm := core.Method{
			Export:   exportLevel(m.Pub),
			Name:     m.Name,
			Recv:     liftRecv(m.Recv),
			RecvType: recvType,
			Result:   resultT,
			Body:     l.block(m.Body, resultT),
		}
		for i, p := range m.Params {
			pt := types.Type(types.Unit)
			if i < len(mi.Params) {
				pt = l.zonk(mi.Params[i])
			}
			cm.Params = append(cm.Params, core.Param{Name: p.Name, Ty: pt})
		}
		for _, tv := range mi.TParams {
			cm.TypeParams = append(cm.TypeParams, core.TypeParam{Name: tv.Name})
		}
		cid.Methods = append(cid.Methods, cm)
	}
	return cid
}

// ownerType is the method receiver's type: the owner instantiated at its own
// rigid parameters (TYPING.md §11).
func (l *lifter) ownerType(owner string) types.Type {
	if r, ok := l.r.Record(owner); ok {
		return conOf(owner, r.Params)
	}
	if a, ok := l.r.ADT(owner); ok {
		return conOf(owner, a.Params)
	}
	return &types.Con{Name: owner}
}

// conOf instantiates a declaration at its own type parameters. The checker's rigid
// variables have identity; core's are named (CORE_IR.md §2.2.4), so only the name
// crosses over.
func conOf(name string, params []*chk.Var) types.Type {
	if len(params) == 0 {
		return &types.Con{Name: name}
	}
	args := make([]types.Type, len(params))
	for i, v := range params {
		args[i] = &types.Var{Name: v.Name}
	}
	return &types.Con{Name: name, Args: args}
}

func liftRecv(r surface.Receiver) core.Receiver {
	switch r {
	case surface.RecvRef:
		return core.RecvRef
	case surface.RecvRefMut:
		return core.RecvRefMut
	default:
		return core.RecvValue
	}
}

func (l *lifter) typeDecl(td *surface.TypeDecl) core.Decl {
	ctd := &core.TypeDecl{Export: l.exportOf(td.Name, td.Pub), Name: td.Name, Derives: td.Derives}
	switch td.Body.(type) {
	case *surface.RecordBody:
		def, ok := l.r.Record(td.Name)
		if !ok {
			l.fail("no resolved record def for %s", td.Name)
			return ctd
		}
		ctd.TypeParams = l.liftDefTypeParams(def.Params, def.ParamBounds)
		rb := &core.RecordBody{}
		for _, f := range def.Fields {
			rb.Fields = append(rb.Fields, core.Field{Name: f.Name, Ty: l.zonk(f.Type)})
		}
		ctd.Body = rb
	case *surface.SumBody:
		def, ok := l.r.ADT(td.Name)
		if !ok {
			l.fail("no resolved ADT def for %s", td.Name)
			return ctd
		}
		ctd.TypeParams = l.liftDefTypeParams(def.Params, def.ParamBounds)
		sb := &core.SumBody{}
		for _, v := range def.Variants {
			cv := core.Variant{Name: v.Name, IsRecord: v.IsRecord}
			for i, ft := range v.Fields {
				name := ""
				if i < len(v.FieldNames) {
					name = v.FieldNames[i]
				}
				cv.Fields = append(cv.Fields, core.Field{Name: name, Ty: l.zonk(ft)})
			}
			sb.Variants = append(sb.Variants, cv)
		}
		ctd.Body = sb
	default:
		l.fail("unsupported type body %T", td.Body)
	}
	return ctd
}

// liftDefTypeParams builds core TypeParams from a resolved definition's rigid
// variables and their declared bounds.
func (l *lifter) liftDefTypeParams(params []*chk.Var, bounds [][]*chk.Con) []core.TypeParam {
	if len(params) == 0 {
		return nil
	}
	out := make([]core.TypeParam, len(params))
	for i, v := range params {
		var b []*chk.Con
		if i < len(bounds) {
			b = bounds[i]
		}
		out[i] = core.TypeParam{Name: v.Name, Bounds: l.zonkBounds(b)}
	}
	return out
}

func (l *lifter) fnDecl(fn *surface.FnDecl) *core.FnDecl {
	sch := l.info.FnScheme[fn.Name]
	if sch == nil {
		l.fail("no scheme for fn %s", fn.Name)
		return nil
	}
	ft, ok := sch.Type.(*chk.Fn)
	if !ok {
		l.fail("fn %s scheme is not a function type", fn.Name)
		return nil
	}
	params := make([]core.Param, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = core.Param{Name: p.Name, Ty: l.zonk(ft.Params[i])}
	}
	resultT := l.zonk(ft.Result)
	return &core.FnDecl{
		Export:     l.exportOf(fn.Name, fn.Pub),
		Name:       fn.Name,
		TypeParams: l.liftTypeParams(sch),
		Params:     params,
		Result:     resultT,
		Body:       l.block(fn.Body, resultT),
	}
}

// liftTypeParams turns a scheme's quantified variables into core TypeParams,
// preserving their declared bounds. The scheme itself does not cross the boundary:
// core has no scheme form, and quantification becomes this declaration-level list
// (CORE_IR.md §2.2.3).
func (l *lifter) liftTypeParams(sch *chk.Scheme) []core.TypeParam {
	if len(sch.Vars) == 0 {
		return nil
	}
	out := make([]core.TypeParam, len(sch.Vars))
	for i, v := range sch.Vars {
		out[i] = core.TypeParam{Name: v.Name, Bounds: l.zonkBounds(sch.Bounds[v])}
	}
	return out
}

func (l *lifter) block(b *surface.Block, expected types.Type) *core.Block {
	cb := &core.Block{Typed: core.Typed{T: expected}}
	n := len(b.Stmts)
	for i, s := range b.Stmts {
		if us, ok := s.(*surface.UseStmt); ok {
			// `use p̄ <- f(ā); rest` is the block's tail: the checker desugared it to
			// `f(ā, |p̄| { rest })`, with the continuation captured in the closure.
			if ui := l.info.Uses[us]; ui != nil {
				cb.Result = l.expr(ui.Call)
			} else {
				l.fail("use statement was not elaborated")
			}
			return cb
		}
		if i == n-1 && b.HasValue {
			es := s.(*surface.ExprStmt)
			cb.Result = l.expr(es.X)
			break
		}
		cb.Stmts = append(cb.Stmts, l.stmt(s))
	}
	return cb
}

func (l *lifter) stmt(s surface.Stmt) core.Stmt {
	switch s := s.(type) {
	case *surface.ExprStmt:
		return &core.ExprStmt{X: l.expr(s.X)}
	case *surface.LetStmt:
		init := l.expr(s.Init)
		bindT := l.typeOf(s.Init)
		if s.Type != nil {
			declT := l.zonk(l.r.ResolveType(s.Type))
			if isDynamic(declT) && !isDynamic(bindT) {
				init = &core.Coerce{Typed: core.Typed{T: declT}, X: init}
			}
			bindT = declT
		}
		return &core.Let{Mut: s.Mut, Pat: l.pattern(s.Pat, bindT), Init: init}
	case *surface.AssignStmt:
		return l.assign(s)
	default:
		l.fail("unsupported statement %T", s)
		return &core.ExprStmt{X: l.unit()}
	}
}

func (l *lifter) assign(s *surface.AssignStmt) core.Stmt {
	val := l.expr(s.Value)
	if base, compound := s.Op.BinOp(); compound { // `lval op= v` → `lval = lval <op> v`
		op, ok := binOp(base)
		if !ok {
			l.fail("unsupported assignment operator %v", s.Op)
			return &core.ExprStmt{X: l.unit()}
		}
		val = &core.Binary{Typed: core.Typed{T: l.typeOf(s.LValue)}, Op: op, L: l.expr(s.LValue), R: val}
	}
	return &core.Assign{LValue: l.expr(s.LValue), Value: val}
}

func (l *lifter) expr(e surface.Expr) core.Expr {
	switch e := e.(type) {
	case *surface.Paren:
		return l.expr(e.X)
	case *surface.Ascription:
		inner := l.expr(e.X)
		ascT := l.typeOf(e)
		if !types.Equal(ascT, inner.Ty()) {
			return &core.Coerce{Typed: core.Typed{T: ascT}, X: inner}
		}
		return inner
	case *surface.UnsafeExpr:
		return l.expr(e.Body)
	case *surface.Downcast:
		dt := l.typeOf(e) // Option<T>
		target := types.Type(types.Unit)
		if c, ok := dt.(*types.Con); ok && c.Name == "Option" && len(c.Args) == 1 {
			target = c.Args[0]
		}
		x := l.expr(e.X)
		if !isDynamic(x.Ty()) {
			x = &core.Coerce{Typed: core.Typed{T: types.Dynamic}, X: x}
		}
		return &core.Downcast{Typed: core.Typed{T: dt}, Target: target, X: x}
	case *surface.Pipe:
		if d, ok := l.info.Pipes[e]; ok {
			return l.expr(d) // the checker desugared `x |> f(ā)` to the call f(x, ā)
		}
		l.fail("pipe was not desugared")
		return l.unit()
	case *surface.Literal:
		return &core.Lit{Typed: core.Typed{T: l.typeOf(e)}, Value: l.litValue(e)}
	case *surface.Ident:
		return &core.Var{Typed: core.Typed{T: l.typeOf(e)}, Sym: l.symbolOf(e)}
	case *surface.Binary:
		return l.binary(e)
	case *surface.Call:
		return l.call(e)
	case *surface.IfExpr:
		return l.ifExpr(e)
	case *surface.Block:
		return l.block(e, l.typeOf(e))
	case *surface.TupleLit:
		return &core.Tuple{Typed: core.Typed{T: l.typeOf(e)}, Elems: l.exprs(e.Elems)}
	case *surface.TupleField:
		return &core.TupleField{Typed: core.Typed{T: l.typeOf(e)}, Recv: l.base(e.Recv), Index: e.Index}
	case *surface.RecordLit:
		return l.recordLit(e)
	case *surface.RecordUpd:
		ru := &core.RecordUpd{Typed: core.Typed{T: l.typeOf(e)}, Base: l.expr(e.Base)}
		for _, fi := range e.Fields {
			if fi.Value == nil {
				ru.Fields = append(ru.Fields, core.FieldInit{
					Name:  fi.Name,
					Value: &core.Var{Typed: core.Typed{T: l.recordFieldType(l.typeOf(e), fi.Name)}, Sym: core.Symbol{Name: fi.Name, Kind: core.SymLocal}},
				})
				continue
			}
			ru.Fields = append(ru.Fields, core.FieldInit{Name: fi.Name, Value: l.expr(fi.Value)})
		}
		return ru
	case *surface.FieldAccess:
		if e.Path {
			return l.pathMember(e)
		}
		if v := l.methodValue(e); v != nil {
			return v // `Type.method` as a first-class value
		}
		recv := l.base(e.Recv)
		goName := ""
		if c, ok := recv.Ty().(*types.Con); ok {
			if ft, ok := l.r.ForeignType(c.Name); ok && ft.IsStruct {
				for _, ff := range ft.Fields {
					if ff.ReiName == e.Name {
						goName = ff.GoName
						break
					}
				}
			}
		}
		return &core.Select{Typed: core.Typed{T: l.typeOf(e)}, Recv: recv, Name: e.Name, GoName: goName}
	case *surface.Constructor:
		return l.constructor(e)
	case *surface.MatchExpr:
		return l.matchExpr(e)
	case *surface.Closure:
		return l.closure(e)
	case *surface.MethodCall:
		return l.methodCall(e)
	case *surface.Unary:
		op, ok := unOp(e.Op)
		if !ok {
			l.fail("unsupported unary operator %v", e.Op)
			return l.unit()
		}
		return &core.Unary{Typed: core.Typed{T: l.typeOf(e)}, Op: op, X: l.expr(e.X)}
	case *surface.Index:
		return &core.Index{Typed: core.Typed{T: l.typeOf(e)}, Recv: l.base(e.Recv), Index: l.expr(e.Index)}
	case *surface.SliceLit:
		lit := &core.SliceLit{Typed: core.Typed{T: l.typeOf(e)}, Elems: l.exprs(e.Elems)}
		if e.HasTail {
			lit.Tail = l.expr(e.Tail)
		}
		return lit
	case *surface.SliceExpr:
		s := &core.Slice{Typed: core.Typed{T: l.typeOf(e)}, Recv: l.base(e.Recv), Inclusive: e.Inclusive}
		if e.Low != nil {
			s.Lo = l.expr(e.Low)
		}
		if e.High != nil {
			s.Hi = l.expr(e.High)
		}
		return s
	default:
		l.fail("unsupported expression %T", e)
		return l.unit()
	}
}

func (l *lifter) ifExpr(e *surface.IfExpr) core.Expr {
	ifT := l.typeOf(e)
	if e.Cond == nil {
		// `if let Pat = scrut { then } else { els }` desugars to
		// `match scrut { Pat -> then, _ -> els }` (SYNTAX.md §9.4).
		scrutT := l.typeOf(e.LetExpr)
		m := &core.Match{Typed: core.Typed{T: ifT}, Scrutinee: l.expr(e.LetExpr)}
		m.Arms = append(m.Arms, core.MatchArm{Pat: l.pattern(e.LetPat, scrutT), Body: l.block(e.Then, ifT)})
		var els core.Expr
		switch x := e.Else.(type) {
		case nil:
			els = l.unit()
		case *surface.Block:
			els = l.block(x, ifT)
		default:
			els = l.expr(x)
		}
		m.Arms = append(m.Arms, core.MatchArm{Pat: &core.WildcardPat{Typed: core.Typed{T: scrutT}}, Body: els})
		return m
	}
	then := l.block(e.Then, ifT)
	var els core.Expr
	switch x := e.Else.(type) {
	case nil:
		els = l.unit()
	case *surface.Block:
		els = l.block(x, ifT)
	default:
		els = l.expr(x) // else-if chain
	}
	return &core.If{Typed: core.Typed{T: ifT}, Cond: l.expr(e.Cond), Then: then, Else: els}
}

func (l *lifter) call(e *surface.Call) core.Expr {
	resultT := l.typeOf(e)
	// A generic function reference carries explicit instantiation type arguments
	// (recorded by the checker on the callee, or the call) so Go never has to
	// infer a type parameter it cannot see.
	tyargs := l.info.CallTypeArgs[e.Fn]
	if tyargs == nil {
		tyargs = l.info.CallTypeArgs[e]
	}
	return &core.App{
		Typed:  core.Typed{T: resultT},
		Fn:     l.callee(e.Fn, e.Args, resultT),
		Args:   l.exprs(e.Args),
		TyArgs: l.tyArgs(tyargs),
	}
}

// callee lifts a call's function position. A callee identifier whose type the
// checker did not record is a built-in (print_int/print_string); synthesize its
// function type from the argument and result types so the core Var is fully
// typed and marked SymBuiltin.
func (l *lifter) callee(fn surface.Expr, args []surface.Expr, resultT types.Type) core.Expr {
	if id, ok := fn.(*surface.Ident); ok {
		if _, has := l.info.Types[id]; !has {
			return &core.Var{
				Typed: core.Typed{T: &types.Fn{Params: l.argTypes(args), Result: resultT}},
				Sym:   core.Symbol{Name: id.Name, Kind: core.SymBuiltin},
			}
		}
	}
	return l.expr(fn)
}

func (l *lifter) exprs(xs []surface.Expr) []core.Expr {
	out := make([]core.Expr, len(xs))
	for i, x := range xs {
		out[i] = l.expr(x)
	}
	return out
}

func (l *lifter) binary(e *surface.Binary) core.Expr {
	if e.Op == surface.Dollar {
		if d, ok := l.info.Apps[e]; ok {
			return l.expr(d) // the checker desugared `f $ x` to the call f(x)
		}
		l.fail("`$` was not desugared")
		return l.unit()
	}
	op, ok := binOp(e.Op)
	if !ok {
		l.fail("unsupported binary operator %v", e.Op)
		return l.unit()
	}
	return &core.Binary{
		Typed: core.Typed{T: l.typeOf(e)},
		Op:    op,
		L:     l.expr(e.Left),
		R:     l.expr(e.Right),
	}
}

func (l *lifter) constructor(e *surface.Constructor) core.Expr {
	ref := l.info.Cons[e]
	if ref == nil {
		l.fail("unresolved constructor %s", e.Con.Name)
		return l.unit()
	}
	cr := core.ConRef{Ty: ref.ADT, Variant: ref.Variant}
	if ft, isFn := l.typeOf(e).(*types.Fn); isFn {
		// Constructor used as a value: η-expand to |ā| Con(ā) (CODEGEN.md §3).
		lam := &core.Lam{Typed: core.Typed{T: ft}}
		args := make([]core.Expr, len(ft.Params))
		for i, pt := range ft.Params {
			name := fmt.Sprintf("__a%d", i)
			lam.Params = append(lam.Params, core.Param{Name: name, Ty: pt})
			args[i] = &core.Var{Typed: core.Typed{T: pt}, Sym: core.Symbol{Name: name, Kind: core.SymParam}}
		}
		lam.Body = &core.Con{Typed: core.Typed{T: ft.Result}, Con: cr, Args: args}
		return lam
	}
	if e.Fields != nil {
		// Record-form `C { f: e, … }`: normalize to positional in declared field
		// order (a positional Go struct literal sets fields in declaration order).
		vd, ok := l.variantDef(ref)
		if !ok {
			l.fail("no variant def for %s.%s", ref.ADT, ref.Variant)
			return l.unit()
		}
		provided := map[string]*surface.FieldInit{}
		for _, fi := range e.Fields {
			provided[fi.Name] = fi
		}
		args := make([]core.Expr, len(vd.FieldNames))
		for i, fname := range vd.FieldNames {
			ft := types.Type(types.Unit)
			if i < len(vd.Fields) {
				ft = l.zonk(vd.Fields[i])
			}
			switch fi := provided[fname]; {
			case fi == nil:
				l.fail("missing field %q in %s", fname, e.Con.Name)
				args[i] = l.unit()
			case fi.Value == nil: // punned
				args[i] = &core.Var{Typed: core.Typed{T: ft}, Sym: core.Symbol{Name: fname, Kind: core.SymLocal}}
			default:
				args[i] = l.expr(fi.Value)
			}
		}
		return &core.Con{Typed: core.Typed{T: l.typeOf(e)}, Con: cr, Args: args}
	}
	return &core.Con{Typed: core.Typed{T: l.typeOf(e)}, Con: cr, Args: l.exprs(e.Args)}
}

func (l *lifter) methodCall(e *surface.MethodCall) core.Expr {
	if id, ok := e.Recv.(*surface.Ident); ok {
		if id.Name == "debug" {
			return l.debugCall(e)
		}
		switch id.Name {
		case "slice", "string", "map", "chan", "option", "result":
			return l.moduleCall(id.Name, e)
		}
		// A rei-module call: a same-package sibling (`stem::fn`) is a plain top-level
		// call; a cross-package one (`pkg::fn`, including the shipped `list` library) is
		// an import-qualified call. Both lower to a core App below.
		if mod, ok := l.r.ReiModule(id.Name); ok {
			if mod.SamePackage {
				// `stem::fn(ā)` — a sibling file in the same Go package: a plain call
				// to that top-level function (translate resolves its Go name).
				return &core.App{
					Typed:  core.Typed{T: l.typeOf(e)},
					Fn:     &core.Var{Typed: core.Typed{T: l.identFnType(e)}, Sym: core.Symbol{Name: e.Name, Stem: id.Name, Kind: core.SymTopFn}},
					Args:   l.exprs(e.Args),
					TyArgs: l.tyArgs(l.info.CallTypeArgs[e]),
				}
			}
			// `pkg::fn(ā)` — a call into an imported rei package: a Go call qualified
			// by that package's selector, with its import path recorded on the symbol
			// so translate emits the `import`.
			return &core.App{
				Typed:  core.Typed{T: l.typeOf(e)},
				Fn:     &core.Var{Typed: core.Typed{T: l.identFnType(e)}, Sym: core.Symbol{Module: mod.GoImportPath, Stem: mod.GoPkgName, Name: e.Name, Kind: core.SymCrossPkg}},
				Args:   l.exprs(e.Args),
				TyArgs: l.tyArgs(l.info.CallTypeArgs[e]),
			}
		}
		if pkg, ok := l.r.FFIPackage(id.Name); ok {
			// `pkg.fn(ā)` — a call into an imported Go package (FFI.md): the raw
			// Go call, marshaled into the node's rei result type by translate.
			sig := pkg.Funcs[e.Name]
			if sig == nil {
				l.fail("no signature for foreign function %s.%s", id.Name, e.Name)
				return l.unit()
			}
			return &core.ForeignCall{
				Typed:    core.Typed{T: l.typeOf(e)},
				Path:     pkg.Path,
				Sel:      pkg.Name,
				GoName:   sig.GoName,
				Args:     l.exprs(e.Args),
				Variadic: sig.Variadic,
			}
		}
	}
	if con, ok := e.Recv.(*surface.Constructor); ok && con.Con.Type == nil && !con.Con.Leading &&
		len(con.Args) == 0 && len(con.Fields) == 0 {
		owner := con.Con.Name
		_, isADT := l.r.ADT(owner)
		_, isRecord := l.r.Record(owner)
		if isADT || isRecord {
			mi, miOK := l.r.Method(owner, e.Name)
			if miOK && mi.Recv == surface.RecvNone {
				// `Owner::assoc(ā)` — call the namespaced free function.
				return &core.App{
					Typed:  core.Typed{T: l.typeOf(e)},
					Fn:     &core.Var{Typed: core.Typed{T: &types.Fn{Params: l.zonkAll(mi.Params), Result: l.zonk(mi.Result)}}, Sym: core.Symbol{Name: assocFnName(owner, e.Name), Kind: core.SymTopFn}},
					Args:   l.exprs(e.Args),
					TyArgs: l.tyArgs(l.info.CallTypeArgs[e]),
				}
			}
			// `Owner::method(recv, ā)` — UFCS: the first argument is the receiver.
			if len(e.Args) >= 1 {
				return &core.Dispatch{
					Typed:  core.Typed{T: l.typeOf(e)},
					Recv:   l.expr(e.Args[0]),
					Method: e.Name,
					Args:   l.exprs(e.Args[1:]),
					TyArgs: l.tyArgs(l.info.CallTypeArgs[e]),
				}
			}
		}
		l.fail("static/associated call %s::%s not resolved", owner, e.Name)
		return l.unit()
	}
	return l.dispatchOrForeignMethod(e)
}

func (l *lifter) dispatchOrForeignMethod(e *surface.MethodCall) core.Expr {
	recv := l.expr(e.Recv)
	baseTy := recv.Ty()
	if ref, ok := baseTy.(*types.Ref); ok {
		baseTy = ref.Elem
	}
	if c, ok := baseTy.(*types.Con); ok {
		if ft, ok := l.r.ForeignType(c.Name); ok {
			if sig, ok := ft.Methods[e.Name]; ok {
				return &core.ForeignCall{
					Typed:    core.Typed{T: l.typeOf(e)},
					Path:     ft.ImportPath,
					Recv:     recv,
					GoName:   sig.GoName,
					Args:     l.exprs(e.Args),
					Variadic: sig.Variadic,
				}
			}
		}
	}
	return &core.Dispatch{
		Typed:  core.Typed{T: l.typeOf(e)},
		Recv:   recv,
		Method: e.Name,
		Args:   l.exprs(e.Args),
		TyArgs: l.tyArgs(l.info.CallTypeArgs[e]),
	}
}

// debugCall lifts `debug::print(x)` / `debug::printf(fmt, ā)` to an application of
// a compiler intrinsic (a SymBuiltin), which translate expands to os.Stderr +
// reiShow at emit time. printf's format literal is split here, at its `{}` holes,
// and handed on structurally: the arguments alternate segment, value, segment, …,
// 2n+1 of them for n holes. The split belongs here because it needs the raw lexeme
// and core carries none (ELABORATION.md §6.3).
func (l *lifter) debugCall(e *surface.MethodCall) core.Expr {
	args := l.exprs(e.Args)
	if e.Name == "printf" {
		args = l.formatArgs(e.Args)
	}
	params := make([]types.Type, len(args))
	for i, a := range args {
		params[i] = a.Ty()
	}
	if e.Name == "abort" {
		retT := l.typeOf(e)
		fn := &core.Var{
			Typed: core.Typed{T: &types.Fn{Params: params, Result: retT}},
			Sym:   core.Symbol{Name: "debug.abort", Kind: core.SymBuiltin},
		}
		return &core.App{Typed: core.Typed{T: retT}, Fn: fn, Args: args}
	}
	fn := &core.Var{
		Typed: core.Typed{T: &types.Fn{Params: params, Result: types.Unit}},
		Sym:   core.Symbol{Name: "debug." + e.Name, Kind: core.SymBuiltin},
	}
	return &core.App{Typed: core.Typed{T: types.Unit}, Fn: fn, Args: args}
}

// formatArgs splits printf's format literal at its interpolation holes and
// interleaves the segments with the values filling them. The checker has already
// required a literal format and matched the hole count to the argument count
// (prelude.go), so a deviation here is an internal inconsistency, not a user error.
func (l *lifter) formatArgs(args []surface.Expr) []core.Expr {
	lit, ok := args[0].(*surface.Literal)
	if !ok || lit.Kind != surface.LitString {
		l.fail("debug.printf format is not a string literal")
		return l.exprs(args)
	}
	segs := strlit.FormatSegments(lit.Lit)
	values := l.exprs(args[1:])
	if len(values) != len(segs)-1 {
		l.fail("debug.printf has %d placeholder(s) and %d argument(s)", len(segs)-1, len(values))
		return l.exprs(args)
	}
	out := make([]core.Expr, 0, 2*len(segs)-1)
	for i, seg := range segs {
		if i > 0 {
			out = append(out, values[i-1])
		}
		out = append(out, l.stringLit(seg))
	}
	return out
}

// stringLit builds a core string literal holding s (already decoded).
func (l *lifter) stringLit(s string) core.Expr {
	return &core.Lit{Typed: core.Typed{T: types.String}, Value: core.StringValue(s)}
}

// moduleCall lifts a prelude module primitive (`slice.map`, `map.get`, …) to an
// application of a compiler intrinsic; translate emits the inlined reilib_ helper.
func (l *lifter) moduleCall(mod string, e *surface.MethodCall) core.Expr {
	fn := &core.Var{
		Typed: core.Typed{T: &types.Fn{Params: l.argTypes(e.Args), Result: l.typeOf(e)}},
		Sym:   core.Symbol{Name: mod + "." + e.Name, Kind: core.SymBuiltin},
	}
	return &core.App{Typed: core.Typed{T: l.typeOf(e)}, Fn: fn, Args: l.exprs(e.Args), TyArgs: l.tyArgs(l.info.CallTypeArgs[e])}
}

// identFnType synthesizes the function type of a method-call callee from its
// argument and result types (used for cross-file/module call references, whose
// callee node the checker does not type directly).
func (l *lifter) identFnType(e *surface.MethodCall) types.Type {
	return &types.Fn{Params: l.argTypes(e.Args), Result: l.typeOf(e)}
}

// argTypes is the resolved types of a call's arguments — the single source of
// truth for synthesizing an intrinsic/foreign callee's parameter types.
func (l *lifter) argTypes(args []surface.Expr) []types.Type {
	ts := make([]types.Type, len(args))
	for i, a := range args {
		ts[i] = l.typeOf(a)
	}
	return ts
}

func isDynamic(t types.Type) bool {
	c, ok := t.(*types.Con)
	return ok && c.Name == "Dynamic"
}

func (l *lifter) closure(e *surface.Closure) core.Expr {
	ft, ok := l.typeOf(e).(*types.Fn)
	if !ok {
		l.fail("closure without a function type")
		return l.unit()
	}
	lam := &core.Lam{Typed: core.Typed{T: ft}}
	var prologue []core.Stmt // destructuring params bind in the body
	for i, p := range e.Params {
		pt := types.Type(types.Unit)
		if i < len(ft.Params) {
			pt = ft.Params[i]
		}
		switch pat := p.Pat.(type) {
		case *surface.BindPat:
			lam.Params = append(lam.Params, core.Param{Name: pat.Name, Ty: pt})
		case *surface.WildcardPat:
			lam.Params = append(lam.Params, core.Param{Name: "_", Ty: pt})
		default:
			// A destructuring parameter (`|(a, b)|`) binds through a fresh parameter
			// name: `let <pat> = <param>` prepended to the body.
			name := fmt.Sprintf("__p%d", i)
			lam.Params = append(lam.Params, core.Param{Name: name, Ty: pt})
			prologue = append(prologue, &core.Let{
				Pat:  l.pattern(pat, pt),
				Init: &core.Var{Typed: core.Typed{T: pt}, Sym: core.Symbol{Name: name, Kind: core.SymParam}},
			})
		}
	}
	body := l.expr(e.Body)
	if len(prologue) > 0 {
		body = &core.Block{Typed: core.Typed{T: body.Ty()}, Stmts: prologue, Result: body}
	}
	lam.Body = body
	return lam
}

func (l *lifter) matchExpr(e *surface.MatchExpr) core.Expr {
	m := &core.Match{Typed: core.Typed{T: l.typeOf(e)}, Scrutinee: l.expr(e.Scrutinee)}
	scrutT := l.typeOf(e.Scrutinee)
	for _, arm := range e.Arms {
		var guard core.Expr
		if arm.Guard != nil {
			guard = l.expr(arm.Guard)
		}
		m.Arms = append(m.Arms, core.MatchArm{Pat: l.pattern(arm.Pat, scrutT), Guard: guard, Body: l.expr(arm.Body)})
	}
	return m
}

// variantFieldTypes returns the resolved field types of a constructor's variant.
func (l *lifter) variantFieldTypes(ref *typecheck.ConRef) []types.Type {
	if v, ok := l.variantDef(ref); ok {
		return l.zonkAll(v.Fields)
	}
	return nil
}

// variantDef returns the resolved shape of a constructor's variant.
func (l *lifter) variantDef(ref *typecheck.ConRef) (typecheck.VariantShape, bool) {
	return l.r.Variant(ref.ADT, ref.Variant)
}

// pathMember lifts a `Recv::name` value. The common case is a static member —
// `Type::method` as a first-class function value: an ADT instance method becomes
// its shared free function (self-first), an associated function its free
// function; both carry instantiation type args when generic.
func (l *lifter) pathMember(e *surface.FieldAccess) core.Expr {
	if id, ok := e.Recv.(*surface.Ident); ok {
		if pkg, ok := l.r.FFIPackage(id.Name); ok {
			if v := pkg.Values[e.Name]; v != nil {
				return &core.Var{Typed: core.Typed{T: l.typeOf(e)}, Sym: core.Symbol{Module: pkg.Path, Stem: pkg.Name, Name: v.GoName, Kind: core.SymForeign}}
			}
		}
		if mod, ok := l.r.ReiModule(id.Name); ok {
			sym := core.Symbol{Name: e.Name, Stem: id.Name, Kind: core.SymTopFn}
			if !mod.SamePackage {
				sym = core.Symbol{Module: mod.GoImportPath, Stem: mod.GoPkgName, Name: e.Name, Kind: core.SymCrossPkg}
			}
			return &core.Var{Typed: core.Typed{T: l.typeOf(e)}, TyArgs: l.tyArgs(l.info.CallTypeArgs[e]), Sym: sym}
		}
		if typecheck.IsPreludeModule(id.Name) {
			return &core.Var{Typed: core.Typed{T: l.typeOf(e)}, TyArgs: l.tyArgs(l.info.CallTypeArgs[e]), Sym: core.Symbol{Name: id.Name + "." + e.Name, Kind: core.SymBuiltin}}
		}
	}
	if v := l.methodValue(e); v != nil {
		return v
	}
	l.fail("path member access %q is not yet supported", e.Name)
	return l.unit()
}

func (l *lifter) recordLit(e *surface.RecordLit) core.Expr {
	recTy := l.typeOf(e)
	rec := &core.Record{Typed: core.Typed{T: recTy}}
	var fStruct *typecheck.ForeignTypeShape
	if c, ok := recTy.(*types.Con); ok {
		if ft, ok := l.r.ForeignType(c.Name); ok && ft.IsStruct {
			fStruct = &ft
			if ft.ImportPath != "" {
				l.foreignImports = append(l.foreignImports, core.Import{Path: ft.ImportPath, Alias: ft.PkgName})
			}
		}
	}
	for _, fi := range e.Fields {
		var goName string
		var unopt core.FieldUnopt
		if fStruct != nil {
			for _, ff := range fStruct.Fields {
				if ff.ReiName == fi.Name {
					goName = ff.GoName
					if ff.UnoptPtr {
						unopt = core.UnoptPtr
					} else if ff.UnoptSlice {
						unopt = core.UnoptPtrSlice
					} else if ff.UnoptErr || ff.UnoptIface {
						unopt = core.UnoptVal
					}
					break
				}
			}
		}
		if fi.Value == nil {
			rec.Fields = append(rec.Fields, core.FieldInit{
				Name:   fi.Name,
				GoName: goName,
				Unopt:  unopt,
				Value:  &core.Var{Typed: core.Typed{T: l.recordFieldType(recTy, fi.Name)}, Sym: core.Symbol{Name: fi.Name, Kind: core.SymLocal}},
			})
			continue
		}
		rec.Fields = append(rec.Fields, core.FieldInit{Name: fi.Name, GoName: goName, Unopt: unopt, Value: l.expr(fi.Value)})
	}
	return rec
}

func (l *lifter) recordFieldType(recTy types.Type, field string) types.Type {
	if c, ok := recTy.(*types.Con); ok {
		if def, ok := l.r.Record(c.Name); ok {
			for _, f := range def.Fields {
				if f.Name == field {
					return l.zonk(f.Type)
				}
			}
		}
		if ft, ok := l.r.ForeignType(c.Name); ok && ft.IsStruct {
			for _, ff := range ft.Fields {
				if ff.ReiName == field {
					return l.zonk(ff.Type)
				}
			}
		}
	}
	return types.Unit
}

func (l *lifter) pattern(p surface.Pattern, t types.Type) core.Pattern {
	switch p := p.(type) {
	case *surface.BindPat:
		return &core.BindPat{Typed: core.Typed{T: t}, Name: p.Name}
	case *surface.WildcardPat:
		return &core.WildcardPat{Typed: core.Typed{T: t}}
	case *surface.LitPat:
		return &core.LitPat{Typed: core.Typed{T: t}, Value: l.litPatValue(p)}
	case *surface.OrPat:
		or := &core.OrPat{Typed: core.Typed{T: t}}
		for _, a := range p.Alts {
			or.Alts = append(or.Alts, l.pattern(a, t))
		}
		return or
	case *surface.TuplePat:
		tp := &core.TuplePat{Typed: core.Typed{T: t}}
		var elems []types.Type
		if tt, ok := t.(*types.Tuple); ok {
			elems = tt.Elems
		}
		for i, sub := range p.Elems {
			et := types.Type(types.Unit)
			if i < len(elems) {
				et = elems[i]
			}
			tp.Elems = append(tp.Elems, l.pattern(sub, et))
		}
		return tp
	case *surface.AsPat:
		return &core.AsPat{Typed: core.Typed{T: t}, Name: p.Name, Pat: l.pattern(p.Pat, t)}
	case *surface.SlicePat:
		sp := &core.SlicePat{Typed: core.Typed{T: t}}
		elemT := types.Type(types.Unit)
		if c, ok := t.(*types.Con); ok && c.Name == "Slice" && len(c.Args) == 1 {
			elemT = c.Args[0]
		}
		for _, sub := range p.Elems {
			sp.Elems = append(sp.Elems, l.pattern(sub, elemT))
		}
		if p.HasRest {
			r := p.Rest
			sp.Rest = &r
		}
		return sp
	case *surface.RecordPat:
		rp := &core.RecordPat{Typed: core.Typed{T: t}}
		for _, fp := range p.Fields {
			ft := l.recordFieldType(t, fp.Name)
			var sub core.Pattern
			if fp.Pat == nil {
				sub = &core.BindPat{Typed: core.Typed{T: ft}, Name: fp.Name}
			} else {
				sub = l.pattern(fp.Pat, ft)
			}
			rp.Fields = append(rp.Fields, core.FieldPat{Name: fp.Name, Pat: sub})
		}
		return rp
	case *surface.ConPat:
		ref := l.info.Cons[p]
		if ref == nil {
			l.fail("unresolved constructor pattern %s", p.Con.Name)
			return &core.WildcardPat{Typed: core.Typed{T: t}}
		}
		cp := &core.ConPat{Typed: core.Typed{T: t}, Con: core.ConRef{Ty: ref.ADT, Variant: ref.Variant}}
		if p.Fields != nil {
			// Record-form `.C { f, f: p }`: normalize to positional in declared field
			// order, so the same field-binding path serves both forms.
			vd, ok := l.variantDef(ref)
			if !ok {
				l.fail("no variant def for %s.%s", ref.ADT, ref.Variant)
				return cp
			}
			provided := map[string]*surface.FieldPat{}
			for _, fp := range p.Fields {
				provided[fp.Name] = fp
			}
			for i, fname := range vd.FieldNames {
				ft := types.Type(types.Unit)
				if i < len(vd.Fields) {
					ft = l.zonk(vd.Fields[i])
				}
				switch fp := provided[fname]; {
				case fp == nil:
					cp.Args = append(cp.Args, &core.WildcardPat{Typed: core.Typed{T: ft}})
				case fp.Pat == nil: // punned `{ f }` binds f
					cp.Args = append(cp.Args, &core.BindPat{Typed: core.Typed{T: ft}, Name: fname})
				default:
					cp.Args = append(cp.Args, l.pattern(fp.Pat, ft))
				}
			}
			return cp
		}
		fieldTypes := l.variantFieldTypes(ref)
		for i, sub := range p.Args {
			ft := types.Type(types.Unit)
			if i < len(fieldTypes) {
				ft = fieldTypes[i]
			}
			cp.Args = append(cp.Args, l.pattern(sub, ft))
		}
		return cp
	default:
		l.fail("unsupported pattern %T", p)
		return &core.WildcardPat{Typed: core.Typed{T: t}}
	}
}

// litPatValue is the decoded value of a literal pattern (ELABORATION.md §6.3).
func (l *lifter) litPatValue(p *surface.LitPat) core.Value {
	return l.decodeLit(p.Kind, p.Lit)
}

func (l *lifter) symbolOf(e *surface.Ident) core.Symbol {
	kind := core.SymUnknown
	if id, ok := l.info.Idents[e]; ok {
		kind = symbolKind(id.Kind)
	}
	sym := core.Symbol{Name: e.Name, Kind: kind}
	if kind == core.SymTopFn {
		sym.Stem = l.stem // a same-file top-level function (for file-qualified naming)
	}
	return sym
}

func (l *lifter) unit() core.Expr {
	return &core.Lit{Typed: core.Typed{T: types.Unit}, Value: core.UnitValue()}
}

// exportLevel maps a method's `pub` flag directly to its export level. Methods do
// NOT obey the package-facade rule that governs top-level names (exportOf): a method
// is reached through its owner type, never as a package-level `stem::item`, so its
// Go name is always exported and its level follows `pub` alone. Top-level functions,
// types, interfaces, and aliases use exportOf (the facade set) instead.
func exportLevel(pub bool) core.ExportLevel {
	if pub {
		return core.External
	}
	return core.Internal
}

func symbolKind(k typecheck.IdentKind) core.SymbolKind {
	switch k {
	case typecheck.IdentLocal:
		return core.SymLocal
	case typecheck.IdentParam:
		return core.SymParam
	case typecheck.IdentFunc:
		return core.SymTopFn
	case typecheck.IdentBuiltin:
		return core.SymBuiltin
	default:
		return core.SymUnknown
	}
}

// litValue is the decoded value of a literal expression (ELABORATION.md §6.3).
func (l *lifter) litValue(e *surface.Literal) core.Value {
	return l.decodeLit(e.Kind, e.Lit)
}

// decodeLit turns a surface literal's kind and lexeme into the value core carries
// (ELABORATION.md §6.3). This is the last place rei's literal syntax is read: the
// lexer has already rejected a malformed literal (SYNTAX.md §5), so a parse failure
// here is a range violation.
func (l *lifter) decodeLit(k surface.LitKind, lit string) core.Value {
	switch k {
	case surface.LitInt:
		// Base 0 reads rei's radix prefixes and `_` separators, which coincide with
		// Go's. A literal is never negative — negation is a unary node over it — so
		// unsigned is the right domain.
		v, err := strconv.ParseUint(lit, 0, 64)
		if err != nil {
			l.fail("integer literal %s is out of range", lit)
		}
		return core.IntValue(v)
	case surface.LitFloat:
		v, err := strconv.ParseFloat(lit, 64)
		if err != nil {
			l.fail("floating-point literal %s is out of range", lit)
		}
		return core.FloatValue(v)
	case surface.LitString:
		return core.StringValue(strlit.Decode(lit))
	case surface.LitByte:
		b, ok := strlit.DecodeByte(lit)
		if !ok {
			l.fail("byte literal %s does not denote a single byte", lit)
		}
		return core.ByteValue(b)
	case surface.LitBool:
		return core.BoolValue(lit == "true")
	default:
		return core.UnitValue()
	}
}

// base elaborates a projection receiver, inserting the explicit deref a reference
// receiver implies: `r.f` on `r: &T` is `select(unary(*, r), f)`. Core states the deref
// rather than leaning on Go's implicit one (CORE_IR.md §1.5), which is what makes mut(lv)
// decidable over core (§3.4) — `c.value = …` on `c: &mut Counter` is a write through the
// reference, and only the deref node says so.
func (l *lifter) base(e surface.Expr) core.Expr {
	x := l.expr(e)
	for {
		r, ok := x.Ty().(*types.Ref)
		if !ok {
			return x
		}
		x = &core.Unary{Typed: core.Typed{T: r.Elem}, Op: core.Deref, X: x}
	}
}

func unOp(k surface.UnOp) (core.UnOp, bool) {
	switch k {
	case surface.Neg:
		return core.Neg, true
	case surface.Not:
		return core.Not, true
	case surface.Deref:
		return core.Deref, true
	case surface.Ref:
		return core.Ref, true
	default:
		return 0, false
	}
}

func binOp(k surface.BinOp) (core.BinOp, bool) {
	switch k {
	case surface.Add:
		return core.Add, true
	case surface.Sub:
		return core.Sub, true
	case surface.Mul:
		return core.Mul, true
	case surface.Quo:
		return core.Quo, true
	case surface.Rem:
		return core.Rem, true
	case surface.Eq:
		return core.Eq, true
	case surface.Ne:
		return core.Ne, true
	case surface.Lt:
		return core.Lt, true
	case surface.Le:
		return core.Le, true
	case surface.Gt:
		return core.Gt, true
	case surface.Ge:
		return core.Ge, true
	case surface.And:
		return core.And, true
	case surface.Or:
		return core.Or, true
	case surface.BitAnd:
		return core.BitAnd, true
	case surface.BitOr:
		return core.BitOr, true
	case surface.BitXor:
		return core.BitXor, true
	case surface.Shl:
		return core.Shl, true
	case surface.Shr:
		return core.Shr, true
	default:
		return 0, false
	}
}
