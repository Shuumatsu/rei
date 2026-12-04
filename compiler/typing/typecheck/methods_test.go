package typecheck

import (
	"strings"
	"testing"
)

// TestFFINamedTypeMethod checks that a method call on a parameter annotated with
// a Go-package-qualified named type (`time.Duration`) resolves — i.e. resolveType
// keeps the package qualifier so the foreign type's method set is found.
func TestFFINamedTypeMethod(t *testing.T) {
	src := "import \"time\"\nfn f(d: time::Duration) -> Float { d.hours() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("method on an FFI named-type parameter should resolve, got: %s", got)
	}
}

// TestGenericUsingAlias covers parameterized transparent aliases: an applied
// alias resolves to its substituted body, arity is checked, and a free type
// variable on an alias body (one not bound by the alias's parameters) is an
// error.
func TestGenericUsingAlias(t *testing.T) {
	ok := "pub type Box<a> = { item: a }\n" +
		"pub using Maker<a> = fn(a) -> Box<a>\n" +
		"pub fn use_maker(m: Maker<Int>, x: Int) -> Box<Int> { m(x) }"
	if got := checkSrc(t, ok); got != "" {
		t.Errorf("generic alias should type-check, got: %s", got)
	}

	arity := "pub using P<a> = fn(a) -> a\nfn f(g: P<Int, Int>) -> Int { 0 }"
	if got := checkSrc(t, arity); !strings.Contains(got, "expects 1 type argument") {
		t.Errorf("expected an arity error, got: %q", got)
	}

	// A non-generic alias whose body mentions a bare type variable is rejected
	// (previously it silently produced invalid Go).
	free := "using F = fn(a) -> a\nfn f() -> Int { 0 }"
	if got := checkSrc(t, free); !strings.Contains(got, "undefined type variable") {
		t.Errorf("expected a free-variable error, got: %q", got)
	}
}

func TestInherentMethod(t *testing.T) {
	src := "type P = { x: Int, y: Int }\nimpl P { fn sum(&self) -> Int { self.x + self.y } }\n" +
		"fn f(p: P) -> Int { p.sum() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("inherent method call errored: %s", got)
	}
}

// TestImplTypeParamRename pins that an impl may rename the owner's type parameters
// positionally (like a Go method receiver `func (x Box[B])`): the names need not
// match the type declaration, only the arity.
func TestImplTypeParamRename(t *testing.T) {
	// Box is declared <a>; the impl names it <b> and returns the element type b.
	if got := checkSrc(t, "type Box<a> = { value: a }\nimpl Box<b> { fn get(&self) -> b { self.value } }"); got != "" {
		t.Errorf("renamed impl parameter should check cleanly, got: %s", got)
	}
	// A matching name is of course still fine.
	if got := checkSrc(t, "type Box<a> = { value: a }\nimpl Box<a> { fn get(&self) -> a { self.value } }"); got != "" {
		t.Errorf("baseline impl should check cleanly, got: %s", got)
	}
	// Wrong arity: Box has one parameter, the impl names two — reported exactly once.
	got := checkSrc(t, "type Box<a> = { value: a }\nimpl Box<a, b> { fn get(&self) -> a { self.value } }")
	if !strings.Contains(got, "declares 2 type parameter(s), but Box declares 1") {
		t.Errorf("arity mismatch not reported, got: %s", got)
	}
	if strings.Count(got, "declares 2 type parameter") != 1 {
		t.Errorf("arity mismatch should be reported exactly once, got: %s", got)
	}
}

func TestUnknownMethod(t *testing.T) {
	src := "type P = { x: Int }\nfn f(p: P) -> Int { p.nope() }"
	if got := checkSrc(t, src); !strings.Contains(got, `no method "nope"`) {
		t.Errorf("expected an unknown-method error, got: %q", got)
	}
}

func TestMethodOnADT(t *testing.T) {
	src := "type Shape = Sq(Int) | Rect(Int, Int)\n" +
		"impl Shape { fn area(&self) -> Int { match self { .Sq(s) -> s * s, .Rect(w, h) -> w * h } } }\n" +
		"fn f(s: Shape) -> Int { s.area() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("method on ADT errored: %s", got)
	}
}

func TestStructuralSatisfaction(t *testing.T) {
	// A type satisfies an interface — with no declaration — by covering its methods.
	src := "interface Area { fn area(&self) -> Int }\ntype S = Sq(Int)\n" +
		"impl S { fn area(&self) -> Int { match self { .Sq(x) -> x * x } } }\n" +
		"fn need(a: Area) -> Int { a.area() }\nfn f() -> Int { need(S::Sq(3)) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("S structurally satisfies Area, but: %s", got)
	}
}

func TestStructuralSatisfactionMissingMethod(t *testing.T) {
	// Lacking the method, S does not satisfy Area where the interface is expected.
	src := "interface Area { fn area(&self) -> Int }\ntype S = Sq(Int)\n" +
		"fn need(a: Area) -> Int { 0 }\nfn f() -> Int { need(S::Sq(1)) }"
	if got := checkSrc(t, src); !strings.Contains(got, "Area") {
		t.Errorf("expected S not to satisfy Area, got: %q", got)
	}
}

func TestStructuralSatisfactionWrongSignature(t *testing.T) {
	// area->Bool does not match Area's area->Int, so S does not satisfy Area.
	src := "interface Area { fn area(&self) -> Int }\ntype S = Sq(Int)\n" +
		"impl S { fn area(&self) -> Bool { true } }\n" +
		"fn need(a: Area) -> Int { 0 }\nfn f() -> Int { need(S::Sq(1)) }"
	if got := checkSrc(t, src); !strings.Contains(got, "Area") {
		t.Errorf("expected a signature-driven satisfaction failure, got: %q", got)
	}
}

