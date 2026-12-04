package codegen

import (
	"fmt"
	goast "go/ast"
	"go/format"
	gotoken "go/token"
	"sort"
	"strconv"
	"strings"

	"rei.dev/core"
	typesys "rei.dev/types"
)

// Translate lowers a typed core module to Go source — the ⟦·⟧ of
// docs/spec/CODEGEN.md. Unlike the legacy surface-walking generator, it is a
// total fold over the core tree: every type and resolution is read off the node,
// never from a side table. It reuses the low-level go/ast builders, the name
// policy, and the runtime/prelude machinery of this package.
//
// It handles every core node kind: a well-typed program that passes core.Lint
// always lowers to compilable Go. An unhandled state is therefore a compiler-bug
// invariant, not a user error — it panics via unreachable() rather than degrading
// to a returned error. The error result is reserved for a genuine internal
// failure to print the assembled Go (format.Node).
func Translate(m *core.Module, pkgName string) (code string, err error) {
	t := &transCtx{
		Usage:          newUsage(),
		pkgName:        pkgName,
		importSel:      map[string]string{},
		importAlias:    map[string]string{},
		topNames:       map[string]string{},
		typeCollide:    map[string]bool{},
		declaredTypes:  map[string]bool{},
		adtNames:       map[string]bool{},
		ifaceNames:     map[string]bool{},
		variants:       map[string]*core.Variant{},
		adtVariants:    map[string][]string{},
		methodsOf:      map[string][]*core.Method{},
		ordTypes:       map[string]bool{},
		adtTypeParams:  map[string][]core.TypeParam{},
		reexportedADTs: map[string]string{},
		reexportedOrds: map[string]ordReexport{},
	}
	t.registerBuiltinADTs()
	t.buildImports(m)
	t.buildForeign(m)
	t.buildNames(m)
	var decls []goast.Decl
	for _, d := range m.Decls {
		decls = append(decls, t.decl(d)...)
	}

	fset := gotoken.NewFileSet()
	var body strings.Builder
	for i, d := range decls {
		if i > 0 {
			body.WriteString("\n\n")
		}
		if err := format.Node(&body, fset, d); err != nil {
			return "", fmt.Errorf("internal error: could not print generated declaration: %w", err)
		}
	}

	// The prelude assembly is shared with the legacy backend (runtime): it emits the
	// Option/Result aliases to the shared std package, the tuple/FFI/combinator
	// runtime, and reiShow — and registers the imports each needs as a side effect,
	// so it must run before the import block is written.
	prelude := t.runtime(t)

	var out strings.Builder
	fmt.Fprintf(&out, "package %s\n\n", pkgName)
	if len(t.imports) > 0 {
		imps := make([]string, 0, len(t.imports))
		for imp := range t.imports {
			imps = append(imps, imp)
		}
		sort.Strings(imps)
		out.WriteString("import (\n")
		for _, imp := range imps {
			if al := t.importAlias[imp]; al != "" {
				fmt.Fprintf(&out, "\t%s %q\n", al, imp)
			} else {
				fmt.Fprintf(&out, "\t%q\n", imp)
			}
		}
		out.WriteString(")\n\n")
	}
	out.WriteString(prelude)
	out.WriteString(body.String())
	out.WriteString("\n")

	src := out.String()
	formatted, ferr := format.Source([]byte(src))
	if ferr != nil {
		return src, fmt.Errorf("internal error: generated Go did not parse: %w", ferr)
	}
	return string(formatted), nil
}

// transCtx carries the translation state: the runtime/import sink, the lexical
// scope stack for shadow-safe local names, and the package's top-level Go-name
// table (a minimal Resolver until the full one lands).
// All type-indexed state below is keyed by a type's CANONICAL Go name — its bare
// UpperIdent name, file-qualified to `stem_Name` only when the same name is declared
// in more than one file of the package (MODULES.md §4). A type REFERENCE resolves to
// that canonical name via goTypeName: a bare `Con` name belongs to the file of the
// declaration currently being translated (curStem); a `stem.Name` Con is that
// sibling's. This is the whole-package naming decision (decision #5), kept here.
type transCtx struct {
	*Usage
	pkgName        string
	scopes         []map[string]string
	shadowN        int
	tmpN           int
	curStem        string            // file stem of the decl being translated (for bare type refs)
	importSel      map[string]string // imported-package selector -> Go import path (for cross-package types)
	importAlias    map[string]string
	topNames       map[string]string           // rei top-level fn name -> Go name
	typeCollide    map[string]bool             // bare type name declared in >1 file (needs qualification)
	declaredTypes  map[string]bool             // canonical Go names of declared user types (records/ADTs/interfaces/aliases)
	adtNames       map[string]bool             // declared sum-type canonical names (type-switch scrutinees)
	ifaceNames     map[string]bool             // declared interface canonical names
	variants       map[string]*core.Variant    // "CanonicalType.Variant" -> variant (field names/order)
	adtVariants    map[string][]string         // canonical ADT name -> variant names in declaration order
	methodsOf      map[string][]*core.Method   // canonical owner type name -> its impl methods
	ordTypes       map[string]bool             // canonical names with derive(Ord) (need a generated comparator)
	adtTypeParams  map[string][]core.TypeParam // canonical ADT/record name -> its declared type params (with bounds)
	reexportedADTs map[string]string
	reexportedOrds map[string]ordReexport
}

type ordReexport struct {
	target     string
	typeParams []core.TypeParam
}

func (t *transCtx) freshTmp() string {
	t.tmpN++
	return "__m" + strconv.Itoa(t.tmpN)
}

// qualType is a declared type's canonical Go name: bare when unique across the
// package, file-qualified (`stem_Name`) when the same name is declared in more than
// one file (MODULES.md §4). stem is the declaring file's stem.
func (t *transCtx) qualType(stem, bare string) string {
	if t.typeCollide[bare] {
		return goSafe(stem) + "_" + bare
	}
	return bare
}

// goTypeName resolves a core type reference name to its canonical Go name. A
// `stem.Name` reference (a sibling file's type, as the checker names it) resolves in
// that sibling's file; a bare `Name` is a type of the file currently being
// translated (curStem) — or, for a prelude/builtin name, itself (never colliding).
func (t *transCtx) goTypeName(name string) string {
	stem, bare := t.curStem, name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		stem, bare = name[:i], name[i+1:]
	}
	return t.qualType(stem, bare)
}

// registerBuiltinADTs registers the prelude Option/Result sum types so their
// construction and match lower through the ordinary ADT path. Their Go definitions
// live in the shared rei.dev/std package; a consuming file aliases to it (runtime),
// so a value of Option is the SAME Go type across every compiled rei library.
func (t *transCtx) registerBuiltinADTs() {
	t.adtNames["Option"] = true
	t.adtNames["Result"] = true
	t.variants["Option.Some"] = &core.Variant{Name: "Some", Fields: []core.Field{{}}}
	t.variants["Option.None"] = &core.Variant{Name: "None"}
	t.variants["Result.Ok"] = &core.Variant{Name: "Ok", Fields: []core.Field{{}}}
	t.variants["Result.Err"] = &core.Variant{Name: "Err", Fields: []core.Field{{}}}
}

// declaresType reports whether this module declares a prelude type itself (the
// stdlib option/result source), so runtime() suppresses a self-alias. Satisfies
// the typeDeclarer interface shared with the legacy backend.
func (t *transCtx) declaresType(name string) bool {
	_, ok := t.adtVariants[name]
	return ok
}

// Shadow-renaming (CODEGEN.md §5), mirroring the legacy backend: rei allows
// re-binding a name in one block, Go does not, so a within-scope clash gets a
// fresh Go name and references resolve to the binding currently in scope.

func (t *transCtx) pushScope() { t.scopes = append(t.scopes, map[string]string{}) }
func (t *transCtx) popScope()  { t.scopes = t.scopes[:len(t.scopes)-1] }

func (t *transCtx) declare(name string) string {
	if name == "_" {
		return "_"
	}
	if len(t.scopes) == 0 {
		t.pushScope()
	}
	top := t.scopes[len(t.scopes)-1]
	goName := goSafe(name)
	_, clash := top[name]
	_, importClash := t.importSel[name]
	_, topFnClash := t.topNames[name]
	if !topFnClash {
		for _, v := range t.topNames {
			if v == goName {
				topFnClash = true
				break
			}
		}
	}
	if clash || importClash || topFnClash || name == "option" || name == "result" || name == "tuple" {
		t.shadowN++
		goName = fmt.Sprintf("%s__%d", goSafe(name), t.shadowN)
	}
	top[name] = goName
	return goName
}

func (t *transCtx) resolve(name string) string {
	for i := len(t.scopes) - 1; i >= 0; i-- {
		if g, ok := t.scopes[i][name]; ok {
			return g
		}
	}
	return goSafe(name)
}

// buildImports records each imported package's Go selector → import path, so a
// cross-package type reference (a `Con` named `selector.Type`, as the checker
// qualifies it) resolves to `selector.Type` plus the right `import`. The selector
// is the import alias, else the last path element (the Go package name convention).
func (t *transCtx) buildImports(m *core.Module) {
	for _, im := range m.Imports {
		path := im.Path
		if unq, err := strconv.Unquote(path); err == nil {
			path = unq // ast keeps the raw string-literal quotes
		}
		last := path
		if i := strings.LastIndexByte(last, '/'); i >= 0 {
			last = last[i+1:]
		}
		rawSel := im.Alias
		if rawSel == "" {
			rawSel = last
		}
		sel := t.effectiveSel(rawSel, path)
		t.importSel[rawSel] = path
		t.importSel[sel] = path
		if sel != "" && sel != last {
			t.importAlias[path] = sel
		}
	}
}

func (t *transCtx) effectiveSel(alias, path string) string {
	if prev := t.importAlias[path]; prev != "" {
		return prev
	}
	if alias != "" {
		return alias
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

// crossPkgType splits a `selector.Type` type name and reports the Go import path
// when the selector names an imported package (as opposed to a sibling file stem).
func (t *transCtx) crossPkgType(name string) (sel, bare, path string, ok bool) {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return "", "", "", false
	}
	rawSel := name[:i]
	bare = name[i+1:]
	path, ok = t.importSel[rawSel]
	if !ok {
		return "", "", "", false
	}
	sel = rawSel
	if al := t.importAlias[path]; al != "" {
		sel = al
	}
	return sel, bare, path, true
}

// typeKey is the key under which a type reference's codegen state (adtNames,
// variants, ordTypes, …) is stored: an imported type keeps its Go
// selector-qualified name as-is (registered by buildForeign); a local/sibling type
// uses its collision-qualified canonical name.
func (t *transCtx) typeKey(conName string) string {
	if _, _, _, ok := t.crossPkgType(conName); ok {
		return conName
	}
	return t.goTypeName(conName)
}

func (t *transCtx) buildForeign(m *core.Module) {
	for i := range m.Foreign {
		ft := &m.Foreign[i]
		t.declaredTypes[ft.Name] = true
		if ft.IsInterface {
			t.ifaceNames[ft.Name] = true
		}
		for _, dv := range ft.Derives {
			if dv == "Ord" {
				t.ordTypes[ft.Name] = true
			}
		}
		if ft.IsSum {
			t.adtNames[ft.Name] = true
			for j := range ft.Variants {
				v := &ft.Variants[j]
				t.variants[ft.Name+"."+v.Name] = v
				t.adtVariants[ft.Name] = append(t.adtVariants[ft.Name], v.Name)
			}
		}
	}
}

// buildNames records the Go name of each top-level declaration so a reference to
// a top-level function resolves to the right (exported/qualified) Go name.
func (t *transCtx) buildNames(m *core.Module) {
	// Detect top-level function AND type names defined in more than one file so they
	// can be file-qualified (the structural replacement for the old FnScheme/topNames
	// key machinery). Functions and types share no Go namespace collision here — each
	// is tracked separately — but both qualify on a same-name-across-files clash.
	fnStems := map[string]map[string]bool{}
	typeStems := map[string]map[string]bool{}
	addStem := func(m map[string]map[string]bool, name, stem string) {
		if m[name] == nil {
			m[name] = map[string]bool{}
		}
		m[name][stem] = true
	}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *core.FnDecl:
			addStem(fnStems, d.Name, d.Stem)
		case *core.ReexportDecl:
			addStem(fnStems, d.Name, d.Stem)
		case *core.TypeDecl:
			addStem(typeStems, d.Name, d.Stem)
		case *core.InterfaceDecl:
			addStem(typeStems, d.Name, d.Stem)
		case *core.AliasDecl:
			addStem(typeStems, d.Name, d.Stem)
		}
	}
	for name, stems := range typeStems {
		if len(stems) > 1 {
			t.typeCollide[name] = true
		}
	}
	for _, d := range m.Decls {
		ad, ok := d.(*core.AliasDecl)
		if !ok || ad.Export != core.External {
			continue
		}
		targetCon, ok := ad.Target.(*typesys.Con)
		if !ok {
			continue
		}
		targetStem, targetBare := ad.Stem, targetCon.Name
		if i := strings.LastIndexByte(targetCon.Name, '.'); i >= 0 {
			targetStem, targetBare = targetCon.Name[:i], targetCon.Name[i+1:]
		}
		if targetBare != ad.Name {
			continue
		}
		for _, other := range m.Decls {
			if td, ok := other.(*core.TypeDecl); ok && td.Stem == targetStem && td.Name == targetBare {
				if t.typeCollide[ad.Name] {
					if _, isSum := td.Body.(*core.SumBody); isSum {
						t.reexportedADTs[ad.Name] = t.qualType(td.Stem, td.Name)
					}
				}
				for _, dv := range td.Derives {
					if dv == "Ord" && t.typeCollide[ad.Name] {
						t.reexportedOrds[ad.Name] = ordReexport{target: t.qualType(td.Stem, td.Name), typeParams: td.TypeParams}
					}
				}
			}
		}
	}
	for _, d := range m.Decls {
		switch d := d.(type) {
		case *core.FnDecl:
			t.registerTopName(d.Stem, d.Name, d.Export, len(fnStems[d.Name]) > 1)
		case *core.ReexportDecl:
			t.registerTopName(d.Stem, d.Name, d.Export, len(fnStems[d.Name]) > 1)
		case *core.AliasDecl:
			t.declaredTypes[t.qualType(d.Stem, d.Name)] = true
		case *core.InterfaceDecl:
			gn := t.qualType(d.Stem, d.Name)
			t.declaredTypes[gn] = true
			t.ifaceNames[gn] = true
			t.adtTypeParams[gn] = d.TypeParams
		case *core.TypeDecl:
			gn := t.qualType(d.Stem, d.Name)
			t.declaredTypes[gn] = true
			t.adtTypeParams[gn] = d.TypeParams
			for _, dv := range d.Derives {
				if dv == "Ord" {
					t.ordTypes[gn] = true
				}
			}
			if sb, ok := d.Body.(*core.SumBody); ok {
				t.adtNames[gn] = true
				for i := range sb.Variants {
					v := &sb.Variants[i]
					t.variants[gn+"."+v.Name] = v
					t.adtVariants[gn] = append(t.adtVariants[gn], v.Name)
				}
			}
		case *core.ImplDecl:
			owner := t.qualType(d.Stem, d.Type)
			for i := range d.Methods {
				t.methodsOf[owner] = append(t.methodsOf[owner], &d.Methods[i])
			}
		}
	}
}

