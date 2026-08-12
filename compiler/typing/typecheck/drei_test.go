package typecheck

import (
	"strings"
	"testing"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/token"
	"rei.dev/compiler/stdlib"
	"rei.dev/compiler/syntax/parser"
	"rei.dev/compiler/typing/types"
)

// richModule exercises every part of a module's public surface that the .d.rei
// codec must carry: generics with `where` bounds, a derive list, parameter
// bounds on a type, positional and record-form variants, an interface, and impl
// methods on an exported type.
const richModule = `
pub type Color = Red | Green | Blue derive(Eq, Ord, Show)

pub type Shape =
  | Circle(Float)
  | Rect { width: Float, height: Float }

pub type Box<a> = { item: a }

impl Box {
  fn get(self) -> a { self.item }
}

pub type Keyed<k, v> where k: Comparable = { key: k, val: v }

pub using Id = Int
pub using Maker<a> = fn(a) -> Box<a>

pub interface Drawable { fn draw(self) -> String }

impl Shape {
  fn area(self) -> Float {
    match self {
      .Circle(r) -> r,
      .Rect { width, height } -> width
    }
  }
  fn draw(self) -> String { "shape" }
}

pub fn largest(a: t, b: t) -> t where t: Ord { a }
pub fn identity(x: a) -> a { x }
`

// ifaceFromSrc parses and checks src and returns its exported interface with a Go
// binding assigned, failing the test on any parse or typecheck error.
func ifaceFromSrc(t *testing.T, src string) *ModuleIface {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("parse errors: %v", pbag.All())
	}
	_, iface, bag := CheckModule(mod, nil)
	if bag.HasErrors() {
		var msgs []string
		for _, d := range bag.All() {
			msgs = append(msgs, d.Msg)
		}
		t.Fatalf("typecheck errors:\n%s", strings.Join(msgs, "\n"))
	}
	iface.GoImportPath = "rei.test/lib"
	iface.GoPkgName = "lib"
	return iface
}

// TestDReiRoundTripStable asserts the codec is an isomorphism: re-serializing a
// loaded interface reproduces the exact text. If any field stopped being carried,
// the second emission would differ (or LoadDRei would error), so this single
// property guards the whole surface against drift.
func TestDReiRoundTripStable(t *testing.T) {
	iface := ifaceFromSrc(t, richModule)

	text, err := EmitDRei(iface)
	if err != nil {
		t.Fatalf("EmitDRei: %v", err)
	}
	back, err := LoadDRei(text)
	if err != nil {
		t.Fatalf("LoadDRei: %v\n--- text ---\n%s", err, text)
	}
	text2, err := EmitDRei(back)
	if err != nil {
		t.Fatalf("EmitDRei(reloaded): %v", err)
	}
	if text2 != text {
		t.Errorf("round-trip not stable:\n--- first ---\n%s\n--- second ---\n%s", text, text2)
	}
}

// TestDReiCarriesFullSurface checks that each kind of public-surface element
// survives the round-trip with its meaning intact (not merely its name).
func TestDReiCarriesFullSurface(t *testing.T) {
	text, err := EmitDRei(ifaceFromSrc(t, richModule))
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadDRei(text)
	if err != nil {
		t.Fatalf("LoadDRei: %v", err)
	}

	// Binding.
	if m.GoImportPath != "rei.test/lib" || m.GoPkgName != "lib" {
		t.Errorf("binding lost: %q %q", m.GoImportPath, m.GoPkgName)
	}

	// derive(...) — capabilities are part of the surface.
	if d := m.ADTs["Color"]; d == nil || !d.derives["Eq"] || !d.derives["Ord"] || !d.derives["Show"] {
		t.Errorf("Color derives not preserved: %+v", d)
	}

	// Positional + record-form variants, with labels.
	shape := m.ADTs["Shape"]
	if shape == nil || len(shape.variants) != 2 {
		t.Fatalf("Shape variants not preserved: %+v", shape)
	}
	rect, ok := shape.variant("Rect")
	if !ok || !rect.isRecord || len(rect.fieldNames) != 2 || rect.fieldNames[0] != "width" {
		t.Errorf("Rect record-form variant not preserved: %+v", rect)
	}

	// Parameter bounds on a type (`where k: Comparable`).
	keyed := m.Records["Keyed"]
	if keyed == nil || len(keyed.paramBounds) == 0 || len(keyed.paramBounds[0]) != 1 || keyed.paramBounds[0][0].Name != "Comparable" {
		t.Errorf("Keyed parameter bound not preserved: %+v", keyed)
	}

	// Interface with a method.
	drawable := m.Interfaces["Drawable"]
	if drawable == nil || len(drawable.methods) != 1 || drawable.methods[0].name != "draw" {
		t.Errorf("Drawable interface not preserved: %+v", drawable)
	}

	// impl methods on an exported type.
	shapeMethods := m.Methods["Shape"]
	if shapeMethods["area"] == nil || shapeMethods["draw"] == nil {
		t.Errorf("Shape methods not preserved: %+v", shapeMethods)
	}

	// Transparent aliases: monomorphic and generic (with a parameter).
	if id := m.Aliases["Id"]; id == nil || len(id.params) != 0 {
		t.Errorf("monomorphic alias Id not preserved: %+v", id)
	}
	if mk := m.Aliases["Maker"]; mk == nil || len(mk.params) != 1 {
		t.Errorf("generic alias Maker not preserved: %+v", mk)
	}

	// fn `where` bound.
	largest := m.Funcs["largest"]
	if largest == nil || len(largest.Bounds) != 1 {
		t.Fatalf("largest bound not preserved: %+v", largest)
	}
	var hasOrd bool
	for _, caps := range largest.Bounds {
		for _, c := range caps {
			hasOrd = hasOrd || c.Name == "Ord"
		}
	}
	if !hasOrd {
		t.Errorf("largest's Ord bound not preserved: %+v", largest.Bounds)
	}
}

