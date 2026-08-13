package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"rei.dev/compiler/backend/codegen"
	"rei.dev/compiler/ir/core"
	"rei.dev/compiler/ir/elaborate"
	"rei.dev/compiler/syntax/parser"
)

// coreLintEnv is a LintEnv built from a module's declared sum types.
type coreLintEnv struct{ variants map[string]bool }

func (e coreLintEnv) VariantExists(cr core.ConRef) bool { return e.variants[cr.Ty+"."+cr.Variant] }

// VariantCount counts the variants recorded for cr's owning type (CORE_IR.md §3.5).
func (e coreLintEnv) VariantCount(cr core.ConRef) int {
	n := 0
	for k := range e.variants {
		if strings.HasPrefix(k, cr.Ty+".") {
			n++
		}
	}
	return n
}

func buildLintEnv(m *core.Module) coreLintEnv {
	env := coreLintEnv{variants: map[string]bool{
		"Option.Some": true, "Option.None": true, "Result.Ok": true, "Result.Err": true,
	}}
	for _, d := range m.Decls {
		td, ok := d.(*core.TypeDecl)
		if !ok {
			continue
		}
		if sb, ok := td.Body.(*core.SumBody); ok {
			for _, v := range sb.Variants {
				env.variants[td.Name+"."+v.Name] = true
			}
		}
	}
	return env
}

// runCore drives the new pipeline end to end: parse → check → lift → lint →
// translate, failing on the first stage that errors. It returns the emitted Go.
func runCore(t *testing.T, src string) string {
	t.Helper()
	m, bag := parser.Parse(src)
	if bag.HasErrors() {
		t.Fatalf("parse errors: %v", bag)
	}
	cm, err, cbag := elaborate.Elaborate(m)
	if cbag.HasErrors() {
		t.Fatalf("check errors: %v", cbag)
	}
	if err != nil {
		t.Fatalf("elaborate: %v", err)
	}
	if errs := core.Lint(cm, buildLintEnv(cm)); len(errs) != 0 {
		t.Fatalf("core lint violations: %v", errs)
	}
	pkg := "reiout"
	for _, d := range cm.Decls {
		if fn, ok := d.(*core.FnDecl); ok && fn.Name == "main" {
			pkg = "main"
		}
	}
	goSrc, err := codegen.Translate(cm, pkg)
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	return goSrc
}

// runCoreProgram compiles the emitted Go for a `main` program and runs it,
// returning its stdout. This is the behavioral gate: the program's observable
// behavior is the behavior of the compiled Go (CODEGEN.md §1).
func runCoreProgram(t *testing.T, src string) string {
	t.Helper()
	goSrc := runCore(t, src)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(goSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	// Wire the scratch module exactly as the driver's Run does: when the emitted Go
	// imports the shared std package (Option/Result programs do), materialize it and
	// add the replace — the same single path, so the test exercises real shipping.
	mf, err := baseModFile("reiprog")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeScratchMod(dir, mf, goSrc); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go run failed: %v\n--- output ---\n%s\n--- generated ---\n%s", err, out, goSrc)
	}
	return string(out)
}

// TestCorePipelineRunPrint is the first behavioral check: a main program that
// prints through the new pipeline actually runs and produces the right output.
func TestCorePipelineRunPrint(t *testing.T) {
	out := runCoreProgram(t, "fn main() -> Unit {\n    print_int(21 + 21)\n}\n")
	if strings.TrimSpace(out) != "42" {
		t.Errorf("want stdout 42, got %q", out)
	}
}

// TestCorePipelineShadow exercises multi-let shadow renaming and a top-level
// call: f(5) = ((5+1)*2)+100 = 112.
func TestCorePipelineShadow(t *testing.T) {
	src := `fn f(x: Int) -> Int {
    let x = x + 1;
    let x = x * 2;
    let x = x + 100;
    x
}

fn main() -> Unit {
    print_int(f(5))
}
`
	if out := runCoreProgram(t, src); strings.TrimSpace(out) != "112" {
		t.Errorf("want stdout 112, got %q", out)
	}
}

// TestCorePipelineIf exercises if-expressions in both tail (factorial, mutual
// recursion) and value (the string choice) position.
func TestCorePipelineIf(t *testing.T) {
	src := `fn factorial(n: Int) -> Int {
    if n <= 1 { 1 } else { n * factorial(n - 1) }
}

fn is_even(n: Int) -> Bool {
    if n == 0 { true } else { is_odd(n - 1) }
}

fn is_odd(n: Int) -> Bool {
    if n == 0 { false } else { is_even(n - 1) }
}

fn main() -> Unit {
    print_int(factorial(5));
    print_string(if is_even(10) { "even" } else { "odd" })
}
`
	out := strings.Fields(runCoreProgram(t, src))
	want := []string{"120", "even"}
	if len(out) != 2 || out[0] != want[0] || out[1] != want[1] {
		t.Errorf("want %v, got %q", want, out)
	}
}

