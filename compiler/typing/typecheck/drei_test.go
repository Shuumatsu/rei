package typecheck

import (
	"strings"
	"testing"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/token"
	"rei.dev/compiler/ir/iface"
	"rei.dev/compiler/stdlib"
	"rei.dev/compiler/syntax/parser"
	"rei.dev/compiler/typing/types"
)

// The checker's half of the interface protocol: that a real module's whole public
// surface reaches the published interface, and that importing one back yields
// definitions this checker can instantiate. The codec's own laws are tested in
// ir/iface.

// richModule exercises every part of a module's public surface that the interface
// must carry: generics with `where` bounds, a derive list, parameter bounds on a
// type, positional and record-form variants, an interface, and impl methods on an
// exported type.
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
func ifaceFromSrc(t *testing.T, src string) *iface.Module {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("parse errors: %v", pbag.All())
	}
	_, dep, bag := CheckModule(mod, nil)
	if bag.HasErrors() {
		var msgs []string
		for _, d := range bag.All() {
			msgs = append(msgs, d.Msg)
		}
		t.Fatalf("typecheck errors:\n%s", strings.Join(msgs, "\n"))
	}
	dep.GoImportPath = "rei.test/lib"
	dep.GoPkgName = "lib"
	return dep
}

// TestExportedIfaceRoundTrips asserts a checked module's published interface survives
// the codec unchanged. Producing and serializing are separate steps, and this is what
// keeps them agreeing.
func TestExportedIfaceRoundTrips(t *testing.T) {
	text := iface.Emit(ifaceFromSrc(t, richModule))
	back, err := iface.Load(text)
	if err != nil {
		t.Fatalf("Load: %v\n--- text ---\n%s", err, text)
	}
	if text2 := iface.Emit(back); text2 != text {
		t.Errorf("round-trip not stable:\n--- first ---\n%s\n--- second ---\n%s", text, text2)
	}
}

// TestExportedIfaceCarriesSurface checks that each kind of public-surface element
// reaches the interface with its meaning intact, not merely its name.
func TestExportedIfaceCarriesSurface(t *testing.T) {
	m := ifaceFromSrc(t, richModule)

	if d := m.ADTs["Color"]; d == nil || !d.Derives["Eq"] || !d.Derives["Ord"] || !d.Derives["Show"] {
		t.Errorf("Color derives not preserved: %+v", d)
	}
	shape := m.ADTs["Shape"]
	if shape == nil || len(shape.Variants) != 2 {
		t.Fatalf("Shape variants not preserved: %+v", shape)
	}
	rect, ok := shape.Variant("Rect")
	if !ok || !rect.IsRecord || len(rect.FieldNames) != 2 || rect.FieldNames[0] != "width" {
		t.Errorf("Rect record-form variant not preserved: %+v", rect)
	}
	// `where k: Comparable` binds only the first parameter; the second stays unbounded.
	if keyed := m.Records["Keyed"]; keyed == nil || len(keyed.Params) != 2 ||
		len(keyed.Params[0].Bounds) != 1 || keyed.Params[0].Bounds[0].Name != "Comparable" ||
		len(keyed.Params[1].Bounds) != 0 {
		t.Errorf("Keyed parameter bounds not preserved: %+v", keyed)
	}
	if d := m.Interfaces["Drawable"]; d == nil || len(d.Methods) != 1 || d.Methods[0].Name != "draw" {
		t.Errorf("Drawable interface not preserved: %+v", d)
	}
	if ms := m.Methods["Shape"]; ms["area"] == nil || ms["draw"] == nil {
		t.Errorf("Shape methods not preserved: %+v", ms)
	}
	if id := m.Aliases["Id"]; id == nil || len(id.Params) != 0 {
		t.Errorf("monomorphic alias Id not preserved: %+v", id)
	}
	if mk := m.Aliases["Maker"]; mk == nil || len(mk.Params) != 1 {
		t.Errorf("generic alias Maker not preserved: %+v", mk)
	}
	largest := m.Funcs["largest"]
	if largest == nil || len(largest.Params) != 1 || len(largest.Params[0].Bounds) != 1 ||
		largest.Params[0].Bounds[0].Name != "Ord" {
		t.Errorf("largest's Ord bound not preserved: %+v", largest)
	}
}

