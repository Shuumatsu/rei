package codegen

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rei.dev/compiler/ffi"
	"rei.dev/compiler/ir/core"
	"rei.dev/compiler/ir/elaborate"
	"rei.dev/compiler/syntax/parser"
	"rei.dev/compiler/typing/typecheck"
)

var update = flag.Bool("update", false, "rewrite golden .go files")

// emit compiles src to Go through the core pipeline (elaborate → translate),
// failing on any front-end or codegen error. The goldens are a change-detector for
// the core backend's output (behavior, not bytes, is normative — DYNAMICS.md §1).
func emit(t *testing.T, name, src string) string {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("parse errors: %v", pbag.All())
	}
	cm, err, sbag := elaborate.ElaborateConfig(mod, typecheck.LoadConfig{Dir: "testdata/codegen", Loader: ffi.NewLoader()})
	if sbag.HasErrors() {
		t.Fatalf("check errors: %v", sbag.All())
	}
	if err != nil {
		t.Fatalf("elaborate error: %v", err)
	}
	pkg := "reiout"
	for _, d := range cm.Decls {
		if fn, ok := d.(*core.FnDecl); ok && fn.Name == "main" {
			pkg = "main"
		}
	}
	out, terr := Translate(cm, pkg)
	if terr != nil {
		t.Fatalf("translate error: %v\n%s", terr, out)
	}
	return out
}

