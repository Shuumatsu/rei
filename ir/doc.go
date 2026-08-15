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
//	surface/    the surface language, what the user wrote  (docs/spec/SURFACE_IR.md)
//	core/       the core language                          (docs/spec/CORE_IR.md)
//	  types/      its type language                        (docs/spec/CORE_IR.md §2)
//	iface/      a module's published interface, with its .d.rei codec
//	            (docs/spec/MODULES.md §8)
//
// The two languages are leaves. Nothing reaches out of surface/ or out of core/,
// and there is no edge between them: a program is in one language or the other, and
// the transform between them is a phase's business. core is two Go packages only
// because a language has terms and types, Var and Tuple and Con name one of each,
// and a Go package is one namespace; ir/core/types is CORE_IR.md §2, not something
// core depends on. iface is not a language — it publishes a compiled module's
// surface, written in core's types, so it sits on core.
//
// Neither language names a token or a line number. An operator and a literal kind
// are productions of SYNTAX.md §8, and a source extent is a pair of byte offsets, so
// how a program was tokenized and how its bytes fall into lines are facts about a
// lexer and a file that reach no representation. A second front end conforms by
// producing the same nodes.
//
// The producers and consumers live in rei.dev/compiler, which this module does not
// name. A representation is the contract between two of them, so it belongs to
// neither.
package ir
