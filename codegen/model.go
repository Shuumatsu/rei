package codegen

import (
	"rei.dev/sema"
	"rei.dev/syntax/ast"
)

// Package is the read-only symbol model of a whole rei package: the package-wide
// name table plus every type's structure (variants, methods, derived traits, type
// parameters) and the cross-module/foreign import facts. It is built once before
// generation (buildPackage) and never mutated while a file is lowered, so per-file
// generation is a pure function of (Package, file): the single shared input that
// file-private→Go-package-flat name resolution and cross-file construction/matching
// consult.
//
// Fields are kept flat so a bodyCtx that embeds *Package resolves `c.topNames` /
// `c.variants[...]` without a qualifier, and the lookup methods (topName/goTypeName/
// typeKey) read through the same way.
type Package struct {
	info           *sema.Info
	external       map[string]bool           // external decls "stem\x00name" (sema-decided): exported in Go
	topNames       map[string]string         // "stem\x00name" -> Go name for top-level decls (file-qualified on collision)
	variants       map[string]*ast.Variant   // "ADT.Variant" -> variant (field names/order)
	adtVariants    map[string][]*ast.Variant // ADT name -> variants in declaration order
	eqTypes        map[string]bool           // declared type name -> has derived Eq method
	ordTypes       map[string]bool           // declared type name -> has derived Ord (a generated comparator)
	typeParamNames map[string][]string       // type name -> its parameter names
	interfaces     map[string]bool           // declared interface names (for bound -> Go constraint)
	methodsOf      map[string][]*ast.Method  // type name -> methods defined on it (its impl blocks)
	foreignImport  map[string]string         // imported rei module's Go pkg name -> import path
	samePkg        map[string]bool           // same-package sibling stems: emit bare, no import (MODULES.md §4)
}

// newPackage allocates the read-only model's maps. The built-in ADT/interface
// registrations and the package-wide name/type tables are filled by buildPackage
// (built-in/imported registration, then buildTopNames and indexTypes), which run
// before any file is lowered.
func newPackage(info *sema.Info) *Package {
	return &Package{
		info:           info,
		topNames:       map[string]string{},
		variants:       map[string]*ast.Variant{},
		adtVariants:    map[string][]*ast.Variant{},
		eqTypes:        map[string]bool{},
		ordTypes:       map[string]bool{},
		typeParamNames: map[string][]string{},
		interfaces:     map[string]bool{"Error": true}, // prelude Error -> Go `error`
		methodsOf:      map[string][]*ast.Method{},
		foreignImport:  map[string]string{},
		samePkg:        map[string]bool{},
	}
}

// buildPackage constructs the read-only package model and is the only package-wide
// step in codegen: it registers the built-in Option/Result variants, the package's
// declared interfaces, and every imported rei module's exported types and Go import
// path; then it builds the package-wide name table (buildTopNames) and indexes each
// local type's structure (indexTypes — keyed by resolved Go name, so it must run
// after buildTopNames). The returned *Package is never mutated while files are
// lowered. `m` is the concatenation of the package's files (for the package-global
// interface scan); `order`/`files` drive the per-file name/type tables.
func buildPackage(m *ast.Module, info *sema.Info, external map[string]bool, order []string, files map[string]*ast.Module) *Package {
	p := newPackage(info)
	p.external = external
	// Built-in ADT variants, so constructor/match codegen resolves Option/Result.
	// Positional single-payload variants: their Go struct field is F0 (see
	// variantFieldName), matching the migrated stdlib Option/Result declarations.
	p.variants["Option.Some"] = &ast.Variant{Name: "Some", Fields: []*ast.Field{{}}}
	p.variants["Option.None"] = &ast.Variant{Name: "None"}
	p.variants["Result.Ok"] = &ast.Variant{Name: "Ok", Fields: []*ast.Field{{}}}
	p.variants["Result.Err"] = &ast.Variant{Name: "Err", Fields: []*ast.Field{{}}}
	for _, d := range m.Decls {
		if id, ok := d.(*ast.InterfaceDecl); ok {
			p.interfaces[id.Name] = true
		}
	}
	// Imported rei modules: register their exported types under Go-qualified names
	// (e.g. "geom.Shape") so cross-module construction and matching resolve
	// variant/field names, and record each module's import path so a qualified
	// reference can pull in its package on demand. A SamePackage sibling records NO
	// import (its decls are already in the combined module). Imported Go types: record
	// each one's package so a qualified reference (`pkg.T`) pulls in its import.
	for _, ft := range info.ForeignTypes {
		p.foreignImport[ft.PkgName] = ft.ImportPath
	}
	for _, mod := range info.ReiTypeModules {
		if mod.SamePackage {
			p.samePkg[mod.GoPkgName] = true
		} else {
			p.foreignImport[mod.GoPkgName] = mod.GoImportPath
		}
		for _, t := range mod.CodegenTypes() {
			q := mod.GoPkgName + "." + t.Name
			if t.Derives["Eq"] {
				p.eqTypes[q] = true
			}
			if t.Derives["Ord"] {
				p.ordTypes[q] = true
			}
			if !t.IsSum {
				continue
			}
			// Register the imported sum type's variants under its Go-qualified name so
			// cross-module construction and matching resolve labels/arity.
			vs := make([]*ast.Variant, len(t.Variants))
			for i, cv := range t.Variants {
				v := &ast.Variant{Name: cv.Name, IsRecord: cv.IsRecord}
				for _, fn := range cv.FieldNames {
					v.Fields = append(v.Fields, &ast.Field{Name: fn})
				}
				vs[i] = v
				p.variants[q+"."+cv.Name] = v
			}
			p.adtVariants[q] = vs
		}
	}
	p.buildTopNames(order, files)
	p.indexTypes(order, files)
	return p
}
