package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFFIDynamicDowncast exercises the dynamic boundary (FFI.md): a Go
// `any` surfaces as rei Dynamic, and `as<T>(d)` recovers the concrete type as
// Option<T> (Some on a match, None otherwise). It builds, compiles, and runs.
func TestFFIDynamicDowncast(t *testing.T) {
	app := t.TempDir()
	mustMkdir(t, filepath.Join(app, "gop"))
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "gop", "gop.go"), `package gop

// Box returns an any: an int when asInt, otherwise a string. rei sees Dynamic.
func Box(asInt bool) any {
	if asInt {
		return 42
	}
	return "hi"
}
`)
	mustWrite(t, filepath.Join(app, "main.rei"), `import "example.com/app/gop"

fn as_int(d: Dynamic) -> Int {
  match as<Int>(d) { Some(n) -> n, None -> -1 }
}

fn main() -> Unit {
  print_int(as_int(gop.box(true)));
  print_int(as_int(gop.box(false)))
}
`)

	// FFI resolves the local Go package from the project directory the driver
	// threads down (REVIEW.md #16), not the process cwd — no os.Chdir needed.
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
		t.Fatalf("run failed: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := "42\n-1" // as<Int>(42)→Some(42); as<Int>("hi")→None→-1
	if got != want {
		t.Fatalf("dynamic downcast mismatch:\ngot:\n%s\nwant:\n%s\n--- main.go ---\n%s", got, want, mainGo)
	}
}

func TestFFIForeignInterfaceDowncastAndAlias(t *testing.T) {
	app := t.TempDir()
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.27\n\nrequire rei.dev/std v0.0.0\n\nreplace rei.dev/std => ./.reistd\n")
	mustWrite(t, filepath.Join(app, "main.rei"), `import "go/types" as gotypes

fn basic_kind(ot: Option<gotypes::Type>) -> Int {
    match ot {
        .Some(t) -> match gotypes::unalias(t) {
            .Some(ut) -> match as<&gotypes::Basic>(ut) {
                .Some(b) -> int_of_kind(b.kind()),
                .None -> -1
            },
            .None -> -5
        },
        .None -> -6
    }
}

fn int_of_kind(k: gotypes::BasicKind) -> Int {
    if k == gotypes::int { 1 } else { 0 }
}

fn main() -> Unit {
    let u = gotypes::universe;
    match u {
        .Some(scope) -> match scope.lookup("int") {
            .Some(obj) -> match as<&gotypes::TypeName>(obj) {
                .Some(tn) -> print_int(basic_kind(tn.type_())),
                .None -> print_int(-2)
            },
            .None -> print_int(-3)
        },
        .None -> print_int(-4)
    }
}
`)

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
	got := strings.TrimSpace(string(out))
	if got != "1" {
		t.Fatalf("foreign interface downcast mismatch: got %q, want \"1\"\n--- main.go ---\n%s", got, mainGo)
	}
}

func TestFFIStructFieldsCallbacksAndInModuleGoScratch(t *testing.T) {
	app := t.TempDir()
	mustMkdir(t, filepath.Join(app, "bridge"))
	mustWrite(t, filepath.Join(app, "go.mod"), "module example.com/app\n\ngo 1.27\n")
	mustWrite(t, filepath.Join(app, "bridge", "bridge.go"), `package bridge

import "io"

type Holder struct {
	Ptr *int
	Rdr io.Reader
	Err error
}

func NewInt(v int) *int {
	return &v
}

func ReadPtr(h Holder) int {
	if h.Ptr == nil {
		return -1
	}
	return *h.Ptr
}

func HasRdr(h Holder) bool {
	return h.Rdr != nil
}

func RunVoid(fn func(int)) {
	fn(7)
}

func RunPtrCallback(v *int, fn func(*int) *int) int {
	out := fn(v)
	if out == nil {
		return -9
	}
	return *out
}

func MakeAdder(base int) func(*int) int {
	return func(p *int) int {
		if p == nil {
			return base
		}
		return base + *p
	}
}
`)
	mustWrite(t, filepath.Join(app, "main.rei"), `import "bytes"
import "example.com/app/bridge"

fn main() -> Unit {
	let mut h = bridge::Holder { ptr: None, rdr: None, err: None };
	let initial_none = match h.rdr { .None -> 1, .Some(_) -> 0 };
	print_int(initial_none);
	print_int(bridge::readPtr(h));

	let p = bridge::newInt(42);
	h.ptr = p;
	match bytes::newBufferString("ok") {
		.Some(buf) -> { h.rdr = Some(buf); },
		.None -> ()
	};
	print_int(bridge::readPtr(h));
	print_int(if bridge::hasRdr(h) { 1 } else { 0 });

	h.ptr = None;
	h.rdr = None;
	print_int(bridge::readPtr(h));
	print_int(if bridge::hasRdr(h) { 1 } else { 0 });

	let mut captured = 0;
	bridge::runVoid(|x| { captured = x + 3; });
	print_int(captured);

	let p_val = match p { .Some(rp) -> rp, .None -> debug::abort("nil") };
	let cb_res = bridge::runPtrCallback(p_val, |opt_p| match opt_p {
		.Some(rp) -> bridge::newInt(*rp + 8),
		.None -> None
	});
	print_int(cb_res);

	let adder = bridge::makeAdder(100);
	print_int(adder(p));
	print_int(adder(None))
}
`)

	binPath := filepath.Join(t.TempDir(), "appbin")
	code, pr, err := BuildProjectBinary(t.Context(), app, binPath)
	if err != nil || code != 0 || ProjectHasErrors(pr) {
		t.Fatalf("BuildProjectBinary failed (code=%d, err=%v):\n%s", code, err, RenderProjectDiagnostics(pr))
	}
	out, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("running built binary failed: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := strings.Join([]string{"1", "-1", "42", "1", "-1", "0", "10", "50", "142", "100"}, "\n")
	if got != want {
		t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
