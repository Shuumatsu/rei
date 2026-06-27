package types

import "testing"

// --- Force / union-find -----------------------------------------------------

// TestForceFollowsChain checks Force walks a chain of bound metas to the
// representative, and is the identity on a leaf (Con/Var/unsolved Meta).
func TestForceFollowsChain(t *testing.T) {
	m1, m2, m3 := Fresh(1), Fresh(2), Fresh(3)
	// m1 -> m2 -> m3 -> Int
	m1.bound = m2
	m2.bound = m3
	m3.bound = Int
	if got := Force(m1); got != Type(Int) {
		t.Errorf("Force(chain) = %s, want Int", got)
	}
	// Leaves are returned as-is.
	if got := Force(Int); got != Type(Int) {
		t.Errorf("Force(Int) = %s, want Int", got)
	}
	un := Fresh(9)
	if got := Force(un); got != Type(un) {
		t.Errorf("Force(unsolved) should return the meta itself")
	}
	v := &Var{Name: "a"}
	if got := Force(v); got != Type(v) {
		t.Errorf("Force(Var) should return the var itself")
	}
}

// TestUnifyMetaUnionFind checks unifying two metas links them so both Force to
// the same representative, and a later concrete binding is seen through the link.
func TestUnifyMetaUnionFind(t *testing.T) {
	m1, m2 := Fresh(1), Fresh(2)
	if err := Unify(m1, m2); err != nil {
		t.Fatalf("unify two metas: %v", err)
	}
	if err := Unify(m1, String); err != nil {
		t.Fatalf("bind representative: %v", err)
	}
	if Force(m1) != Type(String) || Force(m2) != Type(String) {
		t.Errorf("both metas should Force to String, got %s / %s", Force(m1), Force(m2))
	}
}

// --- occurs check -----------------------------------------------------------

