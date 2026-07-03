package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProjectConsumesReiLibraryFullSurface exercises the full cross-module
// surface through a published `.d.rei`: a generic function, an ADT constructed
// and passed across the boundary, and a method (from an impl block) called on an
// imported value. Before the interface carried methods/generics faithfully, the
// method call and the generic call could not type-check against the `.d.rei`
// alone; this proves they now do, and that the assembled Go compiles (interface
// and implementation agree).
func TestProjectConsumesReiLibraryFullSurface(t *testing.T) {
	root := t.TempDir()

	// 1. A library exporting an ADT with an impl method, a function over it, and a
	//    generic function.
	libSrc := filepath.Join(root, "libsrc")
	mustMkdir(t, filepath.Join(libSrc, "geomkit"))
	mustWrite(t, filepath.Join(libSrc, "go.mod"), "module example.com/geomlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(libSrc, "geomkit", "package.rei"),
		"pub interface Sized { fn area(self) -> Int }\n\n"+
			"pub type Shape = Circle(Int) | Square(Int) derive(Show)\n\n"+
			"impl Shape {\n"+
			"  fn area(self) -> Int {\n"+
			"    match self {\n"+
			"      .Circle(r) -> r * r,\n"+
			"      .Square(s) -> s * s\n"+
			"    }\n"+
			"  }\n"+
			"}\n\n"+
			"pub fn bigger(a: Shape, b: Shape) -> Shape {\n"+
			"  if a.area() > b.area() { a } else { b }\n"+
			"}\n\n"+
			"pub fn echo(x: a) -> a { x }\n")
	libPR := BuildProject(filepath.Join(libSrc, "geomkit"))
	if ProjectHasErrors(libPR) {
		t.Fatalf("library build failed:\n%s", RenderProjectDiagnostics(libPR))
	}
	var lib *ModuleBuild
	for _, m := range libPR.Modules {
		if m.Name == "geomkit" {
			lib = m
		}
	}
	if lib == nil || lib.DRei == "" || lib.Go == "" {
		t.Fatal("expected a compiled geomkit module with a .d.rei")
	}

	// 2. Publish the compiled package plus its interface.
	pub := filepath.Join(root, "pub")
	mustMkdir(t, filepath.Join(pub, "geomkit"))
	mustWrite(t, filepath.Join(pub, "go.mod"), "module example.com/geomlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(pub, "geomkit", "geomkit.go"), lib.Go)
	mustWrite(t, filepath.Join(pub, "geomkit", "geomkit.d.rei"), lib.DRei)

	// 3. A consumer that constructs the imported ADT, calls a method on it, calls
	//    a function over it, and calls the generic function — all resolved against
	//    the `.d.rei` only.
	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire example.com/geomlib v0.0.0\n\nreplace example.com/geomlib => ../pub\n")
	mustWrite(t, filepath.Join(app, "main.rei"),
		"import \"example.com/geomlib/geomkit\"\n\n"+
			"fn describe(x: geomkit::Sized) -> Int { x.area() }\n\n"+
			"fn main() -> Unit {\n"+
			"  let c: geomkit::Shape = .Circle(5);\n"+
			"  let s: geomkit::Shape = .Square(3);\n"+
			"  let b: geomkit::Shape = geomkit::bigger(c, s);\n"+
			"  print_int(b.area());\n"+
			"  print_int(describe(c));\n"+ // concrete Shape used where the imported Sized interface is expected
			"  print_int(geomkit::echo(7))\n"+
			"}\n")

	appPR := BuildProject(app)
	if ProjectHasErrors(appPR) {
		t.Fatalf("consumer build failed:\n%s", RenderProjectDiagnostics(appPR))
	}
	var mainGo string
	for _, m := range appPR.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	// Echo is generic; a cross-package generic call carries explicit Go type
	// arguments (Go cannot infer a type parameter that occurs only inside an
	// interface-typed ADT argument, so they are always supplied for safety).
	for _, want := range []string{`"example.com/geomlib/geomkit"`, "geomkit.Bigger(", ".Area()", "geomkit.Echo[int](", "geomkit.Sized"} {
		if !strings.Contains(mainGo, want) {
			t.Errorf("consumer main.go missing %q:\n%s", want, mainGo)
		}
	}

	// 4. Assemble and compile with the Go toolchain to prove the .d.rei matched the
	//    real compiled package across the whole surface.
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("assembled program failed to compile: %v\n%s", err, out)
	}
}

