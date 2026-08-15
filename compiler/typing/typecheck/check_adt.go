package typecheck

import (
	"rei.dev/compiler/typing/types"
	"rei.dev/ir/surface"
	"rei.dev/ir/token"
)

// This file types constructors, `match`, `if`, and patterns (TYPING.md §7, §9).

// ---------------------------------------------------------------------------
// Constructors (S-Con, C-DotCon)
// ---------------------------------------------------------------------------

// adtKey is the table key for a (possibly module-qualified) type name: an
// imported rei type `mod.T` is registered under its Go package name (e.g.
// "geom.Shape"), matching how loadImports and codegen qualify it.
func (c *checker) adtKey(tn *surface.TypeName) string {
	if tn.Module != "" {
		if iface := c.reiModules[tn.Module]; iface != nil {
			return iface.GoPkgName + "." + tn.Name
		}
	}
	return tn.Name
}

// synthConstructor types a qualified `D.C(ē)` or a bare prelude constructor.
// A contextual `.C` has no synthesizable type and is an error here (it is typed
// in checking mode against an expected type).
func (c *checker) synthConstructor(e *surface.Constructor) types.Type {
	if e.Con.Leading {
		c.bag.Errorf(posOf(e), "cannot infer the type of constructor .%s; supply an expected type (e.g. an annotation)", e.Con.Name)
		return c.fresh()
	}
	if e.Con.Type == nil {
		// Bare constructors are reserved for the prelude (Some/None/Ok/Err).
		if bc, ok := bareConstructors[e.Con.Name]; ok {
			adt := c.adts[bc.adt]
			vd, _ := adt.variant(bc.variant)
			return c.constructorOrValue(e, adt, vd)
		}
		c.bag.Errorf(posOf(e), "unknown constructor %s (bare constructors are reserved for the prelude; write Type.%s)", e.Con.Name, e.Con.Name)
		return c.fresh()
	}
	adt, ok := c.adts[c.adtKey(e.Con.Type)]
	if !ok {
		c.bag.Errorf(posOf(e), "unknown type %q", e.Con.Type.Name)
		return c.fresh()
	}
	vd, ok := adt.variant(e.Con.Name)
	if !ok {
		c.bag.Errorf(posOf(e), "type %s has no variant %q", adt.name, e.Con.Name)
		return c.fresh()
	}
	return c.constructorOrValue(e, adt, vd)
}

// constructorOrValue applies a constructor, or — when a constructor that takes
// fields is named with no parentheses and no arguments — yields it as a first-class
// function value `fn(fields…) -> D<…>` (form A). `Shape.Circle` is the function,
// `Shape.Circle(2)` the application; a niladic constructor (`Color.Red`) is always
// the value itself, never a function.
func (c *checker) constructorOrValue(e *surface.Constructor, adt *adtDef, vd *variantDef) types.Type {
	if !e.HasParens && len(e.Args) == 0 && e.Fields == nil && len(vd.fields) > 0 {
		args := make([]types.Type, len(adt.params))
		sub := map[*types.Var]types.Type{}
		for i, v := range adt.params {
			m := c.fresh()
			args[i] = m
			sub[v] = m
		}
		params := make([]types.Type, len(vd.fields))
		for i, ft := range vd.fields {
			params[i] = types.Substitute(ft, sub)
		}
		c.info.Cons[e] = &ConRef{ADT: adt.name, Variant: vd.name}
		return c.record(e, &types.Fn{Params: params, Result: &types.Con{Name: adt.name, Args: args}})
	}
	return c.applyConstructor(e, adt, vd, nil)
}

// checkConstructorDot types a contextual `.C(ē)` against an expected ADT type
// (C-DotCon): the owner D is recovered from the expected type.
func (c *checker) checkConstructorDot(e *surface.Constructor, expected types.Type) {
	con, ok := types.Force(expected).(*types.Con)
	if !ok {
		c.bag.Errorf(posOf(e), "expected type %s is not an ADT, so .%s has no meaning here", expected, e.Con.Name)
		return
	}
	adt, ok := c.adts[con.Name]
	if !ok {
		c.bag.Errorf(posOf(e), "type %s is not an ADT", con.Name)
		return
	}
	vd, ok := adt.variant(e.Con.Name)
	if !ok {
		c.bag.Errorf(posOf(e), "type %s has no variant %q", adt.name, e.Con.Name)
		return
	}
	c.applyConstructor(e, adt, vd, con.Args)
}

