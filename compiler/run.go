package compiler

// Shared run machinery for the three runners (single-file Run, project
// RunProject, workspace runWorkspaceBuild). Each used to triplicate the
// temp-dir + std-materialization + `go run` + ExitError-decode block, and they
// had already drifted apart — only the workspace runner resolved symlinks
// (REVIEW.md driver-review L11 / Lows). This file collects the single source of
// truth for:
//
//   - scratchDir: a resolved (symlinks evaluated) temp directory + cleanup, used
//     by ALL runners so the inconsistency is gone;
//   - buildThenRun: compile the generated Go with `go build` FIRST, distinguishing
//     a compile failure of the generated Go (an internal compiler bug — reserved
//     exit code, never conflated with the user program) from the program's own
//     exit code, then exec the built binary forwarding stdio and report ITS code.
//
// Both honor a context.Context so SIGINT/SIGTERM kill the child promptly
// (REVIEW.md driver-review M3 / Mediums).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/mod/modfile"
)

// InternalCompileExitCode is the RESERVED exit code reported when the *generated*
// Go fails to compile. That is an internal compiler invariant violation (the spec
// promises a well-typed rei program emits Go that compiles — DESIGN §10), NOT a
// failure of the user's program, so it must never be confused with the program's
// own exit status. 70 is BSD sysexits' EX_SOFTWARE ("internal software error").
const InternalCompileExitCode = 70

// killGrace is how long a child gets to exit after its context is cancelled
// before the runner force-kills it (via exec.Cmd.WaitDelay).
const killGrace = 2 * time.Second

// scratch is a run scratch module: a resolved temp directory plus its cleanup.
// All three runners go through newScratch so symlink resolution and cleanup are
// identical (macOS /var/folders temp dirs are symlinks, which the Go toolchain's
// module/replace path handling is sensitive to — only the workspace runner used
// to resolve them).
type scratch struct {
	Dir     string
	cleanup func()
}

// newScratch creates a resolved scratch directory. The caller must defer
// s.Cleanup(). pattern is the os.MkdirTemp pattern (e.g. "rei-run-*").
func newScratch(pattern string) (*scratch, error) {
	dir, err := os.MkdirTemp("", pattern)
	if err != nil {
		return nil, err
	}
	if real, rerr := filepath.EvalSymlinks(dir); rerr == nil {
		dir = real
	}
	return &scratch{Dir: dir, cleanup: func() { _ = os.RemoveAll(dir) }}, nil
}

// Cleanup removes the scratch directory.
func (s *scratch) Cleanup() {
	if s.cleanup != nil {
		s.cleanup()
	}
}

// baseModFile starts a run scratch module's go.mod with the given module path and
// the pinned Go directive — the minimal prefix shared by the single-file runner
// (module "reimain") and the project runner (scratchModFile then layers the
// project's own require/replace directives on top).
func baseModFile(modulePath string) (*modfile.File, error) {
	mf := &modfile.File{}
	if err := mf.AddModuleStmt(modulePath); err != nil {
		return nil, err
	}
	if err := mf.AddGoStmt(goVersion); err != nil {
		return nil, err
	}
	return mf, nil
}

// writeScratchMod finishes a run scratch module rooted at tmp: if any of srcs uses
// the prelude it materializes the shared std module under tmp/.reistd and adds the
// matching replace to mf, then formats mf and writes tmp/go.mod. This is the single
// source of truth for std-wiring + go.mod emission shared by the single-file and
// project runners (the block used to be duplicated across them and had drifted).
func writeScratchMod(tmp string, mf *modfile.File, srcs ...string) error {
	if usesStd(srcs...) {
		if err := materializeStd(filepath.Join(tmp, ".reistd")); err != nil {
			return err
		}
		if err := addStdReplace(mf); err != nil {
			return err
		}
	}
	gomod, err := mf.Format()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(tmp, "go.mod"), gomod, 0o644)
}