// TestGolden compiles each testdata/codegen/*.rei to Go and compares against the
// sibling *.go golden (regenerated with -update).
func TestGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/codegen/*.rei")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no testdata/codegen/*.rei files found")
	}
	for _, f := range files {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".rei"), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			got := emit(t, filepath.Base(f), string(src))
			golden := strings.TrimSuffix(f, ".rei") + ".go"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("missing golden (run -update): %v", err)
			}
			if got != string(want) {
				t.Errorf("Go mismatch for %s (run -update):\n--- got ---\n%s\n--- want ---\n%s", f, got, want)
			}
		})
	}
}

// TestEmitProperties asserts emitted output is well-formed Go and, since codegen
// builds a go/ast, carries no //line directives.
func TestEmitProperties(t *testing.T) {
	out := emit(t, "p.rei", "fn compute() -> Int {\n  let x = 2 + 3;\n  x * 7\n}\nfn main() -> Unit { print_int(compute()) }")
	if strings.Contains(out, "//line") {
		t.Errorf("unexpected //line directive:\n%s", out)
	}
	if !strings.Contains(out, "func main()") || !strings.Contains(out, "fmt.Println") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

// TestStringLiteralDecode locks in that a string literal is decoded to its value
// and re-quoted for Go (literalGo / reiStringValue): raw strings (r"…" / r#"…"#)
// and the \u{…} code-point escape have no Go spelling, so emitting the rei source
// verbatim would produce invalid Go. The common escapes round-trip unchanged.
func TestStringLiteralDecode(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"raw-backslash", `fn main() -> Unit { print_string(r"a\b") }`, `"a\\b"`},
		{"raw-hash-quote", `fn main() -> Unit { print_string(r#"a"b"#) }`, `"a\"b"`},
		{"unicode-escape", `fn main() -> Unit { print_string("x\u{41}y") }`, `"xAy"`},
		{"common-escapes", `fn main() -> Unit { print_string("a\tb\nc") }`, `"a\tb\nc"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := emit(t, "s.rei", tc.src)
			if !strings.Contains(out, tc.want) {
				t.Errorf("want emitted Go to contain %q, got:\n%s", tc.want, out)
			}
		})
	}
}

// TestDynamicInterfaceWidening locks in that a `let` whose declared type lowers to
// a Go interface (here Dynamic → any) binds at that interface type, boxing a
// concrete initializer (`var d any = 42`) instead of `:=`-inferring its concrete
// type. Without this the later `as<T>` downcast — a type assertion `d.(int)` —
// would be applied to a non-interface value and fail to compile (letDecl).
func TestDynamicInterfaceWidening(t *testing.T) {
	out := emit(t, "d.rei", `fn main() -> Unit {
  let d: Dynamic = 42;
  match as<Int>(d) {
    .Some(n) -> print_int(n),
    .None -> print_int(0)
  }
}`)
	if !strings.Contains(out, "var d any = any(42)") {
		t.Errorf("want emitted Go to contain `var d any = any(42)` (boxed), got:\n%s", out)
	}
}

// TestGenericMethod locks in the generic-method lowering (Go 1.27 generic methods):
// a method with its own type parameter (`b`) on an ADT emits (1) a shared free
// function carrying it as a real Go type parameter and (2) a real generic Go method
// per variant delegating to it; a call is lowered to the shared function with
// explicit type arguments so the result stays fully typed. (A generic method is not
// listed in the ADT interface — Go interface methods cannot have type parameters.)
func TestGenericMethod(t *testing.T) {
	out := emit(t, "gm.rei", `type Box<a> = MkBox(a)
impl Box<a> {
  fn map(&self, f: fn(a) -> b) -> Box<b> {
    match self { .MkBox(v) -> Box::MkBox(f(v)) }
  }
}
fn main() -> Unit {
  let doubled = Box::MkBox(21).map(|n| n * 2);
  print_int(match doubled { .MkBox(v) -> v })
}`)
	wants := []string{
		"func reiM_Box_map[A any, B any](self Box[A], f func(A) B) Box[B]", // shared, real B
		"func (self BoxMkBox[A]) Map[B any](f func(A) B) Box[B]",           // real generic Go method
		"reiM_Box_map[int, int](",                                          // call, explicit type args
	}
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("want emitted Go to contain %q, got:\n%s", w, out)
		}
	}
}

// TestResultMapExplicitTypeArgs locks in that result.map emits explicit Go type
// arguments. Its error type parameter `E` occurs only inside the Result (a Go
// interface) argument, which Go cannot infer through, so the call must supply
// `result.Map[A, B, E](...)` or the emitted Go fails to compile.
func TestResultMapExplicitTypeArgs(t *testing.T) {
	out := emit(t, "rm.rei", `type E = A | B
fn cd(x: Int) -> Result<Int, E> { Ok(x) }
fn main() -> Unit {
  let r = cd(5) |> result.map(|n| n * 2);
  print_int(match r { .Ok(v) -> v, .Err(_) -> 0 })
}`)
	// Type-argument order follows result.map's scheme variables (a, e, b).
	if !strings.Contains(out, "result.Map[int, E, int](") {
		t.Errorf("want result.Map with explicit type args, got:\n%s", out)
	}
}

// TestUnsafeBlockTransparent locks in that `unsafe { … }` lowers transparently to
// its block — no marker survives, and a simple value block stays a plain binding
// (no IIFE wrapper). The unsafe keyword has no runtime of its own in v1.
func TestUnsafeBlockTransparent(t *testing.T) {
	out := emit(t, "u.rei", `fn f() -> Int { unsafe { let a = 4; a * 5 } }
fn main() -> Unit {
  let x = unsafe { 7 };
  print_int(x + f())
}`)
	if strings.Contains(out, "unsafe") {
		t.Errorf("no `unsafe` marker should survive lowering:\n%s", out)
	}
	// The block is inlined like any block — its statements appear directly, with no
	// IIFE wrapper (`func() int { … }()`) around them.
	if !strings.Contains(out, "a := 4") || !strings.Contains(out, "return a * 5") {
		t.Errorf("an `unsafe` block should inline transparently to its block:\n%s", out)
	}
	if strings.Contains(out, "func() int {") {
		t.Errorf("an `unsafe` value block should not be wrapped in an IIFE:\n%s", out)
	}
}

// TestAssociatedFunction locks in that an `impl` method with no receiver lowers to
// a namespaced free function, and a `Type.fn(…)` call lowers to a call on it (not
// a method call on a bare constructor).
func TestAssociatedFunction(t *testing.T) {
	out := emit(t, "af.rei", `type P = { x: Int }
impl P {
  fn make(v: Int) -> P { P { x: v } }
}
fn main() -> Unit {
  let p = P.make(5);
  print_int(p.x)
}`)
	if !strings.Contains(out, "func P_make(v int) P") {
		t.Errorf("want a namespaced free function for the associated function, got:\n%s", out)
	}
	if !strings.Contains(out, "P_make(5)") {
		t.Errorf("want the call lowered to the free function, got:\n%s", out)
	}
}

// TestMapConstruction locks in the map primitives: a Map<k,v> is a Go map[k]v,
// and `map.empty()` (which has no argument to infer from) gets explicit type
// arguments from the binding's annotation.
func TestMapConstruction(t *testing.T) {
	out := emit(t, "m.rei", `fn main() -> Unit {
  let m: Map<String, Int> = map.empty();
  let m2 = map.set(m, "a", 1);
  print_int(map.len(m2))
}`)
	for _, want := range []string{
		"reilib_map_empty[string, int]()",    // empty with explicit K,V from the annotation
		"reilib_map_set[string, int](",       // set, with type arguments supplied
		"reilib_map_len[string, int](",       // len, with type arguments supplied
		"func reilib_map_empty[K comparable", // the empty-map runtime, K constrained comparable
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want emitted Go to contain %q, got:\n%s", want, out)
		}
	}
}

// TestDeriveOrdComparator locks in that derive(Ord) on an ADT generates a
// lexicographic comparator (rank by variant, then fields) and lowers `<` through
// it — Go cannot compare interface/struct values with `<`.
func TestDeriveOrdComparator(t *testing.T) {
	out := emit(t, "ord.rei", `type Shape = Circle(Int) | Rect(Int, Int) derive(Ord, Eq)
fn less(a: Shape, b: Shape) -> Bool { a < b }
fn main() -> Unit { print_int(0) }`)
	for _, want := range []string{
		"func reiRank_Shape(s Shape) int",         // variant rank
		"func reiCmp_Shape(a Shape, b Shape) int", // comparator
		"cmp.Compare(",           // field/rank comparison
		"reiCmp_Shape(a, b) < 0", // `<` lowered through the comparator
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want emitted Go to contain %q, got:\n%s", want, out)
		}
	}
}

// TestUFCSStaticMethodCall locks in uniform function call: a method invoked on the
// type, `Owner.m(recv, args)`, lowers to exactly `recv.m(args)` — the ordinary Go
// method call (Go auto-addresses the receiver) — so the two spellings are identical.
func TestUFCSStaticMethodCall(t *testing.T) {
	out := emit(t, "ufcs.rei", `type P = { x: Int, y: Int }
impl P { fn sum(&self) -> Int { self.x + self.y } }
fn main() -> Unit {
  let p = P { x: 3, y: 4 };
  print_int(P.sum(p))
}`)
	if !strings.Contains(out, "p.Sum()") {
		t.Errorf("want `P.sum(p)` to lower to the method call `p.Sum()`, got:\n%s", out)
	}
}

// TestMethodValue locks in first-class methods (form A): `C.get` with no call is
// a function value — an η-expanded closure taking the receiver as its first
// argument, forwarding to the method.
func TestMethodValue(t *testing.T) {
	out := emit(t, "mv.rei", `type C = { x: Int }
impl C { fn get(&self) -> Int { self.x } }
fn main() -> Unit {
  let g = C.get;
  print_int(g(C { x: 9 }))
}`)
	// A closure `func(__a0 C) int { return __a0.Get() }` (receiver-first).
	if !strings.Contains(out, "func(__a0 C) int") || !strings.Contains(out, "__a0.Get()") {
		t.Errorf("want `C.get` to materialize as a receiver-first closure, got:\n%s", out)
	}
}

// TestConstructorValue locks in first-class constructors: `C.Mk` with no parens is
// a function value `fn(Int) -> C`, η-expanded to a closure that builds the variant.
func TestConstructorValue(t *testing.T) {
	out := emit(t, "cv.rei", `type Box = Mk(Int)
fn main() -> Unit {
  let f = Box::Mk;
  print_int(match f(7) { .Mk(v) -> v })
}`)
	if !strings.Contains(out, "func(__a0 int) Box") || !strings.Contains(out, "BoxMk{__a0}") {
		t.Errorf("want `Box.Mk` to materialize as a constructor closure, got:\n%s", out)
	}
}

// TestDeriveShowRendersViaReiShow locks in Show semantics: a value is rendered by
// the shared reiShow reflection renderer (one Show semantics, shared with
// debug.print), NOT `fmt.Sprintf("%v", …)`. The core backend needs no per-type Show
// method — reiShow reflects over records and variant structs — so showing a
// derive(Show) value pulls in the reiShow runtime and routes through it.
func TestDeriveShowRendersViaReiShow(t *testing.T) {
	out := emit(t, "show.rei", `type Point = { x: Int, y: Int } derive(Show)

fn main() -> Unit {
  debug::print(Point { x: 1, y: 2 })
}
`)
	if !strings.Contains(out, "reiShow(") {
		t.Errorf("Show must render through reiShow, got:\n%s", out)
	}
	if !strings.Contains(out, "func reiShow(v any) string") {
		t.Errorf("showing a value must pull in the reiShow runtime:\n%s", out)
	}
	if strings.Contains(out, `fmt.Sprintf("%v", self)`) {
		t.Errorf("Show must not emit a per-type Go-flavored %%v fallback:\n%s", out)
	}
}

// TestDerivedEqADTComparisonBoxesToInterface locks in equality lowering for
// sum-type values: raw Go `ColorRed{} != ColorBlue{}` is invalid (different
// concrete structs), so each operand is boxed to the ADT interface and Go compares
// dynamic type + value — `Color(ColorRed{}) != Color(ColorBlue{})`.
func TestDerivedEqADTComparisonBoxesToInterface(t *testing.T) {
	out := emit(t, "eq.rei", `type Color = Red | Blue derive(Eq)

fn different() -> Bool {
  Color::Red != Color::Blue
}
`)
	if !strings.Contains(out, "Color(ColorRed{}) != Color(ColorBlue{})") {
		t.Fatalf("derived ADT inequality should box both operands to the interface, got:\n%s", out)
	}
}

// TestReiShowNumericWidths locks in codegen-review M2: the reiShow runtime renders
// every numeric width through strconv with the correct bit size (not a Go `%v`
// fallback), so Int64/Uint/Float32/etc. render consistently with Int/Float.
func TestReiShowNumericWidths(t *testing.T) {
	out := emit(t, "n.rei", `type R = { f: Float32 } derive(Show)
fn main() -> Unit {
  debug.print(R { f: 0.5 })
}
`)
	for _, want := range []string{
		"case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:",
		"return strconv.FormatInt(rv.Int(), 10)",
		"case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:",
		"return strconv.FormatUint(rv.Uint(), 10)",
		"case reflect.Float32:",
		"return strconv.FormatFloat(rv.Float(), 'g', -1, 32)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("reiShow must render numeric widths via strconv; missing %q:\n%s", want, out)
		}
	}
}

// TestVariadicFFIEmitsDirectArgs locks in the variadic call-site lowering
// (REVIEW.md #18): a variadic Go function is called as `f(a, b)` and its trailing
// args are emitted DIRECTLY into the native Go variadic call — `fmt.Println("a",
// "b")` — with no list and no `xs...`. Mixed concrete types coerce into the
// `...any` (Dynamic) element with no extra lowering (Go auto-boxes).
func TestVariadicFFIEmitsDirectArgs(t *testing.T) {
	out := emit(t, "v.rei", `import "fmt"
fn main() -> Unit {
  let _ = fmt.println("a", "b");
  let _ = fmt.println(1, "two", true);
  let _ = fmt.println();
}
`)
	for _, want := range []string{`fmt.Println("a", "b")`, `fmt.Println(1, "two", true)`, `fmt.Println()`} {
		if !strings.Contains(out, want) {
			t.Fatalf("variadic FFI call did not emit %q (direct args):\n%s", want, out)
		}
	}
	if strings.Contains(out, "...)") {
		t.Fatalf("variadic FFI call must not spread with xs...; got:\n%s", out)
	}
}

// TestExportedNamePolicy locks in codegen-review L2: a snake_case exported rei
// name maps to a PascalCase Go name with the underscores dropped (`map_err` ->
// `MapErr`), not a snake/Pascal hybrid (`Map_err`). The rule applies uniformly to
// pub functions, record fields, and variant labels, and — because both the
// declaration and every reference route through exported() — a cross-module call
// resolves to the same Go name.
func TestExportedNamePolicy(t *testing.T) {
	cases := map[string]string{
		"map_err":   "MapErr",
		"is_record": "IsRecord",
		"parse_all": "ParseAll",
		"then_":     "Then", // a trailing underscore is dropped
		"a_b_c":     "ABC",  // every segment is capitalized
		"already":   "Already",
		"":          "",
	}
	for in, want := range cases {
		if got := exported(in); got != want {
			t.Errorf("exported(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(exported(in), "_") {
			t.Errorf("exported(%q) = %q still contains an underscore (snake/Pascal hybrid)", in, exported(in))
		}
	}

	// End-to-end: a pub function and a record field with underscores emit the
	// PascalCase Go name at the declaration and at the use site.
	out := emit(t, "names.rei", `type Cfg = { is_record: Bool, min_bp: Int }
pub fn make_cfg() -> Cfg { Cfg { is_record: true, min_bp: 0 } }
fn use_it(c: Cfg) -> Int { c.min_bp }
fn main() -> Unit {
  let c = make_cfg();
  print_int(use_it(c))
}
`)
	for _, want := range []string{"func MakeCfg() Cfg", "IsRecord", "MinBp", "c.MinBp", "MakeCfg()"} {
		if !strings.Contains(out, want) {
			t.Errorf("exported-name policy: emitted Go missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Make_cfg") || strings.Contains(out, "Is_record") || strings.Contains(out, "Min_bp") {
		t.Errorf("exported-name policy: emitted a snake/Pascal hybrid:\n%s", out)
	}
}

// TestStatementContextLoweringNoIIFE locks in codegen-review L5: a match/if/block
// in tail (return) or let-binding position lowers to a Go switch/if/block emitted
// straight into the return/binding, NOT wrapped in an immediately-invoked function
// literal. The IIFE is reserved for genuinely nested expression positions.
func TestStatementContextLoweringNoIIFE(t *testing.T) {
	// Tail/return position: the function body is a match.
	tail := emit(t, "tail.rei", `type T = A(Int) | B
fn f(t: T) -> Int {
  match t {
    .A(n) -> n,
    .B   -> 0
  }
}
fn main() -> Unit { print_int(f(T::B)) }
`)
	if strings.Contains(tail, "func() int {") {
		t.Errorf("tail-position match must not be wrapped in an IIFE:\n%s", tail)
	}
	if !strings.Contains(tail, "switch __m1 := t.(type) {") {
		t.Errorf("tail-position match must lower to a direct switch:\n%s", tail)
	}

	// let-binding position: `let r = match …` assigns the result in each arm.
	letbind := emit(t, "let.rei", `type T = A(Int) | B
fn f(t: T) -> Int {
  let r = match t {
    .A(n) -> n,
    .B   -> 0
  };
  r + 1
}
fn main() -> Unit { print_int(f(T::B)) }
`)
	if strings.Contains(letbind, "func() int {") {
		t.Errorf("let = match must not be wrapped in an IIFE:\n%s", letbind)
	}
	if !strings.Contains(letbind, "var r int") {
		t.Errorf("let = match must declare the binding then assign it in place:\n%s", letbind)
	}
	if !strings.Contains(letbind, "r = n") || !strings.Contains(letbind, "r = 0") {
		t.Errorf("let = match must assign the binding in each arm:\n%s", letbind)
	}

	// A nested expression position keeps the IIFE (the value is consumed inline).
	nested := emit(t, "nested.rei", `type T = A(Int) | B
fn g(x: Int) -> Int { x }
fn f(t: T) -> Int {
  g(match t {
    .A(n) -> n,
    .B   -> 0
  })
}
fn main() -> Unit { print_int(f(T::B)) }
`)
	if !strings.Contains(nested, "func() int {") {
		t.Errorf("a match in nested expression position must keep the IIFE:\n%s", nested)
	}
}

// TestIfChainNoTrueWrapper locks in codegen-review L4: the if-chain match emitter
// does not emit `if true { … }` for a guarded irrefutable arm, and does not wrap
// arms in redundant no-op blocks.
func TestIfChainNoTrueWrapper(t *testing.T) {
	out := emit(t, "guard.rei", `type C = X | Y
fn classify(c: C, flag: Bool) -> Int {
  match c {
    .X           -> 1,
    other if flag -> 2,
    _            -> 3
  }
}
fn main() -> Unit { print_int(classify(C::Y, true)) }
`)
	if strings.Contains(out, "if true {") {
		t.Errorf("if-chain match must not emit `if true {`:\n%s", out)
	}
}
