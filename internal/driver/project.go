package driver

// Project (multi-module) builds. A project is a directory of `.rei` files; each
// file is a module compiled to its own Go package, and the module that defines
// `fn main` becomes Go `package main`. A rei `import "mod"` naming a sibling
// module surfaces that module's `pub` functions for cross-module calls. This is
// the M-A core of the module system (rei module → Go package); a single rei file
// remains a one-module project handled by Build/Run.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"

	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei/internal/codegen"
	"rei/internal/sema"
)

// projModulePath is the default Go module path for a project with no go.mod;
// submodules import each other as projModulePath + "/" + name.
const projModulePath = "reimain"

// projectModulePath is the project's module path: its go.mod module directive,
// or the default. This is the base import path under which the project's modules
// are published, so a `.d.rei` records the real path a consumer will import.
func projectModulePath(dir string) string {
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		if p := modfile.ModulePath(data); p != "" {
			return p
		}
	}
	return projModulePath
}

// ProjectResult is the outcome of building a project: one ModuleBuild per module
// plus project-level diagnostics (discovery, duplicate names, import cycles).
type ProjectResult struct {
	Dir         string
	Modules     []*ModuleBuild
	Bag         *diag.Bag
	file        *source.File                 // placeholder for rendering project-level diagnostics
	ifaces      map[string]*sema.ModuleIface // full Go import path -> checked interface
	depProjects []*ProjectResult             // source projects compiled from the active go.work
}

// ModuleBuild is one module's compile result.
type ModuleBuild struct {
	Name   string
	GoPath string // output path relative to the project root, e.g. "main.go" or "mathx/mathx.go"
	File   *source.File
	Bag    *diag.Bag
	Go     string // generated Go (empty if a stage before codegen failed)
	DRei   string // serialized .d.rei interface (M-C), for publishing the module
	IsMain bool
}

// modUnit is a discovered module during a project build.
type modUnit struct {
	name       string
	path       string
	file       *source.File
	mod        *ast.Module
	parseBag   *diag.Bag
	isMain     bool
	goPkg      string // Go package name ("main" for the entry, else the module name)
	goImport   string // Go import path of the compiled package
	outPath    string // relative .go output path
	reiImports []reiEdge
}

// reiEdge is a resolved import of a sibling rei module.
type reiEdge struct {
	target string // imported module name
	path   string // import path as written (unquoted); equals target in the flat layout
}

// IsDir reports whether path is a directory (a project), as opposed to a file.
func IsDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// BuildProject discovers, type-checks, and code-generates every module in dir.
func BuildProject(dir string) *ProjectResult {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	ctx, err := newProjectBuildContext(abs)
	if err != nil {
		pr := &ProjectResult{Dir: abs, Bag: &diag.Bag{}, file: source.New(abs, ""), ifaces: map[string]*sema.ModuleIface{}}
		pr.Bag.Errorf(token.Pos{}, "cannot load Go workspace: %v", err)
		return pr
	}
	pr := buildProject(ctx, abs)
	ctx.finishTop(abs, pr)
	return pr
}

