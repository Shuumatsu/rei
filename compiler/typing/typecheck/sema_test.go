package typecheck

import (
	"strings"
	"testing"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/syntax/parser"
)

// checkSrc parses and checks src, returning the rendered semantic ERRORS. A
// warning (e.g. an unreachable arm, L1) is non-fatal — it does not make a check
// fail (Bag.HasErrors ignores it) — so it is excluded here, exactly as "did the
// program type-check" should ignore it. Warnings are asserted via checkWarnings.
func checkSrc(t *testing.T, src string) string {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("unexpected parse errors: %v", pbag.All())
	}
	_, bag := Check(mod)
	var msgs []string
	for _, d := range bag.All() {
		if d.Severity == diag.Error {
			msgs = append(msgs, d.Msg)
		}
	}
	return strings.Join(msgs, "\n")
}

// checkWarnings parses and checks src, returning the rendered WARNING diagnostics
// (the non-fatal channel), so L1 unreachable-arm tests can assert them.
func checkWarnings(t *testing.T, src string) string {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("unexpected parse errors: %v", pbag.All())
	}
	_, bag := Check(mod)
	var msgs []string
	for _, d := range bag.All() {
		if d.Severity == diag.Warning {
			msgs = append(msgs, d.Msg)
		}
	}
	return strings.Join(msgs, "\n")
}

func TestChecksValidProgram(t *testing.T) {
	src := "fn compute() -> Int {\n  let x = 2 + 3;\n  x * 7\n}\nfn main() -> Unit { print_int(compute()) }"
	if got := checkSrc(t, src); got != "" {
		t.Fatalf("expected no errors, got:\n%s", got)
	}
}

func TestTypeMismatch(t *testing.T) {
	got := checkSrc(t, "fn f() -> Int { true }")
	if !strings.Contains(got, "mismatch") {
		t.Errorf("expected a type mismatch, got: %q", got)
	}
}

func TestUndefinedName(t *testing.T) {
	got := checkSrc(t, "fn f() -> Int { y }")
	if !strings.Contains(got, `undefined name "y"`) {
		t.Errorf("expected an undefined-name error, got: %q", got)
	}
}

// Redeclaring a name is reported, the first declaration wins, and the checker
// never panics — in particular when the redeclaration's arity differs (which a
// stale signature in Σ would otherwise index out of range, see checkFn).
func TestRedeclaration(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{
			"function",
			"fn a(x: Int, y: Int) -> Int { x }\nfn a() -> Int { 0 }",
			`function "a" is already declared`,
		},
		{
			"function whose redeclaration has more params",
			"fn a() -> Int { 0 }\nfn a(x: Int, y: Int) -> Int { x + y }",
			`function "a" is already declared`,
		},
		{
			"type",
			"type T = { a: Int }\ntype T = { b: Int }",
			`type "T" is already declared`,
		},
		{
			"method",
			"type T = MkT(Int)\nimpl T {\n  fn m(&self) -> Int { 1 }\n  fn m(&self) -> Int { 2 }\n}",
			`method "m" is already defined`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := checkSrc(t, tc.src) // would panic (failing the test) if the checker crashed
			if !strings.Contains(got, tc.want) {
				t.Errorf("expected %q, got: %q", tc.want, got)
			}
		})
	}
}

func TestArithmeticRequiresNumeric(t *testing.T) {
	got := checkSrc(t, "fn f() -> Bool { let b = true;\n b + b }")
	if !strings.Contains(got, "arithmetic requires a numeric type") {
		t.Errorf("expected a numeric-operand error, got: %q", got)
	}
}

func TestCallArity(t *testing.T) {
	got := checkSrc(t, "fn g(a: Int) -> Int { a }\nfn f() -> Int { g() }")
	if !strings.Contains(got, "wrong number of arguments") {
		t.Errorf("expected an arity error, got: %q", got)
	}
}

// `$` is low-precedence function application, typed through the ordinary Call path:
// `f $ x` checks exactly as `f(x)`, and a non-function LHS reuses the Call error.
func TestDollarIsFunctionApplication(t *testing.T) {
	if got := checkSrc(t, "fn inc(x: Int) -> Int { x + 1 }\nfn f() -> Int { inc $ 41 }"); got != "" {
		t.Errorf("inc $ 41 should check clean, got: %q", got)
	}
	got := checkSrc(t, "fn f() -> Int { 5 $ 3 }")
	if !strings.Contains(got, "not callable") {
		t.Errorf("5 $ 3 should report the not-callable Call diagnostic, got: %q", got)
	}
}

