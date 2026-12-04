package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runSingleFile(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.rei")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	res := Build(path)
	if res.Bag.HasErrors() {
		t.Fatalf("build failed:\n%s", RenderDiagnostics(res))
	}
	stdDir := filepath.Join(t.TempDir(), "std")
	if err := MaterializeStd(stdDir); err != nil {
		t.Fatal(err)
	}
	stdout, _ := runGoSource(t, res.Go, stdDir)
	return strings.TrimSpace(stdout)
}

type reiProgram struct {
	name string
	src  string
	want []string
}

func (p reiProgram) run(t *testing.T) {
	t.Run(p.name, func(t *testing.T) {
		expectLines(t, runSingleFile(t, p.src), p.want...)
	})
}

var constantStackProgram = reiProgram{
	name: "constant-stack",
	src: `
fn count(n: Int, acc: Int) -> Int {
    if n == 0 { acc } else { count(n - 1, acc + 1) }
}

fn countdown(n: Int) -> Unit {
    match n {
        0 -> {},
        _ -> countdown(n - 1)
    }
}

type Counter = { value: Int }

impl Counter {
    fn advance_by(&mut self, times: Int) -> Unit {
        if times > 0 {
            self.value += 1;
            self.advance_by(times - 1)
        }
    }

    fn start(n: Int, acc: Int) -> Counter {
        if n == 0 { Counter { value: acc } } else { Counter::start(n - 1, acc + 2) }
    }
}

type Chain = End | Link(Int, Chain)

impl Chain {
    fn total(&self, acc: Int) -> Int {
        match self {
            .End -> acc,
            .Link(n, rest) -> rest.total(acc + n)
        }
    }

    fn build(n: Int, acc: Chain) -> Chain {
        if n == 0 { acc } else { Chain::build(n - 1, Chain::Link(n, acc)) }
    }
}

fn main() -> Unit {
    print_int(count(100000000, 0));
    countdown(100000000);
    let mut c = Counter { value: 0 };
    c.advance_by(100000000);
    print_int(c.value);
    print_int(Counter::start(100000000, 0).value);
    print_int(Chain::build(1000000, Chain::End).total(0))
}
`,
	want: []string{"100000000", "100000000", "200000000", "500000500000"},
}

var freshBindingProgram = reiProgram{
	name: "fresh-bindings",
	src: `
fn collect(i: Int, acc: Slice<fn() -> Int>) -> Slice<fn() -> Int> {
    if i >= 3 {
        acc
    } else {
        collect(i + 1, slice::append(acc, || i))
    }
}

fn swap(a: Int, b: Int, n: Int) -> Int {
    if n == 0 { a * 10 + b } else { swap(b, a, n - 1) }
}

type Cell = { value: Int }

impl Cell {
    fn readers(self, n: Int, acc: Slice<fn() -> Int>) -> Slice<fn() -> Int> {
        if n == 0 {
            acc
        } else {
            let next = Cell { value: self.value + 1 };
            next.readers(n - 1, slice::append(acc, || self.value))
        }
    }
}

fn main() -> Unit {
    let fs = collect(0, []);
    print_int(fs[0]());
    print_int(fs[1]());
    print_int(fs[2]());
    print_int(swap(1, 2, 3));
    let rs = Cell { value: 7 }.readers(3, []);
    print_int(rs[0]() * 100 + rs[1]() * 10 + rs[2]())
}
`,
	want: []string{"0", "1", "2", "21", "789"},
}

func TestSelfTailCalls(t *testing.T) {
	constantStackProgram.run(t)
	freshBindingProgram.run(t)
}

func TestRecursiveEntryPointRunsInConstantStack(t *testing.T) {
	got := runUnitFnProgram(t, `package gop

var left = 100000000

func Tick() bool {
	left--
	return left > 0
}

func Left() int { return left }
`, `import "example.com/app/gop"

fn main() -> Unit {
    match gop::tick() {
        true -> main(),
        done if done -> main(),
        _ -> print_int(gop::left())
    }
}
`)
	expectLines(t, got, "0")
}