// applyConstructor checks argument types against a variant's fields and returns
// the constructed type. instanceArgs pins the ADT's type arguments (from an
// expected type); when nil, fresh metavariables are used and solved by the args.
func (c *checker) applyConstructor(e *surface.Constructor, adt *adtDef, vd *variantDef, instanceArgs []types.Type) types.Type {
	args := instanceArgs
	sub := map[*types.Var]types.Type{}
	if args == nil {
		args = make([]types.Type, len(adt.params))
		for i, v := range adt.params {
			m := c.fresh()
			args[i] = m
			sub[v] = m
		}
	} else {
		for i, v := range adt.params {
			if i < len(args) {
				sub[v] = args[i]
			}
		}
	}
	if vd.isRecord {
		c.checkConstructorRecordFields(e, adt, vd, sub)
	} else {
		if e.Fields != nil {
			c.bag.Errorf(posOf(e), "constructor %s.%s has positional fields; construct it as %s(...)", adt.name, vd.name, vd.name)
		}
		if len(e.Args) != len(vd.fields) {
			c.bag.Errorf(posOf(e), "constructor %s.%s expects %d argument(s), found %d", adt.name, vd.name, len(vd.fields), len(e.Args))
		}
		c.checkArgs(e.Args, vd.fields, sub)
	}
	c.info.Cons[e] = &ConRef{ADT: adt.name, Variant: vd.name}
	t := &types.Con{Name: adt.name, Args: args}
	c.record(e, t)
	return t
}

// checkConstructorRecordFields checks a record-form constructor `C { f: e, … }`:
// every declared field must appear exactly once, its value (or a punned local of
// the same name) matching the field type.
func (c *checker) checkConstructorRecordFields(e *surface.Constructor, adt *adtDef, vd *variantDef, sub map[*types.Var]types.Type) {
	if e.Fields == nil {
		c.bag.Errorf(posOf(e), "constructor %s.%s is a record variant; construct it as %s { … }", adt.name, vd.name, vd.name)
		for _, a := range e.Args {
			c.synthExpr(a)
		}
		return
	}
	idx := fieldIndex(vd.fieldNames)
	seen := map[string]bool{}
	for _, fi := range e.Fields {
		i, ok := idx[fi.Name]
		if !ok {
			start, _ := fi.Span()
			c.bag.Errorf(start, "constructor %s.%s has no field %q", adt.name, vd.name, fi.Name)
			if fi.Value != nil {
				c.synthExpr(fi.Value)
			}
			continue
		}
		if seen[fi.Name] {
			start, _ := fi.Span()
			c.bag.Errorf(start, "duplicate field %q", fi.Name)
		}
		seen[fi.Name] = true
		want := types.Substitute(vd.fields[i], sub)
		if fi.Value != nil {
			c.checkExpr(fi.Value, want)
		} else if b, found := c.lookup(fi.Name); found {
			if err := types.Unify(want, b.typ); err != nil {
				start, _ := fi.Span()
				c.bag.Errorf(start, "%s", err)
			}
		} else {
			start, _ := fi.Span()
			c.bag.Errorf(start, "undefined name %q in field shorthand", fi.Name)
		}
	}
	for _, n := range vd.fieldNames {
		if !seen[n] {
			c.bag.Errorf(posOf(e), "missing field %q in %s.%s", n, adt.name, vd.name)
		}
	}
}

// ---------------------------------------------------------------------------
// if / if let (C-If; `if let` is sugar for match, TYPING.md §7)
// ---------------------------------------------------------------------------

func (c *checker) synthIf(e *surface.IfExpr) types.Type {
	rt := c.fresh()
	c.checkIf(e, rt)
	return rt
}

func (c *checker) checkIf(e *surface.IfExpr, expected types.Type) {
	if e.LetExpr != nil {
		st := c.synthExpr(e.LetExpr)
		c.pushScope()
		c.checkPattern(e.LetPat, st)
		c.checkExpr(e.Then, expected)
		c.popScope()
	} else {
		c.checkExpr(e.Cond, types.Bool)
		c.checkExpr(e.Then, expected)
	}
	switch {
	case e.Else != nil:
		c.checkExpr(e.Else, expected)
	default:
		// No else branch: the whole `if` has type Unit.
		if err := types.Unify(expected, types.Unit); err != nil {
			c.bag.Errorf(posOf(e), "`if` without `else` has type Unit, but %s was expected", expected)
		}
	}
	c.record(e, expected)
}

// ---------------------------------------------------------------------------
// match (C-Match) + exhaustiveness
// ---------------------------------------------------------------------------

func (c *checker) synthMatch(e *surface.MatchExpr) types.Type {
	rt := c.fresh()
	c.checkMatch(e, rt)
	return rt
}

