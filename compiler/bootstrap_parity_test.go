package compiler

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"rei.dev/compiler/syntax/lexer"
	"rei.dev/compiler/syntax/parser"
	"rei.dev/compiler/syntax/token"
	"rei.dev/core"
	"rei.dev/surface"
)

func TestSelfBootstrapDifferentialParity(t *testing.T) {
	rei0Bin := filepath.Join(t.TempDir(), "rei0")
	code, pr, err := BuildProjectBinary(context.Background(), "../experimental/bootstrap/tooling/rei0", rei0Bin)
	if err != nil || code != 0 || ProjectHasErrors(pr) {
		t.Fatalf("failed to build bootstrap rei0 (code=%d, err=%v):\n%s", code, err, RenderProjectDiagnostics(pr))
	}

	var reiFiles []string
	for _, root := range []string{"../examples", "../compiler/stdlib", "../experimental/bootstrap"} {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, werr error) error {
			if werr == nil && !d.IsDir() && strings.HasSuffix(p, ".rei") {
				reiFiles = append(reiFiles, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("LexAndParseParity", func(t *testing.T) {
		for _, path := range reiFiles {
			srcBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			src := string(srcBytes)
			mod, bag := parser.Parse(src)
			if bag.HasErrors() {
				t.Fatalf("Go parser rejected %s", path)
			}
			wantSexp := surface.Print(mod)

			gotSexp, err := exec.Command(rei0Bin, "parse", path).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 parse %s failed: %v\n%s", path, err, gotSexp)
			}
			if string(gotSexp) != wantSexp {
				t.Fatalf("parse AST mismatch on %s:\n--- rei0 ---\n%s\n--- go rei ---\n%s", path, gotSexp, wantSexp)
			}

			toks, lbag := lexer.Tokenize(src)
			if lbag.HasErrors() {
				t.Fatalf("Go lexer rejected %s", path)
			}
			gotLex, err := exec.Command(rei0Bin, "lex", path).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 lex %s failed: %v\n%s", path, err, gotLex)
			}
			lines := strings.Split(strings.TrimSuffix(string(gotLex), "\n"), "\n")
			if string(gotLex) == "" {
				lines = nil
			}
			wantTokCount := 0
			for _, tk := range toks {
				if tk.Kind != token.EOF {
					wantTokCount++
				}
			}
			if len(lines) != wantTokCount {
				t.Fatalf("lex token count mismatch on %s: got %d, want %d", path, len(lines), wantTokCount)
			}
		}
	})

	t.Run("DReiRoundTripAndEmissionParity", func(t *testing.T) {
		for _, pkgDir := range []string{
			"../experimental/bootstrap/ir/sexpr",
			"../experimental/bootstrap/ir/types",
			"../experimental/bootstrap/ir/surface",
			"../experimental/bootstrap/ir/iface",
			"../experimental/bootstrap/ir/core",
			"../experimental/bootstrap/compiler/typing/solver",
			"../experimental/bootstrap/compiler/stdlib",
			"../experimental/bootstrap/compiler/ffi",
			"../experimental/bootstrap/compiler/typing/typecheck",
			"../experimental/bootstrap/compiler/typing/elaborate",
			"../experimental/bootstrap/compiler/backend/codegen",
			"../experimental/bootstrap/compiler/driver",
		} {
			bpr := BuildProject(pkgDir)
			if ProjectHasErrors(bpr) {
				t.Fatalf("BuildProject(%s) failed:\n%s", pkgDir, RenderProjectDiagnostics(bpr))
			}
			dreiPath := filepath.Join(t.TempDir(), "pkg.d.rei")
			dreiText := bpr.Modules[0].DRei
			if err := os.WriteFile(dreiPath, []byte(dreiText), 0o644); err != nil {
				t.Fatal(err)
			}
			gotDRei, err := exec.Command(rei0Bin, "drei", dreiPath).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 drei %s failed: %v\n%s", pkgDir, err, gotDRei)
			}
			if string(gotDRei) != dreiText {
				t.Fatalf(".d.rei roundtrip mismatch for %s:\n--- rei0 ---\n%s\n--- go rei ---\n%s", pkgDir, gotDRei, dreiText)
			}

			emittedDRei, err := exec.Command(rei0Bin, "drei", pkgDir).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 drei (from source) %s failed: %v\n%s", pkgDir, err, emittedDRei)
			}
			if string(emittedDRei) != dreiText {
				t.Fatalf("source-emitted .d.rei mismatch for %s:\n--- rei0 ---\n%s\n--- go rei ---\n%s", pkgDir, emittedDRei, dreiText)
			}
		}
	})

	t.Run("FullPipelineAndExecutionParity", func(t *testing.T) {
		stdDir := filepath.Join(t.TempDir(), "std")
		if err := MaterializeStd(stdDir); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir("../examples")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rei") {
				continue
			}
			path := filepath.Join("../examples", e.Name())
			res := Build(path)
			if res.Bag.HasErrors() {
				t.Fatalf("Build(%s) failed:\n%s", path, RenderDiagnostics(res))
			}
			coreSexp := core.Emit(res.Core)
			coreFile := filepath.Join(t.TempDir(), e.Name()+".core")
			if err := os.WriteFile(coreFile, []byte(coreSexp), 0o644); err != nil {
				t.Fatal(err)
			}

			gotCore, err := exec.Command(rei0Bin, "core-lint", coreFile).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 core-lint %s failed: %v\n%s", path, err, gotCore)
			}
			if string(gotCore) != coreSexp {
				t.Fatalf("core S-expr roundtrip mismatch on %s:\n--- rei0 ---\n%s\n--- go rei ---\n%s", path, gotCore, coreSexp)
			}

			gotFullGo, err := exec.Command(rei0Bin, "build", path).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 build %s failed: %v\n%s", path, err, gotFullGo)
			}

			refOut, refErr := runGoSource(t, res.Go, stdDir)
			rei0Out, rei0Err := runGoSource(t, string(gotFullGo), stdDir)
			if rei0Out != refOut || rei0Err != refErr {
				t.Fatalf("execution output mismatch on %s:\nrei0 stdout=%q stderr=%q\nref  stdout=%q stderr=%q\n--- rei0 Go ---\n%s",
					path, rei0Out, rei0Err, refOut, refErr, gotFullGo)
			}
		}
	})

	t.Run("LoweringExecutionParity", func(t *testing.T) {
		stdDir := filepath.Join(t.TempDir(), "std")
		if err := MaterializeStd(stdDir); err != nil {
			t.Fatal(err)
		}
		for _, prog := range append([]reiProgram{constantStackProgram, freshBindingProgram, stepLibraryProgram}, loweringPrograms(t)...) {
			path := filepath.Join(t.TempDir(), "main.rei")
			if err := os.WriteFile(path, []byte(prog.src), 0o644); err != nil {
				t.Fatal(err)
			}
			gotGo, err := exec.Command(rei0Bin, "build", path).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 build %s failed: %v\n%s", prog.name, err, gotGo)
			}
			stdout, _ := runGoSource(t, string(gotGo), stdDir)
			expectLines(t, strings.TrimSpace(stdout), prog.want...)
		}
	})

	t.Run("FixedPointSelfHosting", func(t *testing.T) {
		rei1Bin := filepath.Join(t.TempDir(), "rei1")
		out1, err := exec.Command(rei0Bin, "build", "-o", rei1Bin, "../experimental/bootstrap/tooling/rei0").CombinedOutput()
		if err != nil {
			t.Fatalf("stage-1 -> stage-2 self-build failed: %v\n%s", err, out1)
		}

		rei2Bin := filepath.Join(t.TempDir(), "rei2")
		out2, err := exec.Command(rei1Bin, "build", "-o", rei2Bin, "../experimental/bootstrap/tooling/rei0").CombinedOutput()
		if err != nil {
			t.Fatalf("stage-2 -> stage-3 self-build failed: %v\n%s", err, out2)
		}

		for _, target := range []string{
			"../experimental/bootstrap/compiler/typing/typecheck",
			"../experimental/bootstrap/compiler/typing/elaborate",
			"../experimental/bootstrap/compiler/backend/codegen",
			"../experimental/bootstrap/compiler/driver",
			"../experimental/bootstrap/tooling/rei0",
		} {
			goFromStage1, err := exec.Command(rei0Bin, "build", target).CombinedOutput()
			if err != nil {
				t.Fatalf("rei0 build %s failed: %v\n%s", target, err, goFromStage1)
			}
			goFromStage2, err := exec.Command(rei1Bin, "build", target).CombinedOutput()
			if err != nil {
				t.Fatalf("rei1 build %s failed: %v\n%s", target, err, goFromStage2)
			}
			goFromStage3, err := exec.Command(rei2Bin, "build", target).CombinedOutput()
			if err != nil {
				t.Fatalf("rei2 build %s failed: %v\n%s", target, err, goFromStage3)
			}
			if string(goFromStage1) != string(goFromStage2) {
				t.Fatalf("fixed-point mismatch (rei0 vs rei1) on %s", target)
			}
			if string(goFromStage2) != string(goFromStage3) {
				t.Fatalf("fixed-point mismatch (rei1 vs rei2) on %s", target)
			}
		}

		testOut, err := exec.Command(rei2Bin, "test", "../experimental/bootstrap/compiler/ffi").CombinedOutput()
		if err != nil {
			t.Fatalf("rei2 test compiler/ffi failed: %v\n%s", err, testOut)
		}
	})
}

func runGoSource(t *testing.T, goSrc, stdDir string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(goSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	gomod := "module reicheck\n\ngo 1.27\n\nrequire rei.dev/std v0.0.0\nreplace rei.dev/std => " + stdDir + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go run failed: %v\nstderr:\n%s\n--- main.go ---\n%s", err, stderr.String(), goSrc)
	}
	return stdout.String(), stderr.String()
}