// isInterfaceType reports whether a rei type lowers to a Go interface (an ADT,
// Option/Result, Dynamic, or a declared interface), so a binding of it must carry
// the interface type rather than an inferred concrete variant.
func (t *transCtx) isInterfaceType(ty typesys.Type) bool {
	c, ok := ty.(*typesys.Con)
	if !ok {
		return false
	}
	switch c.Name {
	case "Option", "Result", "Dynamic", "Error":
		return true
	}
	gn := t.typeKey(c.Name)
	return t.adtNames[gn] || t.ifaceNames[gn]
}

// goName resolves a Symbol to its Go identifier.
func (t *transCtx) goName(s core.Symbol) string {
	if s.Kind == core.SymTopFn {
		return t.declGoName(s.Stem, s.Name)
	}
	return goSafe(s.Name)
}

// declGoName looks up a top-level declaration's Go name by (file stem, name),
// falling back to a bare-name entry (single-file / no collision) then goSafe.
func (t *transCtx) declGoName(stem, name string) string {
	if g, ok := t.topNames[stem+"\x00"+name]; ok {
		return g
	}
	if g, ok := t.topNames[name]; ok {
		return g
	}
	return goSafe(name)
}

// topValueGoName is the Go name of a top-level value binding (function or value
// re-export): file-qualified on a cross-file collision, else exported PascalCase
// (external) or a safe lower name.
func topValueGoName(stem, name string, export core.ExportLevel, colliding bool) string {
	if export == core.External && name != "main" {
		return exported(name)
	}
	if colliding {
		return goSafe(stem + "_" + name)
	}
	return goSafe(name)
}

// registerTopName records a top-level value binding's Go name, keyed by (stem,name)
// and — when unique — by bare name too (for same-package references).
func (t *transCtx) registerTopName(stem, name string, export core.ExportLevel, colliding bool) {
	gn := topValueGoName(stem, name, export, colliding)
	t.topNames[stem+"\x00"+name] = gn
	if !colliding {
		t.topNames[name] = gn
	}
}

func (t *transCtx) decl(d core.Decl) []goast.Decl {
	t.curStem = d.FileStem() // bare type references in this decl belong to its file
	switch d := d.(type) {
	case *core.FnDecl:
		return []goast.Decl{t.fn(d)}
	case *core.TypeDecl:
		return t.typeDecl(d)
	case *core.ImplDecl:
		return t.implDecl(d)
	case *core.InterfaceDecl:
		return t.interfaceDecl(d)
	case *core.AliasDecl:
		aliasName := t.qualType(d.Stem, d.Name)
		if d.Export == core.External {
			aliasName = d.Name
		}
		aliasTps := d.TypeParams
		aliasTarget := t.goType(d.Target)
		if len(aliasTps) == 0 {
			if targetCon, ok := d.Target.(*typesys.Con); ok && len(targetCon.Args) == 0 {
				targetKey := t.goTypeName(targetCon.Name)
				if origTps := t.adtTypeParams[targetKey]; len(origTps) > 0 {
					aliasTps = origTps
					aliasTarget = instantiate(aliasTarget, typeParamIdents(origTps))
				}
			}
		}
		decls := []goast.Decl{&goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
			Name: ident(aliasName), TypeParams: t.typeParams(aliasTps), Assign: 1, Type: aliasTarget,
		}}}}
		if targetADT, ok := t.reexportedADTs[d.Name]; ok {
			tps := t.adtTypeParams[targetADT]
			tpArgs := identExprs(exportedParamNames(tps))
			for _, vn := range t.adtVariants[targetADT] {
				rhs := instantiate(ident(targetADT+vn), tpArgs)
				decls = append(decls, &goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
					Name: ident(d.Name + vn), TypeParams: t.typeParams(tps), Assign: 1, Type: rhs,
				}}})
			}
		}
		if ord, ok := t.reexportedOrds[d.Name]; ok {
			tpArgs := typeParamIdents(ord.typeParams)
			selfT := instantiate(ident(d.Name), tpArgs)
			callFn := instantiate(ident("ReiCmp_"+ord.target), tpArgs)
			decls = append(decls, &goast.FuncDecl{
				Name: ident("ReiCmp_" + d.Name),
				Type: &goast.FuncType{
					TypeParams: t.typeParams(ord.typeParams),
					Params:     &goast.FieldList{List: []*goast.Field{field("a", selfT), field("b", selfT)}},
					Results:    results(ident("int")),
				},
				Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(callFn, ident("a"), ident("b")))}},
			})
		}
		return decls
	case *core.ReexportDecl:
		// `var Name = target` — bind the re-exported function value to this package's
		// (possibly exported) name; Go infers the type from the target.
		return []goast.Decl{&goast.GenDecl{Tok: gotoken.VAR, Specs: []goast.Spec{&goast.ValueSpec{
			Names: []*goast.Ident{ident(t.declGoName(d.Stem, d.Name))}, Values: []goast.Expr{t.expr(d.Target)},
		}}}}
	default:
		panic(unreachable("unhandled declaration %T (core.Decl is a closed set)", d))
	}
}

// interfaceDecl emits a rei interface as a Go interface: an ADT/record satisfies
// it structurally by carrying the same (exported) method set.
func (t *transCtx) interfaceDecl(id *core.InterfaceDecl) []goast.Decl {
	methods := &goast.FieldList{}
	for _, em := range id.Embeds {
		methods.List = append(methods.List, &goast.Field{Type: t.goType(em)}) // embedded interface
	}
	for _, sig := range id.Methods {
		params := &goast.FieldList{}
		for _, p := range sig.Params {
			params.List = append(params.List, &goast.Field{Type: t.goType(p.Ty)})
		}
		ft := &goast.FuncType{Params: params, Results: results(t.goType(sig.Result))}
		methods.List = append(methods.List, field(exported(sig.Name), ft))
	}
	return []goast.Decl{&goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{&goast.TypeSpec{
		Name: ident(t.qualType(id.Stem, id.Name)), TypeParams: t.typeParams(id.TypeParams), Type: &goast.InterfaceType{Methods: methods},
	}}}}
}

// implDecl emits one real Go method per rei method (Go 1.27 generic methods, so
// no static-fn + any-erased-method dual emit — decision: emit generic methods).
func (t *transCtx) implDecl(id *core.ImplDecl) []goast.Decl {
	if t.adtNames[t.qualType(id.Stem, id.Type)] {
		return t.implDeclADT(id) // ADT: shared fn + per-variant delegating methods
	}
	var decls []goast.Decl
	for i := range id.Methods {
		decls = append(decls, t.method(&id.Methods[i])) // record: a direct Go method
	}
	return decls
}

// implDeclADT lowers methods on a sum type: a Go interface cannot be a receiver,
// so the body is emitted once as a shared free function and each variant carries
// a delegating method that forwards to it (CODEGEN.md §3).
func (t *transCtx) implDeclADT(id *core.ImplDecl) []goast.Decl {
	var decls []goast.Decl
	owner := t.qualType(id.Stem, id.Type)
	ownerTps := t.adtTypeParams[owner]
	var ownerParams []string
	for _, tp := range ownerTps {
		ownerParams = append(ownerParams, exported(tp.Name))
	}
	for i := range id.Methods {
		m := &id.Methods[i]
		shared := adtMethodFn(owner, m.Name)

		// Shared function: func reiM_D_m[owner…, method…](self D[owner], params) result { body }
		t.pushScope()
		selfName := t.declare("self")
		sparams := &goast.FieldList{List: []*goast.Field{field(selfName, instantiate(ident(owner), identExprs(ownerParams)))}}
		for _, p := range m.Params {
			sparams.List = append(sparams.List, field(t.declare(p.Name), t.goType(p.Ty)))
		}
		sft := &goast.FuncType{TypeParams: t.boundedParams(ownerTps, m.TypeParams), Params: sparams, Results: results(t.goType(m.Result))}
		decls = append(decls, &goast.FuncDecl{Name: ident(shared), Type: sft, Body: &goast.BlockStmt{List: t.blockStmts(m.Body, placement{})}})
		t.popScope()

		// Delegating method per variant: func (self V[owner]) M[method](params) result { return reiM_D_m[owner,method](self, params) }
		for _, vn := range t.adtVariants[owner] {
			t.pushScope()
			recvName := t.declare("self")
			dparams := &goast.FieldList{}
			callArgs := []goast.Expr{ident(recvName)}
			for _, p := range m.Params {
				pn := t.declare(p.Name)
				dparams.List = append(dparams.List, field(pn, t.goType(p.Ty)))
				callArgs = append(callArgs, ident(pn))
			}
			dft := &goast.FuncType{TypeParams: t.typeParams(m.TypeParams), Params: dparams, Results: results(t.goType(m.Result))}
			var targs []goast.Expr
			targs = append(targs, identExprs(ownerParams)...)
			for _, mp := range m.TypeParams {
				targs = append(targs, ident(exported(mp.Name)))
			}
			fn := goast.Expr(ident(shared))
			if len(targs) > 0 {
				fn = instantiate(fn, targs)
			}
			decls = append(decls, &goast.FuncDecl{
				Recv: &goast.FieldList{List: []*goast.Field{field(recvName, instantiate(ident(owner+vn), identExprs(ownerParams)))}},
				Name: ident(exported(m.Name)), Type: dft, Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(fn, callArgs...))}},
			})
			t.popScope()
		}
	}
	return decls
}

// boundedParams builds a `[owner…, method…]` type-parameter clause, lowering
// each parameter's capability bounds to a Go constraint.
func (t *transCtx) boundedParams(owner, method []core.TypeParam) *goast.FieldList {
	fl := &goast.FieldList{}
	for _, tp := range owner {
		fl.List = append(fl.List, field(exported(tp.Name), t.goConstraint(tp.Bounds)))
	}
	for _, tp := range method {
		fl.List = append(fl.List, field(exported(tp.Name), t.goConstraint(tp.Bounds)))
	}
	if len(fl.List) == 0 {
		return nil
	}
	return fl
}

func exportedParamNames(tps []core.TypeParam) []string {
	out := make([]string, len(tps))
	for i, tp := range tps {
		out[i] = exported(tp.Name)
	}
	return out
}

func identExprs(names []string) []goast.Expr {
	if len(names) == 0 {
		return nil
	}
	out := make([]goast.Expr, len(names))
	for i, n := range names {
		out[i] = ident(n)
	}
	return out
}

func (t *transCtx) method(m *core.Method) *goast.FuncDecl {
	t.pushScope()
	defer t.popScope()
	recvName := t.declare("self")
	recvT := t.goType(m.RecvType) // owner[params] — the receiver clause declares the owner's type params
	// Only `&mut self` needs a Go pointer receiver (to mutate). `&self` (shared) and
	// `self` (owned) are value receivers, so the value type still satisfies an
	// interface / where-bound whose method takes `&self` (CODEGEN.md §3).
	if m.Recv == core.RecvRefMut {
		recvT = &goast.StarExpr{X: recvT}
	}
	params := &goast.FieldList{}
	for _, p := range m.Params {
		params.List = append(params.List, field(t.declare(p.Name), t.goType(p.Ty)))
	}
	return &goast.FuncDecl{
		Recv: &goast.FieldList{List: []*goast.Field{field(recvName, recvT)}},
		Name: ident(exported(m.Name)),
		Type: &goast.FuncType{TypeParams: t.typeParams(m.TypeParams), Params: params, Results: results(t.goType(m.Result))},
		Body: &goast.BlockStmt{List: t.blockStmts(m.Body, placement{})},
	}
}

// typeDecl emits a record type as a Go struct. ADTs (sealed interface + variant
// structs) and aliases arrive with their corpus slices.
func (t *transCtx) typeDecl(td *core.TypeDecl) []goast.Decl {
	tn := t.qualType(td.Stem, td.Name)
	switch b := td.Body.(type) {
	case *core.RecordBody:
		fields := &goast.FieldList{}
		for _, f := range b.Fields {
			fields.List = append(fields.List, field(exported(f.Name), t.goType(f.Ty)))
		}
		decls := []goast.Decl{&goast.GenDecl{
			Tok: gotoken.TYPE,
			Specs: []goast.Spec{&goast.TypeSpec{
				Name:       ident(tn),
				TypeParams: t.typeParams(td.TypeParams),
				Type:       &goast.StructType{Fields: fields},
			}},
		}}
		if t.ordTypes[tn] {
			decls = append(decls, t.deriveOrdRecord(td, b))
		}
		return decls
	case *core.SumBody:
		decls := t.adtDecl(td, b)
		if t.ordTypes[tn] {
			decls = append(decls, t.deriveOrdADT(td, b)...)
		}
		return decls
	default:
		panic(unreachable("unhandled type body %T (core has only record and sum bodies)", b))
	}
}

func isOrderOp(op core.BinOp) bool {
	return op == core.Lt || op == core.Le || op == core.Gt || op == core.Ge
}