// buildThenRun compiles the Go module in modDir (which must contain a go.mod and
// the generated sources) into a binary, then runs that binary. runDir is the
// directory whose package is compiled and from which the binary runs (it equals
// modDir for single-file/single-project runs, or a sub-package directory for a
// workspace build). extraEnv is appended to the inherited environment (e.g. a
// GOWORK override); pass nil to inherit unchanged.
//
// Phases are split so the two failure modes never conflate (REVIEW.md M4):
//
//   - `go build`: a non-zero result here means the GENERATED Go did not compile —
//     an internal compiler bug. Reported with a distinct, clearly-labelled
//     message and the RESERVED InternalCompileExitCode, with the toolchain's
//     stderr surfaced (it is the diagnostic), never as the program's exit code.
//   - exec the built binary: its exit code IS the program's exit code, forwarded
//     verbatim; its stdio is the user's stdio.
//
// A missing Go toolchain (exec.ErrNotFound) is distinguished with an actionable
// message rather than a generic failure.
func buildThenRun(ctx context.Context, modDir, runDir string, extraEnv []string) (int, error) {
	return buildThenRunArgs(ctx, modDir, runDir, runDir, extraEnv, nil)
}

func buildThenRunArgs(ctx context.Context, modDir, buildDir, execCwd string, extraEnv []string, progArgs []string) (int, error) {
	binName := "reiprog"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(modDir, binName)

	build := commandContext(ctx, "go", "build", "-o", binPath, ".")
	build.Dir = buildDir
	if extraEnv != nil {
		build.Env = append(os.Environ(), extraEnv...)
	}
	var buildErr stderrCapture
	build.Stderr = &buildErr
	if err := build.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return InternalCompileExitCode, fmt.Errorf("the Go toolchain is required to run rei programs but `go` was not found on PATH; install Go and ensure `go` is on your PATH")
		}
		if errors.As(err, new(*exec.ExitError)) {
			return InternalCompileExitCode, fmt.Errorf("internal: generated Go failed to compile (this is a compiler bug, not your program):\n%s", buildErr.String())
		}
		return InternalCompileExitCode, fmt.Errorf("internal: could not compile generated Go: %w", err)
	}

	run := commandContext(ctx, binPath, progArgs...)
	if execCwd != "" {
		run.Dir = execCwd
	} else {
		run.Dir = buildDir
	}
	if extraEnv != nil {
		run.Env = append(os.Environ(), extraEnv...)
	}
	run.Stdout = os.Stdout
	run.Stderr = os.Stderr
	run.Stdin = os.Stdin
	if err := run.Run(); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return exit.ExitCode(), nil // the user program's own exit code
		}
		if errors.Is(err, exec.ErrNotFound) {
			// Should not happen (we just built it), but report distinctly.
			return InternalCompileExitCode, fmt.Errorf("internal: could not exec the compiled program: %w", err)
		}
		return 1, fmt.Errorf("running compiled program: %w", err)
	}
	return 0, nil
}

func buildBinaryOnly(ctx context.Context, buildDir, binPath string, extraEnv []string) (int, error) {
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		return 1, err
	}
	build := commandContext(ctx, "go", "build", "-o", binPath, ".")
	build.Dir = buildDir
	if extraEnv != nil {
		build.Env = append(os.Environ(), extraEnv...)
	}
	var buildErr stderrCapture
	build.Stderr = &buildErr
	if err := build.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return InternalCompileExitCode, fmt.Errorf("the Go toolchain is required to build rei programs but `go` was not found on PATH")
		}
		if errors.As(err, new(*exec.ExitError)) {
			return InternalCompileExitCode, fmt.Errorf("internal: generated Go failed to compile (this is a compiler bug, not your program):\n%s", buildErr.String())
		}
		return InternalCompileExitCode, fmt.Errorf("internal: could not compile generated Go: %w", err)
	}
	return 0, nil
}

// commandContext builds an *exec.Cmd bound to ctx so that cancellation (SIGINT /
// SIGTERM via signal.NotifyContext in the CLI) terminates the child promptly: on
// cancel the child is interrupted, and WaitDelay force-kills it if it does not
// exit within the grace period. (exec.CommandContext's default Cancel kills with
// SIGKILL; we send SIGINT first so the child can clean up, then WaitDelay escalates.)
func commandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Signal(os.Interrupt)
	}
	cmd.WaitDelay = killGrace
	return cmd
}

// stderrCapture is a small bounded buffer for a child's stderr (compiler
// diagnostics). It avoids importing bytes just for this and keeps the captured
// text from growing without bound on a pathological toolchain error.
type stderrCapture struct {
	buf []byte
}

const maxCapture = 1 << 16 // 64 KiB is ample for a compiler error report

func (c *stderrCapture) Write(p []byte) (int, error) {
	if room := maxCapture - len(c.buf); room > 0 {
		if len(p) <= room {
			c.buf = append(c.buf, p...)
		} else {
			c.buf = append(c.buf, p[:room]...)
		}
	}
	return len(p), nil
}

func (c *stderrCapture) String() string { return string(c.buf) }