// TestImportInternsVars is the regression test for the bug that made every published
// generic unusable. A published parameter is a name; the checker's is a *Var compared
// by identity, so the importer must resolve every occurrence of a name to one binder.
// Interning is now the import boundary's job — the codec has no scope to get wrong.
func TestImportInternsVars(t *testing.T) {
	dep, err := iface.Load(iface.Emit(ifaceFromSrc(t, richModule)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	im := newImporter(dep.LocalTypeNames(), dep.GoPkgName)

	// Structural: every Var in identity's body is its binder.
	id := im.scheme(dep.Funcs["identity"])
	if len(id.Vars) != 1 {
		t.Fatalf("identity scheme malformed: %+v", id)
	}
	for v := range bodyVars(id.Type) {
		if v != id.Vars[0] {
			t.Errorf("body var %p (%s) is not the binder %p — interning broken", v, v.Name, id.Vars[0])
		}
	}

	// Semantic: instantiating yields fn(?m) -> ?m with the SAME fresh meta in both
	// positions. Without interning, substitution is a no-op and this fails.
	c := newChecker(&diag.Bag{}, nil)
	inst := types.Force(c.instantiate(id, token.Pos{}))
	ft, ok := inst.(*types.Fn)
	if !ok || len(ft.Params) != 1 {
		t.Fatalf("instantiated identity is not a 1-arg function: %s", inst)
	}
	if types.Force(ft.Params[0]) != types.Force(ft.Result) {
		t.Errorf("instantiation did not link param and result: %s -> %s", ft.Params[0], ft.Result)
	}

	// The subtlest path: a method on a generic type references the owner's parameter,
	// so the owner and its methods must be imported through the SAME importer, or
	// method-call substitution (paramSubVars, by identity) silently fails.
	own := newImporter(dep.LocalTypeNames(), dep.GoPkgName)
	box := own.record("lib.Box", dep.Records["Box"])
	get := own.methods(dep.Methods["Box"])["get"]
	if box == nil || get == nil || len(box.params) != 1 {
		t.Fatalf("Box/get not imported: box=%+v get=%+v", box, get)
	}
	if types.Force(get.result) != box.params[0] {
		t.Errorf("method result var %p is not the owner param %p — owner-param interning broken", get.result, box.params[0])
	}
}

// bodyVars returns the set of type variables occurring in t, reusing the structural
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

// TestPreludeIfaceRoundTrip keeps the real-world fixture (the option prelude) passing
// through the codec.
func TestPreludeIfaceRoundTrip(t *testing.T) {
	optAST := stdlib.Modules()[0].AST // "option" sorts first
	_, dep, bag := CheckBootstrap(optAST, nil)
	if bag.HasErrors() {
		t.Fatal("option failed to bootstrap")
	}
	dep.GoImportPath = "rei.dev/std/option"
	dep.GoPkgName = "option"

	text := iface.Emit(dep)
	for _, want := range []string{"(module", "(adt Option", "(variant Some", "(variant None", "(fn map", "(fn then", "(fn or"} {
		if !strings.Contains(text, want) {
			t.Errorf(".d.rei missing %q in:\n%s", want, text)
		}
	}
	back, err := iface.Load(text)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if back.GoImportPath != dep.GoImportPath || back.ADTs["Option"] == nil || len(back.Funcs) != len(dep.Funcs) {
		t.Errorf("interface not preserved: %d funcs, Option=%v", len(back.Funcs), back.ADTs["Option"])
	}
	if text2 := iface.Emit(back); text2 != text {
		t.Errorf("round-trip not stable:\n--- first ---\n%s\n--- second ---\n%s", text, text2)
	}
}

// TestCrossModuleAlias checks that a `pub using` alias survives the round-trip and
// resolves transparently in a consumer: `mod.Id` is usable exactly as its target.
func TestCrossModuleAlias(t *testing.T) {
	lib := ifaceFromSrc(t, "pub type Box<a> = { item: a }\npub type P = { x: Int }\n"+
		"pub using Id = Int\npub using PAlias = P\npub using BoxAlias<a> = Box<a>\npub fn make() -> Id { 0 }")

	dep, err := iface.Load(iface.Emit(lib))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if dep.Aliases["Id"] == nil || dep.Aliases["PAlias"] == nil {
		t.Fatalf("aliases not serialized: %+v", dep.Aliases)
	}
	if ba := dep.Aliases["BoxAlias"]; ba == nil || len(ba.Params) != 1 {
		t.Fatalf("generic alias BoxAlias not serialized: %+v", ba)
	}

	// A consumer uses lib.Id where an Int is wanted (transparency), lib.PAlias where the
	// underlying record's field is read, and the GENERIC lib.BoxAlias<Int> (which
	// expands to lib.Box<Int>, whose `item` field is then read).
	src := "import \"lib\"\n" +
		"fn use_id(x: lib::Id) -> Int { x + 1 }\n" +
		"fn use_alias(p: lib::PAlias) -> Int { p.x }\n" +
		"fn use_box(b: lib::BoxAlias<Int>) -> Int { b.item }\n"
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("parse: %v", pbag.All())
	}
	_, _, bag := CheckModule(mod, map[string]*iface.Module{"lib": dep})
	if bag.HasErrors() {
		var msgs []string
		for _, d := range bag.All() {
			msgs = append(msgs, d.Msg)
		}
		t.Errorf("consumer using cross-module aliases should type-check, got:\n%s", strings.Join(msgs, "\n"))
	}
}