// deriveOrdADT emits a sum type's rank function (variant index) and comparator
// (rank first, then field-wise within a variant), mirroring the legacy backend.
func (t *transCtx) deriveOrdADT(td *core.TypeDecl, sum *core.SumBody) []goast.Decl {
	tn := t.qualType(td.Stem, td.Name)
	tpArgs := typeParamIdents(td.TypeParams)
	variantT := func(vn string) goast.Expr { return instantiate(ident(tn+vn), tpArgs) }
	selfT := func() goast.Expr { return instantiate(ident(tn), tpArgs) }

	rankSwitch := &goast.TypeSwitchStmt{Assign: &goast.ExprStmt{X: &goast.TypeAssertExpr{X: ident("s")}}, Body: &goast.BlockStmt{}}
	for i, v := range sum.Variants {
		rankSwitch.Body.List = append(rankSwitch.Body.List, &goast.CaseClause{List: []goast.Expr{variantT(v.Name)}, Body: []goast.Stmt{ret(intLit(i))}})
	}
	rankFn := &goast.FuncDecl{
		Name: ident("reiRank_" + tn),
		Type: &goast.FuncType{TypeParams: t.typeParams(td.TypeParams), Params: &goast.FieldList{List: []*goast.Field{field("s", selfT())}}, Results: results(ident("int"))},
		Body: &goast.BlockStmt{List: []goast.Stmt{rankSwitch, ret(intLit(0))}},
	}

	t.imports["cmp"] = true
	rankCall := func(a goast.Expr) goast.Expr { return call(instantiate(ident("reiRank_"+tn), tpArgs), a) }
	body := []goast.Stmt{&goast.IfStmt{
		Init: &goast.AssignStmt{Lhs: []goast.Expr{ident("__ra"), ident("__rb")}, Tok: gotoken.DEFINE, Rhs: []goast.Expr{rankCall(ident("a")), rankCall(ident("b"))}},
		Cond: &goast.BinaryExpr{X: ident("__ra"), Op: gotoken.NEQ, Y: ident("__rb")},
		Body: &goast.BlockStmt{List: []goast.Stmt{ret(call(qualified("cmp", "Compare"), ident("__ra"), ident("__rb")))}},
	}}
	if anyVariantHasFieldsCore(sum) {
		sw := &goast.TypeSwitchStmt{Assign: define(ident("x"), &goast.TypeAssertExpr{X: ident("a")}), Body: &goast.BlockStmt{}}
		for _, v := range sum.Variants {
			var caseBody []goast.Stmt
			if len(v.Fields) == 0 {
				caseBody = []goast.Stmt{ret(intLit(0))}
			} else {
				caseBody = append(caseBody, define(ident("y"), &goast.TypeAssertExpr{X: ident("b"), Type: variantT(v.Name)}))
				var fcs []fieldCmpCore
				for i, f := range v.Fields {
					fn := variantGoField(&v, f, i)
					fcs = append(fcs, fieldCmpCore{ty: f.Ty, x: sel(ident("x"), fn), y: sel(ident("y"), fn)})
				}
				caseBody = append(caseBody, t.cmpFields(fcs)...)
			}
			sw.Body.List = append(sw.Body.List, &goast.CaseClause{List: []goast.Expr{variantT(v.Name)}, Body: caseBody})
		}
		body = append(body, sw)
	}
	body = append(body, ret(intLit(0)))
	cmpFn := &goast.FuncDecl{
		Name: ident("ReiCmp_" + tn),
		Type: &goast.FuncType{TypeParams: t.typeParams(td.TypeParams), Params: &goast.FieldList{List: []*goast.Field{field("a", selfT()), field("b", selfT())}}, Results: results(ident("int"))},
		Body: &goast.BlockStmt{List: body},
	}
	return []goast.Decl{rankFn, cmpFn}
}

func anyVariantHasFieldsCore(sum *core.SumBody) bool {
	for _, v := range sum.Variants {
		if len(v.Fields) > 0 {
			return true
		}
	}
	return false
}

// deriveOrdRecord emits a record's comparator: a lexicographic field-by-field
// compare in declaration order (reusing cmpFields), so `<`/`>` on a derive(Ord)
// record lowers to `reiCmp_T(a, b) <op> 0` just like an ADT. Mirrors deriveOrdADT
// for the struct (single-shape) case.
func (t *transCtx) deriveOrdRecord(td *core.TypeDecl, rec *core.RecordBody) goast.Decl {
	tn := t.qualType(td.Stem, td.Name)
	selfT := instantiate(ident(tn), typeParamIdents(td.TypeParams))
	var fcs []fieldCmpCore
	for _, f := range rec.Fields {
		gf := exported(f.Name)
		fcs = append(fcs, fieldCmpCore{ty: f.Ty, x: sel(ident("a"), gf), y: sel(ident("b"), gf)})
	}
	return &goast.FuncDecl{
		Name: ident("ReiCmp_" + tn),
		Type: &goast.FuncType{TypeParams: t.typeParams(td.TypeParams), Params: &goast.FieldList{List: []*goast.Field{field("a", selfT), field("b", selfT)}}, Results: results(ident("int"))},
		Body: &goast.BlockStmt{List: t.cmpFields(fcs)},
	}
}

type fieldCmpCore struct {
	ty   typesys.Type
	x, y goast.Expr
}

// cmpFields lowers a lexicographic field comparison: each field but the last is
// `if __c := cmp(x,y); __c != 0 { return __c }`, the last `return cmp(x,y)`.
func (t *transCtx) cmpFields(fields []fieldCmpCore) []goast.Stmt {
	if len(fields) == 0 {
		return []goast.Stmt{ret(intLit(0))}
	}
	var out []goast.Stmt
	for i, f := range fields {
		c := t.cmpFieldExpr(f.ty, f.x, f.y)
		if i == len(fields)-1 {
			out = append(out, ret(c))
		} else {
			out = append(out, &goast.IfStmt{
				Init: define(ident("__c"), c), Cond: &goast.BinaryExpr{X: ident("__c"), Op: gotoken.NEQ, Y: intLit(0)},
				Body: &goast.BlockStmt{List: []goast.Stmt{ret(ident("__c"))}},
			})
		}
	}
	return out
}

func (t *transCtx) ordCmpExpr(conName string) (goast.Expr, bool) {
	gn := t.typeKey(conName)
	if !t.ordTypes[gn] {
		return nil, false
	}
	if sel, bare, path, ok := t.crossPkgType(conName); ok {
		t.imports[path] = true
		return qualified(sel, "ReiCmp_"+bare), true
	}
	return ident("ReiCmp_" + gn), true
}

// cmpFieldExpr compares one field: a base scalar/String via cmp.Compare, a nested
// Ord type via its own comparator.
func (t *transCtx) cmpFieldExpr(ty typesys.Type, x, y goast.Expr) goast.Expr {
	if c, ok := ty.(*typesys.Con); ok {
		if cmpFn, ok := t.ordCmpExpr(c.Name); ok {
			return call(cmpFn, x, y)
		}
	}
	t.imports["cmp"] = true
	return call(qualified("cmp", "Compare"), x, y)
}

// adtDecl emits an ADT as a sealed interface plus a struct per variant with an
// unexported marker method, so each variant value satisfies the interface by
// Go's structural rule (CODEGEN.md §3). Methods and derives arrive later.
func (t *transCtx) adtDecl(td *core.TypeDecl, sum *core.SumBody) []goast.Decl {
	tn := t.qualType(td.Stem, td.Name)
	tps := t.typeParams(td.TypeParams)
	iface := &goast.InterfaceType{Methods: &goast.FieldList{List: []*goast.Field{
		{Names: []*goast.Ident{ident("is" + tn)}, Type: &goast.FuncType{Params: &goast.FieldList{}}},
	}}}
	// The ADT interface lists the instance methods defined on it, so a value
	// satisfies any interface those cover (CODEGEN.md §3); each variant carries a
	// delegating method (emitted in implDeclADT).
	for _, m := range t.methodsOf[tn] {
		if len(m.TypeParams) > 0 {
			continue // Go interface methods cannot have type parameters (a generic
			// method is reached via the concrete variant, not the interface).
		}
		params := &goast.FieldList{}
		for _, p := range m.Params {
			params.List = append(params.List, &goast.Field{Type: t.goType(p.Ty)})
		}
		mft := &goast.FuncType{Params: params, Results: results(t.goType(m.Result))}
		iface.Methods.List = append(iface.Methods.List, field(exported(m.Name), mft))
	}
	decls := []goast.Decl{&goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{
		&goast.TypeSpec{Name: ident(tn), TypeParams: tps, Type: iface},
	}}}
	for i := range sum.Variants {
		v := &sum.Variants[i]
		structName := tn + v.Name
		fields := &goast.FieldList{}
		for fi, f := range v.Fields {
			fields.List = append(fields.List, field(variantGoField(v, f, fi), t.goType(f.Ty)))
		}
		decls = append(decls,
			&goast.GenDecl{Tok: gotoken.TYPE, Specs: []goast.Spec{
				&goast.TypeSpec{Name: ident(structName), TypeParams: tps, Type: &goast.StructType{Fields: fields}},
			}},
			&goast.FuncDecl{
				Recv: &goast.FieldList{List: []*goast.Field{{Type: instantiate(ident(structName), typeParamIdents(td.TypeParams))}}},
				Name: ident("is" + tn),
				Type: &goast.FuncType{Params: &goast.FieldList{}},
				Body: &goast.BlockStmt{},
			})
	}
	return decls
}

// variantGoField is the Go struct field name for a variant field: a positional
// field uses F0/F1/…; a record-form field uses its exported label.
func variantGoField(v *core.Variant, f core.Field, i int) string {
	if v.IsRecord && f.Name != "" {
		return exported(f.Name)
	}
	return "F" + strconv.Itoa(i)
}

// adtMethodFn is the name of the shared free function an ADT generic method
// delegates to (`reiM_<owner>_<method>`) — the single source of truth for both its
// definition (implDeclADT) and its call site (dispatch), which must mint the
// identical name or the generated Go fails to link.
func adtMethodFn(owner, method string) string {
	return "reiM_" + owner + "_" + method
}

// conFieldName is the Go struct field name for the i-th field of a constructor
// pattern's variant — the single source of truth for every path that projects a
// variant field (the match type-switch, the if-chain, and irrefutable let
// destructuring), so they never disagree on a field name.
func (t *transCtx) conFieldName(con core.ConRef, i int) string {
	if v := t.variants[t.typeKey(con.Ty)+"."+con.Variant]; v != nil && i < len(v.Fields) {
		return variantGoField(v, v.Fields[i], i)
	}
	return "F" + strconv.Itoa(i)
}

// typeParamIdents renders `[A, B]` for a variant struct's method receiver.
func typeParamIdents(tps []core.TypeParam) []goast.Expr {
	if len(tps) == 0 {
		return nil
	}
	out := make([]goast.Expr, len(tps))
	for i, tp := range tps {
		out[i] = ident(exported(tp.Name))
	}
	return out
}

func (t *transCtx) fn(fn *core.FnDecl) *goast.FuncDecl {
	t.pushScope()
	defer t.popScope()
	params := &goast.FieldList{}
	for _, p := range fn.Params {
		params.List = append(params.List, field(t.declare(p.Name), t.goType(p.Ty)))
	}
	name := t.declGoName(fn.Stem, fn.Name)
	ft := &goast.FuncType{TypeParams: t.typeParams(fn.TypeParams), Params: params}
	place := placement{bare: true}
	if !t.isEntryPoint(name) {
		ft.Results = results(t.goType(fn.Result))
		place = placement{}
	}
	return &goast.FuncDecl{
		Name: ident(name),
		Type: ft,
		Body: &goast.BlockStmt{List: t.blockStmts(fn.Body, place)},
	}
}

func (t *transCtx) isEntryPoint(goName string) bool {
	return t.pkgName == "main" && goName == "main"
}

// goConstraint lowers a type parameter's rei capability bounds to a Go
// constraint: Ord→cmp.Ordered, Comparable/Eq/Hash→comparable, a user interface→
// that interface; Show/Clone (reflection-dispatched) and none→`any`.
func (t *transCtx) goConstraint(caps []*typesys.Con) goast.Expr {
	var terms []goast.Expr
	seen := map[string]bool{}
	add := func(key string, e goast.Expr) {
		if !seen[key] {
			seen[key] = true
			terms = append(terms, e)
		}
	}
	for _, cap := range caps {
		switch cap.Name {
		case "Ord":
			t.imports["cmp"] = true
			add("cmp.Ordered", qualified("cmp", "Ordered"))
		case "Comparable", "Eq", "Hash":
			add("comparable", ident("comparable"))
		case "Show", "Clone":
			// reflection-dispatched: no Go constraint
		default:
			if cap.Name == "Error" {
				add(cap.String(), ident("error"))
			} else if t.ifaceNames[t.typeKey(cap.Name)] {
				var base goast.Expr
				if sel, bare, path, ok := t.crossPkgType(cap.Name); ok {
					t.imports[path] = true
					base = qualified(sel, bare)
				} else {
					base = ident(t.goTypeName(cap.Name))
				}
				if len(cap.Args) > 0 {
					base = instantiate(base, t.goTypeArgs(cap.Args))
				}
				add(cap.String(), base)
			}
		}
	}
	switch len(terms) {
	case 0:
		return ident("any")
	case 1:
		return terms[0]
	default:
		methods := &goast.FieldList{}
		for _, tm := range terms {
			methods.List = append(methods.List, &goast.Field{Type: tm})
		}
		return &goast.InterfaceType{Methods: methods}
	}
}

// typeParams builds a Go type-parameter clause from core TypeParams, lowering
// each parameter's capability bounds to a Go constraint.
func (t *transCtx) typeParams(tps []core.TypeParam) *goast.FieldList {
	if len(tps) == 0 {
		return nil
	}
	fl := &goast.FieldList{}
	for _, tp := range tps {
		fl.List = append(fl.List, field(exported(tp.Name), t.goConstraint(tp.Bounds)))
	}
	return fl
}

// blockStmts lowers a block's statements without opening a new scope (the caller
// owns it — a function body shares its parameter scope). The trailing value is
// routed into the given placement.
func (t *transCtx) blockStmts(b *core.Block, place placement) []goast.Stmt {
	var out []goast.Stmt
	for i, s := range b.Stmts {
		// A `let` binding is emitted knowing the rest of the block, so an unused local
		// (which rei permits but Go rejects) can be masked with `_ = name`.
		if let, ok := s.(*core.Let); ok {
			out = append(out, t.letStmt(let, b.Stmts[i+1:], b.Result)...)
			continue
		}
		out = append(out, t.stmt(s)...)
	}
	if b.Result != nil {
		out = append(out, t.tailStmt(b.Result, place)...)
	} else if !place.bare {
		out = append(out, placeValue(place, unitLit()))
	}
	return out
}