func buildProject(ctx *projectBuildContext, dir string) *ProjectResult {
	if pr := ctx.built[dir]; pr != nil {
		return pr
	}
	if !ctx.enter(dir) {
		return &ProjectResult{Dir: dir, Bag: &diag.Bag{}, file: source.New(dir, ""), ifaces: map[string]*sema.ModuleIface{}}
	}
	pr := &ProjectResult{Dir: dir, Bag: &diag.Bag{}, file: source.New(dir, ""), ifaces: map[string]*sema.ModuleIface{}}
	defer ctx.leave(dir, pr)

	units, err := discoverModules(dir)
	if err != nil {
		pr.Bag.Errorf(token.Pos{}, "%v", err)
		return pr
	}
	if len(units) == 0 {
		pr.Bag.Errorf(token.Pos{}, "no .rei files found in %s", dir)
		return pr
	}

	byName := map[string]*modUnit{}
	for _, u := range units {
		if _, dup := byName[u.name]; dup {
			pr.Bag.Errorf(token.Pos{}, "duplicate module %q", u.name)
		}
		byName[u.name] = u
	}

	assignBindings(units, pr, projectModulePath(dir))
	resolveEdges(units, byName)

	order, cycle := topoOrder(units, byName)
	if cycle != nil {
		pr.Bag.Errorf(token.Pos{}, "import cycle: %s", strings.Join(cycle, " → "))
		return pr
	}

	// External rei dependencies (M-C): imports that are neither siblings nor Go
	// FFI, resolved to their published `.d.rei` interfaces via the project go.mod.
	importPaths := allImportPaths(units)
	reiExtern, depErrs := resolveReiDeps(dir, importPaths)
	for _, e := range depErrs {
		pr.Bag.Errorf(token.Pos{}, "%v", e)
	}
	reiSource, sourceErrs := ctx.sourceInterfaces(dir, importPaths)
	for _, e := range sourceErrs {
		pr.Bag.Errorf(token.Pos{}, "%v", e)
	}
	for path, iface := range reiSource {
		reiExtern[path] = iface
	}
	// Preserve the complete dependency interface closure on the project result.
	// A workspace consumer may need a transitive type exposed by one of this
	// project's public functions without importing that dependency directly.
	for path, iface := range reiExtern {
		pr.ifaces[path] = iface
	}

	// Check and emit each module after its dependencies, carrying interfaces
	// forward so cross-module `mod.fn(…)` calls resolve.
	ifaces := map[string]*sema.ModuleIface{}
	for _, u := range order {
		mb := &ModuleBuild{Name: u.name, GoPath: u.outPath, File: u.file, Bag: &diag.Bag{}, IsMain: u.isMain}
		mb.Bag.Merge(u.parseBag)
		if u.mod == nil || u.parseBag.HasErrors() {
			pr.Modules = append(pr.Modules, mb)
			continue
		}

		deps := map[string]*sema.ModuleIface{}
		for _, e := range u.reiImports {
			if iface := ifaces[e.target]; iface != nil {
				deps[e.path] = iface
			}
		}
		// Make the whole external-dependency closure available. The module's
		// direct imports are surfaced fully (callable as `mod.fn`/`mod.T`); the rest
		// of the closure is surfaced types-only by sema, so a type a direct import
		// exposes from a transitive dependency is still inspectable.
		for path, iface := range reiExtern {
			deps[path] = iface
		}
		info, iface, sbag := sema.CheckModule(u.mod, deps)
		mb.Bag.Merge(sbag)
		iface.GoImportPath = u.goImport
		iface.GoPkgName = u.goPkg
		ifaces[u.name] = iface
		pr.ifaces[u.goImport] = iface

		if !mb.Bag.HasErrors() {
			goSrc, err := codegen.EmitPackage(u.path, u.mod, info, u.goPkg)
			if err != nil {
				mb.Bag.Errorf(token.Pos{}, "%v", err)
			}
			mb.Go = goSrc
			if drei, derr := sema.EmitDRei(iface); derr != nil { // M-C: the module's publishable interface
				mb.Bag.Errorf(token.Pos{}, "cannot serialize module interface: %v", derr)
			} else {
				mb.DRei = drei
			}
		}
		pr.Modules = append(pr.Modules, mb)
	}
	return pr
}

