package typecheck

import "sort"

// sortedMapKeys returns a map's keys in sorted order — the single helper every
// deterministic traversal uses, so iteration order is never a source of churn.
func sortedMapKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