// isNonDefaultNumeric reports whether ty is a numeric type whose Go representation
// differs from what Go infers for an untyped constant (int / float64) — i.e. any
// integral other than Int or any floating other than Float. Such a binding needs an
// explicit `var name T =` to pin the width.
func isNonDefaultNumeric(ty typesys.Type) bool {
	c, ok := ty.(*typesys.Con)
	if !ok {
		return false
	}
	if typesys.IsIntegral(ty) {
		return c.Name != "Int"
	}
	if typesys.IsFloating(ty) {
		return c.Name != "Float"
	}
	return false
}

// mentionsLocal reports whether a local named `name` is referenced in any of the
// given statements or the trailing result — a conservative name-occurrence scan
// (mirroring the legacy backend) used to mask an unused `let` with `_ = name`.
func mentionsLocal(name string, stmts []core.Stmt, result core.Expr) bool {
	for _, s := range stmts {
		if stmtMentions(name, s) {
			return true
		}
	}
	return result != nil && exprMentions(name, result)
}

func stmtMentions(name string, s core.Stmt) bool {
	switch s := s.(type) {
	case *core.Let:
		return exprMentions(name, s.Init)
	case *core.Assign:
		return exprMentions(name, s.LValue) || exprMentions(name, s.Value)
	case *core.ExprStmt:
		return exprMentions(name, s.X)
	}
	return false
}

// exprMentions reports whether a local named `name` occurs anywhere in e.
func exprMentions(name string, e core.Expr) bool {
	any := func(es []core.Expr) bool {
		for _, x := range es {
			if exprMentions(name, x) {
				return true
			}
		}
		return false
	}
	switch e := e.(type) {
	case *core.Var:
		return e.Sym.Kind == core.SymLocal && e.Sym.Name == name
	case *core.Tuple:
		return any(e.Elems)
	case *core.SliceLit:
		return any(e.Elems) || (e.Tail != nil && exprMentions(name, e.Tail))
	case *core.Slice:
		return exprMentions(name, e.Recv) || (e.Lo != nil && exprMentions(name, e.Lo)) || (e.Hi != nil && exprMentions(name, e.Hi))
	case *core.Unary:
		return exprMentions(name, e.X)
	case *core.Binary:
		return exprMentions(name, e.L) || exprMentions(name, e.R)
	case *core.App:
		return exprMentions(name, e.Fn) || any(e.Args)
	case *core.Dispatch:
		return exprMentions(name, e.Recv) || any(e.Args)
	case *core.Index:
		return exprMentions(name, e.Recv) || exprMentions(name, e.Index)
	case *core.Select:
		return exprMentions(name, e.Recv)
	case *core.TupleField:
		return exprMentions(name, e.Recv)
	case *core.Lam:
		return e.Body != nil && exprMentions(name, e.Body)
	case *core.Match:
		if exprMentions(name, e.Scrutinee) {
			return true
		}
		for _, arm := range e.Arms {
			if (arm.Guard != nil && exprMentions(name, arm.Guard)) || (arm.Body != nil && exprMentions(name, arm.Body)) {
				return true
			}
		}
		return false
	case *core.If:
		return exprMentions(name, e.Cond) || exprMentions(name, e.Then) || (e.Else != nil && exprMentions(name, e.Else))
	case *core.Con:
		return any(e.Args)
	case *core.Record:
		for _, f := range e.Fields {
			if exprMentions(name, f.Value) {
				return true
			}
		}
		return false
	case *core.RecordUpd:
		if exprMentions(name, e.Base) {
			return true
		}
		for _, f := range e.Fields {
			if exprMentions(name, f.Value) {
				return true
			}
		}
		return false
	case *core.Downcast:
		return exprMentions(name, e.X)
	case *core.Coerce:
		return exprMentions(name, e.X)
	case *core.ForeignCall:
		if e.Recv != nil && exprMentions(name, e.Recv) {
			return true
		}
		return any(e.Args)
	case *core.Block:
		return mentionsLocal(name, e.Stmts, e.Result)
	}
	return false
}

// tailStmt emits a trailing value into a placement. Control-flow (if/match/block)
// is lowered directly into the placement so its branches return/assign in place;
// any other expression is emitted as a value and routed through the placement.
func (t *transCtx) tailStmt(e core.Expr, place placement) []goast.Stmt {
	switch e := e.(type) {
	case *core.If:
		return t.ifStmts(e, place)
	case *core.Match:
		// A chain-lowered match escapes each matched arm with `return`, which is
		// valid only in return position or inside an IIFE. Inlined into an assign or
		// bare placement, that `return` would exit the *enclosing* function, so emit
		// the match as a value IIFE (matchExpr) and place its result instead. Switch-
		// and irrefutable-lowered matches carry no such escape and inline directly.
		if !place.isReturn() && needsChain(e) {
			return []goast.Stmt{placeValue(place, t.matchExpr(e))}
		}
		return t.switchStmts(e, place)
	case *core.Block:
		t.pushScope()
		defer t.popScope()
		inner := t.blockStmts(e, place)
		if len(inner) == 0 {
			return nil
		}
		return []goast.Stmt{blockIfBinds(inner)}
	}
	if goCall, ok := t.procedureCall(e); ok {
		run := &goast.ExprStmt{X: goCall}
		if place.bare {
			return []goast.Stmt{run}
		}
		return []goast.Stmt{run, placeValue(place, unitLit())}
	}
	if place.bare {
		return t.discard(e)
	}
	return []goast.Stmt{placeValue(place, t.expr(e))}
}

func (t *transCtx) discard(e core.Expr) []goast.Stmt {
	switch e.(type) {
	case *core.Lit:
		return nil
	case *core.App, *core.Dispatch, *core.ForeignCall:
		return []goast.Stmt{&goast.ExprStmt{X: t.expr(e)}}
	}
	return []goast.Stmt{blank(t.expr(e))}
}

func (t *transCtx) procedureCall(e core.Expr) (goast.Expr, bool) {
	switch e := e.(type) {
	case *core.ForeignCall:
		if typesys.IsUnit(e.Ty()) {
			return t.foreignGoCall(e), true
		}
	case *core.App:
		if v, ok := e.Fn.(*core.Var); ok && v.Sym.Kind == core.SymBuiltin {
			return t.printIntrinsic(e, v.Sym.Name)
		}
	}
	return nil, false
}

// branch lowers one arm of a control-flow expression into a placement, in its
// own lexical scope.
func (t *transCtx) branch(e core.Expr, place placement) []goast.Stmt {
	t.pushScope()
	defer t.popScope()
	return t.tailStmt(e, place)
}

// ifStmts lowers `if cond then else` into a Go if-statement, each branch routing
// its value into the placement (no IIFE).
func (t *transCtx) ifStmts(e *core.If, place placement) []goast.Stmt {
	stmt := &goast.IfStmt{
		Cond: t.expr(e.Cond),
		Body: &goast.BlockStmt{List: t.branch(e.Then, place)},
	}
	if e.Else != nil {
		stmt.Else = &goast.BlockStmt{List: t.branch(e.Else, place)}
	}
	return []goast.Stmt{stmt}
}

// isControlFlow reports whether e is a control-flow expression that can be lowered
// directly into a placement (assign/return in each arm) rather than as a value IIFE.
func isControlFlow(e core.Expr) bool {
	switch e.(type) {
	case *core.If, *core.Match, *core.Block:
		return true
	}
	return false
}

// iife wraps statements as an immediately-invoked function returning rt — used
// when control flow appears in value position.
func (t *transCtx) iife(rt typesys.Type, body []goast.Stmt) goast.Expr {
	ft := &goast.FuncType{Params: &goast.FieldList{}, Results: results(t.goType(rt))}
	return call(&goast.FuncLit{Type: ft, Body: &goast.BlockStmt{List: body}})
}

func (t *transCtx) stmt(s core.Stmt) []goast.Stmt {
	switch s := s.(type) {
	case *core.ExprStmt:
		return t.tailStmt(s.X, placement{bare: true})
	case *core.Assign:
		return []goast.Stmt{&goast.AssignStmt{
			Lhs: []goast.Expr{t.lvalue(s.LValue)}, Tok: gotoken.ASSIGN, Rhs: []goast.Expr{t.assignRhs(s.LValue, s.Value)},
		}}
	default:
		panic(unreachable("unhandled statement %T (let is lowered by blockStmts)", s))
	}
}

// letStmt lowers a `let` binding. rest/result are the statements following it in
// its block and the block's trailing value — used to mask an unused binding with
// `_ = name` (rei permits unused bindings; Go rejects them).
func (t *transCtx) letStmt(s *core.Let, rest []core.Stmt, result core.Expr) []goast.Stmt {
	// `let x = <if/match/block>` where the RHS does not mention x lowers to
	// `var x T` + the control flow assigning x in each arm — no value IIFE. (A
	// self-mentioning RHS must see the OLD x, so it stays the IIFE value form below.)
	if bp, ok := s.Pat.(*core.BindPat); ok && bp.Name != "_" && isControlFlow(s.Init) && !exprMentions(bp.Name, s.Init) {
		name := t.declare(bp.Name)
		out := []goast.Stmt{varDecl(name, t.goType(s.Init.Ty()), nil)}
		out = append(out, t.tailStmt(s.Init, placement{assignTo: name})...)
		if !mentionsLocal(bp.Name, rest, result) {
			out = append(out, blank(ident(name)))
		}
		return out
	}
	// Lower the initializer before declaring the binding, so a re-binding
	// `let x = x + 1` resolves its RHS to the previous x.
	rhs := t.expr(s.Init)
	// `let _ = e` (a wildcard pattern) discards the value but keeps the effect:
	// `_ = e` (never a fresh temp, which Go rejects as declared-and-not-used).
	if _, ok := s.Pat.(*core.WildcardPat); ok {
		return []goast.Stmt{blank(rhs)}
	}
	if bp, ok := s.Pat.(*core.BindPat); ok {
		name := t.declare(bp.Name)
		if name == "_" {
			return []goast.Stmt{blank(rhs)}
		}
		var decl goast.Stmt
		switch bt := bp.Ty(); {
		// An interface-typed binding (ADT/Option/Result/Dynamic) gets an explicit
		// type so the variable carries the interface, not the concrete variant Go
		// would otherwise infer from a constructor literal (which breaks a later
		// type-switch on it).
		case t.isInterfaceType(bt):
			decl = varDecl(name, t.goType(bt), rhs)
		// A non-default numeric width pins its Go type: `let n: Uint64 = 255` must be
		// `var n uint64 = 255`, since `n := 255` lets Go default the untyped constant
		// to `int`. Plain Int/Float already match Go's default (int/float64), so they
		// stay an idiomatic `:=` (no needless `var`).
		case isNonDefaultNumeric(bt):
			decl = varDecl(name, t.goType(bt), rhs)
		default:
			decl = define(ident(name), rhs)
		}
		out := []goast.Stmt{decl}
		if !mentionsLocal(bp.Name, rest, result) {
			out = append(out, blank(ident(name))) // rei allows unused bindings; Go does not
		}
		return out
	}
	// Irrefutable destructure (tuple/record/single-variant): bind through a temp.
	tmp := t.freshTmp()
	var decl goast.Stmt = define(ident(tmp), rhs)
	if _, ok := s.Pat.(*core.ConPat); ok {
		// A top-level constructor pattern must see the ADT interface (its
		// bindIrrefutable case asserts on it), not the concrete variant Go would
		// infer from a constructor-literal RHS — so pin the temp to the pattern type.
		decl = varDecl(tmp, t.goType(s.Pat.Ty()), rhs)
	}
	out := []goast.Stmt{decl}
	return append(out, t.bindIrrefutable(s.Pat, ident(tmp))...)
}

func (t *transCtx) expr(e core.Expr) goast.Expr {
	if goCall, ok := t.procedureCall(e); ok {
		return t.iife(typesys.Unit, []goast.Stmt{&goast.ExprStmt{X: goCall}, ret(unitLit())})
	}
	switch e := e.(type) {
	case *core.Var:
		if e.Sym.Kind == core.SymLocal || e.Sym.Kind == core.SymParam {
			return ident(t.resolve(e.Sym.Name))
		}
		var base goast.Expr
		switch e.Sym.Kind {
		case core.SymCrossPkg:
			t.imports[e.Sym.Module] = true
			sel := e.Sym.Stem
			if al := t.importAlias[e.Sym.Module]; al != "" {
				sel = al
			}
			base = qualified(sel, exported(e.Sym.Name))
		case core.SymForeign:
			t.imports[e.Sym.Module] = true
			sel := e.Sym.Stem
			if al := t.importAlias[e.Sym.Module]; al != "" {
				sel = al
			}
			base = t.marshalLeaf(qualified(sel, e.Sym.Name), e.Ty())
		case core.SymBuiltin:
			base = t.builtinValue(e)
		default:
			name := t.goName(e.Sym)
			base = ident(name)
			if ft, ok := e.Ty().(*typesys.Fn); ok && e.Sym.Kind == core.SymTopFn && t.isEntryPoint(name) {
				base = t.inboundFn(base, ft, true)
			}
		}
		if e.TyArgs.Explicit() {
			base = instantiate(base, t.goTypeArgs(e.TyArgs.Args)) // generic function used as a value
		}
		return base
	case *core.Lit:
		return t.lit(e)
	case *core.Binary:
		x, y := t.expr(e.L), t.expr(e.R)
		// Structural equality on a derived-Eq ADT/interface: box both operands to
		// the interface so Go compares dynamic type + value (a concrete variant
		// struct can't be `==`'d against a different variant's struct directly).
		if (e.Op == core.Eq || e.Op == core.Ne) && t.isInterfaceType(e.L.Ty()) {
			it := t.goType(e.L.Ty())
			x, y = call(it, x), call(it, y)
		}
		if isOrderOp(e.Op) {
			if c, ok := e.L.Ty().(*typesys.Con); ok {
				if cmpFn, ok := t.ordCmpExpr(c.Name); ok {
					return &goast.BinaryExpr{X: call(cmpFn, x, y), Op: coreBinTok[e.Op], Y: intLit(0)}
				}
			}
		}
		return &goast.BinaryExpr{X: binaryOperand(x), Op: coreBinTok[e.Op], Y: binaryOperand(y)}
	case *core.App:
		return t.app(e)
	case *core.If:
		return t.iife(e.Ty(), t.tailStmt(e, placement{}))
	case *core.Block:
		return t.blockValue(e)
	case *core.Tuple:
		tt := e.Ty().(*typesys.Tuple)
		t.usedTuples[len(tt.Elems)] = true
		return &goast.CompositeLit{
			Type: instantiate(ident(tupleName(len(tt.Elems))), t.goTypeArgs(tt.Elems)),
			Elts: t.exprs(e.Elems),
		}
	case *core.TupleField:
		return sel(t.selBase(e.Recv), "F"+strconv.Itoa(e.Index))
	case *core.Record:
		var elts []goast.Expr
		for _, fi := range e.Fields {
			key := exported(fi.Name)
			if fi.GoName != "" {
				key = fi.GoName
			}
			val := t.expr
			if fi.GoName != "" {
				val = t.outboundValue
			}
			elts = append(elts, &goast.KeyValueExpr{Key: ident(key), Value: t.unoptFieldVal(fi.Unopt, fi.Value.Ty(), val(fi.Value))})
		}
		return &goast.CompositeLit{Type: t.goType(e.Ty()), Elts: elts}
	case *core.Select:
		key := exported(e.Name)
		if e.GoName != "" {
			key = e.GoName
		}
		raw := sel(t.selBase(e.Recv), key)
		if e.GoName != "" {
			return t.marshalLeaf(raw, e.Ty())
		}
		return raw
	case *core.RecordUpd:
		return t.recordUpd(e)
	case *core.Con:
		return t.con(e)
	case *core.Match:
		return t.matchExpr(e)
	case *core.Unary:
		return t.unary(e)
	case *core.Index:
		return &goast.IndexExpr{X: t.expr(e.Recv), Index: t.expr(e.Index)}
	case *core.SliceLit:
		return t.sliceLit(e)
	case *core.Slice:
		return t.slice(e)
	case *core.Lam:
		return t.lam(e)
	case *core.Dispatch:
		return t.dispatch(e)
	case *core.ForeignCall:
		return t.foreignCall(e)
	case *core.Downcast:
		return t.downcast(e)
	case *core.Coerce:
		if c, ok := e.Ty().(*typesys.Con); ok && c.Name == "Dynamic" {
			return call(ident("any"), t.expr(e.X)) // box a concrete value into Dynamic
		}
		return t.expr(e.X) // interface widening / other coercions Go performs implicitly
	default:
		panic(unreachable("unhandled expression %T (core.Expr is a closed set)", e))
	}
}

