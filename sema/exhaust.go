package sema

import (
	"sort"
	"strconv"
	"strings"

	"rei.dev/syntax/ast"
	"rei.dev/typesys"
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

// dischargeExhaustive runs every deferred exhaustiveness check now that the
// enclosing body's unification has completed (symmetric with
// dischargeObligations), then clears the pending list back to `start`.
func (c *checker) dischargeExhaustive(start int) {
	for _, o := range c.exhaustObligs[start:] {
		c.checkExhaustive(o.e, o.st)
	}
	c.exhaustObligs = c.exhaustObligs[:start]
}

// checkExhaustive reports an error if the match's arms do not cover the scrutinee
// type. Guarded arms do not count toward coverage (STATICS.md §9.2). It is called
// from dischargeExhaustive, after the body unifies, so the scrutinee type is
// solved; if it is still an unsolved metavariable, its constructor set is unknown,
// so we cannot decide coverage — report that precisely rather than silently
// treating it as an open type (M3).
func (c *checker) checkExhaustive(e *ast.MatchExpr, st types.Type) {
	if _, unsolved := types.Force(st).(*types.Meta); unsolved {
		start, _ := e.Span()
		c.bag.Errorf(start, "cannot determine the type of the matched value; add a type annotation")
		return
	}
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
	c.checkArmUsefulness(e, st)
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

// checkArmUsefulness warns on each redundant (unreachable) match arm (TYPES §7.2,
// L1). An arm is redundant when every value it could match is already matched by
// an earlier arm — i.e. its row is NOT useful against the matrix of the rows
// before it. We reuse the same specialize/defaultMatrix/usefulness machinery as
// exhaustiveness. Guarded arms are skipped: a guard may fail at runtime, so a
// guarded arm neither shadows a later arm (it is not added to the preceding
// matrix) nor is reported as unreachable itself (it may well be reached).
func (c *checker) checkArmUsefulness(e *ast.MatchExpr, st types.Type) {
	var prior [][]pat // rows of the arms before the current one (guarded arms excluded)
	for _, arm := range e.Arms {
		if arm.Guard != nil {
			continue
		}
		rows := normalizePat(arm.Pat)
		armUseful := false
		for _, row := range rows {
			if c.useful(prior, []pat{row}, []types.Type{st}) {
				armUseful = true
			}
		}
		if !armUseful && len(rows) > 0 {
			start, _ := arm.Pat.Span()
			c.bag.Warnf(start, "unreachable match arm: every value it matches is already covered by an earlier arm")
		}
		for _, row := range rows {
			prior = append(prior, []pat{row})
		}
	}
}

// useful reports whether the query row q is useful against matrix P at column
// types colTypes — i.e. whether some value matched by q is matched by no row of P
// (Maranget's U(P, q)). It is the per-row generalization of missing (which is
// U over the all-wildcard query); the two share specialize/defaultMatrix.
func (c *checker) useful(matrix [][]pat, q []pat, colTypes []types.Type) bool {
	if len(q) == 0 {
		// Base case: the query is exhausted. It is useful iff no row remains to
		// subsume it (an empty matrix leaves the value uncovered).
		return len(matrix) == 0
	}
	head := q[0]
	if !head.wild {
		// A constructed head: specialize both the matrix and the query to that
		// constructor and recurse on the expanded columns.
		s := ctorSig{name: head.ctor, fields: c.ctorFields(colTypes[0], head)}
		// Normalize the head's sub-patterns to EXACTLY the constructor's arity so
		// the recursion's query columns stay aligned with nextCols (an arity
		// mismatch is already a type error reported elsewhere; here we only keep
		// the matrix well-formed so the checker never indexes past colTypes).
		// Too few args: pad with wildcards. Too many: drop the surplus, which
		// cannot widen the matched value set beyond the constructor's fields.
		headArgs := head.args
		switch {
		case len(headArgs) < len(s.fields):
			pad := make([]pat, len(s.fields)-len(headArgs))
			for i := range pad {
				pad[i] = pat{wild: true}
			}
			headArgs = append(append([]pat{}, headArgs...), pad...)
		case len(headArgs) > len(s.fields):
			headArgs = headArgs[:len(s.fields)]
		}
		sub := append(append([]pat{}, headArgs...), q[1:]...)
		nextCols := append(append([]types.Type{}, s.fields...), colTypes[1:]...)
		return c.useful(specialize(matrix, s), sub, nextCols)
	}
	// A wildcard head. If the column's type is finite and every constructor already
	// appears in the matrix, the wildcard is useful iff it is useful under some
	// constructor's specialization; otherwise the default matrix decides.
	sigs, finite := c.signature(colTypes[0])
	present := ctorsPresent(matrix)
	if finite && complete(sigs, present) {
		for _, s := range sigs {
			wilds := make([]pat, len(s.fields))
			for i := range wilds {
				wilds[i] = pat{wild: true}
			}
			sub := append(append([]pat{}, wilds...), q[1:]...)
			nextCols := append(append([]types.Type{}, s.fields...), colTypes[1:]...)
			if c.useful(specialize(matrix, s), sub, nextCols) {
				return true
			}
		}
		return false
	}
	return c.useful(defaultMatrix(matrix), q[1:], colTypes[1:])
}

// ctorFields returns the field types of the head constructor of `head` at column
// type t, so a constructed query head can be specialized. An unknown constructor
// (already an error) yields its query arity as wildcard-typed columns so the
// recursion stays well-formed.
func (c *checker) ctorFields(t types.Type, head pat) []types.Type {
	sigs, _ := c.signature(t)
	for _, s := range sigs {
		if s.name == head.ctor {
			return s.fields
		}
	}
	fields := make([]types.Type, len(head.args))
	for i := range fields {
		fields[i] = types.Dynamic // open type: no constructor set, side-effect-free
	}
	return fields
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
	case *ast.SlicePat:
		if p.HasRest && len(p.Elems) == 0 {
			return []pat{{wild: true}} // [..rest] matches any list
		}
		// Key the list constructor by its *shape* — fixed length, plus `+` for a
		// `..rest` tail — so distinct shapes are distinct constructors. Without this,
		// every list pattern shared one key and the usefulness check treated two
		// disjoint shapes (e.g. `[]` and `[h, ..t]`) as covering each other, falsely
		// flagging the second as unreachable. List stays an *open* type in
		// signature() (a wildcard is still required for exhaustiveness, §9.2); these
		// keys only refine reachability, so they can never introduce a false
		// unreachable, only avoid one.
		key := "[]list/" + strconv.Itoa(len(p.Elems))
		if p.HasRest {
			key += "+"
		}
		return productPat(key, p.Elems)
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
