package sema

import (
	"sync"

	"rei.dev/stdlib"
)

// Shipped standard-library packages (rei.dev/std/list, …). Unlike the prelude
// (Option/Result, auto-imported), these have NO compiler knowledge: a program
// reaches them with an ordinary `import "rei.dev/std/list"`. The toolchain ships
// them, so they resolve without appearing in the project's go.mod — exactly like
// Go's own standard library. Their interfaces are derived once from embedded rei
// source (checked WITH the prelude, since they use Option/Slice), then surfaced to
// any module that imports them.

var (
	stdLibsOnce sync.Once
	stdLibsData map[string]*ModuleIface
)

// loadStdLibs checks the shipped standard-library packages once and returns their
// interfaces keyed by import path. A type error here is a compiler bug (the source
// is part of the toolchain), so it panics.
func loadStdLibs() map[string]*ModuleIface {
	stdLibsOnce.Do(func() {
		stdLibsData = map[string]*ModuleIface{}
		for _, lib := range stdlib.Libraries() {
			_, iface, bag := CheckModule(lib.AST, nil)
			if bag.HasErrors() {
				panic("stdlib: type errors in library " + lib.ImportPath)
			}
			iface.GoImportPath = lib.ImportPath
			iface.GoPkgName = lib.Name
			iface.SamePackage = false
			stdLibsData[lib.ImportPath] = iface
		}
	})
	return stdLibsData
}

// stdLibIface returns the interface of a shipped standard-library package by its
// import path, if path names one.
func stdLibIface(path string) (*ModuleIface, bool) {
	i, ok := loadStdLibs()[path]
	return i, ok
}

// IsStdLib reports whether path names a shipped standard-library package. Exported
// for the driver, which materializes these packages' Go sources into the scratch
// std module so the generated code links.
func IsStdLib(path string) bool {
	_, ok := loadStdLibs()[path]
	return ok
}
