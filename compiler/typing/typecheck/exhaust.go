package typecheck

import (
	"sort"
	"strconv"
	"strings"

	"rei.dev/compiler/typing/types"
	"rei.dev/ir/surface"
)

// Exhaustiveness checking via Maranget's usefulness algorithm (TYPING.md §9.2):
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
// type. Guarded arms do not count toward coverage (TYPING.md §9.2). It is called
// from dischargeExhaustive, after the body unifies, so the scrutinee type is
// solved; if it is still an unsolved metavariable, its constructor set is unknown,
// so we cannot decide coverage — report that precisely rather than silently
// treating it as an open type (M3).
func (c *checker) checkExhaustive(e *surface.MatchExpr, st types.Type) {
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
		for _, row := range c.normalizePat(arm.Pat, st) {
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
func (c *checker) checkArmUsefulness(e *surface.MatchExpr, st types.Type) {
	var prior [][]pat // rows of the arms before the current one (guarded arms excluded)
	for _, arm := range e.Arms {
		if arm.Guard != nil {
			continue
		}
		rows := c.normalizePat(arm.Pat, st)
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
		if rec, ok := c.records[t.Name]; ok {
			// A record is a finite single-constructor product type (like a tuple), so
			// its fields enter the usefulness matrix and a record match is exhaustive
			// iff its fields cover their types.
			sub := paramSubVars(rec.params, t.Args)
			fields := make([]types.Type, len(rec.fields))
			for i, f := range rec.fields {
				fields[i] = types.Substitute(f.typ, sub)
			}
			return []ctorSig{{name: recordCtor, fields: fields}}, true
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
// expanding or-patterns (including nested ones) into the cartesian product. It is
// TYPE-AWARE: the column type t lets record and record-form-variant patterns align
// their field sub-patterns to the declared field order (omitted/punned fields → a
// wildcard), so their refutable sub-patterns enter the usefulness matrix — without
// it, a record pattern would collapse to a bare wildcard and a non-exhaustive
// record match would be silently accepted (then panic at runtime).
func (c *checker) normalizePat(p surface.Pattern, t types.Type) []pat {
	switch p := p.(type) {
	case *surface.WildcardPat, *surface.BindPat:
		return []pat{{wild: true}}
	case *surface.AsPat:
		return c.normalizePat(p.Pat, t)
	case *surface.LitPat:
		return []pat{{ctor: p.Lit}}
	case *surface.OrPat:
		var out []pat
		for _, alt := range p.Alts {
			out = append(out, c.normalizePat(alt, t)...)
		}
		return out
	case *surface.TuplePat:
		return productPat("()", c.subAlts(p.Elems, tupleElemTypes(t, len(p.Elems))))
	case *surface.ConPat:
		return c.conPat(p, t)
	case *surface.RecordPat:
		return c.recordPat(p, t)
	case *surface.SlicePat:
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
		return productPat(key, c.subAlts(p.Elems, sliceElemTypes(t, len(p.Elems))))
	default:
		return []pat{{wild: true}}
	}
}

// conPat normalizes a constructor pattern, aligning a record-form variant's field
// sub-patterns to the variant's declared field order.
func (c *checker) conPat(p *surface.ConPat, t types.Type) []pat {
	vd, sub := c.variantOf(t, p.Con.Name)
	if vd == nil {
		return productPat(p.Con.Name, c.subAlts(p.Args, nil)) // unknown ctor (already an error)
	}
	fieldTypes := make([]types.Type, len(vd.fields))
	for i, f := range vd.fields {
		fieldTypes[i] = types.Substitute(f, sub)
	}
	if len(p.Fields) > 0 { // record-form `.C { f: p, … }`: align by field name
		return productPat(p.Con.Name, c.fieldAlts(p.Fields, vd.fieldNames, fieldTypes))
	}
	return productPat(p.Con.Name, c.subAlts(p.Args, fieldTypes))
}

// recordPat normalizes a record pattern, aligning its field sub-patterns to the
// record type's declared field order (a single-constructor product type).
func (c *checker) recordPat(p *surface.RecordPat, t types.Type) []pat {
	rec, sub, ok := c.recordDefOf(t)
	if !ok {
		return []pat{{wild: true}}
	}
	names := make([]string, len(rec.fields))
	fieldTypes := make([]types.Type, len(rec.fields))
	for i, f := range rec.fields {
		names[i] = f.name
		fieldTypes[i] = types.Substitute(f.typ, sub)
	}
	return productPat(recordCtor, c.fieldAlts(p.Fields, names, fieldTypes))
}

// recordCtor is the single-constructor key for a record product type (records have
// exactly one shape, so the specific key only needs to agree with signature()).
const recordCtor = "{}"

// fieldAlts aligns record-form field patterns to the declared field order,
// producing one sub-alternative set per declared field (an omitted or punned field
// is a wildcard), each normalized at the field's type.
func (c *checker) fieldAlts(fields []*surface.FieldPat, names []string, fieldTypes []types.Type) [][]pat {
	byName := map[string]*surface.FieldPat{}
	for _, f := range fields {
		byName[f.Name] = f
	}
	out := make([][]pat, len(names))
	for i, n := range names {
		ft := types.Type(types.Dynamic)
		if i < len(fieldTypes) {
			ft = fieldTypes[i]
		}
		if f, ok := byName[n]; ok && f.Pat != nil {
			out[i] = c.normalizePat(f.Pat, ft)
		} else {
			out[i] = []pat{{wild: true}} // omitted or punned `{ name }`
		}
	}
	return out
}

// subAlts normalizes positional sub-patterns, each at its column type (Dynamic when
// the type is unknown, which is side-effect-free for an open column).
func (c *checker) subAlts(subs []surface.Pattern, subTypes []types.Type) [][]pat {
	out := make([][]pat, len(subs))
	for i, s := range subs {
		ft := types.Type(types.Dynamic)
		if i < len(subTypes) {
			ft = subTypes[i]
		}
		out[i] = c.normalizePat(s, ft)
	}
	return out
}

// productPat builds the cartesian product of already-normalized sub-alternatives
// under a constructor key.
func productPat(ctor string, subAlts [][]pat) []pat {
	combos := [][]pat{{}}
	for _, alts := range subAlts {
		var next [][]pat
		for _, combo := range combos {
			for _, a := range alts {
				next = append(next, append(append([]pat{}, combo...), a))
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

// variantOf resolves an ADT variant by name at type t, with the parameter
// substitution for t's type arguments; (nil, nil) if t is not an ADT with it.
func (c *checker) variantOf(t types.Type, name string) (*variantDef, map[*types.Var]types.Type) {
	con, ok := types.Force(t).(*types.Con)
	if !ok {
		return nil, nil
	}
	adt, ok := c.adts[con.Name]
	if !ok {
		return nil, nil
	}
	vd, ok := adt.variant(name)
	if !ok {
		return nil, nil
	}
	return vd, paramSubVars(adt.params, con.Args)
}

// recordDefOf resolves a record definition at type t, with the parameter
// substitution for t's type arguments.
func (c *checker) recordDefOf(t types.Type) (*recordDef, map[*types.Var]types.Type, bool) {
	con, ok := types.Force(t).(*types.Con)
	if !ok {
		return nil, nil, false
	}
	rec, ok := c.records[con.Name]
	if !ok {
		return nil, nil, false
	}
	return rec, paramSubVars(rec.params, con.Args), true
}

// tupleElemTypes returns t's tuple element types, or n Dynamic columns if t is not
// a tuple of the expected arity (keeps the recursion well-formed on an error path).
func tupleElemTypes(t types.Type, n int) []types.Type {
	if tup, ok := types.Force(t).(*types.Tuple); ok && len(tup.Elems) == n {
		return tup.Elems
	}
	return dynamicCols(n)
}

// sliceElemTypes returns n columns of a Slice's element type (Dynamic if t is not a
// Slice); list patterns stay open, so precision here only refines reachability.
func sliceElemTypes(t types.Type, n int) []types.Type {
	if con, ok := types.Force(t).(*types.Con); ok && con.Name == "Slice" && len(con.Args) == 1 {
		cols := make([]types.Type, n)
		for i := range cols {
			cols[i] = con.Args[0]
		}
		return cols
	}
	return dynamicCols(n)
}

func dynamicCols(n int) []types.Type {
	cols := make([]types.Type, n)
	for i := range cols {
		cols[i] = types.Dynamic
	}
	return cols
}
