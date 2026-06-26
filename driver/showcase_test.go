package driver

import (
	"strings"
	"testing"
)

// TestShowcaseProjectBuilds builds examples/showcase — the one project that
// exercises all three module-system milestones — and checks the entry module's
// generated Go reflects each: M-A (a sibling module's ADT, `shapes.ShapeCircle`),
// M-B (the rei-sourced prelude, an inlined `Option`), and M-C (an external rei
// dependency resolved through go.mod and its committed `.d.rei`, `geomkit.Scale`).
func TestShowcaseProjectBuilds(t *testing.T) {
	pr := BuildProject(repoPath(t, "examples", "showcase"))
	if ProjectHasErrors(pr) {
		t.Fatalf("examples/showcase failed to build:\n%s", RenderProjectDiagnostics(pr))
	}
	var mainGo string
	for _, m := range pr.Modules {
		if m.IsMain {
			mainGo = m.Go
		}
	}
	for _, want := range []string{
		`"rei.example/showcase/shapes"`, // M-A: sibling module import
		"shapes.ShapeCircle",            // M-A: cross-module ADT construction
		"type Option[",                  // M-B: rei-sourced prelude, inlined
		`"rei.example/geomkit"`,         // M-C: external dependency import
		"geomkit.Scale",                 // M-C: call resolved via the .d.rei
	} {
		if !strings.Contains(mainGo, want) {
			t.Errorf("showcase main.go missing %q in:\n%s", want, mainGo)
		}
	}
}
