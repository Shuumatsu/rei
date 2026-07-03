package compiler

import (
	"context"
	"path/filepath"
	"testing"
)

// TestRunnersShareHelperParity asserts the single-file runner (Run) and the
// project runner (RunProject) exhibit identical run behavior because both now
// funnel through the one shared buildThenRun helper (REVIEW.md L11 — the
// temp-dir + build + exec + exit-decode block is no longer triplicated). The
// same rei program, run each way, must yield the same exit code:
//
//   - a clean program exits 0 through both paths;
//   - a program that panics at runtime (index past the end of an empty list)
//     surfaces the SAME non-zero, non-reserved process exit code through both
//     paths — and crucially NOT the reserved InternalCompileExitCode, since the
//     Go compiles fine and only the user program faults (REVIEW.md M4).
func TestRunnersShareHelperParity(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantZero  bool
		wantPanic bool
	}{
		{
			name: "clean-exit",
			src: `
fn main() -> Unit {
  print_int(7)
}
`,
			wantZero: true,
		},
		{
			name: "runtime-panic",
			src: `
fn main() -> Unit {
  let xs = ([] : Slice<Int>);
  print_int(xs[0])
}
`,
			wantPanic: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()

			// Single-file Run.
			fileDir := t.TempDir()
			reiFile := filepath.Join(fileDir, "main.rei")
			mustWrite(t, reiFile, tc.src)
			fileCode, fileRes, fileErr := Run(ctx, reiFile)
			if fileRes.Bag.HasErrors() {
				t.Fatalf("single-file Run reported compile errors:\n%s", RenderDiagnostics(fileRes))
			}
			if fileErr != nil {
				t.Fatalf("single-file Run setup error: %v", fileErr)
			}

			// Project RunProject (a single-file directory project).
			projDir := t.TempDir()
			mustWrite(t, filepath.Join(projDir, "go.mod"), "module example.com/"+tc.name+"\n\ngo "+goVersion+"\n")
			mustWrite(t, filepath.Join(projDir, "main.rei"), tc.src)
			projCode, projPR, projErr := RunProject(ctx, projDir)
			if ProjectHasErrors(projPR) {
				t.Fatalf("project RunProject reported compile errors:\n%s", RenderProjectDiagnostics(projPR))
			}
			if projErr != nil {
				t.Fatalf("project RunProject setup error: %v", projErr)
			}

			// Parity: both paths must agree on the exit code.
			if fileCode != projCode {
				t.Fatalf("runners disagree on exit code: Run=%d RunProject=%d (helper not shared?)", fileCode, projCode)
			}
			if tc.wantZero && fileCode != 0 {
				t.Fatalf("clean program should exit 0, got %d", fileCode)
			}
			if tc.wantPanic {
				if fileCode == 0 {
					t.Fatalf("panicking program should exit non-zero, got %d", fileCode)
				}
				if fileCode == InternalCompileExitCode {
					t.Fatalf("a runtime panic must not be reported as the reserved internal compile code %d", InternalCompileExitCode)
				}
			}
		})
	}
}