// TestCorePipelineTuple exercises tuple construction, the TupleN runtime, and
// positional projection: (1+2, 30+9).0 + .1 = 3 + 39 = 42.
func TestCorePipelineTuple(t *testing.T) {
	src := `fn main() -> Unit {
    let p = (1 + 2, 30 + 9);
    print_int(p.0 + p.1)
}
`
	if out := runCoreProgram(t, src); strings.TrimSpace(out) != "42" {
		t.Errorf("want 42, got %q", out)
	}
}

// TestCorePipelineRecordSeam pins the record-vs-ADT lowering parity found missing by
// the migration audit: (a) a record's `&self` method is a Go VALUE receiver, so the
// value satisfies an interface / where-bound; (b) a first-class `Type::method` value
// on a record works (η-expanded, not an ADT-only shared fn); (c) a generic method on
// a record emits a real generic Go method whose call passes only the method's own
// type args; (d) an as-pattern with a refutable sub-pattern lowers via the if-chain.
func TestCorePipelineRecordSeam(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"iface-&self-value-recv", `
interface Reader { fn rd(&self) -> Int }
type F = { n: Int }
impl F { fn rd(&self) -> Int { self.n } }
fn useit(r: Reader) -> Int { r.rd() }
fn main() -> Unit { print_int(useit(F { n: 7 })) }`, "7"},
		{"record-method-value", `
type C = { x: Int }
impl C { fn get(&self) -> Int { self.x } }
fn main() -> Unit { let g = C::get; print_int(g(C { x: 9 })) }`, "9"},
		{"record-generic-method", `
type Box<a> = { v: a }
impl Box<a> { fn map(&self, f: fn(a) -> b) -> b { f(self.v) } }
fn main() -> Unit { print_int(Box { v: 21 }.map(|n| n * 2)) }`, "42"},
		{"as-pattern-refutable", `
fn f(o: Option<Int>) -> Int { match o { x @ Some(n) -> n, None -> 0 } }
fn main() -> Unit { print_int(f(Some(5))) }`, "5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if out := strings.TrimSpace(runCoreProgram(t, tc.src)); out != tc.want {
				t.Errorf("want %q, got %q", tc.want, out)
			}
		})
	}
}

// TestCorePipelineDeriveOrdRecord exercises derive(Ord) on a RECORD (not an ADT):
// `<` lowers to the generated lexicographic comparator reiCmp_P, comparing fields in
// declaration order. Here x ties (1 == 1) so the y field decides: (1,5) < (1,9).
func TestCorePipelineDeriveOrdRecord(t *testing.T) {
	src := `type P = { x: Int, y: Int } derive(Ord, Eq)

fn main() -> Unit {
    let a = P { x: 1, y: 5 };
    let b = P { x: 1, y: 9 };
    print_int(if a < b { 1 } else { 0 });
    print_int(if b < a { 1 } else { 0 })
}
`
	out := strings.Fields(runCoreProgram(t, src))
	if len(out) != 2 || out[0] != "1" || out[1] != "0" {
		t.Errorf("want [1 0], got %q", out)
	}
}

// TestCorePipelineStatementIf pins the statement-position control-flow lowering: an
// `if …{}else{}` followed by `;` (Unit, non-tail) must lower to a plain Go if, not a
// value IIFE — a branch whose Go form returns values (print) would otherwise be
// `return`ed in a func() with no result and fail to compile.
func TestCorePipelineStatementIf(t *testing.T) {
	src := `fn main() -> Unit {
    let n = 3;
    if n > 0 { print_int(1) } else { print_int(0) };
    print_int(n)
}
`
	out := strings.Fields(runCoreProgram(t, src))
	if len(out) != 2 || out[0] != "1" || out[1] != "3" {
		t.Errorf("want [1 3], got %q", out)
	}
}

// TestCorePipelineEnum exercises a nullary sum type and a type-switch match.
func TestCorePipelineEnum(t *testing.T) {
	src := `type Light = Red | Green | Yellow

fn rank(l: Light) -> Int {
    match l {
        .Red -> 0,
        .Green -> 1,
        .Yellow -> 2,
    }
}

fn main() -> Unit {
    print_int(rank(Light::Green))
}
`
	if out := runCoreProgram(t, src); strings.TrimSpace(out) != "1" {
		t.Errorf("want 1, got %q", out)
	}
}

// TestCorePipelineADTPayload exercises payload variants, positional field
// binding in a match arm, and a value-position match.
func TestCorePipelineADTPayload(t *testing.T) {
	src := `type Shape = Circle(Int) | Rect(Int, Int)

fn area(s: Shape) -> Int {
    match s {
        .Circle(r) -> 3 * r * r,
        .Rect(w, h) -> w * h,
    }
}

fn main() -> Unit {
    print_int(area(Shape::Circle(10)));
    print_int(area(Shape::Rect(6, 7)))
}
`
	out := strings.Fields(runCoreProgram(t, src))
	if len(out) != 2 || out[0] != "300" || out[1] != "42" {
		t.Errorf("want [300 42], got %q", out)
	}
}