func TestAssignImmutable(t *testing.T) {
	got := checkSrc(t, "fn f() -> Int { let x = 1;\n x = 2;\n x }")
	if !strings.Contains(got, "immutable") {
		t.Errorf("expected an immutability error, got: %q", got)
	}
	// `let mut` makes assignment legal.
	if got := checkSrc(t, "fn f() -> Int { let mut x = 1;\n x = 2;\n x }"); got != "" {
		t.Errorf("expected no error for mutable assignment, got: %q", got)
	}
}

func TestRecords(t *testing.T) {
	prog := "type Point = { x: Int, y: Int }\n"
	// Field access and record literal type correctly.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: 1, y: 2 };\n p.x }"); got != "" {
		t.Errorf("valid record program errored: %s", got)
	}
	// Wrong field type.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: true, y: 2 };\n p.x }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a field type mismatch, got: %q", got)
	}
	// Missing field.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: 1 };\n p.x }"); !strings.Contains(got, "missing field") {
		t.Errorf("expected a missing-field error, got: %q", got)
	}
	// Unknown field access.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: 1, y: 2 };\n p.z }"); !strings.Contains(got, `no field "z"`) {
		t.Errorf("expected an unknown-field error, got: %q", got)
	}
}

func TestGenericRecordInference(t *testing.T) {
	prog := "type Box<a> = { value: a }\nfn f() -> Int { let b = Box { value: 42 };\n b.value }"
	if got := checkSrc(t, prog); got != "" {
		t.Errorf("generic record inference failed: %s", got)
	}
	// The value's type must flow to the field access.
	bad := "type Box<a> = { value: a }\nfn f() -> Bool { let b = Box { value: 42 };\n b.value }"
	if got := checkSrc(t, bad); !strings.Contains(got, "mismatch") {
		t.Errorf("expected Int/Bool mismatch via inference, got: %q", got)
	}
}

func TestBlockValueIsTrailingExpr(t *testing.T) {
	// A block ending in a let has Unit value, so checking it against Int fails.
	got := checkSrc(t, "fn f() -> Int { let x = 1; }")
	if !strings.Contains(got, "Unit") {
		t.Errorf("expected a Unit/Int mismatch, got: %q", got)
	}
}

// --- Operators participate in the capability system (REVIEW.md #3, #4) ----------

// TestComparisonRequiresOrd: relational operators on a type variable require the
// Ord bound; with the bound the program type-checks, without it it is rejected.
func TestComparisonRequiresOrd(t *testing.T) {
	if got := checkSrc(t, "fn f(x: a, y: a) -> Bool where a: Ord { x < y }"); got != "" {
		t.Errorf("Ord-bounded comparison should check, got: %q", got)
	}
	got := checkSrc(t, "fn f(x: a, y: a) -> Bool { x < y }")
	if !strings.Contains(got, "Ord") {
		t.Errorf("unbounded comparison should require Ord, got: %q", got)
	}
	// Comparable alone does not grant ordering.
	got = checkSrc(t, "fn f(x: a, y: a) -> Bool where a: Comparable { x < y }")
	if !strings.Contains(got, "Ord") {
		t.Errorf("Comparable is not enough for `<`, got: %q", got)
	}
}

// TestEqualityRequiresComparable: equality operators require Comparable; an Ord
// bound (⊇ Comparable) also satisfies them. A List value is never Comparable.
func TestEqualityRequiresComparable(t *testing.T) {
	if got := checkSrc(t, "fn f(x: a, y: a) -> Bool where a: Comparable { x == y }"); got != "" {
		t.Errorf("Comparable-bounded equality should check, got: %q", got)
	}
	if got := checkSrc(t, "fn f(x: a, y: a) -> Bool where a: Ord { x != y }"); got != "" {
		t.Errorf("Ord ⊇ Comparable should satisfy `!=`, got: %q", got)
	}
	got := checkSrc(t, "fn f(x: a, y: a) -> Bool { x == y }")
	if !strings.Contains(got, "Comparable") {
		t.Errorf("unbounded equality should require Comparable, got: %q", got)
	}
	// `==` on List<Int> emits `[]int == []int`, which Go rejects, so it must error.
	got = checkSrc(t, "fn f(a: List<Int>, b: List<Int>) -> Bool { a == b }")
	if !strings.Contains(got, "Comparable") {
		t.Errorf("comparing List<Int> should require Comparable, got: %q", got)
	}
}