// blockValue lowers a block used as a value. A pure value block (no statements)
// is its result expression directly; otherwise it is an IIFE so its statements
// have somewhere to run.
func (t *transCtx) blockValue(b *core.Block) goast.Expr {
	if len(b.Stmts) == 0 {
		if b.Result == nil {
			return unitLit()
		}
		return t.expr(b.Result)
	}
	t.pushScope()
	defer t.popScope()
	return t.iife(b.Ty(), t.blockStmts(b, placement{}))
}

// app lowers a call. A call of a built-in value renders to its Go form; any
// other callee is a plain Go application.
func (t *transCtx) app(a *core.App) goast.Expr {
	if v, ok := a.Fn.(*core.Var); ok && v.Sym.Kind == core.SymBuiltin {
		if g, ok := t.builtin(a, v.Sym.Name); ok {
			return g
		}
	}
	fn := t.expr(a.Fn)
	if a.TyArgs.Explicit() {
		fn = instantiate(fn, t.goTypeArgs(a.TyArgs.Args)) // explicit type args for a generic call
	}
	return call(fn, t.exprs(a.Args)...)
}

// builtin lowers the prelude built-ins: the print/debug intrinsics, the inlined
// slice/map/chan combinator primitives (`reilib_*`), and the option/result
// combinators, which resolve to calls into the shared rei.dev/std package
// (`option.Map(…)`) so a value flows through the SAME Go type across libraries —
// exactly as the legacy backend does (the single source of truth is the std package).
func (t *transCtx) printIntrinsic(a *core.App, name string) (goast.Expr, bool) {
	switch name {
	case "print_int", "print_string":
		t.imports["fmt"] = true
		return call(qualified("fmt", "Println"), t.exprs(a.Args)...), true
	case "debug.print":
		t.usedShow = true
		t.imports["os"] = true
		return stderrWrite(&goast.BinaryExpr{
			X: call(ident("reiShow"), t.expr(a.Args[0])), Op: gotoken.ADD, Y: strLit("\n"),
		}), true
	case "debug.printf":
		return t.debugPrintf(a.Args), true
	}
	return nil, false
}

func (t *transCtx) builtin(a *core.App, name string) (goast.Expr, bool) {
	switch name {
	case "debug.abort":
		t.usedModuleF["debug.abort"] = true
		callee := goast.Expr(ident("reilib_debug_abort"))
		callee = instantiate(callee, []goast.Expr{t.goType(a.Ty())})
		return call(callee, t.exprs(a.Args)...), true
	}
	if i := strings.IndexByte(name, '.'); i > 0 {
		mod, fn := name[:i], name[i+1:]
		switch mod {
		case "option", "result":
			// FFI-bridge folds are Go-implemented primitives (reilib_) even under
			// option/result; the authored combinators are calls into the shared std
			// package, sharing its Option/Result type across libraries.
			if isFFIBridge(mod, fn) {
				t.usedModuleF[name] = true
				t.noteBridgeUsage(mod, fn)
				return call(ident("reilib_"+mod+"_"+fn), t.exprs(a.Args)...), true
			}
			if mod == "option" {
				t.usedOption = true
			} else {
				t.usedResult = true
			}
			t.imports[stdModulePath+"/"+mod] = true
			callee := goast.Expr(qualified(mod, exported(fn)))
			// Explicit type arguments where Go cannot infer them (e.g. result.Map's
			// error type occurs only inside its Result argument). The core node's
			// TyArgs are in scheme-variable order, matching the std signature.
			if a.TyArgs.Explicit() {
				callee = instantiate(callee, t.goTypeArgs(a.TyArgs.Args))
			}
			return call(callee, t.exprs(a.Args)...), true
		case "slice", "string", "list", "map", "chan":
			t.usedModuleF[name] = true
			prim := goast.Expr(ident("reilib_" + mod + "_" + fn))
			if a.TyArgs.Explicit() {
				prim = instantiate(prim, t.goTypeArgs(a.TyArgs.Args))
			}
			return call(prim, t.exprs(a.Args)...), true
		}
	}
	return nil, false
}

func stderrWrite(arg goast.Expr) goast.Expr {
	return call(sel(sel(ident("os"), "Stderr"), "WriteString"), arg)
}

// debugPrintf expands `debug.printf("… {} …", ā)` into a string-concatenation chain
// with one reiShow(arg) per `{}` hole. Elaborate already split the format literal,
// so args alternate segment, value, segment, … beginning and ending with a segment
// (ELABORATION.md §6.3); this only interleaves them, parsing no rei syntax.
func (t *transCtx) debugPrintf(args []core.Expr) goast.Expr {
	t.usedShow = true
	t.imports["os"] = true
	if len(args)%2 == 0 {
		panic(unreachable("debug.printf takes 2n+1 interleaved args, found %d", len(args)))
	}
	expr := goast.Expr(t.segment(args[0]))
	for i := 1; i < len(args); i += 2 {
		hole := call(ident("reiShow"), t.expr(args[i]))
		expr = &goast.BinaryExpr{X: &goast.BinaryExpr{X: expr, Op: gotoken.ADD, Y: hole}, Op: gotoken.ADD, Y: t.segment(args[i+1])}
	}
	return stderrWrite(expr)
}

// segment emits one literal piece of a split format string.
func (t *transCtx) segment(e core.Expr) goast.Expr {
	lit, ok := e.(*core.Lit)
	if !ok || lit.Kind != core.LitString {
		panic(unreachable("debug.printf format segment is %T, not a string literal", e))
	}
	return strLit(lit.Str)
}

// selBase lowers a selector receiver, eliding one explicit core deref: Go's selector
// dereferences a pointer implicitly, so `(*c).Value` would be noise where `c.Value` is
// the same program (CODEGEN.md §1). The deref exists in core because mut(lv) is stated
// over it (CORE_IR.md §3.4); choosing not to print it is the back end's call. Index and
// slice receivers are NOT elided — Go cannot index through a pointer to a slice.
func (t *transCtx) selBase(e core.Expr) goast.Expr {
	if u, ok := e.(*core.Unary); ok && u.Op == core.Deref {
		return t.expr(u.X)
	}
	return t.expr(e)
}

// exprs lowers a slice of core expressions.
func (t *transCtx) exprs(xs []core.Expr) []goast.Expr {
	out := make([]goast.Expr, len(xs))
	for i, x := range xs {
		out[i] = t.expr(x)
	}
	return out
}

func (t *transCtx) lit(l *core.Lit) goast.Expr {
	return t.litValue(l.Value)
}

func (t *transCtx) goType(ty typesys.Type) goast.Expr {
	switch ct := ty.(type) {
	case *typesys.Con:
		if g, ok := goScalar(ct.Name); ok {
			return g
		}
		switch ct.Name {
		case "Slice":
			return &goast.ArrayType{Elt: t.goType(ct.Args[0])}
		case "Map":
			return &goast.MapType{Key: t.goType(ct.Args[0]), Value: t.goType(ct.Args[1])}
		case "Chan":
			return &goast.ChanType{Dir: goast.SEND | goast.RECV, Value: t.goType(ct.Args[0])}
		case "Dynamic":
			return ident("any")
		case "Error":
			return ident("error")
		case "Option":
			t.usedOption = true
			return instantiate(ident("Option"), t.goTypeArgs(ct.Args))
		case "Result":
			t.usedResult = true
			return instantiate(ident("Result"), t.goTypeArgs(ct.Args))
		default:
			if sel, bare, path, ok := t.crossPkgType(ct.Name); ok {
				t.imports[path] = true // a type imported from another rei package: `sel.Type`
				return instantiate(qualified(sel, bare), t.goTypeArgs(ct.Args))
			}
			gn := t.goTypeName(ct.Name)
			if t.declaredTypes[gn] {
				return instantiate(ident(gn), t.goTypeArgs(ct.Args))
			}
			panic(unreachable("resolved type %q names no declaration", ct.Name))
		}
	case *typesys.Tuple:
		t.usedTuples[len(ct.Elems)] = true
		return instantiate(ident(tupleName(len(ct.Elems))), t.goTypeArgs(ct.Elems))
	case *typesys.Ref:
		if isSliceType(ct.Elem) {
			return t.goType(ct.Elem) // a reference to a Slice is the slice itself
		}
		return &goast.StarExpr{X: t.goType(ct.Elem)}
	case *typesys.Fn:
		params := &goast.FieldList{}
		for _, p := range ct.Params {
			params.List = append(params.List, &goast.Field{Type: t.goType(p)})
		}
		return &goast.FuncType{Params: params, Results: results(t.goType(ct.Result))}
	case *typesys.Var:
		return ident(exported(ct.Name))
	default:
		// ir/types is sealed and holds no unsolved form, so this fold is total: the
		// case that used to land here was the checker's unbound metavariable, which
		// was emitted as `any` and hoped for the best. It cannot arrive any more.
		panic(unreachable("core type %T has no Go translation", ty))
	}
}

func (t *transCtx) goTypeArgs(args []typesys.Type) []goast.Expr {
	if len(args) == 0 {
		return nil
	}
	out := make([]goast.Expr, len(args))
	for i, a := range args {
		out[i] = t.goType(a)
	}
	return out
}

// downcast lowers `as<T>(x)` to a checked type assertion yielding Option<T>
// (FFI.md): func() Option[T] { if v, ok := x.(T); ok { return Some }; return None }().
func (t *transCtx) downcast(e *core.Downcast) goast.Expr {
	t.usedOption = true
	target := t.goType(e.Target)
	var cond goast.Expr = ident("ok")
	if ref, isRef := e.Target.(*typesys.Ref); isRef && !isSliceType(ref.Elem) {
		cond = &goast.BinaryExpr{X: ident("ok"), Op: gotoken.LAND, Y: &goast.BinaryExpr{X: ident("v"), Op: gotoken.NEQ, Y: ident("nil")}}
	}
	body := []goast.Stmt{
		&goast.IfStmt{
			Init: &goast.AssignStmt{
				Lhs: []goast.Expr{ident("v"), ident("ok")}, Tok: gotoken.DEFINE,
				Rhs: []goast.Expr{&goast.TypeAssertExpr{X: t.expr(e.X), Type: target}},
			},
			Cond: cond,
			Body: &goast.BlockStmt{List: []goast.Stmt{ret(&goast.CompositeLit{
				Type: instantiate(ident("OptionSome"), []goast.Expr{target}), Elts: []goast.Expr{ident("v")},
			})}},
		},
		ret(&goast.CompositeLit{Type: instantiate(ident("OptionNone"), []goast.Expr{target})}),
	}
	optT := instantiate(ident("Option"), []goast.Expr{target})
	return call(&goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(optT)},
		Body: &goast.BlockStmt{List: body},
	})
}

// foreignCall emits a call to an imported Go function with boundary marshaling
// derived from the rei result type (FFI.md): a Result/Option leaf coming
// from a Go pointer/error is nil-wrapped, and a multi-return is packed into a tuple.
// Variadics pass their trailing args straight into the native Go variadic.
func (t *transCtx) foreignCall(e *core.ForeignCall) goast.Expr {
	return t.marshalResult(t.foreignGoCall(e), e.Ty())
}

func (t *transCtx) foreignGoCall(e *core.ForeignCall) goast.Expr {
	args := make([]goast.Expr, len(e.Args))
	for i, x := range e.Args {
		args[i] = t.outboundValue(x)
	}
	if e.Path != "" {
		t.imports[e.Path] = true
	}
	if e.Recv != nil {
		return call(sel(t.expr(e.Recv), e.GoName), args...)
	}
	sel := e.Sel
	if al := t.importAlias[e.Path]; al != "" {
		sel = al
	}
	return call(qualified(sel, e.GoName), args...)
}

func (t *transCtx) outboundValue(x core.Expr) goast.Expr {
	ft, ok := x.Ty().(*typesys.Fn)
	if !ok || !crossesBoundary(ft) {
		return t.expr(x)
	}
	return t.outboundFn(t.expr(x), ft, isFnDefinition(x))
}

