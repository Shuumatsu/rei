// Package stdlib embeds the rei standard-library source and parses it. The
// prelude (option, result) is authored in rei here, not hardcoded in Go: typecheck
// derives the Option/Result types and the option/result combinator schemes from
// these modules, and codegen generates their runtime from them. Keeping the
// source embedded lets the compiler stay a single self-contained binary.
package stdlib

import (
	"embed"
	"sort"
	"strings"

	"rei.dev/compiler/syntax/parser"
	"rei.dev/surface"
)

//go:embed *.rei
var srcFS embed.FS

//go:embed list/package.rei step/package.rei
var libFS embed.FS

var libraryNames = []string{"list", "step"}

// Module is a parsed standard-library module: its short name (the file stem, used
// as the prelude module name like "option") and its AST.
type Module struct {
	Name string
	AST  *surface.Module
}

// Library is a parsed standard-library *library*: a rei package the toolchain ships
// but does not auto-import. Name is its Go package selector ("list") and ImportPath
// is the path programs import it by ("rei.dev/std/list").
type Library struct {
	Name       string
	ImportPath string
	AST        *surface.Module
}

// Libraries returns the shipped, explicitly-imported standard-library packages.
// They are checked WITH the prelude (they use Option, Slice, …) and materialized
// as subpackages of the shared std module. Panics on a parse error — the embedded
// source is part of the compiler.
func Libraries() []Library {
	libs := make([]Library, len(libraryNames))
	for i, name := range libraryNames {
		src, err := libFS.ReadFile(name + "/package.rei")
		if err != nil {
			panic("stdlib: " + err.Error())
		}
		m, bag := parser.Parse(string(src))
		if bag.HasErrors() {
			panic("stdlib: parse error in " + name + " library")
		}
		libs[i] = Library{Name: name, ImportPath: "rei.dev/std/" + name, AST: m}
	}
	return libs
}

// Modules returns the parsed prelude modules in a deterministic order. It panics
// on a parse error, since the embedded source is part of the compiler and a
// failure here is a build-time bug, not a user error.
func Modules() []Module {
	entries, err := srcFS.ReadDir(".")
	if err != nil {
		panic("stdlib: " + err.Error())
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".rei") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	mods := make([]Module, 0, len(names))
	for _, fname := range names {
		src, err := srcFS.ReadFile(fname)
		if err != nil {
			panic("stdlib: " + err.Error())
		}
		m, bag := parser.Parse(string(src))
		if bag.HasErrors() {
			panic("stdlib: parse error in " + fname)
		}
		mods = append(mods, Module{Name: strings.TrimSuffix(fname, ".rei"), AST: m})
	}
	return mods
}
