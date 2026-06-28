package driver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/modfile"
)

func TestBootstrapReiUnitSuitesRunThroughGoTest(t *testing.T) {
	tests := []struct {
		name string
		dir  string
	}{
		{name: "ast", dir: repoPath(t, "bootstrap", "ast")},
		{name: "parser", dir: repoPath(t, "bootstrap", "parser")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pr := BuildProjectTests(tt.dir)
			if ProjectHasErrors(pr) {
				t.Fatalf("Rei unit suite failed to compile:\n%s", RenderProjectDiagnostics(pr))
			}
			runGeneratedGoTests(t, pr)
		})
	}
}

func runGeneratedGoTests(t *testing.T, pr *ProjectResult) {
	t.Helper()

	root := t.TempDir()
	if realRoot, err := filepath.EvalSymlinks(root); err == nil {
		root = realRoot
	}
	currentDir, workPath := materializeGeneratedWorkspace(t, root, pr)
	for _, m := range pr.Modules {
		if isReiTestModule(m.Name) {
			writeGoTestWrapper(t, currentDir, m)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := commandContext(ctx, "go", "test", "./...")
	cmd.Dir = currentDir
	cmd.Env = append(os.Environ(),
		"GOWORK="+workPath,
		"GOCACHE="+filepath.Join(root, ".gocache"),
		"GOPATH="+filepath.Join(root, ".gopath"),
		"HOME="+filepath.Join(root, ".home"),
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := os.MkdirAll(filepath.Join(root, ".home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Run(); err != nil {
		t.Fatalf("go test generated Rei suite failed: %v\n%s", err, out.String())
	}
}

func materializeGeneratedWorkspace(t *testing.T, root string, pr *ProjectResult) (currentDir, workPath string) {
	t.Helper()

	type materialized struct {
		pr   *ProjectResult
		name string
	}
	projects := make([]materialized, 0, len(pr.depProjects)+1)
	for i, dep := range pr.depProjects {
		projects = append(projects, materialized{pr: dep, name: fmt.Sprintf("dep-%d", i)})
	}
	projects = append(projects, materialized{pr: pr, name: "current"})

	var uses []string
	var allGo []string
	for _, item := range projects {
		dstRoot := filepath.Join(root, item.name)
		if item.pr == pr {
			currentDir = dstRoot
		}
		if err := os.MkdirAll(dstRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, m := range item.pr.Modules {
			dst := filepath.Join(dstRoot, m.GoPath)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dst, []byte(m.Go), 0o644); err != nil {
				t.Fatal(err)
			}
			allGo = append(allGo, m.Go)
		}
		gomod, err := scratchGoMod(item.pr.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstRoot, "go.mod"), gomod, 0o644); err != nil {
			t.Fatal(err)
		}
		uses = append(uses, dstRoot)
	}
	if usesStd(allGo...) {
		stdDir := filepath.Join(root, ".reistd")
		if err := materializeStd(stdDir); err != nil {
			t.Fatal(err)
		}
		uses = append(uses, stdDir)
	}

	sort.Strings(uses)
	wf, err := modfile.ParseWork("go.work", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := wf.AddGoStmt(goVersion); err != nil {
		t.Fatal(err)
	}
	for _, use := range uses {
		if err := wf.AddUse(use, ""); err != nil {
			t.Fatal(err)
		}
	}
	workPath = filepath.Join(root, "go.work")
	if err := os.WriteFile(workPath, modfile.Format(wf.Syntax), 0o644); err != nil {
		t.Fatal(err)
	}
	return currentDir, workPath
}

func isReiTestModule(name string) bool {
	return strings.HasSuffix(name, "_test")
}

func writeGoTestWrapper(t *testing.T, root string, m *ModuleBuild) {
	t.Helper()

	dir := filepath.Join(root, filepath.Dir(m.GoPath))
	testPath := filepath.Join(dir, filepath.Base(m.Name)+"_test.go")
	src := fmt.Sprintf(`package %s

import "testing"

func TestReiUnitSuite(t *testing.T) {
	if msg := RunAll(); msg != "" {
		t.Fatal(msg)
	}
}
`, m.Name)
	if err := os.WriteFile(testPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}
