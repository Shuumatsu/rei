package codegen

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rei.dev/sema"
	"rei.dev/syntax/parser"
)

var update = flag.Bool("update", false, "rewrite golden .go files")

// emit compiles src to Go, failing on any front-end or codegen error.
func emit(t *testing.T, name, src string) string {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("parse errors: %v", pbag.All())
	}
	info, sbag := sema.Check(mod)
	if sbag.HasErrors() {
		t.Fatalf("check errors: %v", sbag.All())
	}
	out, err := Emit(name, mod, info)
	if err != nil {
		t.Fatalf("emit error: %v\n%s", err, out)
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
	out := emit(t, "p.rei", "fn compute() -> Int {\n  let x = 2 + 3\n  x * 7\n}\nfn main() -> Unit { print_int(compute()) }")
	if strings.Contains(out, "//line") {
		t.Errorf("unexpected //line directive:\n%s", out)
	}
	if !strings.Contains(out, "func main()") || !strings.Contains(out, "fmt.Println") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

// TestDeriveShowDelegatesToReiShow locks in codegen-review M1: a `derive(Show)`
// method must delegate to the shared reiShow renderer (one Show semantics with
// debug.print), NOT emit `fmt.Sprintf("%v", self)`. It checks both a record (the
// Show receiver is the struct) and a sum type (each variant struct gets a Show),
// and that requesting Show pulls in the reiShow runtime.
func TestDeriveShowDelegatesToReiShow(t *testing.T) {
	out := emit(t, "show.rei", `type Point = { x: Int, y: Int } derive(Show)

type Shape = Circle(Int) | Rect(Int, Int) derive(Show)

fn main() -> Unit {
  let _ = Point { x: 1, y: 2 }
  let _ = Shape.Circle(5)
  print_int(0)
}
`)
	for _, recv := range []string{"func (self Point) Show() string", "func (self ShapeCircle) Show() string", "func (self ShapeRect) Show() string"} {
		if !strings.Contains(out, recv+" {\n\treturn reiShow(self)\n}") {
			t.Errorf("derive(Show) must delegate to reiShow for %q:\n%s", recv, out)
		}
	}
	if strings.Contains(out, `fmt.Sprintf("%v", self)`) {
		t.Errorf("derive(Show) must not emit the Go-flavored %%v fallback:\n%s", out)
	}
	if !strings.Contains(out, "func reiShow(v any) string") {
		t.Errorf("derive(Show) must pull in the reiShow runtime:\n%s", out)
	}
}

// TestDerivedEqADTConstructorComparisonUsesEqMethod locks in equality lowering
// for sum-type constructor expressions. Raw Go `ColorRed{} != ColorBlue{}` is
// invalid because the variants are different concrete structs; Rei equality must
// compare through the derived ADT Eq method instead.
func TestDerivedEqADTConstructorComparisonUsesEqMethod(t *testing.T) {
	out := emit(t, "eq.rei", `type Color = Red | Blue derive(Eq)

fn different() -> Bool {
  Color.Red != Color.Blue
}
`)
	if !strings.Contains(out, "return !(ColorRed{}).Eq(ColorBlue{})") {
		t.Fatalf("derived ADT inequality should lower through Eq method, got:\n%s", out)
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
  let _ = fmt.println("a", "b")
  let _ = fmt.println(1, "two", true)
  let _ = fmt.println()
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
  let c = make_cfg()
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
    .A(n) -> n
    .B   -> 0
  }
}
fn main() -> Unit { print_int(f(T.B)) }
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
    .A(n) -> n
    .B   -> 0
  }
  r + 1
}
fn main() -> Unit { print_int(f(T.B)) }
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
    .A(n) -> n
    .B   -> 0
  })
}
fn main() -> Unit { print_int(f(T.B)) }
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
    .X           -> 1
    other if flag -> 2
    _            -> 3
  }
}
fn main() -> Unit { print_int(classify(C.Y, true)) }
`)
	if strings.Contains(out, "if true {") {
		t.Errorf("if-chain match must not emit `if true {`:\n%s", out)
	}
}
