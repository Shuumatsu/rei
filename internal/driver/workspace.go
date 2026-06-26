package driver

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/mod/modfile"

	"rei.dev/shared/token"
	"rei/internal/sema"
)

// workspaceTarget is one rei package provided by a Go workspace module.
type workspaceTarget struct {
	projectDir string
}

// workspaceIndex maps generated Go import paths to source project roots. Go's
// workspace remains the authority; rei only notices which workspace packages
// contain .rei source that must be compiled before the Go toolchain runs.
type workspaceIndex struct {
	path    string
	targets map[string]workspaceTarget
}

type projectBuildContext struct {
	workspace *workspaceIndex
	building  map[string]bool
	stack     []string
	built     map[string]*ProjectResult
	cycleErr  string
}

func newProjectBuildContext(dir string) (*projectBuildContext, error) {
	ws, err := loadWorkspace(dir)
	if err != nil {
		return nil, err
	}
	return &projectBuildContext{
		workspace: ws,
		building:  map[string]bool{},
		built:     map[string]*ProjectResult{},
	}, nil
}

func loadWorkspace(dir string) (*workspaceIndex, error) {
	workPath := findUp(dir, "go.work")
	if workPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(workPath)
	if err != nil {
		return nil, err
	}
	wf, err := modfile.ParseWork(workPath, data, nil)
	if err != nil {
		return nil, err
	}
	ws := &workspaceIndex{path: workPath, targets: map[string]workspaceTarget{}}
	baseDir := filepath.Dir(workPath)
	for _, use := range wf.Use {
		root := use.Path
		if !filepath.IsAbs(root) {
			root = filepath.Join(baseDir, root)
		}
		root, err = filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		modulePath := projectModulePath(root)
		units, err := discoverModules(root)
		if err != nil {
			return nil, fmt.Errorf("workspace module %s: %w", root, err)
		}
		dummy := &ProjectResult{Dir: root}
		assignBindings(units, dummy, modulePath)
		for _, u := range units {
			if prev, exists := ws.targets[u.goImport]; exists && prev.projectDir != root {
				return nil, fmt.Errorf("workspace package %q is provided by both %s and %s", u.goImport, prev.projectDir, root)
			}
			ws.targets[u.goImport] = workspaceTarget{projectDir: root}
		}
	}
	return ws, nil
}

func findUp(dir, name string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		path := filepath.Join(abs, name)
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			return path
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return ""
		}
		abs = parent
	}
}

func (ctx *projectBuildContext) sourceInterfaces(projectDir string, importPaths []string) (map[string]*sema.ModuleIface, []error) {
	out := map[string]*sema.ModuleIface{}
	if ctx.workspace == nil {
		return out, nil
	}
	var errs []error
	for _, path := range importPaths {
		target, ok := ctx.workspace.targets[path]
		if !ok || target.projectDir == projectDir {
			continue
		}
		dep := buildProject(ctx, target.projectDir)
		if ProjectHasErrors(dep) {
			errs = append(errs, fmt.Errorf("workspace dependency %q failed", path))
			continue
		}
		if dep.ifaces[path] == nil {
			errs = append(errs, fmt.Errorf("workspace dependency %q did not produce an interface", path))
			continue
		}
		// Carry the dependency's interface closure. This matches published
		// dependency loading: direct imports are callable, while sema surfaces
		// transitive interfaces types-only when they appear in public signatures.
		for p, iface := range dep.ifaces {
			out[p] = iface
		}
	}
	return out, errs
}

func (ctx *projectBuildContext) finishTop(root string, pr *ProjectResult) {
	if ctx.cycleErr != "" {
		pr.Bag.Errorf(token.Pos{}, "%s", ctx.cycleErr)
	}
	for dir, dep := range ctx.built {
		if dir != root {
			pr.depProjects = append(pr.depProjects, dep)
		}
	}
	sort.Slice(pr.depProjects, func(i, j int) bool { return pr.depProjects[i].Dir < pr.depProjects[j].Dir })
}

func (ctx *projectBuildContext) enter(dir string) bool {
	if !ctx.building[dir] {
		ctx.building[dir] = true
		ctx.stack = append(ctx.stack, dir)
		return true
	}
	if ctx.cycleErr == "" {
		var cycle []string
		start := 0
		for i, p := range ctx.stack {
			if p == dir {
				start = i
				break
			}
		}
		for _, p := range ctx.stack[start:] {
			cycle = append(cycle, projectModulePath(p))
		}
		cycle = append(cycle, projectModulePath(dir))
		ctx.cycleErr = "workspace import cycle: " + strings.Join(cycle, " → ")
	}
	return false
}

func (ctx *projectBuildContext) leave(dir string, pr *ProjectResult) {
	delete(ctx.building, dir)
	if len(ctx.stack) > 0 {
		ctx.stack = ctx.stack[:len(ctx.stack)-1]
	}
	ctx.built[dir] = pr
}

// runWorkspaceBuild materializes the current project and every rei-authored
// workspace dependency into a scratch Go workspace. The generated packages keep
// their original module/import paths, so the ordinary Go workspace resolver
// links them exactly as it would checked-in Go source.
func runWorkspaceBuild(tmp string, pr *ProjectResult) (int, *ProjectResult, error) {
	if real, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = real
	}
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
	currentDir := ""
	for _, item := range projects {
		dstRoot := filepath.Join(tmp, item.name)
		if item.pr == pr {
			currentDir = dstRoot
		}
		if err := os.MkdirAll(dstRoot, 0o755); err != nil {
			return 1, pr, err
		}
		for _, m := range item.pr.Modules {
			dst := filepath.Join(dstRoot, m.GoPath)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return 1, pr, err
			}
			if err := os.WriteFile(dst, []byte(m.Go), 0o644); err != nil {
				return 1, pr, err
			}
			allGo = append(allGo, m.Go)
		}
		if err := os.WriteFile(filepath.Join(dstRoot, "go.mod"), []byte(scratchGoMod(item.pr.Dir)), 0o644); err != nil {
			return 1, pr, err
		}
		uses = append(uses, dstRoot)
	}

	if usesStd(allGo...) {
		if err := materializeStd(filepath.Join(tmp, ".reistd")); err != nil {
			return 1, pr, err
		}
		uses = append(uses, filepath.Join(tmp, ".reistd"))
	}
	sort.Strings(uses)
	var work strings.Builder
	work.WriteString("go 1.26\n\nuse (\n")
	for _, use := range uses {
		fmt.Fprintf(&work, "\t%s\n", use)
	}
	work.WriteString(")\n")
	if err := os.WriteFile(filepath.Join(tmp, "go.work"), []byte(work.String()), 0o644); err != nil {
		return 1, pr, err
	}

	cmd := exec.Command("go", "run", ".")
	cmd.Dir = currentDir
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GOWORK=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GOWORK="+filepath.Join(tmp, "go.work"))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), pr, nil
		}
		return 1, pr, err
	}
	return 0, pr, nil
}
