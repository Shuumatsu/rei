package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runUnitFnProgram(t *testing.T, goSrc, reiSrc string) string {
	t.Helper()
	app := t.TempDir()
	mustMkdir(t, filepath.Join(app, "gop"))
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.27\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "gop", "gop.go"), goSrc)
	mustWrite(t, filepath.Join(app, "main.rei"), reiSrc)

	pr := BuildProject(app)
	if ProjectHasErrors(pr) {
		t.Fatalf("build failed:\n%s", RenderProjectDiagnostics(pr))
	}
	var mainGo string
	for _, m := range pr.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	mustWrite(t, filepath.Join(app, "main.go"), mainGo)
	if err := materializeStd(filepath.Join(app, ".reistd")); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("go", "run", ".")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run failed: %v\n%s\n--- main.go ---\n%s", err, out, mainGo)
	}
	return strings.TrimSpace(string(out))
}

func expectLines(t *testing.T, got string, want ...string) {
	t.Helper()
	if joined := strings.Join(want, "\n"); got != joined {
		t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", got, joined)
	}
}

const unitFnGoPackage = `package gop

type Node struct{ ID int }

type Hooks struct {
	OnStart func()
	OnNode  func(*Node) bool
}

var made int

var Global func() = func() { println("global") }

func Made() int { return made }

func Make() func() {
	made++
	return func() { println("made-fn") }
}

func Run(f func()) { f() }

func RunTwice(f func()) { f(); f() }

func Each(ns []int, f func(int)) {
	for _, n := range ns {
		f(n)
	}
}

func Visit(n *Node, f func(*Node) bool) bool { return f(n) }

func With(f func(done func())) { f(func() { println("done") }) }

func Compose(f func(), g func()) func() { return func() { f(); g() } }

func Pair() (func(), int) { return func() { println("pair") }, 7 }

func (h *Hooks) Fire() {
	h.OnStart()
	h.OnNode(&Node{ID: 8})
}
`

func TestUnitFunctionHasOneRepresentation(t *testing.T) {
	got := runUnitFnProgram(t, unitFnGoPackage, `type Shape = Circle(Int) | Square(Int)

impl Shape {
    fn show(&self) -> Unit {
        match self {
            .Circle(r) -> print_int(r),
            .Square(s) -> print_int(s * s)
        }
    }
    fn each(&self, f: fn(Int) -> b) -> b {
        match self { .Circle(r) -> f(r), .Square(s) -> f(s) }
    }
}

interface Shower { fn show(&self) -> Unit }

type Counter = { n: Int }

impl Counter {
    fn show(&self) -> Unit { print_int(self.n) }
    fn bump(&mut self) -> Unit { self.n = self.n + 1 }
}

type Hook = { on_close: Option<fn() -> Unit>, log: fn(Int) -> Unit }

fn work() -> Unit { print_string("work") }

fn log(n: Int) -> Unit { print_int(n) }

fn twice(f: fn() -> Unit) -> Unit { f(); f() }

fn apply(f: fn(a) -> b, x: a) -> b { f(x) }

fn id(x: a) -> a { x }

fn pick(loud: Bool) -> fn(Int) -> Unit {
    if loud { log } else { |n| print_int(n * 100) }
}

fn show_all(xs: Slice<Shower>) -> Unit {
    let _ = slice::map(xs, |x| x.show());
}

fn main() -> Unit {
    twice(work);
    apply(log, 1);
    let mapped = slice::map([2, 3], log);
    let u = work();
    let v: Unit = print_string("value");
    let pair = (work(), 4);
    let units = [id(work()), u, v];
    let r: Result<Unit, String> = Ok(work());
    match r { .Ok(_) -> print_string("ok"), .Err(_) -> () };
    print_int(slice::len(mapped) + slice::len(units) + pair.1);

    let s = Shape::Square(3);
    s.show();
    let each_unit = s.each(log);
    let same = if each_unit == u { print_string("same") } else { () };
    let show = Shape::show;
    show(Shape::Circle(5));
    let mut c = Counter { n: 5 };
    c.bump();
    show_all([c, s]);

    let h = Hook { on_close: Some(work), log: log };
    match h.on_close { .Some(f) -> f(), .None -> () };
    let field_log = h.log;
    field_log(7);
    let fs = [pick(true), pick(false), print_int];
    let _ = slice::map(fs, |f| f(8));
    let m = match c.n { 6 -> log(9), _ -> () };
    let entry = main;
    if m == same { print_string("done") }
}
`)
	expectLines(t, got,
		"work", "work", "1", "2", "3", "work", "value", "work", "work", "work", "ok", "9",
		"9", "3", "same", "5", "6", "9",
		"work", "7", "8", "800", "8", "9", "done")
}

func TestGoProcedureCallbacksCrossTheBoundary(t *testing.T) {
	got := runUnitFnProgram(t, unitFnGoPackage, `import "example.com/app/gop"
import "sync"

fn work() -> Unit { print_string("work") }

fn show(n: Int) -> Unit { print_int(n) }

fn make_worker(tag: String) -> fn() -> Unit {
    print_string("make_worker");
    || print_string(tag)
}

fn check(n: Option<&gop::Node>) -> Bool {
    match n {
        .Some(node) -> { print_int(node.iD); true },
        .None -> false
    }
}

fn spawn(wg: &mut sync::WaitGroup, f: fn() -> Unit) -> Unit { wg.go(f) }

fn main() -> Unit {
    gop::run(work);
    gop::run(|| print_string("closure"));
    gop::runTwice(make_worker("made-once"));
    gop::each([1, 2], show);
    gop::each([3], |n| { let m = n * 2; print_int(m) });
    gop::each([4], print_int);
    let mut node = gop::Node { iD: 5 };
    let _ = gop::visit(&mut node, check);
    gop::with(|done| { print_string("with"); done() });

    let made = gop::make();
    made();
    made();
    print_int(gop::made());
    let composed = gop::compose(work, || print_string("second"));
    composed();
    let global = gop::global;
    global();
    let mut job = work;
    let captured = gop::compose(job, || print_string("then"));
    job = || print_string("reassigned-job");
    captured();
    job();
    let (paired, n) = gop::pair();
    paired();
    print_int(n);

    let mut hooks = gop::Hooks { onStart: work, onNode: check };
    hooks.fire();
    hooks.onStart = || print_string("reassigned");
    let start = hooks.onStart;
    start();

    let mut wg = sync::WaitGroup {};
    spawn(&mut wg, work);
    wg.wait();
    let ran = gop::run(work);
    print_int(slice::len([ran, wg.wait()]))
}
`)
	expectLines(t, got,
		"work", "closure", "make_worker", "made-once", "made-once", "1", "2", "6", "4", "5",
		"with", "done",
		"made-fn", "made-fn", "1", "work", "second", "global", "work", "then", "reassigned-job", "pair", "7",
		"work", "8", "reassigned",
		"work", "work", "2")
}
