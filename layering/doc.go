// Package layering holds the repository's dependency graph, written down once and
// asserted. It has no code of its own: what it contains is a table and the tests
// that hold the tree to it.
//
// The repository is seven Go modules, and the split is a claim about what depends
// on what:
//
//	surface    the surface language, what the user wrote   (docs/spec/SURFACE_IR.md)
//	types      the type language                           (docs/spec/CORE_IR.md §2)
//	core       the core language, over types               (docs/spec/CORE_IR.md)
//	iface      a module's published interface, over types  (docs/spec/MODULES.md §8)
//	compiler   the phases that produce and consume all four, plus the driver
//	cli        the rei binary
//	lsp        the language server
//
// surface and types are leaves: their go.mod has no require and their packages
// import nothing but the standard library. core and iface each depend on types and
// on nothing else. No language names a phase, and no language names another
// language — the transform between two of them is a phase's business.
//
// This lives in its own module because it is an assertion about the repository
// rather than about any member of it, and because a module whose only job is to
// read files needs to depend on nothing it reads.
//
// A Go workspace resolves a cross-module import without a require line, so the
// module boundaries above state the graph and this package is what enforces it.
//
// Run it with -count=1, as the Taskfile does. These tests read the other modules
// instead of importing them, so this module's own sources are unchanged when the
// graph changes and `go test` would serve a cached pass over a tree that no longer
// satisfies the table.
package layering
