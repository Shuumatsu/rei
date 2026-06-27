package driver

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeriveShowMatchesDebugPrint exercises codegen-review M1/M2: a `derive(Show)`
// method must render a value identically to `debug.print` (both delegate to the
// single reiShow renderer), and every numeric width — here Int64 and Float32 —
// must render through strconv with the correct bit size, not a Go-flavored `%v`.
//
// A published rei library exports a record `Reading` with `derive(Show)`, a
// constructor, and a `dump` that calls `debug.print`. A Go program then calls the
// generated `.Show()` (captured on stdout) and `dump` (debug.print, captured on
// stderr) on the same value and asserts the two renderings are byte-identical and
// match the expected rei surface syntax.
func TestDeriveShowMatchesDebugPrint(t *testing.T) {
	root := t.TempDir()
	lib := buildLib(t, root, "showlib", "sensor",
		"pub type Reading = { id: Int64, value: Float32 } derive(Show)\n\n"+
			"pub fn make() -> Reading {\n  Reading { id: 9223372036854775807, value: 0.5 }\n}\n\n"+
			"pub fn dump(r: Reading) -> Unit {\n  debug.print(r)\n}\n")

	app := filepath.Join(root, "app")
	mustMkdir(t, app)
	mustWrite(t, filepath.Join(app, "go.mod"),
		"module example.com/app\n\ngo 1.26\n\n"+
			"require example.com/showlib v0.0.0\nrequire rei.dev/std v0.0.0\n\n"+
			"replace example.com/showlib => "+lib+"\nreplace rei.dev/std => ./.reistd\n")
	// Show() goes to stdout; dump() (debug.print) goes to stderr. Capturing the two
	// streams separately lets us assert the derived renderer and debug.print agree.
	mustWrite(t, filepath.Join(app, "main.go"), `package main

import (
	"fmt"

	"example.com/showlib/sensor"
)

func main() {
	r := sensor.Make()
	fmt.Println(r.Show()) // derived Show -> stdout
	sensor.Dump(r)        // debug.print  -> stderr
}
`)
	if err := materializeStd(filepath.Join(app, ".reistd")); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = app
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("run failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}

	derived := strings.TrimSpace(stdout.String())
	debugPrinted := strings.TrimSpace(stderr.String())

	// Int64 max renders in full (not exponential); Float32 0.5 renders via
	// strconv at 32-bit precision; the record uses rei surface syntax, not Go's
	// `{... ...}` (M1) — and certainly not `%!v` or width-truncated numbers (M2).
	want := "Reading{id: 9223372036854775807, value: 0.5}"
	if derived != want {
		t.Errorf("derive(Show) rendering mismatch:\ngot:  %s\nwant: %s", derived, want)
	}
	if debugPrinted != want {
		t.Errorf("debug.print rendering mismatch:\ngot:  %s\nwant: %s", debugPrinted, want)
	}
	if derived != debugPrinted {
		t.Errorf("derive(Show) and debug.print disagree:\nShow:        %s\ndebug.print: %s", derived, debugPrinted)
	}
}