// TestCorePipelineMethod exercises record methods (value receiver), method
// calls (Dispatch), and method chaining.
func TestCorePipelineMethod(t *testing.T) {
	src := `type Counter = { n: Int }

impl Counter {
    fn bumped(self) -> Counter { Counter { n: self.n + 1 } }
    fn get(self) -> Int { self.n }
}

fn main() -> Unit {
    let c = Counter { n: 41 };
    print_int(c.bumped().get())
}
`
	if out := runCoreProgram(t, src); strings.TrimSpace(out) != "42" {
		t.Errorf("want 42, got %q", out)
	}
}

// TestCorePipelineOption exercises the prelude Option ADT: construction (Some/
// None), an Option<Int> result type, and a match over it — all self-contained.
func TestCorePipelineOption(t *testing.T) {
	src := `fn safe_div(a: Int, b: Int) -> Option<Int> {
    if b == 0 { None } else { Some(a / b) }
}

fn main() -> Unit {
    match safe_div(84, 2) {
        Some(x) -> print_int(x),
        None -> print_int(0 - 1),
    }
}
`
	if out := runCoreProgram(t, src); strings.TrimSpace(out) != "42" {
		t.Errorf("want 42, got %q", out)
	}
}

// TestCorePipelineClosure exercises a closure and a higher-order call (a
// function-typed parameter applied to the closure).
func TestCorePipelineClosure(t *testing.T) {
	src := `fn apply(f: fn(Int) -> Int, x: Int) -> Int {
    f(x)
}

fn main() -> Unit {
    print_int(apply(|n| n * 2, 21))
}
`
	if out := runCoreProgram(t, src); strings.TrimSpace(out) != "42" {
		t.Errorf("want 42, got %q", out)
	}
}

// TestCorePipelineSlice exercises slice literals, indexing, range sub-slices,
// and unary negation.
func TestCorePipelineSlice(t *testing.T) {
	src := `fn main() -> Unit {
    let xs = [10, 20, 12];
    print_int(xs[0] + xs[1] + xs[2]);
    let sub = xs[1..3];
    print_int(sub[0] + sub[1]);
    let n = 5;
    print_int(-n)
}
`
	out := strings.Fields(runCoreProgram(t, src))
	if len(out) != 3 || out[0] != "42" || out[1] != "32" || out[2] != "-5" {
		t.Errorf("want [42 32 -5], got %q", out)
	}
}

// TestCorePipelineRecord exercises a record type declaration (Go struct), record
// construction, and field projection: Point{x:40,y:2}.x + .y = 42.
func TestCorePipelineRecord(t *testing.T) {
	src := `type Point = { x: Int, y: Int }

fn main() -> Unit {
    let p = Point { x: 40, y: 2 };
    print_int(p.x + p.y)
}
`
	if out := runCoreProgram(t, src); strings.TrimSpace(out) != "42" {
		t.Errorf("want 42, got %q", out)
	}
}

// TestCorePipelineArith is the walking skeleton: arithmetic functions with
// params, base types, and the pub→exported name policy lower through the new
// elaborate(lift)→translate pipeline.
func TestCorePipelineArith(t *testing.T) {
	src := `fn poly(a: Int, b: Int, c: Int) -> Int {
    a + b * c - a / b
}

pub fn scale(x: Float, k: Float) -> Float {
    x * k
}
`
	got := runCore(t, src)
	for _, want := range []string{
		"func poly(a int, b int, c int) int",
		"func Scale(x float64, k float64) float64",
		"return a + b*c - a/b",
		"return x * k",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("emitted Go missing %q; full output:\n%s", want, got)
		}
	}
}

// TestCorePipelineMutability is the behavioral gate for CORE_IR.md §3.4: elaborate must
// produce core whose writes satisfy mut(lv), which requires the explicit deref through a
// `&mut` receiver (§1.5) — `c.value = …` on `c: &mut Counter` is a write *through the
// reference*, and only the deref node says so. runCore lints, so a missing deref or a
// missing mut tier fails here rather than becoming Go that compiles and silently mutates.
func TestCorePipelineMutability(t *testing.T) {
	src := `type Counter = { value: Int }

fn bump(c: &mut Counter) -> Unit {
    c.value = c.value + 1;
}

fn main() -> Unit {
    let mut total = 0;
    total = total + 5;
    total += 2;
    print_int(total)
}
`
	out := runCoreProgram(t, src)
	if strings.TrimSpace(out) != "7" {
		t.Errorf("want stdout 7, got %q", out)
	}
}
