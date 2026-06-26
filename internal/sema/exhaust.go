package sema

import (
	"sort"
	"strings"

	"rei.dev/syntax/ast"
	"rei/internal/types"
)

// Exhaustiveness checking via Maranget's usefulness algorithm (STATICS.md §9.2):
// the arm patterns are exhaustive at the scrutinee type iff the all-wildcard row
// is NOT useful against the pattern matrix. We specialize that query to a single
// predicate, missing(), which reports whether some value is matched by no row.

// pat is the normalized pattern used by the algorithm. A wildcard matches
// anything; a constructor pat has a key (variant name, literal text, "()" for a
// tuple) and sub-patterns.
type pat struct {
	wild bool
	ctor string
	args []pat
}

// ctorSig is one constructor of a finite type, with its field types.
type ctorSig struct {
	name   string
	fields []types.Type
}

// checkExhaustive reports an error if the match's arms do not cover the scrutinee
// type. Guarded arms do not count toward coverage (STATICS.md §9.2).
func (c *checker) checkExhaustive(e *ast.MatchExpr, st types.Type) {
	var matrix [][]pat
	for _, arm := range e.Arms {
		if arm.Guard != nil {
			continue
		}
		for _, row := range normalizePat(arm.Pat) {
			matrix = append(matrix, []pat{row})
		}
	}
	if c.missing([]types.Type{st}, matrix) {
		start, _ := e.Span()
		if hint := c.uncoveredHint(st, matrix); hint != "" {
			c.bag.Errorf(start, "non-exhaustive match: %s", hint)
		} else {
			c.bag.Errorf(start, "non-exhaustive match on %s: add the missing cases or a wildcard `_`", st)
		}
	}
}

// missing reports whether some value of colTypes is matched by no row of matrix
// (the usefulness of an all-wildcard query).
func (c *checker) missing(colTypes []types.Type, matrix [][]pat) bool {
	if len(colTypes) == 0 {
		return len(matrix) == 0
	}
	sigs, finite := c.signature(colTypes[0])
	present := ctorsPresent(matrix)
	if finite && complete(sigs, present) {
		for _, s := range sigs {
			sub := append(append([]types.Type{}, s.fields...), colTypes[1:]...)
			if c.missing(sub, specialize(matrix, s)) {
				return true
			}
		}
		return false
	}
	return c.missing(colTypes[1:], defaultMatrix(matrix))
}

// signature returns the complete constructor set of a type, or (nil,false) for an
// infinite/open type (numbers, strings, lists, interfaces) where a wildcard arm
// is mandatory.
func (c *checker) signature(t types.Type) ([]ctorSig, bool) {
	switch t := types.Force(t).(type) {
	case *types.Con:
		if adt, ok := c.adts[t.Name]; ok {
			sub := paramSubVars(adt.params, t.Args)
			sigs := make([]ctorSig, len(adt.variants))
			for i, v := range adt.variants {
				fields := make([]types.Type, len(v.fields))
				for j, f := range v.fields {
					fields[j] = types.Substitute(f, sub)
				}
				sigs[i] = ctorSig{name: v.name, fields: fields}
			}
			return sigs, true
		}
		if t.Name == "Bool" {
			return []ctorSig{{name: "true"}, {name: "false"}}, true
		}
		return nil, false
	case *types.Tuple:
		return []ctorSig{{name: "()", fields: t.Elems}}, true
	default:
		return nil, false
	}
}

func ctorsPresent(matrix [][]pat) map[string]bool {
	present := map[string]bool{}
	for _, row := range matrix {
		if len(row) > 0 && !row[0].wild {
			present[row[0].ctor] = true
		}
	}
	return present
}

func complete(sigs []ctorSig, present map[string]bool) bool {
	for _, s := range sigs {
		if !present[s.name] {
			return false
		}
	}
	return true
}

// specialize keeps rows whose head matches constructor s, expanding its
// sub-patterns into new leading columns; wildcard heads expand to wildcards.
func specialize(matrix [][]pat, s ctorSig) [][]pat {
	var out [][]pat
	arity := len(s.fields)
	for _, row := range matrix {
		if len(row) == 0 {
			continue // defensive: a malformed (already ill-typed) row
		}
		head := row[0]
		switch {
		case head.wild:
			wilds := make([]pat, arity)
			for i := range wilds {
				wilds[i] = pat{wild: true}
			}
			out = append(out, append(wilds, row[1:]...))
		case head.ctor == s.name:
			// Normalize the constructor's sub-patterns to its true arity; a
			// mismatch is already a type error, but we keep matrix rows uniform so
			// the usefulness recursion stays well-formed.
			sub := make([]pat, arity)
			for i := range sub {
				if i < len(head.args) {
					sub[i] = head.args[i]
				} else {
					sub[i] = pat{wild: true}
				}
			}
			out = append(out, append(sub, row[1:]...))
		}
	}
	return out
}

// defaultMatrix keeps only wildcard-headed rows, dropping their first column.
func defaultMatrix(matrix [][]pat) [][]pat {
	var out [][]pat
	for _, row := range matrix {
		if len(row) > 0 && row[0].wild {
			out = append(out, row[1:])
		}
	}
	return out
}

// uncoveredHint, for a top-level ADT or Bool scrutinee, names the constructors no
// arm covers, giving a precise message in the common case.
func (c *checker) uncoveredHint(st types.Type, matrix [][]pat) string {
	sigs, finite := c.signature(st)
	if !finite {
		return ""
	}
	present := ctorsPresent(matrix)
	var missing []string
	for _, s := range sigs {
		if !present[s.name] {
			missing = append(missing, s.name)
		}
	}
	if len(missing) == 0 {
		return "" // non-exhaustiveness is nested; fall back to the generic message
	}
	sort.Strings(missing)
	return "missing case(s): " + strings.Join(missing, ", ")
}

// normalizePat converts a surface pattern to one or more normalized rows,
// expanding or-patterns (including nested ones) into the cartesian product.
func normalizePat(p ast.Pattern) []pat {
	switch p := p.(type) {
	case *ast.WildcardPat, *ast.BindPat:
		return []pat{{wild: true}}
	case *ast.AsPat:
		return normalizePat(p.Pat)
	case *ast.LitPat:
		return []pat{{ctor: p.Lit}}
	case *ast.OrPat:
		var out []pat
		for _, alt := range p.Alts {
			out = append(out, normalizePat(alt)...)
		}
		return out
	case *ast.TuplePat:
		return productPat("()", p.Elems)
	case *ast.ConPat:
		return productPat(p.Con.Name, p.Args)
	case *ast.ListPat:
		if p.HasRest && len(p.Elems) == 0 {
			return []pat{{wild: true}} // [..rest] matches any list
		}
		return productPat("[]list", p.Elems) // open type: never completes, dropped in default
	default:
		return []pat{{wild: true}}
	}
}

// productPat builds the cartesian product of the sub-pattern alternatives under a
// constructor key.
func productPat(ctor string, subs []ast.Pattern) []pat {
	combos := [][]pat{{}}
	for _, s := range subs {
		alts := normalizePat(s)
		var next [][]pat
		for _, combo := range combos {
			for _, a := range alts {
				row := append(append([]pat{}, combo...), a)
				next = append(next, row)
			}
		}
		combos = next
	}
	out := make([]pat, len(combos))
	for i, combo := range combos {
		out[i] = pat{ctor: ctor, args: combo}
	}
	return out
}
