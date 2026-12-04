package typecheck

import (
	"rei.dev/compiler/ffi"
	"rei.dev/compiler/typing/types"
	"rei.dev/surface"
)

// Foreign struct records (FFI.md: an exported-field Go struct is a
// literal-constructible rei record). A `pkg::T { f: v }` constructs one and `e.f`
// projects it; the surfaced ForeignType carries the rei→Go field-name map that
// codegen emits. Construction is the rei↔Go boundary's only structural write, so
// it is kept in one place here, parallel to the rei-record paths in checker.go.

// foreignStruct resolves a record TypeName to a surfaced Go struct, when its
// module names an imported Go package and the type's underlying is a struct.
func (c *checker) foreignStruct(tn surface.TypeName) *ffi.ForeignType {
	if tn.Module == "" {
		return nil
	}
	pkg := c.imports[tn.Module]
	if pkg == nil {
		return nil
	}
	if ft := c.foreignTypes[pkg.Name+"."+tn.Name]; ft != nil && ft.IsStruct {
		return ft
	}
	return nil
}

// foreignField finds a foreign struct's field by the rei name a consumer writes.
func foreignField(ft *ffi.ForeignType, reiName string) *ffi.ForeignField {
	for i := range ft.Fields {
		if ft.Fields[i].ReiName == reiName {
			return &ft.Fields[i]
		}
	}
	return nil
}

// synthForeignRecordLit types `pkg::T { f: v, … }`. Each field is checked against
// its surfaced type — an interface-typed field accepts a concrete value by
// structural subsumption (C-Iface across the FFI). Omitted fields are allowed:
// Go zero-values them, which is exactly how the optional position/decoration
// fields of a go/ast node are left unset.
func (c *checker) synthForeignRecordLit(e *surface.RecordLit, ft *ffi.ForeignType) types.Type {
	seen := map[string]bool{}
	for _, fi := range e.Fields {
		ff := foreignField(ft, fi.Name)
		if ff == nil {
			start, _ := fi.Span()
			c.bag.Errorf(start, "%s has no field %q", ft.Name, fi.Name)
			continue
		}
		if seen[fi.Name] {
			start, _ := fi.Span()
			c.bag.Errorf(start, "duplicate field %q in %s literal", fi.Name, ft.Name)
		}
		seen[fi.Name] = true
		switch {
		case fi.Value != nil:
			c.checkExpr(fi.Value, ff.Type)
		default: // field-punning `{ f }` ≡ `{ f: f }`
			if b, found := c.lookup(fi.Name); found {
				if !c.coercesToSharedRef(b.typ, ff.Type) && !c.coercesToInterface(b.typ, ff.Type) {
					if err := types.Unify(ff.Type, b.typ); err != nil {
						start, _ := fi.Span()
						c.bag.Errorf(start, "%s", err)
					}
				}
			} else {
				start, _ := fi.Span()
				c.bag.Errorf(start, "undefined name %q in field shorthand", fi.Name)
			}
		}
	}
	return &types.Con{Name: ft.Name}
}