// TestDReiVarIdentity is the regression test for the bug that made every
// published generic unusable: after a round-trip a scheme's quantified variable
// and the occurrences of it in the body (and bounds) must be the *same* *Var
// pointer, so instantiation (which substitutes by identity) actually replaces it.
func TestDReiVarIdentity(t *testing.T) {
	text, err := EmitDRei(ifaceFromSrc(t, richModule))
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadDRei(text)
	if err != nil {
		t.Fatalf("LoadDRei: %v", err)
	}

	// Structural check: every Var in identity's body is one of its binders.
	id := m.Funcs["identity"]
	if id == nil || len(id.Vars) != 1 {
		t.Fatalf("identity scheme malformed: %+v", id)
	}
	binders := map[*types.Var]bool{id.Vars[0]: true}
	for v := range bodyVars(id.Type) {
		if !binders[v] {
			t.Errorf("body var %p (%s) is not the binder %p — identity broken", v, v.Name, id.Vars[0])
		}
	}

	// Semantic check: instantiating the loaded scheme yields fn(?m) -> ?m with the
	// SAME fresh meta in both positions. Before the fix the body kept a rigid Var
	// distinct from the binder, so substitution was a no-op and this failed.
	c := newChecker(&diag.Bag{}, nil)
	inst := types.Force(c.instantiate(id, token.Pos{}))
	ft, ok := inst.(*types.Fn)
	if !ok || len(ft.Params) != 1 {
		t.Fatalf("instantiated identity is not a 1-arg function: %s", inst)
	}
	if types.Force(ft.Params[0]) != types.Force(ft.Result) {
		t.Errorf("instantiation did not link param and result: %s -> %s", ft.Params[0], ft.Result)
	}

	// The subtlest interning path: a method on a generic type references the
	// owner's type parameter. After the round-trip the method's result Var must be
	// the SAME pointer as the owner record's parameter, or method-call substitution
	// (paramSubVars by identity) would silently fail to substitute.
	box := m.Records["Box"]
	get := m.Methods["Box"]["get"]
	if box == nil || get == nil || len(box.params) != 1 {
		t.Fatalf("Box/get not preserved: box=%+v get=%+v", box, get)
	}
	if types.Force(get.result) != box.params[0] {
		t.Errorf("method result var %p is not the owner param %p — owner-param interning broken", get.result, box.params[0])
	}
}

// varsOf returns the set of type variables occurring in t, reusing the structural
// transformer so the walk lives in one place.
func bodyVars(t types.Type) map[*types.Var]bool {
	out := map[*types.Var]bool{}
	types.Map(t, func(n types.Type) types.Type {
		if v, ok := n.(*types.Var); ok {
			out[v] = true
		}
		return n
	})
	return out
}

