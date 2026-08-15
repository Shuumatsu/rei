// Package ir names the module that holds rei's representations. It has no code:
// the representations are its subpackages, and this file states the contract they
// are held to.
//
// A representation is a value. It can be built, held, encoded and compared without
// a compiler phase's mutable state, and the module boundary is what makes that
// checkable rather than merely intended: nothing here imports anything outside the
// standard library and this module, so no package here can name a lexer, a checker,
// a solver or a back end.
//
//	token     lexical vocabulary — kinds, positions, tokens
//	surface   the surface IR, what the user wrote      (docs/spec/SURFACE_IR.md)
//	types     the solved type language                 (docs/spec/CORE_IR.md §2)
//	core      the typed core IR, over types            (docs/spec/CORE_IR.md)
//	iface     a module's published interface, over types, with its .d.rei codec
//	          (docs/spec/MODULES.md §8)
//
// The internal graph is a forest: surface over token, core and iface over types.
// layering_test.go asserts both that graph and the closure property.
//
// The producers and consumers live in rei.dev/compiler, which this module does not
// name. A representation is the contract between two of them, so it belongs to
// neither.
package ir