// TestMalformedDReiIsReported checks that a dependency whose `.d.rei` exists but
// fails to parse produces a diagnostic, rather than being silently treated as a
// Go FFI package (which would surface as far-removed, confusing type errors).
func TestMalformedDReiIsReported(t *testing.T) {
	root := t.TempDir()

	pub := filepath.Join(root, "pub")
	mustMkdir(t, filepath.Join(pub, "geomkit"))
	mustWrite(t, filepath.Join(pub, "go.mod"), "module example.com/geomlib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(pub, "geomkit", "geomkit.go"), "package geomkit\n")
	mustWrite(t, filepath.Join(pub, "geomkit", "geomkit.d.rei"), "(module \"example.com/geomlib/geomkit\" \"geomkit\")\n(fn broken (\n")

	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire example.com/geomlib v0.0.0\n\nreplace example.com/geomlib => ../pub\n")
	mustWrite(t, filepath.Join(app, "main.rei"),
		"import \"example.com/geomlib/geomkit\"\n\nfn main() -> Unit { print_int(1) }\n")

	pr := BuildProject(app)
	if !ProjectHasErrors(pr) {
		t.Fatal("expected a diagnostic for the malformed .d.rei, got none")
	}
	if diags := RenderProjectDiagnostics(pr); !strings.Contains(diags, "invalid interface") {
		t.Errorf("diagnostic does not mention the bad interface:\n%s", diags)
	}
}

// TestProjectConsumesTransitiveType proves rei matches Go/Rust transitive type
// visibility: a consumer that imports only `box` can inspect a `shapes.Thing`
// value (field access AND method call) that box's API exposes, even though the
// consumer never imports `shapes`. The shapes interface is loaded transitively
// from box's recorded dependency, and the assembled Go compiles.
func TestProjectConsumesTransitiveType(t *testing.T) {
	root := t.TempDir()

	// 1. A two-package library: `shapes` defines a type with a method; `box`
	//    imports shapes and exposes a `shapes.Thing` through its own type/API.
	libSrc := filepath.Join(root, "libsrc")
	mustMkdir(t, filepath.Join(libSrc, "shapes"))
	mustMkdir(t, filepath.Join(libSrc, "box"))
	mustWrite(t, filepath.Join(libSrc, "go.mod"), "module example.com/lib\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(libSrc, "shapes", "package.rei"),
		"pub type Thing = { value: Int }\n\n"+
			"impl Thing {\n  fn doubled(self) -> Int { self.value * 2 }\n}\n\n"+
			"pub fn origin() -> Thing { Thing { value: 21 } }\n")
	mustWrite(t, filepath.Join(libSrc, "box", "package.rei"),
		"import \"example.com/lib/shapes\"\n\n"+
			"pub type W = { inner: shapes::Thing }\n\n"+
			"pub fn wrap() -> W { W { inner: shapes::origin() } }\n")
	shapesPR := BuildProject(filepath.Join(libSrc, "shapes"))
	boxPR := BuildProject(filepath.Join(libSrc, "box"))
	for _, lpr := range []*ProjectResult{shapesPR, boxPR} {
		if ProjectHasErrors(lpr) {
			t.Fatalf("library build failed:\n%s", RenderProjectDiagnostics(lpr))
		}
	}

	// 2. Publish both packages (compiled Go + .d.rei) under one Go module.
	pub := filepath.Join(root, "pub")
	mustMkdir(t, pub)
	mustWrite(t, filepath.Join(pub, "go.mod"), "module example.com/lib\n\ngo 1.26\n")
	for _, lpr := range []*ProjectResult{shapesPR, boxPR} {
		for _, m := range lpr.Modules {
			dir := filepath.Join(pub, m.Name)
			mustMkdir(t, dir)
			mustWrite(t, filepath.Join(dir, m.Name+".go"), m.Go)
			mustWrite(t, filepath.Join(dir, m.Name+".d.rei"), m.DRei)
		}
	}

	// 3. A consumer that imports ONLY box, yet inspects the shapes.Thing it returns.
	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../pub\n")
	mustWrite(t, filepath.Join(app, "main.rei"),
		"import \"example.com/lib/box\"\n\n"+
			"fn main() -> Unit {\n"+
			"  let w = box::wrap();\n"+
			"  print_int(w.inner.value);\n"+ // field access on a transitively-known type
			"  print_int(w.inner.doubled())\n"+ // method call on a transitively-known type
			"}\n")
	appPR := BuildProject(app)
	if ProjectHasErrors(appPR) {
		t.Fatalf("consumer build failed:\n%s", RenderProjectDiagnostics(appPR))
	}
	var mainGo string
	for _, m := range appPR.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("assembled program failed to compile: %v\n%s", err, out)
	}
}

