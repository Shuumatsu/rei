package driver

import (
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
			name: "composite-literal-comparison",
			src: `
type Kind = A | B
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

	code, pr, err := RunProject(app)
	if err != nil {
		t.Fatalf("run setup failed: %v", err)
	}
	if code != 0 || ProjectHasErrors(pr) {
		t.Fatalf("run failed with code %d:\n%s", code, RenderProjectDiagnostics(pr))
	}
}