// TestDReiPreludeRoundTrip keeps the original real-world fixture (the option
// prelude) passing through the new codec.
func TestDReiPreludeRoundTrip(t *testing.T) {
	optAST := stdlib.Modules()[0].AST // "option" sorts first
	_, iface, bag := CheckBootstrap(optAST, nil)
	if bag.HasErrors() {
		t.Fatal("option failed to bootstrap")
	}
	iface.GoImportPath = "rei.dev/std/option"
	iface.GoPkgName = "option"

	text, err := EmitDRei(iface)
	if err != nil {
		t.Fatalf("EmitDRei: %v", err)
	}
	for _, want := range []string{"(module", "(adt Option", "(variant Some", "(variant None", "(fn map", "(fn then", "(fn or"} {
		if !strings.Contains(text, want) {
			t.Errorf(".d.rei missing %q in:\n%s", want, text)
		}
	}
	back, err := LoadDRei(text)
	if err != nil {
		t.Fatalf("LoadDRei: %v", err)
	}
	if back.GoImportPath != iface.GoImportPath || back.ADTs["Option"] == nil || len(back.Funcs) != len(iface.Funcs) {
		t.Errorf("interface not preserved: %d funcs, Option=%v", len(back.Funcs), back.ADTs["Option"])
	}
	text2, err := EmitDRei(back)
	if err != nil {
		t.Fatal(err)
	}
	if text2 != text {
		t.Errorf("round-trip not stable:\n--- first ---\n%s\n--- second ---\n%s", text, text2)
	}
}

// TestCrossModuleAlias checks that a `pub using` alias survives the .d.rei
// round-trip and resolves transparently in a consumer: `mod.Id` is usable exactly
// as its target type.
func TestCrossModuleAlias(t *testing.T) {
	lib := ifaceFromSrc(t, "pub type Box<a> = { item: a }\npub type P = { x: Int }\n"+
		"pub using Id = Int\npub using PAlias = P\npub using BoxAlias<a> = Box<a>\npub fn make() -> Id { 0 }")

	text, err := EmitDRei(lib)
	if err != nil {
		t.Fatalf("EmitDRei: %v", err)
	}
	dep, err := LoadDRei(text)
	if err != nil {
		t.Fatalf("LoadDRei: %v", err)
	}
	if dep.Aliases["Id"] == nil || dep.Aliases["PAlias"] == nil {
		t.Fatalf("aliases not serialized: %+v", dep.Aliases)
	}
	if ba := dep.Aliases["BoxAlias"]; ba == nil || len(ba.params) != 1 {
		t.Fatalf("generic alias BoxAlias not serialized: %+v", ba)
	}

	// A consumer uses lib.Id where an Int is wanted (transparency), lib.PAlias where
	// the underlying record's field is read, and the GENERIC lib.BoxAlias<Int>
	// (which expands to lib.Box<Int>, whose `item` field is then read).
	src := "import \"lib\"\n" +
		"fn use_id(x: lib::Id) -> Int { x + 1 }\n" +
		"fn use_alias(p: lib::PAlias) -> Int { p.x }\n" +
		"fn use_box(b: lib::BoxAlias<Int>) -> Int { b.item }\n"
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("parse: %v", pbag.All())
	}
	_, _, bag := CheckModule(mod, map[string]*ModuleIface{"lib": dep})
	if bag.HasErrors() {
		var msgs []string
		for _, d := range bag.All() {
			msgs = append(msgs, d.Msg)
		}
		t.Errorf("consumer using cross-module aliases should type-check, got:\n%s", strings.Join(msgs, "\n"))
	}
}

// TestLoadDReiMalformed asserts the loader rejects broken input with an error
// instead of panicking (the artifact is a trust boundary loaded from disk).
func TestLoadDReiMalformed(t *testing.T) {
	cases := []string{
		"(adt)",
		"(adt Foo)",
		"(fn f ())",
		"(record Foo () bar)",
		"((nested))",
		"(fn f () (con))",
		"(bogus x)",
		"(adt Foo () (parambounds) (derives) (variant",
		// Truncated tagged forms must error, not panic (the loader is a trust
		// boundary): an empty list where (bounds/parambounds/derives/embeds …) is
		// expected previously sliced items[1:] out of range.
		"(fn f (a) (var a) ())",       // empty bounds form
		"(adt A () () (derives))",     // empty parambounds form
		"(adt A () (parambounds) ())", // empty derives form
		"(interface I () ())",         // empty embeds form
	}
	for _, in := range cases {
		if _, err := LoadDRei(in); err == nil {
			t.Errorf("LoadDRei(%q) = nil error, want an error", in)
		}
	}
}

// TestLoadDReiTolerant accepts reformatting and comments (the reader is not
// line-oriented).
func TestLoadDReiTolerant(t *testing.T) {
	text := "; a published interface\n(module \"x/y\" \"y\")\n(adt Big ()\n  (parambounds)\n  (derives)\n  (variant A Int)\n  (variant B))\n"
	m, err := LoadDRei(text)
	if err != nil {
		t.Fatalf("LoadDRei (tolerant) errored: %v", err)
	}
	if m.GoPkgName != "y" || m.ADTs["Big"] == nil || len(m.ADTs["Big"].variants) != 2 {
		t.Errorf("tolerant parse lost data: %+v", m.ADTs["Big"])
	}
}