// TestFixedWidthArithmetic: every concrete numeric width is usable with arithmetic
// and bitwise operators (the old checker wrongly accepted only Int/Float).
func TestFixedWidthArithmetic(t *testing.T) {
	ok := []string{
		"fn f(x: Int8, y: Int8) -> Int8 { x + y }",
		"fn f(x: Int16, y: Int16) -> Int16 { x - y }",
		"fn f(x: Int64, y: Int64) -> Int64 { x * y }",
		"fn f(x: Uint32, y: Uint32) -> Uint32 { x / y }",
		"fn f(x: Float32, y: Float32) -> Float32 { x * y }",
		"fn f(x: Byte, y: Byte) -> Byte { x & y }",
		"fn f(x: Uint, y: Uint) -> Uint { x | y }",
		"fn f(x: Int32, y: Int32) -> Int32 { x << y }",
		"fn f(x: Int8) -> Int8 { -x }",
	}
	for _, src := range ok {
		if got := checkSrc(t, src); got != "" {
			t.Errorf("fixed-width op should check: %s\n got: %q", src, got)
		}
	}
}

// TestArithmeticRejectsTypeVar: there is no `Num` capability, so arithmetic and
// bitwise operators on a type variable must be rejected (they have no Go form),
// rather than silently accepted as the old `requireNumeric` did.
func TestArithmeticRejectsTypeVar(t *testing.T) {
	got := checkSrc(t, "fn f(x: a, y: a) -> a { x + y }")
	if !strings.Contains(got, "generic") {
		t.Errorf("generic arithmetic should error clearly, got: %q", got)
	}
	got = checkSrc(t, "fn f(x: a, y: a) -> a where a: Ord { x + y }")
	if !strings.Contains(got, "generic") {
		t.Errorf("Ord does not grant arithmetic, got: %q", got)
	}
	got = checkSrc(t, "fn f(x: a, y: a) -> a { x & y }")
	if !strings.Contains(got, "generic") {
		t.Errorf("generic bitwise op should error clearly, got: %q", got)
	}
}

// TestOperatorSynthesisSymmetric: a bare numeric literal widens toward the other
// operand regardless of side, so `n + 1` and `1 + n` both check (REVIEW.md M4).
func TestOperatorSynthesisSymmetric(t *testing.T) {
	for _, src := range []string{
		"fn f(n: Int8) -> Int8 { n + 1 }",
		"fn f(n: Int8) -> Int8 { 1 + n }",
		"fn f(n: Int8) -> Bool { 0 < n }",
	} {
		if got := checkSrc(t, src); got != "" {
			t.Errorf("symmetric literal widening should check: %s\n got: %q", src, got)
		}
	}
}

// TestDerivedEqIsComparable: a sum type with no derive is not Comparable, but
// derive(Eq) grants it (STATICS.md §5 — E-Builtin is base/struct only).
func TestDerivedEqIsComparable(t *testing.T) {
	got := checkSrc(t, "type Kind = A | B\nfn f(x: Kind, y: Kind) -> Bool { x == y }")
	if !strings.Contains(got, "Comparable") {
		t.Errorf("un-derived ADT equality should error, got: %q", got)
	}
	if got := checkSrc(t, "type Kind = A | B derive(Eq)\nfn f(x: Kind, y: Kind) -> Bool { x == y }"); got != "" {
		t.Errorf("derive(Eq) should make the ADT Comparable, got: %q", got)
	}
}

// TestOperatorObligationInMethodBody: a method body's operator obligation is
// discharged against the owner's `where` bounds, just like a free function.
func TestOperatorObligationInMethodBody(t *testing.T) {
	prog := "type Box<a> where a: Ord = MkBox(a, a)\n" +
		"impl Box<a> {\n  fn ordered(self) -> Bool { match self { MkBox(x, y) -> x < y } }\n}"
	if got := checkSrc(t, prog); got != "" {
		t.Errorf("Ord-bounded method comparison should check, got: %q", got)
	}
	bad := "type Box<a> = MkBox(a, a)\n" +
		"impl Box<a> {\n  fn ordered(self) -> Bool { match self { MkBox(x, y) -> x < y } }\n}"
	if got := checkSrc(t, bad); !strings.Contains(got, "Ord") {
		t.Errorf("unbounded method comparison should require Ord, got: %q", got)
	}
}