func (c *checker) checkMatch(e *surface.MatchExpr, expected types.Type) {
	st := c.synthExpr(e.Scrutinee)
	for _, arm := range e.Arms {
		c.pushScope()
		c.checkPattern(arm.Pat, st)
		if arm.Guard != nil {
			c.checkExpr(arm.Guard, types.Bool)
		}
		c.checkExpr(arm.Body, expected)
		c.popScope()
	}
	// Defer exhaustiveness until the enclosing body's unification has completed, so
	// the scrutinee's type is solved to a concrete head before its constructor set is
	// consulted (M3); drained by dischargeExhaustive, symmetric with the capability
	// obligations.
	c.exhaustObligs = append(c.exhaustObligs, exhaustObligation{e: e, st: st})
	c.record(e, expected)
}

// ---------------------------------------------------------------------------
// Pattern typing (TYPING.md §9.1)
// ---------------------------------------------------------------------------

// checkPattern checks p against the scrutinee type t, binding its variables.
func (c *checker) checkPattern(p surface.Pattern, t types.Type) {
	switch p := p.(type) {
	case *surface.WildcardPat:
		// binds nothing (P-Wild)
	case *surface.BindPat:
		c.bind(p.Name, t, false) // P-Var
	case *surface.LitPat:
		if err := types.Unify(t, litPatType(p)); err != nil {
			c.bag.Errorf(posOf(p), "%s", err)
		}
	case *surface.AsPat:
		c.bind(p.Name, t, false)
		c.checkPattern(p.Pat, t)
	case *surface.OrPat:
		c.checkOrPattern(p, t)
	case *surface.TuplePat:
		c.checkTuplePattern(p, t)
	case *surface.ConPat:
		c.checkConPattern(p, t)
	case *surface.RecordPat:
		c.checkRecordPattern(p, t)
	case *surface.SlicePat:
		c.checkSlicePattern(p, t)
	default:
		c.bag.Errorf(posOf(p), "unsupported pattern")
	}
}

// checkOrPattern checks an or-pattern p₁|p₂|… against scrutinee type t, enforcing
// P-Or (TYPING.md §9.1): every alternative must bind the **same** set of names at
// the **same** types. Each alternative is checked in its own candidate scope; the
// resulting binding maps are then required to be equal as sets of (name -> type),
// unifying the types (a name present on only one side, or one whose types do not
// unify, is an error). The agreed binding set is installed into the real scope.
func (c *checker) checkOrPattern(p *surface.OrPat, t types.Type) {
	if len(p.Alts) == 0 {
		return
	}
	// agreed holds the first alternative's bindings; each later alternative is
	// checked against it. agreed is established from alternative 0.
	var agreed map[string]binding
	for i, alt := range p.Alts {
		c.pushScope()
		c.checkPattern(alt, t)
		got := c.scopes[len(c.scopes)-1]
		c.popScope()

		if i == 0 {
			agreed = got
			continue
		}
		// A name present in the agreed set but missing here (or vice versa) is an error.
		for name := range agreed {
			if _, ok := got[name]; !ok {
				c.bag.Errorf(posOf(alt), "or-pattern alternatives must bind the same variables; %q is not bound in every alternative", name)
			}
		}
		for name, b := range got {
			ab, ok := agreed[name]
			if !ok {
				c.bag.Errorf(posOf(alt), "or-pattern alternatives must bind the same variables; %q is not bound in every alternative", name)
				continue
			}
			if err := types.Unify(ab.typ, b.typ); err != nil {
				c.bag.Errorf(posOf(alt), "or-pattern binds %q at conflicting types: %s", name, err)
			}
		}
	}
	// Install the agreed binding set into the real (current) scope.
	for name, b := range agreed {
		c.bind(name, b.typ, b.mut)
	}
}

func (c *checker) checkTuplePattern(p *surface.TuplePat, t types.Type) {
	tup, ok := types.Force(t).(*types.Tuple)
	if !ok || len(tup.Elems) != len(p.Elems) {
		c.bag.Errorf(posOf(p), "tuple pattern does not match scrutinee type %s", t)
		for _, e := range p.Elems {
			c.checkPattern(e, c.fresh())
		}
		return
	}
	for i, e := range p.Elems {
		c.checkPattern(e, tup.Elems[i])
	}
}