// TestGenericAliasCompiles proves a generic `using` alias lowers to a valid Go
// generic type alias (`type Name[A any] = T`, Go 1.24+) and that a use of it,
// transparently expanded, compiles.
func TestGenericAliasCompiles(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	mustMkdir(t, filepath.Join(src, "boxlib"))
	mustWrite(t, filepath.Join(src, "go.mod"), "module example.com/g\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(src, "boxlib", "package.rei"),
		"pub type Box<a> = { item: a }\n\n"+
			"pub using Maker<a> = fn(a) -> Box<a>\n\n"+
			"pub fn use_maker(m: Maker<Int>, x: Int) -> Box<Int> { m(x) }\n")
	pr := BuildProject(filepath.Join(src, "boxlib"))
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	var mb *ModuleBuild
	for _, m := range pr.Modules {
		if m.Name == "boxlib" {
			mb = m
		}
	}
	if mb == nil {
		t.Fatal("no boxlib module built")
	}
	if !strings.Contains(mb.Go, "type Maker[A any] = func(A) Box[A]") {
		t.Errorf("expected a generic Go alias `type Maker[A any] = …`, got:\n%s", mb.Go)
	}
	out := filepath.Join(root, "out")
	mustMkdir(t, out)
	mustWrite(t, filepath.Join(out, "go.mod"), "module example.com/g\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(out, "boxlib.go"), mb.Go)
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = out
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated generic-alias Go failed to compile: %v\n%s", err, combined)
	}
}

// TestLooksLikeDRei guards the heuristic that distinguishes a malformed rei
// interface (which a `(module …)` header self-identifies) from an unrelated file
// that merely shares the <base>.d.rei name in a Go FFI package — the latter must
// not be reported as a broken dependency.
func TestLooksLikeDRei(t *testing.T) {
	yes := []string{
		"(module \"x/y\" \"y\")\n",
		"; provenance\n(module \"x/y\" \"y\")\n",
		"\n\n(module a b)",
	}
	no := []string{
		"package widget\n",
		"this is not a rei interface\n",
		"; only a comment\n",
		"(fn x () Int)\n",
	}
	for _, s := range yes {
		if !looksLikeDRei([]byte(s)) {
			t.Errorf("looksLikeDRei(%q) = false, want true", s)
		}
	}
	for _, s := range no {
		if looksLikeDRei([]byte(s)) {
			t.Errorf("looksLikeDRei(%q) = true, want false", s)
		}
	}
}
