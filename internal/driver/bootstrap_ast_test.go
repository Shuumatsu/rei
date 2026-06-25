package driver

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapASTLibraryBuilds(t *testing.T) {
	dir := filepath.Join("..", "..", "bootstrap", "ast")
	pr := BuildProject(dir)
	if ProjectHasErrors(pr) {
		t.Fatalf("bootstrap AST library failed:\n%s", RenderProjectDiagnostics(pr))
	}
	if len(pr.Modules) != 1 {
		t.Fatalf("expected one AST module, got %d", len(pr.Modules))
	}
	surface := pr.Modules[0].DRei
	for _, want := range []string{
		"(adt TokenKind",
		"(record Token",
		"(record Module",
		"(adt DeclKind",
		"(variant UsingDecl",
		"(adt ExprKind",
		"(adt PatternKind",
	} {
		if !strings.Contains(surface, want) {
			t.Errorf("AST interface missing %q:\n%s", want, surface)
		}
	}
}