func isFnDefinition(x core.Expr) bool {
	switch x := x.(type) {
	case *core.Lam:
		return true
	case *core.Var:
		return x.Sym.Kind == core.SymTopFn || x.Sym.Kind == core.SymCrossPkg || x.Sym.Kind == core.SymBuiltin
	}
	return false
}

func crossesBoundary(ty typesys.Type) bool {
	if optionWrap(ty) != wrapNone {
		return true
	}
	ft, ok := ty.(*typesys.Fn)
	if !ok {
		return false
	}
	if typesys.IsUnit(ft.Result) || crossesBoundary(ft.Result) {
		return true
	}
	for _, pt := range ft.Params {
		if crossesBoundary(pt) {
			return true
		}
	}
	return false
}

func (t *transCtx) outboundFn(f goast.Expr, ft *typesys.Fn, stable bool) goast.Expr {
	if stable {
		return t.outboundFnLit(f, ft)
	}
	return t.bindOnce(f, t.goType(ft), t.goCallbackType(ft), func(bound goast.Expr) goast.Expr {
		return t.outboundFnLit(bound, ft)
	})
}

func (t *transCtx) outboundFnLit(f goast.Expr, ft *typesys.Fn) goast.Expr {
	params := &goast.FieldList{}
	args := make([]goast.Expr, len(ft.Params))
	for i, pt := range ft.Params {
		name := t.freshTmp()
		params.List = append(params.List, field(name, t.goCallbackType(pt)))
		args[i] = t.inbound(ident(name), pt, true)
	}
	goft := &goast.FuncType{Params: params}
	reiCall := call(f, args...)
	body := []goast.Stmt{&goast.ExprStmt{X: reiCall}}
	if !typesys.IsUnit(ft.Result) {
		goft.Results = results(t.goCallbackType(ft.Result))
		body = []goast.Stmt{ret(t.outbound(reiCall, ft.Result, false))}
	}
	return &goast.FuncLit{Type: goft, Body: &goast.BlockStmt{List: body}}
}

func (t *transCtx) inboundFn(g goast.Expr, ft *typesys.Fn, stable bool) goast.Expr {
	if stable {
		return t.inboundFnLit(g, ft)
	}
	return t.bindOnce(g, t.goCallbackType(ft), t.goType(ft), func(bound goast.Expr) goast.Expr {
		return t.inboundFnLit(bound, ft)
	})
}

func (t *transCtx) inboundFnLit(g goast.Expr, ft *typesys.Fn) goast.Expr {
	params := &goast.FieldList{}
	args := make([]goast.Expr, len(ft.Params))
	for i, pt := range ft.Params {
		name := t.freshTmp()
		params.List = append(params.List, field(name, t.goType(pt)))
		args[i] = t.outbound(ident(name), pt, true)
	}
	goCall := call(g, args...)
	body := []goast.Stmt{&goast.ExprStmt{X: goCall}, ret(unitLit())}
	if !typesys.IsUnit(ft.Result) {
		body = []goast.Stmt{ret(t.inbound(goCall, ft.Result, false))}
	}
	return &goast.FuncLit{
		Type: &goast.FuncType{Params: params, Results: results(t.goType(ft.Result))},
		Body: &goast.BlockStmt{List: body},
	}
}

func (t *transCtx) bindOnce(value, from, to goast.Expr, adapt func(bound goast.Expr) goast.Expr) goast.Expr {
	name := t.freshTmp()
	return call(&goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{List: []*goast.Field{field(name, from)}}, Results: results(to)},
		Body: &goast.BlockStmt{List: []goast.Stmt{ret(adapt(ident(name)))}},
	}, value)
}

func (t *transCtx) goCallbackType(ty typesys.Type) goast.Expr {
	switch optionWrap(ty) {
	case wrapPtr:
		if elem := optionPtrElem(ty); elem != nil {
			return &goast.StarExpr{X: t.goType(elem)}
		}
	case wrapPtrSlice:
		if elem := sliceOptionPtrElem(ty); elem != nil {
			return &goast.ArrayType{Elt: &goast.StarExpr{X: t.goType(elem)}}
		}
	case wrapErr:
		return ident("error")
	case wrapIface:
		if elem := optionValElem(ty); elem != nil {
			return t.goType(elem)
		}
	}
	if ft, ok := ty.(*typesys.Fn); ok {
		params := &goast.FieldList{}
		for _, p := range ft.Params {
			params.List = append(params.List, &goast.Field{Type: t.goCallbackType(p)})
		}
		goft := &goast.FuncType{Params: params}
		if !typesys.IsUnit(ft.Result) {
			goft.Results = results(t.goCallbackType(ft.Result))
		}
		return goft
	}
	return t.goType(ty)
}

func (t *transCtx) outbound(val goast.Expr, ty typesys.Type, stable bool) goast.Expr {
	switch optionWrap(ty) {
	case wrapPtr:
		return t.unoptFieldVal(core.UnoptPtr, ty, val)
	case wrapPtrSlice:
		return t.unoptFieldVal(core.UnoptPtrSlice, ty, val)
	case wrapErr, wrapIface:
		return t.unoptFieldVal(core.UnoptVal, ty, val)
	}
	if ft, ok := ty.(*typesys.Fn); ok && crossesBoundary(ft) {
		return t.outboundFn(val, ft, stable)
	}
	return val
}

func (t *transCtx) lvalue(e core.Expr) goast.Expr {
	switch e := e.(type) {
	case *core.Select:
		key := exported(e.Name)
		if e.GoName != "" {
			key = e.GoName
		}
		return sel(t.lvalueSelBase(e.Recv), key)
	case *core.Index:
		return &goast.IndexExpr{X: t.lvalue(e.Recv), Index: t.expr(e.Index)}
	case *core.TupleField:
		return sel(t.lvalueSelBase(e.Recv), "F"+strconv.Itoa(e.Index))
	case *core.Unary:
		if e.Op == core.Deref {
			if isSliceType(e.Ty()) {
				return t.lvalue(e.X)
			}
			return &goast.StarExpr{X: t.lvalue(e.X)}
		}
	}
	return t.expr(e)
}

func (t *transCtx) lvalueSelBase(e core.Expr) goast.Expr {
	if u, ok := e.(*core.Unary); ok && u.Op == core.Deref {
		return t.lvalue(u.X)
	}
	return t.lvalue(e)
}

func (t *transCtx) assignRhs(lv core.Expr, rhs core.Expr) goast.Expr {
	selExpr, ok := lv.(*core.Select)
	if !ok || selExpr.GoName == "" {
		return t.expr(rhs)
	}
	switch optionWrap(selExpr.Ty()) {
	case wrapPtr:
		return t.unoptFieldVal(core.UnoptPtr, rhs.Ty(), t.expr(rhs))
	case wrapPtrSlice:
		return t.unoptFieldVal(core.UnoptPtrSlice, rhs.Ty(), t.expr(rhs))
	case wrapErr, wrapIface:
		return t.unoptFieldVal(core.UnoptVal, rhs.Ty(), t.expr(rhs))
	}
	return t.outboundValue(rhs)
}

func (t *transCtx) unoptFieldVal(unopt core.FieldUnopt, valTy typesys.Type, val goast.Expr) goast.Expr {
	switch unopt {
	case core.UnoptPtr:
		t.usedFFIUnopt, t.usedOption = true, true
		if elemT := optionPtrElem(valTy); elemT != nil {
			return call(instantiate(ident("reiUnopt"), []goast.Expr{t.goType(elemT)}), val)
		}
		return call(ident("reiUnopt"), val)
	case core.UnoptPtrSlice:
		t.usedFFIUnoptS, t.usedOption = true, true
		if elemT := sliceOptionPtrElem(valTy); elemT != nil {
			return call(instantiate(ident("reiUnoptSlice"), []goast.Expr{t.goType(elemT)}), val)
		}
		return call(ident("reiUnoptSlice"), val)
	case core.UnoptVal:
		t.usedFFIUnoptV, t.usedOption = true, true
		if elemT := optionValElem(valTy); elemT != nil {
			return call(instantiate(ident("reiUnoptVal"), []goast.Expr{t.goType(elemT)}), val)
		}
		return call(ident("reiUnoptVal"), val)
	}
	return val
}

func optionValElem(ty typesys.Type) typesys.Type {
	c, ok := ty.(*typesys.Con)
	if !ok || c.Name != "Option" || len(c.Args) != 1 {
		return nil
	}
	return c.Args[0]
}

func optionPtrElem(ty typesys.Type) typesys.Type {
	c, ok := ty.(*typesys.Con)
	if !ok || c.Name != "Option" || len(c.Args) != 1 {
		return nil
	}
	ref, ok := c.Args[0].(*typesys.Ref)
	if !ok {
		return nil
	}
	return ref.Elem
}

func sliceOptionPtrElem(ty typesys.Type) typesys.Type {
	c, ok := ty.(*typesys.Con)
	if !ok || c.Name != "Slice" || len(c.Args) != 1 {
		return nil
	}
	return optionPtrElem(c.Args[0])
}

func (t *transCtx) builtinValue(e *core.Var) goast.Expr {
	name := e.Sym.Name
	if i := strings.IndexByte(name, '.'); i > 0 {
		mod, fn := name[:i], name[i+1:]
		switch mod {
		case "option", "result":
			if isFFIBridge(mod, fn) {
				t.usedModuleF[name] = true
				t.noteBridgeUsage(mod, fn)
				return ident("reilib_" + mod + "_" + fn)
			}
			if mod == "option" {
				t.usedOption = true
			} else {
				t.usedResult = true
			}
			t.imports[stdModulePath+"/"+mod] = true
			return qualified(mod, exported(fn))
		case "slice", "string", "list", "map", "chan":
			t.usedModuleF[name] = true
			return ident("reilib_" + mod + "_" + fn)
		}
	}
	ft, ok := e.Ty().(*typesys.Fn)
	if !ok {
		panic(unreachable("built-in value %q is not a function", name))
	}
	return t.lam(etaExpand(e, ft))
}

func etaExpand(fn *core.Var, ft *typesys.Fn) *core.Lam {
	lam := &core.Lam{Typed: core.Typed{T: ft}}
	args := make([]core.Expr, len(ft.Params))
	for i, pt := range ft.Params {
		name := "__a" + strconv.Itoa(i)
		lam.Params = append(lam.Params, core.Param{Name: name, Ty: pt})
		args[i] = &core.Var{Typed: core.Typed{T: pt}, Sym: core.Symbol{Name: name, Kind: core.SymParam}}
	}
	lam.Body = &core.App{Typed: core.Typed{T: ft.Result}, Fn: fn, Args: args}
	return lam
}

// marshalResult wraps a Go call into its rei value by structural nil-safety only:
// a nilable leaf (Option<&T>, Option<Error>) is wrapped so no nil enters rei; a
// multi-return is packed into a tuple, marshaling each element (FFI.md).
func (t *transCtx) marshalResult(goCall goast.Expr, resT typesys.Type) goast.Expr {
	if tup, ok := resT.(*typesys.Tuple); ok {
		return t.marshalTuple(goCall, tup)
	}
	return t.marshalLeaf(goCall, resT)
}

func (t *transCtx) marshalLeaf(goVal goast.Expr, ty typesys.Type) goast.Expr {
	return t.inbound(goVal, ty, false)
}

func (t *transCtx) inbound(goVal goast.Expr, ty typesys.Type, stable bool) goast.Expr {
	switch optionWrap(ty) {
	case wrapPtr:
		t.usedFFIOption, t.usedOption = true, true
		return call(ident("reiOption"), goVal)
	case wrapPtrSlice:
		t.usedFFIOptS, t.usedOption = true, true
		return call(ident("reiOptionSlice"), goVal)
	case wrapErr:
		t.usedFFIOptErr, t.usedOption = true, true
		return call(ident("reiOptErr"), goVal)
	case wrapIface:
		t.usedFFIOptIfc, t.usedOption = true, true
		return call(ident("reiOptIface"), goVal)
	}
	if ft, ok := ty.(*typesys.Fn); ok && crossesBoundary(ft) {
		return t.inboundFn(goVal, ft, stable)
	}
	return goVal
}

// marshalTuple packs a Go multi-return into a rei tuple, marshaling each element:
// with no nilable element the one-line reiTupleN helper, else an inline shim that
// destructures and wraps element-wise.
func (t *transCtx) marshalTuple(goCall goast.Expr, tup *typesys.Tuple) goast.Expr {
	n := len(tup.Elems)
	anyWrap := false
	for _, el := range tup.Elems {
		if optionWrap(el) != wrapNone {
			anyWrap = true
			break
		}
		if ft, ok := el.(*typesys.Fn); ok && crossesBoundary(ft) {
			anyWrap = true
			break
		}
	}
	if !anyWrap {
		t.usedTuples[n], t.usedFFITuple[n] = true, true
		return call(ident(fmt.Sprintf("reiTuple%d", n)), goCall)
	}
	tGo := t.goType(tup)
	lhs := make([]goast.Expr, n)
	elts := make([]goast.Expr, n)
	for i := range tup.Elems {
		tmp := t.freshTmp()
		lhs[i] = ident(tmp)
		elts[i] = t.inbound(ident(tmp), tup.Elems[i], true)
	}
	body := []goast.Stmt{
		&goast.AssignStmt{Lhs: lhs, Tok: gotoken.DEFINE, Rhs: []goast.Expr{goCall}},
		ret(&goast.CompositeLit{Type: tGo, Elts: elts}),
	}
	return call(&goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(tGo)},
		Body: &goast.BlockStmt{List: body},
	})
}

