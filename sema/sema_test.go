package sema

import (
	"strings"
	"testing"

	"rei.dev/syntax/parser"
)

// checkSrc parses and checks src, returning the rendered semantic diagnostics.
func checkSrc(t *testing.T, src string) string {
	t.Helper()
	mod, pbag := parser.Parse(src)
	if pbag.HasErrors() {
		t.Fatalf("unexpected parse errors: %v", pbag.All())
	}
	_, bag := Check(mod)
	var msgs []string
	for _, d := range bag.All() {
		msgs = append(msgs, d.Msg)
	}
	return strings.Join(msgs, "\n")
}

func TestChecksValidProgram(t *testing.T) {
	src := "fn compute() -> Int {\n  let x = 2 + 3\n  x * 7\n}\nfn main() -> Unit { print_int(compute()) }"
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
	got := checkSrc(t, "fn f() -> Bool { let b = true\n b + b }")
	if !strings.Contains(got, "Int or Float") {
		t.Errorf("expected a numeric-operand error, got: %q", got)
	}
}

func TestCallArity(t *testing.T) {
	got := checkSrc(t, "fn g(a: Int) -> Int { a }\nfn f() -> Int { g() }")
	if !strings.Contains(got, "wrong number of arguments") {
		t.Errorf("expected an arity error, got: %q", got)
	}
}

func TestAssignImmutable(t *testing.T) {
	got := checkSrc(t, "fn f() -> Int { let x = 1\n x = 2\n x }")
	if !strings.Contains(got, "immutable") {
		t.Errorf("expected an immutability error, got: %q", got)
	}
	// `let mut` makes assignment legal.
	if got := checkSrc(t, "fn f() -> Int { let mut x = 1\n x = 2\n x }"); got != "" {
		t.Errorf("expected no error for mutable assignment, got: %q", got)
	}
}

func TestRecords(t *testing.T) {
	prog := "type Point = { x: Int, y: Int }\n"
	// Field access and record literal type correctly.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: 1, y: 2 }\n p.x }"); got != "" {
		t.Errorf("valid record program errored: %s", got)
	}
	// Wrong field type.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: true, y: 2 }\n p.x }"); !strings.Contains(got, "mismatch") {
		t.Errorf("expected a field type mismatch, got: %q", got)
	}
	// Missing field.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: 1 }\n p.x }"); !strings.Contains(got, "missing field") {
		t.Errorf("expected a missing-field error, got: %q", got)
	}
	// Unknown field access.
	if got := checkSrc(t, prog+"fn f() -> Int { let p = Point { x: 1, y: 2 }\n p.z }"); !strings.Contains(got, `no field "z"`) {
		t.Errorf("expected an unknown-field error, got: %q", got)
	}
}

func TestGenericRecordInference(t *testing.T) {
	prog := "type Box<a> = { value: a }\nfn f() -> Int { let b = Box { value: 42 }\n b.value }"
	if got := checkSrc(t, prog); got != "" {
		t.Errorf("generic record inference failed: %s", got)
	}
	// The value's type must flow to the field access.
	bad := "type Box<a> = { value: a }\nfn f() -> Bool { let b = Box { value: 42 }\n b.value }"
	if got := checkSrc(t, bad); !strings.Contains(got, "mismatch") {
		t.Errorf("expected Int/Bool mismatch via inference, got: %q", got)
	}
}

func TestBlockValueIsTrailingExpr(t *testing.T) {
	// A block ending in a let has Unit value, so checking it against Int fails.
	got := checkSrc(t, "fn f() -> Int { let x = 1 }")
	if !strings.Contains(got, "Unit") {
		t.Errorf("expected a Unit/Int mismatch, got: %q", got)
	}
}
