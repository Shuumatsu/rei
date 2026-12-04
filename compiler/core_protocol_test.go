package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rei.dev/compiler/backend/codegen"
	"rei.dev/core"
)

func TestCoreProtocolInvarianceAcrossExamples(t *testing.T) {
	entries, err := os.ReadDir("../examples")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rei") {
			continue
		}
		path := filepath.Join("../examples", e.Name())
		t.Run(e.Name(), func(t *testing.T) {
			res := Build(path)
			if res.Bag.HasErrors() {
				t.Fatalf("Build(%s) failed:\n%s", path, RenderDiagnostics(res))
			}
			encoded := core.Emit(res.Core)
			decoded, err := core.Load(encoded)
			if err != nil {
				t.Fatalf("core.Load(%s) failed: %v\n--- sexpr ---\n%s", path, err, encoded)
			}
			reencoded := core.Emit(decoded)
			if reencoded != encoded {
				t.Fatalf("core S-expr canonicity failed for %s:\n--- first ---\n%s\n--- second ---\n%s", path, encoded, reencoded)
			}
			goAfter, err := codegen.Translate(decoded, corePkgName(decoded))
			if err != nil {
				t.Fatalf("Translate(decoded) failed for %s: %v", path, err)
			}
			if goAfter != res.Go {
				t.Fatalf("consumer invariance failed for %s:\n--- direct ---\n%s\n--- after round-trip ---\n%s", path, res.Go, goAfter)
			}
		})
		checked++
	}
	if checked == 0 {
		t.Fatal("no example files checked")
	}
}