// dispatch lowers a method call to `recv.Method(args)`; a generic method carries
// explicit Go type arguments (Go 1.27 generic methods).
func (t *transCtx) dispatch(e *core.Dispatch) goast.Expr {
	// A generic method on an ADT isn't in the interface (Go forbids type params in
	// interface methods), so call its shared function directly with the receiver
	// as the zeroth argument and explicit type args.
	if c, ok := e.Recv.Ty().(*typesys.Con); ok {
		if owner := t.goTypeName(c.Name); t.adtNames[owner] {
			if m := t.findMethod(owner, e.Method); m != nil && len(m.TypeParams) > 0 {
				fn := goast.Expr(ident(adtMethodFn(owner, e.Method)))
				if e.TyArgs.Explicit() {
					fn = instantiate(fn, t.goTypeArgs(e.TyArgs.Args))
				}
				return call(fn, append([]goast.Expr{t.expr(e.Recv)}, t.exprs(e.Args)...)...)
			}
		}
	}
	fn := goast.Expr(sel(t.expr(e.Recv), exported(e.Method)))
	// A real Go method's explicit type-argument list is only the method's OWN type
	// parameters — the receiver's are bound by the receiver value. e.TyArgs is
	// [owner…, method…], so drop the leading owner args before instantiating.
	tyArgs := e.TyArgs
	if c, ok := e.Recv.Ty().(*typesys.Con); ok {
		if n := len(t.adtTypeParams[t.typeKey(c.Name)]); n > 0 && n <= len(tyArgs.Args) {
			tyArgs.Args = tyArgs.Args[n:]
		}
	}
	if tyArgs.Explicit() {
		fn = instantiate(fn, t.goTypeArgs(tyArgs.Args))
	}
	return call(fn, t.exprs(e.Args)...)
}

func (t *transCtx) findMethod(owner, name string) *core.Method {
	for _, m := range t.methodsOf[owner] {
		if m.Name == name {
			return m
		}
	}
	return nil
}

// lam lowers a closure to a Go function literal.
func (t *transCtx) lam(e *core.Lam) goast.Expr {
	t.pushScope()
	defer t.popScope()
	params := &goast.FieldList{}
	for _, p := range e.Params {
		params.List = append(params.List, field(t.declare(p.Name), t.goType(p.Ty)))
	}
	goft := &goast.FuncType{Params: params, Results: results(t.goType(e.Ty().(*typesys.Fn).Result))}
	return &goast.FuncLit{Type: goft, Body: &goast.BlockStmt{List: t.tailStmt(e.Body, placement{})}}
}

// unary lowers a prefix operator. References over a Slice are erased (a Go slice
// header already aliases its backing array), matching the legacy backend.
func (t *transCtx) unary(e *core.Unary) goast.Expr {
	switch e.Op {
	case core.Ref:
		if isSliceType(e.X.Ty()) {
			return t.expr(e.X)
		}
		return &goast.UnaryExpr{Op: gotoken.AND, X: t.expr(e.X)}
	case core.Deref:
		if isSliceType(e.Ty()) {
			return t.expr(e.X)
		}
		return &goast.StarExpr{X: t.expr(e.X)}
	case core.Neg:
		return &goast.UnaryExpr{Op: gotoken.SUB, X: t.expr(e.X)}
	case core.Not:
		return &goast.UnaryExpr{Op: gotoken.NOT, X: t.expr(e.X)}
	default:
		panic(unreachable("unknown UnOp %v (core has Neg, Not, Deref, Ref)", e.Op))
	}
}

// sliceLit lowers a Slice literal to a Go `[]T{…}` (with append for a spread).
func (t *transCtx) sliceLit(e *core.SliceLit) goast.Expr {
	var elemGo goast.Expr = ident("any")
	if ct, ok := e.Ty().(*typesys.Con); ok && len(ct.Args) == 1 {
		elemGo = t.goType(ct.Args[0])
	}
	lit := &goast.CompositeLit{Type: &goast.ArrayType{Elt: elemGo}, Elts: t.exprs(e.Elems)}
	if e.Tail != nil {
		return &goast.CallExpr{Fun: ident("append"), Args: []goast.Expr{lit, t.expr(e.Tail)}, Ellipsis: 1}
	}
	return lit
}

// slice lowers a range sub-slice to a Go reslice `recv[lo:hi]`; an inclusive
// `..=hi` becomes `hi+1`.
func (t *transCtx) slice(e *core.Slice) goast.Expr {
	var lo, hi goast.Expr
	if e.Lo != nil {
		lo = t.expr(e.Lo)
	}
	if e.Hi != nil {
		hi = t.expr(e.Hi)
		if e.Inclusive {
			hi = &goast.BinaryExpr{X: hi, Op: gotoken.ADD, Y: intLit(1)}
		}
	}
	return &goast.SliceExpr{X: t.expr(e.Recv), Low: lo, High: hi}
}

// con emits a constructor application as a variant struct literal (positional,
// in declared field order); type arguments come from the constructed ADT type.
func (t *transCtx) con(e *core.Con) goast.Expr {
	var targs []goast.Expr
	if con, ok := e.Ty().(*typesys.Con); ok {
		targs = t.goTypeArgs(con.Args)
	}
	return &goast.CompositeLit{
		Type: instantiate(t.variantType(e.Con), targs),
		Elts: t.exprs(e.Args),
	}
}

// recordUpd lowers `{ ..base, f: e }` to an IIFE that copies base, overwrites
// the given fields, and returns the copy (Go has no record-update syntax).
func (t *transCtx) recordUpd(e *core.RecordUpd) goast.Expr {
	tmp := t.freshTmp()
	stmts := []goast.Stmt{define(ident(tmp), t.expr(e.Base))}
	for _, fi := range e.Fields {
		stmts = append(stmts, &goast.AssignStmt{
			Lhs: []goast.Expr{sel(ident(tmp), exported(fi.Name))}, Tok: gotoken.ASSIGN, Rhs: []goast.Expr{t.expr(fi.Value)},
		})
	}
	stmts = append(stmts, ret(ident(tmp)))
	return call(&goast.FuncLit{
		Type: &goast.FuncType{Params: &goast.FieldList{}, Results: results(t.goType(e.Ty()))},
		Body: &goast.BlockStmt{List: stmts},
	})
}

// variantType is the Go type of an ADT variant struct (`<CanonicalADT><Variant>`),
// qualified by the owning package selector for an imported ADT (`pkg.ShapeCircle`).
func (t *transCtx) variantType(cr core.ConRef) goast.Expr {
	switch cr.Ty {
	case "Option":
		t.usedOption = true
	case "Result":
		t.usedResult = true
	}
	if sel, bare, path, ok := t.crossPkgType(cr.Ty); ok {
		t.imports[path] = true
		return qualified(sel, bare+cr.Variant)
	}
	return ident(t.goTypeName(cr.Ty) + cr.Variant)
}

// matchExpr lowers a match to an IIFE wrapping a Go switch (value position);
// tail-position optimization can inline it later.
func (t *transCtx) matchExpr(x *core.Match) goast.Expr {
	t.pushScope()
	defer t.popScope()
	return t.iife(x.Ty(), t.switchStmts(x, placement{}))
}

// switchStmts builds a type-switch for an ADT scrutinee, else a value switch.
func (t *transCtx) switchStmts(x *core.Match, place placement) []goast.Stmt {
	if needsChain(x) {
		return t.chainMatch(x, place)
	}
	scrutT := x.Scrutinee.Ty()
	if con, ok := scrutT.(*typesys.Con); ok && t.adtNames[t.typeKey(con.Name)] {
		return t.typeSwitch(x, con, place)
	}
	// A single irrefutable arm over a tuple/record (or a plain binder) is a direct
	// destructure, not a switch.
	if len(x.Arms) == 1 {
		switch x.Arms[0].Pat.(type) {
		case *core.TuplePat, *core.RecordPat, *core.BindPat, *core.WildcardPat:
			return t.irrefutableMatch(x, place)
		}
	}
	return t.valueSwitch(x, place)
}

// irrefutableMatch lowers a single-arm match whose pattern always matches
// (tuple/record destructure or a binder) to a temp + bindings + body.
func (t *transCtx) irrefutableMatch(x *core.Match, place placement) []goast.Stmt {
	t.pushScope()
	defer t.popScope()
	arm := x.Arms[0]
	tmp := t.freshTmp()
	out := []goast.Stmt{define(ident(tmp), t.expr(x.Scrutinee))}
	out = append(out, t.bindIrrefutable(arm.Pat, ident(tmp))...)
	return append(out, t.tailStmt(arm.Body, place)...)
}

func (t *transCtx) typeSwitch(x *core.Match, con *typesys.Con, place placement) []goast.Stmt {
	tmp := t.freshTmp()
	targs := t.goTypeArgs(con.Args)
	pre, scrut := t.ifaceScrutinee(x.Scrutinee)
	var assign goast.Stmt
	if matchBinds(x) {
		assign = define(ident(tmp), &goast.TypeAssertExpr{X: scrut})
	} else {
		assign = &goast.ExprStmt{X: &goast.TypeAssertExpr{X: scrut}}
	}
	body := &goast.BlockStmt{}
	hasDefault := false
	for _, arm := range x.Arms {
		if arm.Guard != nil {
			// Unreachable: needsChain routes any guarded match to chainMatch, which
			// lowers guards to an `if` inside the arm. A guard here is a dispatch bug.
			panic(unreachable("guarded match reached the switch path (needsChain invariant broken)"))
		}
		for _, pat := range distributeOr(arm.Pat) {
			cc, isDefault := t.typeSwitchCase(tmp, targs, pat, arm.Body, place)
			hasDefault = hasDefault || isDefault
			body.List = append(body.List, cc)
		}
	}
	if !hasDefault {
		body.List = append(body.List, unreachableCase())
	}
	return append(pre, &goast.TypeSwitchStmt{Assign: assign, Body: body})
}

// ifaceScrutinee lowers a type-switch scrutinee to a Go expression of the ADT's
// sealed-interface type, plus any prelude statements. A `.(type)` switch requires
// an interface operand, but an inline constructor (`match .C(x) { … }`) lowers to
// the concrete variant struct, so bind it to an interface-typed temp first. Every
// other scrutinee (a variable, call result, or field) already has the interface
// type, so it passes through unchanged (no temp, no golden churn).
func (t *transCtx) ifaceScrutinee(scrut core.Expr) ([]goast.Stmt, goast.Expr) {
	ge := t.expr(scrut)
	if _, ok := scrut.(*core.Con); ok {
		tmp := t.freshTmp()
		return []goast.Stmt{varDecl(tmp, t.goType(scrut.Ty()), ge)}, ident(tmp)
	}
	return nil, ge
}

func (t *transCtx) typeSwitchCase(tmp string, targs []goast.Expr, pat core.Pattern, armBody core.Expr, place placement) (*goast.CaseClause, bool) {
	switch p := pat.(type) {
	case *core.ConPat:
		t.pushScope()
		defer t.popScope()
		// tmp is the case's already-asserted concrete variant value: bind fields directly.
		stmts := append(t.bindConFieldsOf(ident(tmp), p), t.tailStmt(armBody, place)...)
		return &goast.CaseClause{List: []goast.Expr{instantiate(t.variantType(p.Con), targs)}, Body: stmts}, false
	case *core.WildcardPat:
		return &goast.CaseClause{Body: t.branch(armBody, place)}, true
	case *core.BindPat:
		t.pushScope()
		defer t.popScope()
		var pre []goast.Stmt
		if name := t.declare(p.Name); name != "_" {
			pre = []goast.Stmt{define(ident(name), ident(tmp)), blank(ident(name))}
		}
		return &goast.CaseClause{Body: append(pre, t.tailStmt(armBody, place)...)}, true
	default:
		panic(unreachable("pattern %T in type-switch", pat))
	}
}

// bindConFieldsOf binds a constructor pattern's sub-patterns to the fields of a
// CONCRETE variant-struct value (a type-switch case temp, or an asserted value).
// It is the single source of truth for projecting a variant's fields; the only
// contextual difference between the match and let paths is whether an interface
// assertion precedes it (see bindIrrefutable's ConPat case).
func (t *transCtx) bindConFieldsOf(structVal goast.Expr, p *core.ConPat) []goast.Stmt {
	var stmts []goast.Stmt
	for i, sub := range p.Args {
		stmts = append(stmts, t.bindIrrefutable(sub, sel(structVal, t.conFieldName(p.Con, i)))...)
	}
	return stmts
}

// bindIrrefutable binds an irrefutable sub-pattern (a binder or wildcard) to a
// selected field path. Nested refutable patterns need the if-chain form (later).
func (t *transCtx) bindIrrefutable(sub core.Pattern, path goast.Expr) []goast.Stmt {
	switch sp := sub.(type) {
	case *core.WildcardPat:
		return nil
	case *core.BindPat:
		name := t.declare(sp.Name)
		if name == "_" {
			return nil
		}
		return []goast.Stmt{define(ident(name), path), blank(ident(name))}
	case *core.TuplePat:
		var stmts []goast.Stmt
		for i, el := range sp.Elems {
			stmts = append(stmts, t.bindIrrefutable(el, sel(path, "F"+strconv.Itoa(i)))...)
		}
		return stmts
	case *core.RecordPat:
		// elaborate always populates FieldPat.Pat (a pun `{ f }` becomes a BindPat),
		// so this mirrors lowerPattern's unconditional recursion — no nil branch.
		var stmts []goast.Stmt
		for _, fp := range sp.Fields {
			stmts = append(stmts, t.bindIrrefutable(fp.Pat, sel(path, exported(fp.Name)))...)
		}
		return stmts
	case *core.ConPat:
		// A single-variant constructor in irrefutable position (`let .C(a, b) = e`).
		// An ADT value is always the sealed interface, so assert to the concrete
		// variant struct, then bind its fields. (The type-switch path binds without
		// an assert because its temp is the already-asserted concrete value.)
		var targs []goast.Expr
		if con, ok := sp.Ty().(*typesys.Con); ok {
			targs = t.goTypeArgs(con.Args)
		}
		v := t.freshTmp()
		stmts := []goast.Stmt{
			define(ident(v), &goast.TypeAssertExpr{X: path, Type: instantiate(t.variantType(sp.Con), targs)}),
			blank(ident(v)),
		}
		return append(stmts, t.bindConFieldsOf(ident(v), sp)...)
	case *core.AsPat:
		// `name @ inner`: bind the whole value to name, then bind the (irrefutable)
		// inner pattern against the same path.
		stmts := t.bindIrrefutable(&core.BindPat{Name: sp.Name}, path)
		return append(stmts, t.bindIrrefutable(sp.Pat, path)...)
	default:
		// core.Lint guarantees an irrefutable position holds only these forms; a
		// refutable literal/slice pattern here is an elaborator bug (a refutable
		// pattern in a let/single-arm position should have been rejected upstream).
		panic(unreachable("refutable pattern %T in an irrefutable binding position", sub))
	}
}

