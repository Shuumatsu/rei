// Package stdlib embeds the rei standard-library source and parses it. The
// prelude (option, result) is authored in rei here, not hardcoded in Go: sema
// derives the Option/Result types and the option/result combinator schemes from
// these modules, and codegen generates their runtime from them. Keeping the
// source embedded lets the compiler stay a single self-contained binary.
package stdlib

import (
	"embed"
	"sort"
	"strings"

	"rei.dev/syntax/ast"
	"rei.dev/syntax/parser"
)

//go:embed *.rei
var srcFS embed.FS

// Module is a parsed standard-library module: its short name (the file stem, used
// as the prelude module name like "option") and its AST.
type Module struct {
	Name string
	AST  *ast.Module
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
