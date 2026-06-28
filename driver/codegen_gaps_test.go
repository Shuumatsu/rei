package driver

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodegenSupportsPreviouslyAwkwardParserPatterns(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "list-patterns",
			src: `
fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn classify(xs: List<Int>) -> Int {
  match xs {
    [] -> 0
    [x] -> x
    [x, y, ..rest] -> x + y + list.len(rest)
    _ -> 99
  }
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  expect(classify(([] : List<Int>)), 0)
  expect(classify([7]), 7)
  expect(classify([2, 3, 4, 5]), 7)
}
`,
		},
		{
			// All-binder tuple/record match (no literal sub-patterns) — the
			// irrefutable case the now-removed dedicated emitters uniquely handled,
			// which routes through ifChainMatchStmts after the pattern-emitter
			// unification. Asserts it still compiles and binds correctly.
			name: "irrefutable-tuple-and-record-match",
			src: `
fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn sum(t: (Int, Int)) -> Int {
  match t {
    (a, b) -> a + b
  }
}

fn swap(t: (Int, Int)) -> (Int, Int) {
  match t {
    (a, b) -> (b, a)
  }
}

type Point = { x: Int, y: Int }

fn px(p: Point) -> Int {
  match p {
    { x, y } -> x + y
  }
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  expect(sum((3, 4)), 7)
  let s = swap((1, 2))
  expect(s.0, 2)
  expect(s.1, 1)
  expect(px(Point { x: 10, y: 5 }), 15)
}
`,
		},
		{
			name: "nested-constructor-patterns",
			src: `
fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn classify(r: Result<Bool, String>) -> Int {
  match r {
    .Ok(true) -> 1
    .Ok(false) -> 2
    .Err(_) -> 3
  }
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  expect(classify(Ok(true)), 1)
  expect(classify(Ok(false)), 2)
  expect(classify(Err("no")), 3)
}
`,
		},
		{
			name: "match-guards",
			src: `
fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn sign(n: Int) -> Int {
  match n {
    x if x > 0 -> 1
    x if x < 0 -> 0 - 1
    _ -> 0
  }
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  expect(sign(5), 1)
  expect(sign(0 - 2), 0 - 1)
  expect(sign(0), 0)
}
`,
		},
		{
			name: "unit-expression-statements",
			src: `
fn main() -> Unit {
  ()
  if true { () } else { () }
  print_int(42)
}
`,
		},
		{
			// REVIEW.md #1: a match arm that binds a name shadowing an outer
			// binding must not leak its Go rename into a later arm (which used to
			// emit `undefined: x__1`). Sibling arms binding the same name must not
			// be gratuitously renamed either.
			name: "match-arm-shadowing",
			src: `
type T = A(Int) | B(Int) | C

fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn shadow(s: T, x: Int) -> Int {
  match s {
    .A(x) -> x + x
    .B(n) -> n + x
    .C    -> x
  }
}

fn siblings(s: T) -> Int {
  match s {
    .A(n) -> n + 1
    .B(n) -> n + 2
    .C    -> 0
  }
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  expect(shadow(T.A(3), 100), 6)
  expect(shadow(T.B(5), 100), 105)
  expect(shadow(T.C, 100), 100)
  expect(siblings(T.A(5)), 6)
  expect(siblings(T.B(5)), 7)
}
`,
		},
		{
			// REVIEW.md #1: per-arm scoping for tuple and if-let matches.
			name: "tuple-and-iflet-shadowing",
			src: `
type Opt = Has(Int) | Empty

fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn classify(t: (Int, Int), a: Int) -> Int {
  match t {
    (0, b) -> b + a
    (a, 0) -> a
    (a, b) -> a + b
  }
}

fn pick(o: Opt, x: Int) -> Int {
  if let .Has(x) = o { x + x } else { x }
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  expect(classify((0, 7), 100), 107)
  expect(classify((3, 0), 100), 3)
  expect(classify((2, 4), 100), 6)
  expect(pick(Opt.Has(3), 100), 6)
  expect(pick(Opt.Empty, 100), 100)
}
`,
		},
		{
			// REVIEW.md #2: a destructuring closure param `|(a, b)|` must bind a
			// and b in the body (it used to emit `_` and drop the bindings), both
			// as a bare closure and when passed to list.map.
			name: "destructuring-closure-param",
			src: `
fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn apply2(f: fn((Int, Int)) -> Int, p: (Int, Int)) -> Int {
  f(p)
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  let add: fn((Int, Int)) -> Int = |(a, b)| a + b
  let pairs = [(1, 2), (3, 4)]
  let sums = list.map(pairs, |(a, b)| a + b)
  expect(apply2(add, (10, 20)), 30)
  expect(list.len(sums), 2)
  expect(sums[0], 3)
  expect(sums[1], 7)
}
`,
		},
		{
			// REVIEW.md Addendum #24: an UNUSED ADT-payload match binding used to
			// emit `n := __m1.F0` with no use -> `go build: declared and not used`.
			// codegen now emits a `_ = name` suppressor for each payload binding
			// (mirroring the tuple-bind path), so unused, used, mixed multi-field,
			// record-variant, and nested payload binds all compile and run.
			name: "unused-payload-binding",
			src: `
type T = A(Int) | B
type Pair = Two(Int, Int) | Zero
type Box = Cell { value: Int, tag: Int } | Empty

fn bad() -> Unit {
  let xs = ([] : List<Int>)
  print_int(xs[0])
}

fn unused(t: T) -> Int {
  match t {
    .A(n) -> 5
    .B    -> 6
  }
}

fn used(t: T) -> Int {
  match t {
    .A(n) -> n + 1
    .B    -> 0
  }
}

fn mixed(p: Pair) -> Int {
  match p {
    .Two(x, y) -> x
    .Zero      -> 0
  }
}

fn record_unused(b: Box) -> Int {
  match b {
    .Cell { value, tag } -> value
    .Empty               -> 0
  }
}

fn nested(t: T, p: Pair) -> Int {
  match t {
    .A(n) -> match p {
      .Two(x, y) -> x
      .Zero      -> 0
    }
    .B -> 0
  }
}

fn expect(got: Int, want: Int) -> Unit {
  if got == want { print_int(1) } else { bad() }
}

fn main() -> Unit {
  expect(unused(T.A(1)), 5)
  expect(unused(T.B), 6)
  expect(used(T.A(2)), 3)
  expect(mixed(Pair.Two(3, 4)), 3)
  expect(record_unused(Box.Cell { value: 7, tag: 9 }), 7)
  expect(nested(T.A(1), Pair.Two(5, 6)), 5)
}
`,
		},
		{
			name: "composite-literal-comparison",
			// Comparing an ADT value with `==` requires the Comparable capability; an
			// ADT gains it via derive (STATICS.md §5, E-Builtin covers base/struct types
			// only — a sum type needs `derive(Eq)`). Without the derive the checker now
			// correctly rejects `token.kind == Kind.A` (REVIEW.md #3).
			src: `
type Kind = A | B derive(Eq)
type Token = { kind: Kind }

fn as_int(token: Token) -> Int {
  if token.kind == Kind.A {
    1
  } else {
    2
  }
}

fn main() -> Unit {
  print_int(as_int(Token { kind: Kind.A }))
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runInlineReiProject(t, tc.name, tc.src)
		})
	}
}

func runInlineReiProject(t *testing.T, name, src string) {
	t.Helper()
	root := t.TempDir()
	app := filepath.Join(root, strings.NewReplacer("/", "-", " ", "-").Replace(name))
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"), "module example.com/"+name+"\n\ngo 1.26\n")
	mustWrite(t, filepath.Join(app, "main.rei"), src)

	code, pr, err := RunProject(context.Background(), app)
	if err != nil {
		t.Fatalf("run setup failed: %v", err)
	}
	if code != 0 || ProjectHasErrors(pr) {
		t.Fatalf("run failed with code %d:\n%s", code, RenderProjectDiagnostics(pr))
	}
}
