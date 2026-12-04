package compiler

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"rei.dev/iface"

	"golang.org/x/mod/modfile"

	"rei.dev/compiler/ffi"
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
	// finishOrder is the DFS finish order of project dirs: a dependency completes
	// (leave) before the project that triggered building it, so this is a valid
	// dependency-before-dependent topological order used to lay out depProjects
	// (REVIEW.md L8) rather than the meaningless dir-name sort.
	finishOrder []string
	// loader caches loaded Go (FFI) packages across every module and dependency
	// project in this build, so packages.Load runs once per (path, dir) instead of
	// per import per module (REVIEW.md M4).
	loader *ffi.Loader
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
		loader:    ffi.NewLoader(),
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
		// Every directory under the use root that contains `.rei` files is one
		// package (MODULES.md §3), keyed by its import path (the enclosing module
		// path joined with the directory's relative subpath).
		walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			if name := d.Name(); p != root && (name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			if !dirHasRei(p) {
				return nil
			}
			ip := packageImportPath(p)
			if prev, exists := ws.targets[ip]; exists && prev.projectDir != p {
				return fmt.Errorf("workspace package %q is provided by both %s and %s", ip, prev.projectDir, p)
			}
			ws.targets[ip] = workspaceTarget{projectDir: p}
			return nil
		})
		if walkErr != nil {
			return nil, fmt.Errorf("workspace module %s: %w", root, walkErr)
		}
	}
	return ws, nil
}

// dirHasRei reports whether dir directly contains any `.rei` source file.
func dirHasRei(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".rei") {
			return true
		}
	}
	return false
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

func (ctx *projectBuildContext) sourceInterfaces(projectDir string, importPaths []string) (map[string]*iface.Module, []error) {
	out := map[string]*iface.Module{}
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
			errs = append(errs, depError{path: path, err: fmt.Errorf("workspace dependency %q failed", path)})
			continue
		}
		if dep.ifaces[path] == nil {
			errs = append(errs, depError{path: path, err: fmt.Errorf("workspace dependency %q did not produce an interface", path)})
			continue
		}
		// Carry the dependency's interface closure. This matches published
		// dependency loading: direct imports are callable, while typecheck surfaces
		// transitive interfaces types-only when they appear in public signatures.
		maps.Copy(out, dep.ifaces)
	}
	return out, errs
}

func (ctx *projectBuildContext) finishTop(root string, pr *ProjectResult) {
	if ctx.cycleErr != "" {
		// A workspace import cycle has no single source location; report it as a
		// plain process-level line rather than a fake :0:0: anchor (REVIEW.md L10).
		pr.globalErrf("%s", ctx.cycleErr)
	}
	// Order dependency projects by build/topo order — the DFS finish order, in which
	// each dependency completes before the dependent that pulled it in — instead of
	// the meaningless dir-name sort (REVIEW.md L8). The root is finished last and is
	// excluded. finishOrder visits each dir once, so dep-N indices are stable and
	// reflect link order.
	for _, dir := range ctx.finishOrder {
		if dir == root {
			continue
		}
		if dep := ctx.built[dir]; dep != nil {
			pr.depProjects = append(pr.depProjects, dep)
		}
	}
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
	ctx.finishOrder = append(ctx.finishOrder, dir) // DFS finish order (REVIEW.md L8)
}