// TestOccursCheck checks Unify rejects a binding that would create an infinite
// type (the meta occurs inside the type it would be bound to), across every
// structural constructor.
func TestOccursCheck(t *testing.T) {
	cases := []struct {
		name string
		ty   func(m *Meta) Type
	}{
		{"in-con-arg", func(m *Meta) Type { return &Con{Name: "List", Args: []Type{m}} }},
		{"in-fn-param", func(m *Meta) Type { return &Fn{Params: []Type{m}, Result: Int} }},
		{"in-fn-result", func(m *Meta) Type { return &Fn{Params: []Type{Int}, Result: m} }},
		{"in-ref", func(m *Meta) Type { return &Ref{Elem: m} }},
		{"in-tuple", func(m *Meta) Type { return &Tuple{Elems: []Type{Int, m}} }},
		{"nested", func(m *Meta) Type {
			return &Con{Name: "List", Args: []Type{&Tuple{Elems: []Type{Int, m}}}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Fresh(1)
			err := Unify(m, tc.ty(m))
			if err == nil {
				t.Fatalf("expected an occurs-check failure for %s", tc.name)
			}
			if m.bound != nil {
				t.Errorf("a rejected binding must leave the meta unbound, got %s", Force(m))
			}
		})
	}
}

// TestOccursThroughBoundMeta checks occurs follows bound metas: binding m1 into a
// structure that (via another already-bound meta) refers back to m1 is rejected.
func TestOccursThroughBoundMeta(t *testing.T) {
	m1, m2 := Fresh(1), Fresh(2)
	m2.bound = m1 // m2 forwards to m1
	// List<m2> forces to List<m1>, so binding m1 to it is infinite.
	err := Unify(m1, &Con{Name: "List", Args: []Type{m2}})
	if err == nil {
		t.Fatal("expected occurs check to see m1 through the bound m2")
	}
}

// --- Substitute (capture-avoiding instantiation) ----------------------------

// TestSubstituteReplacesVars checks Substitute swaps rigid vars per the map and
// leaves unmentioned vars and concretes untouched, producing a fresh tree.
func TestSubstituteReplacesVars(t *testing.T) {
	a, b := &Var{Name: "a"}, &Var{Name: "b"}
	fresh := Fresh(1)
	// fn(a, b) -> List<a>, substituting a -> ?1 (b stays).
	in := &Fn{Params: []Type{a, b}, Result: &Con{Name: "List", Args: []Type{a}}}
	out := Substitute(in, map[*Var]Type{a: fresh}).(*Fn)
	if out.Params[0] != Type(fresh) {
		t.Errorf("param a not substituted: %s", out.Params[0])
	}
	if out.Params[1] != Type(b) {
		t.Errorf("param b should be unchanged, got %s", out.Params[1])
	}
	res := out.Result.(*Con)
	if res.Args[0] != Type(fresh) {
		t.Errorf("result var a not substituted: %s", res.Args[0])
	}
}

// TestSubstituteDoesNotMutate checks Substitute returns a new tree and never
// mutates its input (the original still mentions the original var).
func TestSubstituteDoesNotMutate(t *testing.T) {
	a := &Var{Name: "a"}
	in := &Con{Name: "List", Args: []Type{a}}
	_ = Substitute(in, map[*Var]Type{a: Int})
	if in.Args[0] != Type(a) {
		t.Errorf("Substitute mutated its input: %s", in.Args[0])
	}
}

// TestSubstituteFollowsBoundMeta checks Substitute resolves through a bound meta
// to the representative type, applying the substitution to it.
func TestSubstituteFollowsBoundMeta(t *testing.T) {
	a := &Var{Name: "a"}
	m := Fresh(1)
	m.bound = a // m forwards to the var a
	out := Substitute(m, map[*Var]Type{a: Bool})
	if out != Type(Bool) {
		t.Errorf("Substitute through bound meta = %s, want Bool", out)
	}
}

// TestSubstituteEmptyMapIdentity checks an empty substitution is structurally the
// identity (vars and concretes pass through).
func TestSubstituteEmptyMapIdentity(t *testing.T) {
	a := &Var{Name: "a"}
	in := &Tuple{Elems: []Type{a, Int, &Ref{Mut: true, Elem: String}}}
	out := Substitute(in, map[*Var]Type{})
	if !Equal(in, out) {
		t.Errorf("empty substitution changed the type: %s -> %s", in, out)
	}
}

// TestSubstituteAllKinds checks Substitute reaches into every composite kind
// (Con args, Fn params+result, Ref elem, Tuple elems) and an unsolved Meta leaf.
func TestSubstituteAllKinds(t *testing.T) {
	a := &Var{Name: "a"}
	un := Fresh(99) // an unsolved meta passes through unchanged
	in := &Con{Name: "Box", Args: []Type{
		&Fn{Params: []Type{a, un}, Result: &Ref{Mut: true, Elem: &Tuple{Elems: []Type{a, Int}}}},
	}}
	out := Substitute(in, map[*Var]Type{a: Bool})
	// Every `a` became Bool; no rigid Var remains, and the unsolved meta survives.
	if occursVar(out, a) {
		t.Errorf("Substitute left an `a` behind: %s", out)
	}
	if !occursMeta(out, un) {
		t.Errorf("Substitute dropped the unsolved meta: %s", out)
	}
}

// TestMonotype checks the no-quantifier scheme constructor.
func TestMonotype(t *testing.T) {
	s := Monotype(Int)
	if s.Type != Type(Int) {
		t.Errorf("Monotype(Int).Type = %s, want Int", s.Type)
	}
	if len(s.Vars) != 0 {
		t.Errorf("Monotype should have no quantified vars, got %d", len(s.Vars))
	}
}

// occursVar / occursMeta report whether the given leaf appears anywhere in t.
func occursVar(t Type, v *Var) bool {
	found := false
	Map(t, func(x Type) Type {
		if x == Type(v) {
			found = true
		}
		return x
	})
	return found
}

func occursMeta(t Type, m *Meta) bool {
	found := false
	Map(t, func(x Type) Type {
		if x == Type(m) {
			found = true
		}
		return x
	})
	return found
}

// --- Map (the single structural transformer) --------------------------------

// TestMapIdentity checks Map with the identity function reproduces the type
// structurally and equal-by-Equal.
func TestMapIdentity(t *testing.T) {
	in := &Fn{
		Params: []Type{&Con{Name: "List", Args: []Type{Int}}, &Ref{Elem: String}},
		Result: &Tuple{Elems: []Type{Bool, &Var{Name: "a"}}},
	}
	out := Map(in, func(t Type) Type { return t })
	if !Equal(in, out) {
		t.Errorf("Map(identity) changed the type: %s -> %s", in, out)
	}
}

// TestMapBottomUpRewrite checks Map applies f bottom-up: a leaf rewrite (Int ->
// Float) reaches every position, and the rebuilt parent sees already-mapped
// children.
func TestMapBottomUpRewrite(t *testing.T) {
	in := &Con{Name: "List", Args: []Type{
		&Tuple{Elems: []Type{Int, &Fn{Params: []Type{Int}, Result: Int}}},
	}}
	out := Map(in, func(t Type) Type {
		if c, ok := t.(*Con); ok && c.Name == "Int" {
			return Float
		}
		return t
	})
	// Every Int became Float; no Int remains.
	if occursCon(out, "Int") {
		t.Errorf("Map left an Int behind: %s", out)
	}
	if !occursCon(out, "Float") {
		t.Errorf("Map produced no Float: %s", out)
	}
}

// TestMapFollowsBoundMeta checks Map forces a bound meta to its representative
// before mapping.
func TestMapFollowsBoundMeta(t *testing.T) {
	m := Fresh(1)
	m.bound = Int
	out := Map(m, func(t Type) Type {
		if c, ok := t.(*Con); ok && c.Name == "Int" {
			return Bool
		}
		return t
	})
	if out != Type(Bool) {
		t.Errorf("Map through bound meta = %s, want Bool", out)
	}
}

// occursCon reports whether a Con with the given name appears anywhere in t.
func occursCon(t Type, name string) bool {
	found := false
	Map(t, func(x Type) Type {
		if c, ok := x.(*Con); ok && c.Name == name {
			found = true
		}
		return x
	})
	return found
}

// --- Equal (non-mutating structural comparison) -----------------------------

// TestEqual checks structural equality and inequality across the type kinds, and
// that Equal never mutates a meta.
func TestEqual(t *testing.T) {
	a := &Var{Name: "a"}
	cases := []struct {
		name string
		x, y Type
		want bool
	}{
		{"con-same", Int, Int, true},
		{"con-diff", Int, Bool, false},
		{"con-args-same", &Con{Name: "List", Args: []Type{Int}}, &Con{Name: "List", Args: []Type{Int}}, true},
		{"con-args-diff", &Con{Name: "List", Args: []Type{Int}}, &Con{Name: "List", Args: []Type{Bool}}, false},
		{"con-arity-diff", &Con{Name: "Map", Args: []Type{Int}}, &Con{Name: "Map", Args: []Type{Int, Int}}, false},
		{"var-identity-same", a, a, true},
		{"var-identity-diff", &Var{Name: "a"}, &Var{Name: "a"}, false}, // same name, different identity
		{"fn-same", &Fn{Params: []Type{Int}, Result: Bool}, &Fn{Params: []Type{Int}, Result: Bool}, true},
		{"fn-result-diff", &Fn{Params: []Type{Int}, Result: Bool}, &Fn{Params: []Type{Int}, Result: Int}, false},
		{"fn-arity-diff", &Fn{Params: []Type{Int}, Result: Bool}, &Fn{Params: []Type{Int, Int}, Result: Bool}, false},
		{"ref-same", &Ref{Mut: true, Elem: Int}, &Ref{Mut: true, Elem: Int}, true},
		{"ref-mut-diff", &Ref{Mut: true, Elem: Int}, &Ref{Mut: false, Elem: Int}, false},
		{"tuple-same", &Tuple{Elems: []Type{Int, Bool}}, &Tuple{Elems: []Type{Int, Bool}}, true},
		{"tuple-len-diff", &Tuple{Elems: []Type{Int}}, &Tuple{Elems: []Type{Int, Bool}}, false},
		{"kind-diff", Int, &Tuple{Elems: []Type{Int, Int}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Equal(tc.x, tc.y); got != tc.want {
				t.Errorf("Equal(%s, %s) = %v, want %v", tc.x, tc.y, got, tc.want)
			}
		})
	}
}

// TestEqualMetaIdentityAndForce checks two unsolved metas compare by identity,
// and Equal sees through a bound meta to its representative without mutating it.
func TestEqualMetaIdentityAndForce(t *testing.T) {
	m1, m2 := Fresh(1), Fresh(2)
	if Equal(m1, m2) {
		t.Error("distinct unsolved metas must not be Equal")
	}
	if !Equal(m1, m1) {
		t.Error("a meta must be Equal to itself")
	}
	m2.bound = Int
	if !Equal(m2, Int) {
		t.Error("a meta bound to Int should Equal Int")
	}
	if m2.bound != Type(Int) {
		t.Error("Equal must not mutate the bound of a meta")
	}
}

// TestEqualDoesNotBindMetas guards that comparing an unsolved meta with a concrete
// type leaves the meta unsolved (Equal is non-binding, unlike Unify).
func TestEqualDoesNotBindMetas(t *testing.T) {
	m := Fresh(1)
	_ = Equal(m, Int)
	if m.bound != nil {
		t.Errorf("Equal bound the meta to %s; it must be non-mutating", Force(m))
	}
}

// --- numeric classification (used by the operator typer) --------------------

// TestIsIntegralAndFloating checks the width-set classifiers used for concrete
// numeric operator typing.
func TestIsIntegralAndFloating(t *testing.T) {
	integral := []Type{Int, Int8, Int16, Int32, Int64, Uint, Uint16, Uint32, Uint64, Byte}
	for _, ty := range integral {
		if !IsIntegral(ty) {
			t.Errorf("IsIntegral(%s) = false, want true", ty)
		}
		if IsFloating(ty) {
			t.Errorf("IsFloating(%s) = true, want false", ty)
		}
	}
	floating := []Type{Float, Float32}
	for _, ty := range floating {
		if !IsFloating(ty) {
			t.Errorf("IsFloating(%s) = false, want true", ty)
		}
		if IsIntegral(ty) {
			t.Errorf("IsIntegral(%s) = true, want false", ty)
		}
	}
	for _, ty := range []Type{String, Bool, Unit, &Con{Name: "List", Args: []Type{Int}}} {
		if IsIntegral(ty) || IsFloating(ty) {
			t.Errorf("%s should be neither integral nor floating", ty)
		}
	}
	// Through a bound meta, the classifier forces to the representative.
	m := Fresh(1)
	m.bound = Int
	if !IsIntegral(m) {
		t.Error("IsIntegral should force a bound meta to Int")
	}
}

// TestIsUnit checks the Unit predicate, including through a bound meta.
func TestIsUnit(t *testing.T) {
	if !IsUnit(Unit) {
		t.Error("IsUnit(Unit) = false")
	}
	if IsUnit(Int) {
		t.Error("IsUnit(Int) = true")
	}
	m := Fresh(1)
	m.bound = Unit
	if !IsUnit(m) {
		t.Error("IsUnit should force a bound meta to Unit")
	}
}

// --- LookupBase / base singletons -------------------------------------------

// TestLookupBase checks the base-type name table resolves the shared singletons
// and rejects unknown names.
func TestLookupBase(t *testing.T) {
	for name, want := range map[string]*Con{
		"Int": Int, "Int8": Int8, "Float": Float, "Float32": Float32,
		"String": String, "Bool": Bool, "Byte": Byte, "Unit": Unit, "Dynamic": Dynamic,
	} {
		got, ok := LookupBase(name)
		if !ok {
			t.Errorf("LookupBase(%q) not found", name)
			continue
		}
		if got != want {
			t.Errorf("LookupBase(%q) returned a different singleton", name)
		}
	}
	if _, ok := LookupBase("Nope"); ok {
		t.Error("LookupBase of an unknown name should report !ok")
	}
}

// --- String rendering -------------------------------------------------------

// TestTypeString checks the human-readable rendering of each type kind.
func TestTypeString(t *testing.T) {
	cases := []struct {
		ty   Type
		want string
	}{
		{Int, "Int"},
		{&Con{Name: "List", Args: []Type{Int}}, "List<Int>"},
		{&Con{Name: "Map", Args: []Type{String, Int}}, "Map<String, Int>"},
		{&Var{Name: "a"}, "a"},
		{&Fn{Params: []Type{Int, String}, Result: Bool}, "fn(Int, String) -> Bool"},
		{&Ref{Elem: Int}, "&Int"},
		{&Ref{Mut: true, Elem: Int}, "&mut Int"},
		{&Tuple{Elems: []Type{Int, Bool}}, "(Int, Bool)"},
	}
	for _, tc := range cases {
		if got := tc.ty.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
	// An unsolved meta renders as ?ID; a bound one shows its representative.
	if got := Fresh(7).String(); got != "?7" {
		t.Errorf("unsolved meta String() = %q, want ?7", got)
	}
	m := Fresh(8)
	m.bound = Int
	if got := m.String(); got != "Int" {
		t.Errorf("bound meta String() = %q, want Int", got)
	}
}

// --- successful unification (positive cases) --------------------------------

// TestUnifyStructuralSuccess checks unification succeeds and binds metas through
// nested structure.
func TestUnifyStructuralSuccess(t *testing.T) {
	m1, m2 := Fresh(1), Fresh(2)
	// fn(?1) -> List<?2>  unify  fn(Int) -> List<Bool>
	a := &Fn{Params: []Type{m1}, Result: &Con{Name: "List", Args: []Type{m2}}}
	b := &Fn{Params: []Type{Int}, Result: &Con{Name: "List", Args: []Type{Bool}}}
	if err := Unify(a, b); err != nil {
		t.Fatalf("structural unify failed: %v", err)
	}
	if Force(m1) != Type(Int) {
		t.Errorf("?1 = %s, want Int", Force(m1))
	}
	if Force(m2) != Type(Bool) {
		t.Errorf("?2 = %s, want Bool", Force(m2))
	}
}

// TestUnifyRigidVars checks rigid vars unify only with the identical var.
func TestUnifyRigidVars(t *testing.T) {
	a := &Var{Name: "a"}
	if err := Unify(a, a); err != nil {
		t.Errorf("a var must unify with itself: %v", err)
	}
	b := &Var{Name: "a"} // same name, distinct identity
	if err := Unify(a, b); err == nil {
		t.Error("distinct rigid vars must not unify")
	}
}
