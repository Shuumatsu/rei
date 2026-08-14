package typecheck

import (
	"maps"
	"slices"
)

// What is left of the deep-copy layer (M2). A published definition used to be a
// checker struct shared by every consumer — the prelude via a process-wide sync.Once,
// a dependency's interface via every importer and, with the LSP, concurrently — so
// each consumer had to clone it before it could safely hold or qualify it, preserving
// parameter identity through a fresh-Var substitution as it went.
//
// A published definition is now an ir/iface value, and importing one allocates
// (iface_import.go). Privacy is therefore structural: there is no shared checker
// struct left to alias, and the fresh-Var substitution the clones existed to thread
// is the importer's interning. Only the two leaf copies survive, for the maps and
// slices an imported definition hands over directly.

// cloneCaps copies a capability set.
func cloneCaps(m map[string]bool) map[string]bool {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}

// cloneStrings copies a string slice.
func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s)
}