// runWorkspaceBuild materializes the current project and every rei-authored
// workspace dependency into a scratch Go workspace. The generated packages keep
// their original module/import paths, so the ordinary Go workspace resolver
// links them exactly as it would checked-in Go source.
func prepareWorkspaceScratch(tmp string, pr *ProjectResult) (currentDir string, extraEnv []string, err error) {
	projects := make([]*ProjectResult, 0, len(pr.depProjects)+1)
	projects = append(projects, pr.depProjects...)
	projects = append(projects, pr)

	type moduleScratch struct {
		dir  string
		root string
	}
	mods := map[string]*moduleScratch{}
	var uses []string
	var allGo []string
	for _, proj := range projects {
		root, modPath, ok := moduleRoot(proj.Dir)
		if !ok {
			root, modPath = proj.Dir, projModulePath
		}
		ms := mods[modPath]
		if ms == nil {
			ms = &moduleScratch{dir: filepath.Join(tmp, fmt.Sprintf("mod%d", len(mods))), root: root}
			mods[modPath] = ms
			if err := os.MkdirAll(ms.dir, 0o755); err != nil {
				return "", nil, err
			}
			if ok {
				if err := copyModuleGoPackages(root, ms.dir); err != nil {
					return "", nil, err
				}
			}
			gomod, err := scratchGoMod(proj.Dir)
			if err != nil {
				return "", nil, err
			}
			if err := os.WriteFile(filepath.Join(ms.dir, "go.mod"), gomod, 0o644); err != nil {
				return "", nil, err
			}
			uses = append(uses, ms.dir)
		}
		rel, err := filepath.Rel(ms.root, proj.Dir)
		if err != nil {
			return "", nil, err
		}
		pkgDir := filepath.Join(ms.dir, rel)
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			return "", nil, err
		}
		for _, m := range proj.Modules {
			if err := os.WriteFile(filepath.Join(pkgDir, filepath.Base(m.GoPath)), []byte(m.Go), 0o644); err != nil {
				return "", nil, err
			}
			allGo = append(allGo, m.Go)
		}
		if proj == pr {
			currentDir = pkgDir
		}
	}

	if usesStd(allGo...) {
		if err := materializeStd(filepath.Join(tmp, ".reistd")); err != nil {
			return "", nil, err
		}
		uses = append(uses, filepath.Join(tmp, ".reistd"))
	}
	sort.Strings(uses)
	wf, err := modfile.ParseWork("go.work", nil, nil)
	if err != nil {
		return "", nil, err
	}
	if err := wf.AddGoStmt(goVersion); err != nil {
		return "", nil, err
	}
	for _, use := range uses {
		if err := wf.AddUse(use, ""); err != nil {
			return "", nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, "go.work"), modfile.Format(wf.Syntax), 0o644); err != nil {
		return "", nil, err
	}
	return currentDir, []string{"GOWORK=" + filepath.Join(tmp, "go.work")}, nil
}

func copyModuleGoPackages(modRoot, dstRoot string) error {
	return filepath.WalkDir(modRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != modRoot {
			name := d.Name()
			if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if _, statErr := os.Stat(filepath.Join(p, "go.mod")); statErr == nil {
				return filepath.SkipDir
			}
		}
		if dirHasRei(p) {
			return nil
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(modRoot, p)
		if err != nil {
			return err
		}
		targetDir := filepath.Join(dstRoot, rel)
		created := false
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			nm := e.Name()
			if !strings.HasSuffix(nm, ".go") || strings.HasSuffix(nm, "_test.go") {
				continue
			}
			if !created {
				if err := os.MkdirAll(targetDir, 0o755); err != nil {
					return err
				}
				created = true
			}
			data, err := os.ReadFile(filepath.Join(p, nm))
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(targetDir, nm), data, 0o644); err != nil {
				return err
			}
		}
		return nil
	})
}

func runWorkspaceBuild(ctx context.Context, tmp string, pr *ProjectResult, execCwd string, progArgs []string) (int, *ProjectResult, error) {
	currentDir, extraEnv, err := prepareWorkspaceScratch(tmp, pr)
	if err != nil {
		return 1, pr, err
	}
	code, err := buildThenRunArgs(ctx, currentDir, currentDir, execCwd, extraEnv, progArgs)
	return code, pr, err
}

func buildWorkspaceBinary(ctx context.Context, tmp string, pr *ProjectResult, outPath string) (int, *ProjectResult, error) {
	currentDir, extraEnv, err := prepareWorkspaceScratch(tmp, pr)
	if err != nil {
		return 1, pr, err
	}
	code, err := buildBinaryOnly(ctx, currentDir, outPath, extraEnv)
	return code, pr, err
}