func TestInterfaceEmbeddingMethodCall(t *testing.T) {
	// A method from an embedded interface is callable on the embedding interface.
	src := "interface Reader { fn read(&self) -> Int }\n" +
		"interface ReadWriter: Reader { fn write(&mut self, n: Int) -> Unit }\n" +
		"fn f(rw: ReadWriter) -> Int { rw.read() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("embedded method should be callable: %s", got)
	}
}

func TestInterfaceEmbedCycle(t *testing.T) {
	src := "interface A: B { fn a(&self) -> Int }\ninterface B: A { fn b(&self) -> Int }"
	if got := checkSrc(t, src); !strings.Contains(got, "cyclic embedding") {
		t.Errorf("expected a cyclic-embedding error, got: %q", got)
	}
}

func TestInterfaceEmbedNonInterface(t *testing.T) {
	src := "type R = { x: Int }\ninterface I: R { fn m(&self) -> Int }"
	if got := checkSrc(t, src); !strings.Contains(got, "not an interface") {
		t.Errorf("expected a non-interface embed error, got: %q", got)
	}
}

func TestGenericInterfaceBound(t *testing.T) {
	// A generic interface used as a bound; the method resolves at the bound's args.
	src := "interface Box<a> { fn get(&self) -> a }\n" +
		"fn unwrap(b: t) -> Int where t: Box<Int> { b.get() }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("generic-interface bound should type-check: %s", got)
	}
}

func TestListOfInterfaceCoerces(t *testing.T) {
	// A heterogeneous list of concrete types is a Slice<Iface> by element coercion
	// (the expected element type is pushed into each element).
	src := "interface Area { fn area(&self) -> Int }\n" +
		"type Sq = MkSq(Int)\ntype Disk = MkDisk(Int)\n" +
		"impl Sq { fn area(&self) -> Int { match self { .MkSq(s) -> s * s } } }\n" +
		"impl Disk { fn area(&self) -> Int { match self { .MkDisk(r) -> r } } }\n" +
		"fn count(xs: Slice<Area>) -> Int { 0 }\n" +
		"fn g() -> Int { count([Sq::MkSq(1), Disk::MkDisk(2)]) }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("heterogeneous Slice<Area> should type-check: %s", got)
	}
}

// A method may introduce its own type parameter (a generic method): it is checked
// with that parameter rigid and lowers to a free function carrying it (erased to
// `any` on the Go method), so a valid generic method type-checks cleanly.
func TestGenericMethodAccepted(t *testing.T) {
	src := "type Box<t> = Full(t)\n" +
		"impl Box<t> { fn mapped(&self, f: fn(t) -> u) -> Box<u> { match self { .Full(v) -> Box::Full(f(v)) } } }"
	if got := checkSrc(t, src); got != "" {
		t.Errorf("expected a generic method to be accepted, got: %q", got)
	}
}

// An interface method, by contrast, may not introduce its own type parameter: a Go
// interface method cannot be generic, so the interface's method set must mention
// only the interface's own parameters.
func TestGenericInterfaceMethodRejected(t *testing.T) {
	src := "interface Mapper { fn mapped(&self, f: fn(Int) -> u) -> u }"
	if got := checkSrc(t, src); !strings.Contains(got, "generic methods are not supported") {
		t.Errorf("expected a generic interface-method rejection, got: %q", got)
	}
}

func TestDeriveGivesCapability(t *testing.T) {
	// derive(Eq) makes a record usable as a Map key (Comparable).
	if got := checkSrc(t, "type K = { id: Int } derive(Eq)\nfn f(m: Map<K, Int>) -> Int { 0 }"); got != "" {
		t.Errorf("derived record should be a valid Map key: %s", got)
	}
	if got := checkSrc(t, "type K = { id: Int }\nfn f(m: Map<K, Int>) -> Int { 0 }"); !strings.Contains(got, "Comparable") {
		t.Errorf("undecorated record should not be Comparable, got: %q", got)
	}
}

func TestMutSelfNeedsMutableReceiver(t *testing.T) {
	src := "type C = { n: Int }\nimpl C { fn bump(&mut self) -> Unit { self.n = self.n + 1; } }\n" +
		"fn f() -> Unit { let c = C { n: 0 };\n c.bump() }"
	if got := checkSrc(t, src); !strings.Contains(got, "mutable place") {
		t.Errorf("expected a &mut-self receiver error on an immutable binding, got: %q", got)
	}

	sharedRefSrc := "type C = { n: Int }\nimpl C { fn bump(&mut self) -> Unit { self.n = self.n + 1; } }\n" +
		"fn f(r: &C) -> Unit { r.bump() }"
	if got := checkSrc(t, sharedRefSrc); !strings.Contains(got, "immutable reference") {
		t.Errorf("expected a &mut-self receiver error on a shared &C reference, got: %q", got)
	}

	mutRefSrc := "type C = { n: Int }\nimpl C { fn bump(&mut self) -> Unit { self.n = self.n + 1; } }\n" +
		"fn f(r: &mut C) -> Unit { r.bump() }"
	if got := checkSrc(t, mutRefSrc); got != "" {
		t.Errorf("expected &mut C receiver to satisfy &mut self, got: %q", got)
	}

	varBoundSharedRef := "interface Bump { fn bump(&mut self) -> Unit }\nfn f(r: &b) -> Unit where b: Bump { r.bump() }"
	if got := checkSrc(t, varBoundSharedRef); !strings.Contains(got, "immutable reference") {
		t.Errorf("expected type-variable &mut-self check to reject shared &b, got: %q", got)
	}
}