// allImportPaths gathers the unquoted import paths across all modules.
func allImportPaths(units []*modUnit) []string {
	seen := map[string]bool{}
	var paths []string
	for _, u := range units {
		if u.mod == nil {
			continue
		}
		for _, imp := range u.mod.Imports {
			if p, err := strconv.Unquote(imp.Path); err == nil && !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// assignBindings sets each module's Go package name, import path, and output
// path. The unique module defining `main` is the entry (Go `package main`).
func assignBindings(units []*modUnit, pr *ProjectResult, base string) {
	var entries []string
	for _, u := range units {
		if u.isMain {
			entries = append(entries, u.name)
		}
	}
	sort.Strings(entries)
	if len(entries) > 1 {
		pr.Bag.Errorf(token.Pos{}, "multiple modules define `main`: %s", strings.Join(entries, ", "))
	}
	for _, u := range units {
		if u.isMain {
			u.goPkg, u.goImport, u.outPath = "main", base, "main.go"
		} else {
			u.goPkg, u.goImport, u.outPath = u.name, base+"/"+u.name, filepath.Join(u.name, u.name+".go")
		}
	}
}

// resolveEdges records, for each module, the imports that name a sibling module
// (as opposed to a Go FFI package, which sema handles).
func resolveEdges(units []*modUnit, byName map[string]*modUnit) {
	for _, u := range units {
		if u.mod == nil {
			continue
		}
		for _, imp := range u.mod.Imports {
			path, err := strconv.Unquote(imp.Path)
			if err != nil {
				continue // sema reports malformed paths
			}
			if _, ok := byName[path]; ok {
				u.reiImports = append(u.reiImports, reiEdge{target: path, path: path})
			}
		}
	}
}

// topoOrder returns the modules ordered so each follows its dependencies, or the
// nodes of an import cycle if one exists.
func topoOrder(units []*modUnit, byName map[string]*modUnit) (order []*modUnit, cycle []string) {
	const (
		unvisited = 0
		onStack   = 1
		done      = 2
	)
	state := map[string]int{}
	var stack []string
	var visit func(u *modUnit) []string
	visit = func(u *modUnit) []string {
		state[u.name] = onStack
		stack = append(stack, u.name)
		for _, e := range u.reiImports {
			dep := byName[e.target]
			if dep == nil {
				continue
			}
			switch state[e.target] {
			case onStack:
				return cyclePath(stack, e.target)
			case unvisited:
				if c := visit(dep); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[u.name] = done
		order = append(order, u)
		return nil
	}
	sorted := append([]*modUnit{}, units...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].name < sorted[j].name })
	for _, u := range sorted {
		if state[u.name] == unvisited {
			if c := visit(u); c != nil {
				return nil, c
			}
		}
	}
	return order, nil
}

func cyclePath(stack []string, target string) []string {
	for i, n := range stack {
		if n == target {
			return append(append([]string{}, stack[i:]...), target)
		}
	}
	return append(append([]string{}, stack...), target)
}

// discoverModules reads and parses every .rei file in dir (one module per file).
func discoverModules(dir string) ([]*modUnit, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".rei") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	units := make([]*modUnit, 0, len(names))
	for _, fname := range names {
		path := filepath.Join(dir, fname)
		f, mod, bag := load(path)
		u := &modUnit{
			name:     strings.TrimSuffix(fname, ".rei"),
			path:     path,
			file:     f,
			mod:      mod,
			parseBag: bag,
		}
		if mod != nil {
			u.isMain = hasMain(mod)
		}
		units = append(units, u)
	}
	return units, nil
}

func hasMain(m *ast.Module) bool {
	for _, d := range m.Decls {
		if fn, ok := d.(*ast.FnDecl); ok && fn.Name == "main" {
			return true
		}
	}
	return false
}

// RunProject builds a project and runs its entry module with the Go toolchain.
func RunProject(dir string) (int, *ProjectResult, error) {
	pr := BuildProject(dir)
	if ProjectHasErrors(pr) {
		return 1, pr, nil
	}
	hasEntry := false
	for _, m := range pr.Modules {
		if m.IsMain {
			hasEntry = true
			break
		}
	}
	if !hasEntry {
		pr.Bag.Errorf(token.Pos{}, "no `main` function found in project %s", dir)
		return 1, pr, nil
	}

	tmp, err := os.MkdirTemp("", "rei-run-*")
	if err != nil {
		return 1, pr, err
	}
	defer os.RemoveAll(tmp)

	if len(pr.depProjects) > 0 {
		return runWorkspaceBuild(tmp, pr)
	}

	for _, m := range pr.Modules {
		dst := filepath.Join(tmp, m.GoPath)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return 1, pr, err
		}
		if err := os.WriteFile(dst, []byte(m.Go), 0o644); err != nil {
			return 1, pr, err
		}
	}
	gomod := scratchGoMod(dir)
	srcs := make([]string, 0, len(pr.Modules))
	for _, m := range pr.Modules {
		srcs = append(srcs, m.Go)
	}
	if usesStd(srcs...) {
		if err := materializeStd(filepath.Join(tmp, ".reistd")); err != nil {
			return 1, pr, err
		}
		gomod = withStdReplace(gomod)
	}
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte(gomod), 0o644); err != nil {
		return 1, pr, err
	}

	cmd := exec.Command("go", "run", ".")
	cmd.Dir = tmp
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

// scratchGoMod builds the go.mod for the run scratch module: the project's
// module path plus its require/replace directives (so external rei dependencies
// resolve), with relative replace targets rewritten to absolute paths since the
// scratch module lives elsewhere. For a project with no go.mod it is just the
// default module line.
func scratchGoMod(dir string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "module %s\n\ngo 1.26\n", projectModulePath(dir))
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return b.String()
	}
	mf, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return b.String()
	}
	for _, r := range mf.Require {
		fmt.Fprintf(&b, "\nrequire %s %s\n", r.Mod.Path, r.Mod.Version)
	}
	for _, r := range mf.Replace {
		target := r.New.Path
		if modfile.IsDirectoryPath(target) {
			if !filepath.IsAbs(target) {
				target = filepath.Join(dir, target)
			}
			if abs, err := filepath.Abs(target); err == nil {
				target = abs // Go requires a replace directory to be rooted
			}
		}
		if r.New.Version != "" {
			fmt.Fprintf(&b, "\nreplace %s => %s %s\n", r.Old.Path, target, r.New.Version)
		} else {
			fmt.Fprintf(&b, "\nreplace %s => %s\n", r.Old.Path, target)
		}
	}
	return b.String()
}

// ProjectHasErrors reports whether any project-level or per-module diagnostics
// are errors.
func ProjectHasErrors(pr *ProjectResult) bool {
	if pr.Bag.HasErrors() {
		return true
	}
	for _, m := range pr.Modules {
		if m.Bag.HasErrors() {
			return true
		}
	}
	return false
}

// RenderProjectDiagnostics renders project-level and per-module diagnostics.
func RenderProjectDiagnostics(pr *ProjectResult) string {
	var b strings.Builder
	if pr.Bag.Count() > 0 {
		b.WriteString(diag.RenderAll(pr.file, pr.Bag))
	}
	for _, m := range pr.Modules {
		if m.Bag.Count() > 0 {
			b.WriteString(diag.RenderAll(m.File, m.Bag))
		}
	}
	return b.String()
}
