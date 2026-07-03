package compiler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeScratchModule writes a one-file Go main package (module reimain) into a
// fresh scratch dir and returns it. The caller drives buildThenRun against it.
func writeScratchModule(t *testing.T, mainGo string) *scratch {
	t.Helper()
	sc, err := newScratch("rei-run-test-*")
	if err != nil {
		t.Fatalf("newScratch: %v", err)
	}
	t.Cleanup(sc.Cleanup)
	mustWrite(t, filepath.Join(sc.Dir, "go.mod"), "module reimain\n\ngo "+goVersion+"\n")
	mustWrite(t, filepath.Join(sc.Dir, "main.go"), mainGo)
	return sc
}

// TestBuildThenRunCompileFailureUsesReservedCode asserts that when the GENERATED
// Go does not compile, buildThenRun reports the RESERVED InternalCompileExitCode
// (REVIEW.md M4) with a clearly-labelled internal error — never conflating it
// with the user program's own exit code. This is the "generated-Go compile
// failure yields the reserved internal exit code" coverage required by the task.
func TestBuildThenRunCompileFailureUsesReservedCode(t *testing.T) {
	// Deliberately non-compiling Go (undefined identifier), standing in for a
	// codegen invariant violation (a well-typed rei program must emit compiling
	// Go; if it ever doesn't, this is the path that fires).
	sc := writeScratchModule(t, "package main\n\nfunc main() { undefinedSymbol() }\n")

	code, err := buildThenRun(context.Background(), sc.Dir, sc.Dir, nil)
	if code != InternalCompileExitCode {
		t.Fatalf("generated-Go compile failure: got exit code %d, want reserved %d", code, InternalCompileExitCode)
	}
	if err == nil || !strings.Contains(err.Error(), "internal:") {
		t.Fatalf("compile failure should report a clearly-labelled internal error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "undefinedSymbol") {
		t.Errorf("internal error should surface the toolchain diagnostic, got: %v", err)
	}
}

// TestBuildThenRunForwardsProgramExitCode asserts the SECOND phase: once the Go
// compiles, buildThenRun execs the binary and forwards ITS exit code verbatim,
// distinct from the reserved internal code (REVIEW.md M4). A program exiting 3
// must surface 3, not 1 and not 70.
func TestBuildThenRunForwardsProgramExitCode(t *testing.T) {
	sc := writeScratchModule(t, "package main\n\nimport \"os\"\n\nfunc main() { os.Exit(3) }\n")

	code, err := buildThenRun(context.Background(), sc.Dir, sc.Dir, nil)
	if err != nil {
		t.Fatalf("a compiling program must not return a setup error: %v", err)
	}
	if code != 3 {
		t.Fatalf("program exit code not forwarded: got %d, want 3", code)
	}
	if code == InternalCompileExitCode {
		t.Fatalf("program exit code was conflated with the reserved internal code %d", InternalCompileExitCode)
	}
}

// TestBuildThenRunZeroOnSuccess: a clean program returns 0 and no error.
func TestBuildThenRunZeroOnSuccess(t *testing.T) {
	sc := writeScratchModule(t, "package main\n\nfunc main() {}\n")
	code, err := buildThenRun(context.Background(), sc.Dir, sc.Dir, nil)
	if code != 0 || err != nil {
		t.Fatalf("clean program: got code=%d err=%v, want 0/nil", code, err)
	}
}

// TestBuildThenRunHonorsContextCancellation: a long-running program is killed
// promptly when the context is cancelled (REVIEW.md M3 — exec.CommandContext +
// Cancel/WaitDelay). The call must return well within the WaitDelay grace once
// cancelled, rather than waiting the program's full sleep.
func TestBuildThenRunHonorsContextCancellation(t *testing.T) {
	sc := writeScratchModule(t, "package main\n\nimport \"time\"\n\nfunc main() { time.Sleep(30 * time.Second) }\n")

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel shortly after the child should have started.
	go func() {
		time.Sleep(750 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	_, _ = buildThenRun(ctx, sc.Dir, sc.Dir, nil)
	elapsed := time.Since(start)
	// Build + cancel + grace must complete far sooner than the 30s sleep. Allow
	// generous slack for a cold build cache.
	if elapsed > 25*time.Second {
		t.Fatalf("cancellation did not terminate the child promptly: took %v", elapsed)
	}
}

// TestNewScratchResolvesSymlinks: every runner now goes through newScratch, which
// resolves symlinks once for ALL of them (REVIEW.md L11 — only the workspace
// runner used to). On macOS the temp root (/var -> /private/var) is a symlink, so
// the returned dir must be the resolved, canonical path.
func TestNewScratchResolvesSymlinks(t *testing.T) {
	sc, err := newScratch("rei-run-symlink-*")
	if err != nil {
		t.Fatalf("newScratch: %v", err)
	}
	defer sc.Cleanup()
	if real, err := filepath.EvalSymlinks(sc.Dir); err == nil && real != sc.Dir {
		t.Errorf("scratch dir not symlink-resolved: dir=%q resolved=%q", sc.Dir, real)
	}
	if _, err := os.Stat(sc.Dir); err != nil {
		t.Errorf("scratch dir does not exist: %v", err)
	}
}

// TestScratchCleanupRemovesDir: Cleanup removes the directory.
func TestScratchCleanupRemovesDir(t *testing.T) {
	sc, err := newScratch("rei-run-cleanup-*")
	if err != nil {
		t.Fatalf("newScratch: %v", err)
	}
	dir := sc.Dir
	sc.Cleanup()
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("scratch dir not removed after Cleanup: stat err=%v", err)
	}
}
