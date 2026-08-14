package iface

import (
	"strings"
	"testing"

	"rei.dev/compiler/ir/types"
)

// The codec's own tests: the round-trip law over a hand-built interface, and
// totality over malformed input. The checker-driven tests — that a real module's
// whole public surface survives — live with the checker, which is what produces one.

// richModule is an interface exercising every form the encoding has: bounds on a
// scheme and on a type's parameters, derives, positional and record-form variants,
// an interface with a method, impl methods, and both alias shapes.
func richModule() *Module {
	m := New()
	m.GoImportPath, m.GoPkgName = "rei.test/lib", "lib"
	m.Deps = []string{"rei.test/dep"}
	a := &types.Var{Name: "a"}
	m.ADTs["Shape"] = &ADT{
		Name:    "Shape",
		Derives: map[string]bool{"Eq": true, "Show": true},
		Variants: []Variant{
			{Name: "Circle", Fields: []types.Type{types.Float}, FieldNames: []string{""}},
			{Name: "Rect", Fields: []types.Type{types.Float, types.Float}, FieldNames: []string{"width", "height"}, IsRecord: true},
			{Name: "Empty"},
		},
	}
	m.Records["Keyed"] = &Record{
		Name:   "Keyed",
		Params: []Param{{Name: "k", Bounds: []*types.Con{{Name: "Comparable"}}}},
		Fields: []Field{{Name: "key", Type: &types.Var{Name: "k"}}},
	}
	m.Interfaces["Drawable"] = &Interface{
		Name:    "Drawable",
		Embeds:  []*types.Con{{Name: "Show"}},
		Methods: []*Method{{Name: "draw", Recv: RecvRef, Result: types.String}},
	}
	m.Methods["Shape"] = map[string]*Method{
		"area":  {Name: "area", Recv: RecvValue, Result: types.Float},
		"scale": {Name: "scale", Recv: RecvRefMut, Params: []types.Type{types.Float}, Result: types.Unit},
	}
	m.Aliases["Id"] = &Alias{Target: types.Int}
	m.Aliases["Maker"] = &Alias{Params: []Param{{Name: "a"}}, Target: &types.Fn{Result: a}}
	m.Funcs["largest"] = &Scheme{
		Params: []Param{{Name: "t", Bounds: []*types.Con{{Name: "Ord"}}}},
		Type:   &types.Fn{Params: []types.Type{&types.Var{Name: "t"}}, Result: &types.Var{Name: "t"}},
	}
	m.Funcs["pack"] = &Scheme{Type: &types.Fn{
		Params: []types.Type{&types.Ref{Mut: true, Elem: types.Int}, &types.Tuple{Elems: []types.Type{types.Int, types.Bool}}},
		Result: &types.Con{Name: "Slice", Args: []types.Type{types.Byte}},
	}}
	return m
}

// TestDReiRoundTrip is the codec's law (PROTOCOL.md): decoding an emission and
// re-emitting it reproduces the exact text. If any field stopped being carried, the
// second emission would differ, so this one property guards the whole surface.
func TestDReiRoundTrip(t *testing.T) {
	text := Emit(richModule())
	back, err := Load(text)
	if err != nil {
		t.Fatalf("Load: %v\n--- text ---\n%s", err, text)
	}
	if text2 := Emit(back); text2 != text {
		t.Errorf("round-trip not stable:\n--- first ---\n%s\n--- second ---\n%s", text, text2)
	}
}