func (t *transCtx) valueSwitch(x *core.Match, place placement) []goast.Stmt {
	body := &goast.BlockStmt{}
	hasDefault := false
	for _, arm := range x.Arms {
		if arm.Guard != nil {
			// Unreachable: needsChain routes any guarded match to chainMatch, which
			// lowers guards to an `if` inside the arm. A guard here is a dispatch bug.
			panic(unreachable("guarded match reached the switch path (needsChain invariant broken)"))
		}
		var lits []goast.Expr
		isDefault := false
		for _, pat := range distributeOr(arm.Pat) {
			switch p := pat.(type) {
			case *core.LitPat:
				lits = append(lits, t.litValue(p.Value))
			case *core.WildcardPat, *core.BindPat:
				isDefault = true
			default:
				panic(unreachable("pattern %T in value-switch", pat))
			}
		}
		t.pushScope()
		bodyStmts := t.tailStmt(arm.Body, place)
		t.popScope()
		if isDefault {
			hasDefault = true
			body.List = append(body.List, &goast.CaseClause{Body: bodyStmts})
		} else {
			body.List = append(body.List, &goast.CaseClause{List: lits, Body: bodyStmts})
		}
	}
	if !hasDefault {
		body.List = append(body.List, unreachableCase())
	}
	return []goast.Stmt{&goast.SwitchStmt{Tag: t.expr(x.Scrutinee), Body: body}}
}

// needsChain routes a match to the general if-chain form when a switch cannot
// express it: any guard, any slice pattern, or any nested refutable sub-pattern.
func needsChain(x *core.Match) bool {
	for _, arm := range x.Arms {
		if arm.Guard != nil {
			return true
		}
		for _, p := range distributeOr(arm.Pat) {
			if patNeedsChain(p, true) {
				return true
			}
		}
	}
	return false
}

func patNeedsChain(p core.Pattern, top bool) bool {
	switch p := p.(type) {
	case *core.SlicePat:
		return true
	case *core.LitPat:
		return !top // a top-level literal is a value-switch case; nested needs the chain
	case *core.ConPat:
		if !top {
			return true
		}
		for _, a := range p.Args {
			if patNeedsChain(a, false) {
				return true
			}
		}
	case *core.TuplePat:
		for _, e := range p.Elems {
			if patNeedsChain(e, false) {
				return true
			}
		}
	case *core.RecordPat:
		for _, f := range p.Fields {
			if patNeedsChain(f.Pat, false) {
				return true
			}
		}
	case *core.AsPat:
		// An as-pattern binds the whole scrutinee to a name in addition to matching
		// its inner pattern. Only the if-chain lowering (lowerPattern) emits that
		// extra binding — the switch paths cannot — so route every as-pattern there.
		return true
	}
	return false
}

// chainMatch lowers a match to a sequence of `prologue; if cond { binds; body }`
// (CODEGEN.md §5), handling guards and arbitrarily-nested refutable patterns.
func (t *transCtx) chainMatch(x *core.Match, place placement) []goast.Stmt {
	tmp := t.freshTmp()
	// An inline-constructor scrutinee is presented as the ADT interface (its ConPat
	// arms type-assert on tmp), just as in typeSwitch; other scrutinees pass through.
	pre, scrut := t.ifaceScrutinee(x.Scrutinee)
	out := append(pre, define(ident(tmp), scrut))
	done := false
	for _, arm := range x.Arms {
		for _, pat := range distributeOr(arm.Pat) {
			t.pushScope()
			lo := t.lowerPattern(pat, ident(tmp))
			body := append([]goast.Stmt{}, lo.binds...)
			if arm.Guard != nil {
				body = append(body, &goast.IfStmt{Cond: t.expr(arm.Guard), Body: &goast.BlockStmt{List: t.matchArmExit(arm.Body, place)}})
			} else {
				body = append(body, t.matchArmExit(arm.Body, place)...)
			}
			t.popScope()
			if lo.cond == nil && arm.Guard == nil {
				out = append(out, blockIfBinds(append(lo.prologue, body...)))
				done = true
				break
			}
			block := append([]goast.Stmt{}, lo.prologue...)
			if lo.cond == nil {
				block = append(block, &goast.BlockStmt{List: body})
			} else {
				block = append(block, &goast.IfStmt{Cond: lo.cond, Body: &goast.BlockStmt{List: body}})
			}
			out = append(out, block...)
		}
		if done {
			break
		}
	}
	if !done {
		out = append(out, &goast.ExprStmt{X: call(ident("panic"), strLit("unreachable: non-exhaustive match"))})
	}
	return out
}

// matchArmExit emits an arm body into the placement, then a `return` so a matched
// arm breaks out of the chain (the return placement already returns).
func (t *transCtx) matchArmExit(body core.Expr, place placement) []goast.Stmt {
	stmts := t.tailStmt(body, place)
	if !place.isReturn() {
		stmts = append(stmts, &goast.ReturnStmt{})
	}
	return stmts
}

func (t *transCtx) bindName(name string, rhs goast.Expr) []goast.Stmt {
	g := t.declare(name)
	if g == "_" {
		return nil
	}
	return []goast.Stmt{define(ident(g), rhs), blank(ident(g))}
}

func (t *transCtx) lowerPattern(p core.Pattern, path goast.Expr) patLowering {
	switch p := p.(type) {
	case *core.WildcardPat:
		return patLowering{}
	case *core.BindPat:
		return patLowering{binds: t.bindName(p.Name, path)}
	case *core.LitPat:
		return patLowering{cond: &goast.BinaryExpr{X: path, Op: gotoken.EQL, Y: t.litValue(p.Value)}}
	case *core.AsPat:
		lo := t.lowerPattern(p.Pat, path)
		lo.binds = append(lo.binds, t.bindName(p.Name, path)...)
		return lo
	case *core.TuplePat:
		var out patLowering
		for i, sub := range p.Elems {
			out.merge(t.lowerPattern(sub, sel(path, "F"+strconv.Itoa(i))))
		}
		return out
	case *core.RecordPat:
		var out patLowering
		for _, fp := range p.Fields {
			out.merge(t.lowerPattern(fp.Pat, sel(path, exported(fp.Name))))
		}
		return out
	case *core.ConPat:
		return t.lowerConPattern(p, path)
	case *core.SlicePat:
		return t.lowerSlicePattern(p, path)
	default:
		// OrPat is eliminated by distributeOr before any pattern reaches here, and
		// every other core.Pattern kind is handled above — a default hit means a new
		// pattern kind was added without a lowering (previously this silently
		// accepted the value, dropping the pattern's constraint).
		panic(unreachable("pattern %T has no lowering", p))
	}
}

func (lo *patLowering) merge(s patLowering) {
	lo.prologue = append(lo.prologue, s.prologue...)
	lo.cond = andCond(lo.cond, s.cond)
	lo.binds = append(lo.binds, s.binds...)
}

func (t *transCtx) lowerConPattern(p *core.ConPat, path goast.Expr) patLowering {
	var targs []goast.Expr
	if con, ok := p.Ty().(*typesys.Con); ok {
		targs = t.goTypeArgs(con.Args)
	}
	valueTmp, okTmp := t.freshTmp(), t.freshTmp()
	out := patLowering{
		prologue: []goast.Stmt{
			&goast.AssignStmt{Lhs: []goast.Expr{ident(valueTmp), ident(okTmp)}, Tok: gotoken.DEFINE,
				Rhs: []goast.Expr{&goast.TypeAssertExpr{X: path, Type: instantiate(t.variantType(p.Con), targs)}}},
			blank(ident(valueTmp)),
		},
		cond: ident(okTmp),
	}
	for i, sub := range p.Args {
		out.merge(t.lowerPattern(sub, sel(ident(valueTmp), t.conFieldName(p.Con, i))))
	}
	return out
}

func (t *transCtx) lowerSlicePattern(p *core.SlicePat, path goast.Expr) patLowering {
	n := len(p.Elems)
	op := gotoken.EQL
	if p.Rest != nil {
		op = gotoken.GEQ
	}
	out := patLowering{cond: &goast.BinaryExpr{X: call(ident("len"), path), Op: op, Y: intLit(n)}}
	for i, sub := range p.Elems {
		out.merge(t.lowerPattern(sub, &goast.IndexExpr{X: path, Index: intLit(i)}))
	}
	if p.Rest != nil && *p.Rest != "" {
		out.binds = append(out.binds, t.bindName(*p.Rest, &goast.SliceExpr{X: path, Low: intLit(n)})...)
	}
	return out
}

func unreachableCase() *goast.CaseClause {
	return &goast.CaseClause{Body: []goast.Stmt{
		&goast.ExprStmt{X: call(ident("panic"), strLit("unreachable: non-exhaustive match"))},
	}}
}

// distributeOr eliminates or-patterns by distributing them over their enclosing
// pattern — `.C(1 | 2, y)` becomes `.C(1, y)` and `.C(2, y)` — returning the full
// cartesian expansion in source order. It is the single place or-patterns are
// removed, so every downstream lowering (patNeedsChain, the switch paths,
// lowerPattern, bindIrrefutable) is guaranteed never to see an OrPat, at any
// nesting depth. (Previously only the outermost OrPat was flattened, so a nested
// one survived into a switch/bind path that could not handle it.)
func distributeOr(p core.Pattern) []core.Pattern {
	switch p := p.(type) {
	case *core.OrPat:
		var out []core.Pattern
		for _, a := range p.Alts {
			out = append(out, distributeOr(a)...)
		}
		return out
	case *core.ConPat:
		return mapPatternCombos(p.Args, func(args []core.Pattern) core.Pattern {
			return &core.ConPat{Typed: p.Typed, Con: p.Con, Args: args}
		})
	case *core.TuplePat:
		return mapPatternCombos(p.Elems, func(elems []core.Pattern) core.Pattern {
			return &core.TuplePat{Typed: p.Typed, Elems: elems}
		})
	case *core.SlicePat:
		return mapPatternCombos(p.Elems, func(elems []core.Pattern) core.Pattern {
			return &core.SlicePat{Typed: p.Typed, Elems: elems, Rest: p.Rest}
		})
	case *core.RecordPat:
		subs := make([]core.Pattern, len(p.Fields))
		for i, f := range p.Fields {
			subs[i] = f.Pat
		}
		return mapPatternCombos(subs, func(pats []core.Pattern) core.Pattern {
			fields := make([]core.FieldPat, len(p.Fields))
			for i, f := range p.Fields {
				fields[i] = core.FieldPat{Name: f.Name, Pat: pats[i]}
			}
			return &core.RecordPat{Typed: p.Typed, Fields: fields}
		})
	case *core.AsPat:
		var out []core.Pattern
		for _, inner := range distributeOr(p.Pat) {
			out = append(out, &core.AsPat{Typed: p.Typed, Name: p.Name, Pat: inner})
		}
		return out
	default:
		return []core.Pattern{p}
	}
}

// mapPatternCombos distributes or-patterns across a positional sub-pattern list
// (constructor args, tuple/slice elements, record fields), forming the cartesian
// product of each position's own distribution and rebuilding the parent via mk.
func mapPatternCombos(subs []core.Pattern, mk func([]core.Pattern) core.Pattern) []core.Pattern {
	combos := [][]core.Pattern{{}}
	for _, sub := range subs {
		alts := distributeOr(sub)
		var next [][]core.Pattern
		for _, prefix := range combos {
			for _, alt := range alts {
				row := append(append([]core.Pattern{}, prefix...), alt)
				next = append(next, row)
			}
		}
		combos = next
	}
	out := make([]core.Pattern, len(combos))
	for i, row := range combos {
		out[i] = mk(row)
	}
	return out
}

// matchBinds reports whether any arm binds a name (so the type-switch needs the
// `tmp := x.(type)` form rather than the blank form Go requires when the scrutinee
// temp is unused).
func matchBinds(x *core.Match) bool {
	for _, arm := range x.Arms {
		for _, p := range distributeOr(arm.Pat) {
			if patternBinds(p) {
				return true
			}
		}
	}
	return false
}

// patternBinds reports whether lowering p introduces any Go binding that reads from the
// matched value. It reads core.Binders, the same enumeration the binding lowering follows,
// so the decision can never be shallower than the code that references it.
func patternBinds(p core.Pattern) bool {
	for name := range core.Binders(p) {
		if name != "_" {
			return true
		}
	}
	return false
}

// litValue builds the Go literal denoting a core literal's value (⟦lit(κ_ℓ, ν)⟧) —
// the single source of truth shared by literal expressions and literal patterns, so
// a value and the pattern matching it always lower to identical Go. The value is
// already decoded (CORE_IR.md §1.7), so nothing here reads rei syntax: an integer
// renders in decimal whatever radix it was written in.
func (t *transCtx) litValue(v core.Value) goast.Expr {
	switch v.Kind {
	case core.LitInt, core.LitByte:
		return rawExpr(strconv.FormatUint(v.Int, 10))
	case core.LitFloat:
		return rawExpr(goFloat(v.Float))
	case core.LitString:
		return strLit(v.Str)
	case core.LitBool:
		return ident(strconv.FormatBool(v.Bool))
	case core.LitUnit:
		return unitLit()
	default:
		panic(unreachable("core.LitKind %d is not in the enum", v.Kind))
	}
}

// goFloat renders a float value as a Go *floating-point* literal. The shortest
// round-tripping form is not always one: FormatFloat gives 2.0 as "2", and an
// untyped integer constant is not an untyped float constant in Go — `2 / 3` is 0
// where `2.0 / 3.0` is 0.666…, so the decimal point has to be put back.
func goFloat(v float64) string {
	s := strconv.FormatFloat(v, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

// coreBinTok maps a core binary operator to its Go token.
var coreBinTok = map[core.BinOp]gotoken.Token{
	core.Add: gotoken.ADD, core.Sub: gotoken.SUB, core.Mul: gotoken.MUL,
	core.Quo: gotoken.QUO, core.Rem: gotoken.REM,
	core.Eq: gotoken.EQL, core.Ne: gotoken.NEQ,
	core.Lt: gotoken.LSS, core.Le: gotoken.LEQ, core.Gt: gotoken.GTR, core.Ge: gotoken.GEQ,
	core.And: gotoken.LAND, core.Or: gotoken.LOR,
	core.BitAnd: gotoken.AND, core.BitOr: gotoken.OR, core.BitXor: gotoken.XOR,
	core.Shl: gotoken.SHL, core.Shr: gotoken.SHR,
}