func (c *checker) checkConPattern(p *surface.ConPat, t types.Type) {
	con, ok := types.Force(t).(*types.Con)
	if !ok {
		c.bag.Errorf(posOf(p), "constructor pattern .%s used against non-ADT type %s", p.Con.Name, t)
		return
	}
	adt, ok := c.adts[con.Name]
	if !ok {
		c.bag.Errorf(posOf(p), "type %s is not an ADT", con.Name)
		return
	}
	if p.Con.Type != nil && c.adtKey(p.Con.Type) != adt.name {
		c.bag.Errorf(posOf(p), "constructor %s.%s does not belong to %s", p.Con.Type.Name, p.Con.Name, adt.name)
	}
	vd, ok := adt.variant(p.Con.Name)
	if !ok {
		c.bag.Errorf(posOf(p), "type %s has no variant %q", adt.name, p.Con.Name)
		return
	}
	sub := paramSubVars(adt.params, con.Args)
	if vd.isRecord {
		c.checkConPatternRecordFields(p, adt, vd, sub)
	} else {
		if p.Fields != nil {
			c.bag.Errorf(posOf(p), "constructor %s.%s has positional fields; match it as .%s(...)", adt.name, vd.name, vd.name)
		}
		if len(p.Args) != len(vd.fields) {
			c.bag.Errorf(posOf(p), "constructor pattern %s expects %d field(s), found %d", vd.name, len(vd.fields), len(p.Args))
		}
		for i, sub2 := range p.Args {
			if i < len(vd.fields) {
				c.checkPattern(sub2, types.Substitute(vd.fields[i], sub))
			}
		}
	}
	c.info.Cons[p] = &ConRef{ADT: adt.name, Variant: vd.name}
}

// checkConPatternRecordFields checks a record-form constructor pattern
// `.C { f, f: p, … }`; a bare `{ f }` binds the field's value to `f`.
func (c *checker) checkConPatternRecordFields(p *surface.ConPat, adt *adtDef, vd *variantDef, sub map[*types.Var]types.Type) {
	if p.Fields == nil {
		c.bag.Errorf(posOf(p), "constructor %s.%s is a record variant; match it as .%s { … }", adt.name, vd.name, vd.name)
		for _, a := range p.Args {
			c.checkPattern(a, c.fresh())
		}
		return
	}
	c.bindFieldPats(p.Fields, vd.fieldNames, vd.fields, sub, adt.name+"."+vd.name)
}

// bindFieldPats checks record-style field sub-patterns (shared by record-variant
// and plain-record patterns): each name must be a declared field; `{ f }` punning
// binds `f` to the field value, `{ f: p }` matches p against the field type.
func (c *checker) bindFieldPats(fps []*surface.FieldPat, names []string, fieldTypes []types.Type, sub map[*types.Var]types.Type, owner string) {
	idx := fieldIndex(names)
	for _, fp := range fps {
		i, ok := idx[fp.Name]
		if !ok {
			start, _ := fp.Span()
			c.bag.Errorf(start, "%s has no field %q", owner, fp.Name)
			if fp.Pat != nil {
				c.checkPattern(fp.Pat, c.fresh())
			}
			continue
		}
		ft := types.Substitute(fieldTypes[i], sub)
		if fp.Pat != nil {
			c.checkPattern(fp.Pat, ft)
		} else {
			c.bind(fp.Name, ft, false)
		}
	}
}

// checkRecordPattern checks a plain record-destructuring pattern `{ f, f: p, … }`.
func (c *checker) checkRecordPattern(p *surface.RecordPat, t types.Type) {
	con, ok := types.Force(t).(*types.Con)
	if !ok {
		c.bag.Errorf(posOf(p), "record pattern used against non-record type %s", t)
		return
	}
	def, ok := c.records[con.Name]
	if !ok {
		c.bag.Errorf(posOf(p), "type %s is not a record", con.Name)
		return
	}
	names := make([]string, len(def.fields))
	ftypes := make([]types.Type, len(def.fields))
	for i, f := range def.fields {
		names[i], ftypes[i] = f.name, f.typ
	}
	c.bindFieldPats(p.Fields, names, ftypes, paramSubVars(def.params, con.Args), def.name)
}

func (c *checker) checkSlicePattern(p *surface.SlicePat, t types.Type) {
	elem := c.fresh()
	if err := types.Unify(t, &types.Con{Name: "Slice", Args: []types.Type{elem}}); err != nil {
		c.bag.Errorf(posOf(p), "slice pattern used against non-slice type %s", t)
	}
	for _, e := range p.Elems {
		c.checkPattern(e, elem)
	}
	if p.HasRest && p.Rest != "" {
		c.bind(p.Rest, &types.Con{Name: "Slice", Args: []types.Type{elem}}, false)
	}
}

func paramSubVars(params []*types.Var, args []types.Type) map[*types.Var]types.Type {
	sub := map[*types.Var]types.Type{}
	for i, v := range params {
		if i < len(args) {
			sub[v] = args[i]
		}
	}
	return sub
}

// fieldIndex maps each field name to its declaration position.
func fieldIndex(names []string) map[string]int {
	idx := make(map[string]int, len(names))
	for i, n := range names {
		idx[n] = i
	}
	return idx
}

func litPatType(p *surface.LitPat) types.Type {
	switch p.Kind {
	case token.INT:
		return types.Int
	case token.FLOAT:
		return types.Float
	case token.STRING:
		return types.String
	case token.BYTE:
		return types.Byte
	default:
		return types.Bool // true/false
	}
}