// TestDReiCarriesFullSurface checks that each kind of element survives with its
// meaning intact, not merely its name.
func TestDReiCarriesFullSurface(t *testing.T) {
	m, err := Load(Emit(richModule()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m.GoImportPath != "rei.test/lib" || m.GoPkgName != "lib" {
		t.Errorf("binding lost: %q %q", m.GoImportPath, m.GoPkgName)
	}
	if len(m.Deps) != 1 || m.Deps[0] != "rei.test/dep" {
		t.Errorf("deps lost: %v", m.Deps)
	}
	shape := m.ADTs["Shape"]
	if shape == nil || len(shape.Variants) != 3 {
		t.Fatalf("Shape variants not preserved: %+v", shape)
	}
	if !shape.Derives["Eq"] || !shape.Derives["Show"] {
		t.Errorf("Shape derives not preserved: %+v", shape.Derives)
	}
	rect, ok := shape.Variant("Rect")
	if !ok || !rect.IsRecord || len(rect.FieldNames) != 2 || rect.FieldNames[0] != "width" {
		t.Errorf("Rect record-form variant not preserved: %+v", rect)
	}
	if keyed := m.Records["Keyed"]; keyed == nil || len(keyed.Params) != 1 ||
		len(keyed.Params[0].Bounds) != 1 || keyed.Params[0].Bounds[0].Name != "Comparable" {
		t.Errorf("Keyed parameter bound not preserved: %+v", keyed)
	}
	d := m.Interfaces["Drawable"]
	if d == nil || len(d.Methods) != 1 || d.Methods[0].Name != "draw" || d.Methods[0].Recv != RecvRef {
		t.Errorf("Drawable interface not preserved: %+v", d)
	}
	if len(d.Embeds) != 1 || d.Embeds[0].Name != "Show" {
		t.Errorf("Drawable embeds not preserved: %+v", d.Embeds)
	}
	ms := m.Methods["Shape"]
	if ms["area"] == nil || ms["scale"] == nil || ms["scale"].Recv != RecvRefMut {
		t.Errorf("Shape methods not preserved: %+v", ms)
	}
	if id := m.Aliases["Id"]; id == nil || len(id.Params) != 0 || !types.Equal(id.Target, types.Int) {
		t.Errorf("monomorphic alias Id not preserved: %+v", id)
	}
	if mk := m.Aliases["Maker"]; mk == nil || len(mk.Params) != 1 {
		t.Errorf("generic alias Maker not preserved: %+v", mk)
	}
	largest := m.Funcs["largest"]
	if largest == nil || len(largest.Params) != 1 || len(largest.Params[0].Bounds) != 1 ||
		largest.Params[0].Bounds[0].Name != "Ord" {
		t.Fatalf("largest's Ord bound not preserved: %+v", largest)
	}
	// Compound types are structurally equal after the trip — which is a question that
	// can be asked at all only because a core type has no identity (CORE_IR.md §2.2.4).
	want := richModule().Funcs["pack"]
	if !types.Equal(m.Funcs["pack"].Type, want.Type) {
		t.Errorf("pack signature changed: %s want %s", m.Funcs["pack"].Type, want.Type)
	}
}

// TestLoadMalformed asserts the loader rejects broken input with an error instead of
// panicking (the artifact is a trust boundary loaded from disk).
func TestLoadMalformed(t *testing.T) {
	cases := []string{
		"(adt)",
		"(adt Foo)",
		"(fn f ())",
		"(record Foo () bar)",
		"((nested))",
		"(fn f () (con))",
		"(bogus x)",
		"(adt Foo () (parambounds) (derives) (variant",
		// Truncated tagged forms must error, not panic: an empty list where
		// (bounds/parambounds/derives/embeds …) is expected would otherwise slice
		// items[1:] out of range.
		"(fn f (a) (var a) ())",       // empty bounds form
		"(adt A () () (derives))",     // empty parambounds form
		"(adt A () (parambounds) ())", // empty derives form
		"(interface I () ())",         // empty embeds form
	}
	for _, in := range cases {
		if _, err := Load(in); err == nil {
			t.Errorf("Load(%q) = nil error, want an error", in)
		}
	}
}

// TestLoadTolerant accepts reformatting and comments (the reader is not
// line-oriented).
func TestLoadTolerant(t *testing.T) {
	text := "; a published interface\n(module \"x/y\" \"y\")\n(adt Big ()\n  (parambounds)\n  (derives)\n  (variant A Int)\n  (variant B))\n"
	m, err := Load(text)
	if err != nil {
		t.Fatalf("Load (tolerant) errored: %v", err)
	}
	if m.GoPkgName != "y" || m.ADTs["Big"] == nil || len(m.ADTs["Big"].Variants) != 2 {
		t.Errorf("tolerant parse lost data: %+v", m.ADTs["Big"])
	}
	if strings.Contains(Emit(m), ";") {
		t.Errorf("emission should not carry comments: %s", Emit(m))
	}
}
