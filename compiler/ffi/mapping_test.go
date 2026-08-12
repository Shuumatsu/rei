package ffi

import (
	gotypes "go/types"
	"testing"

	"rei.dev/compiler/typing/types"
)

// emptyPkg builds a bare *Package suitable for exercising the mapType/mapSignature
// helpers directly (no go/packages load required).
func emptyPkg() *Package {
	return &Package{Name: "p", Funcs: map[string]*FnSig{}, Values: map[string]*ValueSig{}, Types: map[string]*ForeignType{}}
}

// basic returns the go/types singleton for a basic kind.
func basic(k gotypes.BasicKind) gotypes.Type { return gotypes.Typ[k] }

// conName returns the rei Con name of a mapped type, or "" if it is not a Con.
func conName(t types.Type) string {
	if c, ok := t.(*types.Con); ok {
		return c.Name
	}
	return ""
}

// --- primitives (DYNAMICS §6 width set) -------------------------------------

// TestMapBasicPrimitives checks each Go basic kind maps to its exact rei width
// type (no lossy narrowing), and that rune/int32 and byte/uint8 collapse as the
// spec notes.
func TestMapBasicPrimitives(t *testing.T) {
	cases := []struct {
		kind gotypes.BasicKind
		want *types.Con
	}{
		{gotypes.Int, types.Int},
		{gotypes.Int8, types.Int8},
		{gotypes.Int16, types.Int16},
		{gotypes.Int32, types.Int32}, // also rune
		{gotypes.Int64, types.Int64},
		{gotypes.Uint, types.Uint},
		{gotypes.Uint8, types.Byte}, // also byte
		{gotypes.Uint16, types.Uint16},
		{gotypes.Uint32, types.Uint32},
		{gotypes.Uint64, types.Uint64},
		{gotypes.Float32, types.Float32},
		{gotypes.Float64, types.Float},
		{gotypes.String, types.String},
		{gotypes.Bool, types.Bool},
		// Untyped constant kinds default like Go's untyped constants.
		{gotypes.UntypedInt, types.Int},
		{gotypes.UntypedFloat, types.Float},
		{gotypes.UntypedString, types.String},
		{gotypes.UntypedBool, types.Bool},
		{gotypes.UntypedRune, types.Int32},
	}
	p := emptyPkg()
	for _, tc := range cases {
		t.Run(tc.want.Name, func(t *testing.T) {
			got := p.mapType(basic(tc.kind))
			if got != types.Type(tc.want) {
				t.Errorf("mapType(%v) = %v, want %s", tc.kind, got, tc.want.Name)
			}
		})
	}
}

// TestMapBasicUnrepresentable checks the kinds with no safe rei type map to nil.
func TestMapBasicUnrepresentable(t *testing.T) {
	for _, k := range []gotypes.BasicKind{
		gotypes.Uintptr, gotypes.Complex64, gotypes.Complex128, gotypes.UnsafePointer,
	} {
		if got := emptyPkg().mapType(basic(k)); got != nil {
			t.Errorf("mapType(%v) = %v, want nil (unrepresentable)", k, got)
		}
	}
}

// --- slices / arrays / maps -------------------------------------------------

// TestMapSliceAndArray checks []T maps to Slice<T> (zero-copy), while a Go fixed
// array [N]T is unrepresentable (a value type that copies — not interchangeable
// with []T), recursively mapping the slice element.
func TestMapSliceAndArray(t *testing.T) {
	p := emptyPkg()
	slice := gotypes.NewSlice(basic(gotypes.String))
	got := p.mapType(slice).(*types.Con)
	if got.Name != "Slice" || conName(got.Args[0]) != "String" {
		t.Errorf("[]string mapped to %s, want Slice<String>", got)
	}
	arr := gotypes.NewArray(basic(gotypes.Int), 4)
	if gotA := p.mapType(arr); gotA != nil {
		t.Errorf("[4]int mapped to %v, want nil (fixed arrays are not interchangeable with []T)", gotA)
	}
	// A slice of an unrepresentable element is itself unrepresentable.
	bad := gotypes.NewSlice(basic(gotypes.Uintptr))
	if got := p.mapType(bad); got != nil {
		t.Errorf("[]uintptr mapped to %v, want nil", got)
	}
}

// TestMapMap checks map[K]V → Map<K, V> and that an unrepresentable key or value
// makes the whole map unrepresentable.
func TestMapMap(t *testing.T) {
	p := emptyPkg()
	m := gotypes.NewMap(basic(gotypes.String), basic(gotypes.Int))
	got := p.mapType(m).(*types.Con)
	if got.Name != "Map" || conName(got.Args[0]) != "String" || conName(got.Args[1]) != "Int" {
		t.Errorf("map[string]int → %s, want Map<String, Int>", got)
	}
	badV := gotypes.NewMap(basic(gotypes.String), basic(gotypes.Uintptr))
	if p.mapType(badV) != nil {
		t.Error("map[string]uintptr should be unrepresentable")
	}
}

// TestMapNestedCollections checks recursive mapping: map[string][]int.
func TestMapNestedCollections(t *testing.T) {
	p := emptyPkg()
	m := gotypes.NewMap(basic(gotypes.String), gotypes.NewSlice(basic(gotypes.Int)))
	got := p.mapType(m).(*types.Con) // Map<String, Slice<Int>>
	if got.Name != "Map" {
		t.Fatalf("want Map, got %s", got)
	}
	inner := got.Args[1].(*types.Con)
	if inner.Name != "Slice" || conName(inner.Args[0]) != "Int" {
		t.Errorf("inner = %s, want Slice<Int>", inner)
	}
}

// --- pointers: *T, **T, []*T (DYNAMICS §6 nil-safety) -----------------------

// TestMapPointer checks *T → Option<&T> (nil → None; zero-copy reference).
func TestMapPointer(t *testing.T) {
	p := emptyPkg()
	ptr := gotypes.NewPointer(basic(gotypes.Int))
	got := p.mapType(ptr).(*types.Con) // Option<&Int>
	if got.Name != "Option" {
		t.Fatalf("*int → %s, want Option<&Int>", got)
	}
	ref, ok := got.Args[0].(*types.Ref)
	if !ok || conName(ref.Elem) != "Int" || ref.Mut {
		t.Errorf("*int inner = %s, want &Int (immutable ref)", got.Args[0])
	}
}

// TestMapDoublePointer checks **T → Option<&Option<&T>> (each pointer level is a
// distinct nilable layer).
func TestMapDoublePointer(t *testing.T) {
	p := emptyPkg()
	ptr := gotypes.NewPointer(gotypes.NewPointer(basic(gotypes.Int)))
	got := p.mapType(ptr).(*types.Con) // Option<&Option<&Int>>
	if got.Name != "Option" {
		t.Fatalf("**int → %s", got)
	}
	ref := got.Args[0].(*types.Ref)
	inner := ref.Elem.(*types.Con)
	if inner.Name != "Option" {
		t.Fatalf("**int inner = %s, want Option<&Int>", inner)
	}
	innerRef := inner.Args[0].(*types.Ref)
	if conName(innerRef.Elem) != "Int" {
		t.Errorf("**int leaf = %s, want Int", innerRef.Elem)
	}
}

// TestMapSliceOfPointer checks []*T → Slice<Option<&T>>.
func TestMapSliceOfPointer(t *testing.T) {
	p := emptyPkg()
	sl := gotypes.NewSlice(gotypes.NewPointer(basic(gotypes.String)))
	got := p.mapType(sl).(*types.Con) // Slice<Option<&String>>
	if got.Name != "Slice" {
		t.Fatalf("[]*string → %s", got)
	}
	opt := got.Args[0].(*types.Con)
	if opt.Name != "Option" {
		t.Fatalf("element = %s, want Option<&String>", opt)
	}
	ref := opt.Args[0].(*types.Ref)
	if conName(ref.Elem) != "String" {
		t.Errorf("ref elem = %s, want String", ref.Elem)
	}
}

// --- channels ---------------------------------------------------------------

// TestMapChan checks chan T / <-chan T / chan<- T all map to Chan<T>.
func TestMapChan(t *testing.T) {
	p := emptyPkg()
	for _, dir := range []gotypes.ChanDir{gotypes.SendRecv, gotypes.RecvOnly, gotypes.SendOnly} {
		ch := gotypes.NewChan(dir, basic(gotypes.Int))
		got := p.mapType(ch).(*types.Con)
		if got.Name != "Chan" || conName(got.Args[0]) != "Int" {
			t.Errorf("chan(dir=%v) int → %s, want Chan<Int>", dir, got)
		}
	}
	// Unrepresentable element.
	bad := gotypes.NewChan(gotypes.SendRecv, basic(gotypes.Uintptr))
	if p.mapType(bad) != nil {
		t.Error("chan uintptr should be unrepresentable")
	}
}

// --- any / interface{} → Dynamic --------------------------------------------

// TestMapEmptyInterfaceIsDynamic checks the empty interface (interface{} / any)
// surfaces as Dynamic, the top of the boundary.
func TestMapEmptyInterfaceIsDynamic(t *testing.T) {
	p := emptyPkg()
	iface := gotypes.NewInterfaceType(nil, nil)
	iface.Complete()
	if got := conName(p.mapType(iface)); got != "Dynamic" {
		t.Errorf("interface{} → %q, want Dynamic", got)
	}
}

// --- func types -------------------------------------------------------------

// TestMapFuncType checks a plain func(A) B surfaces as fn(A) -> B, a niladic-result
// func maps its result to Unit, and the copy-free restrictions (variadic / multi
// or error result) make it unrepresentable.
func TestMapFuncType(t *testing.T) {
	p := emptyPkg()
	// func(int) string → fn(Int) -> String
	fn := sigOf([]*gotypes.Var{v("", basic(gotypes.Int))}, []*gotypes.Var{v("", basic(gotypes.String))}, false)
	got := p.mapType(fn).(*types.Fn)
	if len(got.Params) != 1 || conName(got.Params[0]) != "Int" || conName(got.Result) != "String" {
		t.Errorf("func(int) string → %s, want fn(Int) -> String", got)
	}
	// func() → fn() -> Unit
	noRes := sigOf(nil, nil, false)
	gotU := p.mapType(noRes).(*types.Fn)
	if conName(gotU.Result) != "Unit" {
		t.Errorf("func() result = %s, want Unit", gotU.Result)
	}
	// func(int) (int, error) — multi/error result is not a copy-free func type.
	bad := sigOf([]*gotypes.Var{v("", basic(gotypes.Int))},
		[]*gotypes.Var{v("", basic(gotypes.Int)), v("", errorGoType())}, false)
	if p.mapType(bad) != nil {
		t.Error("func returning (int, error) should not surface as a fn type")
	}
}

// --- results / marshaling rows (DYNAMICS §6) --------------------------------

// TestMapResults checks the result-bundling rows: none→Unit, one→itself,
// error→Option<Error>, (T,error)→(T, Option<Error>), (A,B)→tuple.
func TestMapResults(t *testing.T) {
	p := emptyPkg()

	// () → Unit
	if got := p.mapResults(gotypes.NewTuple()); conName(got) != "Unit" {
		t.Errorf("() → %s, want Unit", got)
	}
	// (int) → Int
	if got := p.mapResults(gotypes.NewTuple(v("", basic(gotypes.Int)))); conName(got) != "Int" {
		t.Errorf("(int) → %s, want Int", got)
	}
	// (error) → Option<Error>
	gotErr := p.mapResults(gotypes.NewTuple(v("", errorGoType())))
	optErr, ok := gotErr.(*types.Con)
	if !ok || optErr.Name != "Option" || conName(optErr.Args[0]) != "Error" {
		t.Errorf("(error) → %s, want Option<Error>", gotErr)
	}
	// (int, error) → (Int, Option<Error>)  — a tuple, NOT auto-folded to Result.
	gotTE := p.mapResults(gotypes.NewTuple(v("", basic(gotypes.Int)), v("", errorGoType())))
	tup, ok := gotTE.(*types.Tuple)
	if !ok || len(tup.Elems) != 2 {
		t.Fatalf("(int, error) → %s, want a 2-tuple", gotTE)
	}
	if conName(tup.Elems[0]) != "Int" {
		t.Errorf("(int, error)[0] = %s, want Int", tup.Elems[0])
	}
	if c, ok := tup.Elems[1].(*types.Con); !ok || c.Name != "Option" || conName(c.Args[0]) != "Error" {
		t.Errorf("(int, error)[1] = %s, want Option<Error>", tup.Elems[1])
	}
	// (*int, error) → (Option<&Int>, Option<Error>) — nothing discarded.
	gotPE := p.mapResults(gotypes.NewTuple(
		v("", gotypes.NewPointer(basic(gotypes.Int))), v("", errorGoType())))
	tupP := gotPE.(*types.Tuple)
	if c := tupP.Elems[0].(*types.Con); c.Name != "Option" {
		t.Errorf("(*int, error)[0] = %s, want Option<&Int>", tupP.Elems[0])
	}
	// (int, bool) comma-ok → (Int, Bool) tuple.
	gotOK := p.mapResults(gotypes.NewTuple(v("", basic(gotypes.Int)), v("", basic(gotypes.Bool))))
	tupOK := gotOK.(*types.Tuple)
	if conName(tupOK.Elems[0]) != "Int" || conName(tupOK.Elems[1]) != "Bool" {
		t.Errorf("(int, bool) → %s, want (Int, Bool)", gotOK)
	}
	// (A, B, C) → 3-tuple.
	got3 := p.mapResults(gotypes.NewTuple(
		v("", basic(gotypes.Int)), v("", basic(gotypes.String)), v("", basic(gotypes.Bool))))
	if tup3, ok := got3.(*types.Tuple); !ok || len(tup3.Elems) != 3 {
		t.Errorf("(int, string, bool) → %s, want a 3-tuple", got3)
	}
}

// TestMapSignatureFull checks a fully representable function surfaces concrete with
// the right param/result rei types and lowercased GoName preserved.
func TestMapSignatureFull(t *testing.T) {
	p := emptyPkg()
	// func Atoi(s string) (int, error)
	fs := p.mapSignature("Atoi", sigOf(
		[]*gotypes.Var{v("s", basic(gotypes.String))},
		[]*gotypes.Var{v("", basic(gotypes.Int)), v("", errorGoType())}, false))
	if fs.Opaque != "" {
		t.Fatalf("Atoi surfaced opaque: %s", fs.Opaque)
	}
	if fs.GoName != "Atoi" {
		t.Errorf("GoName = %q, want Atoi", fs.GoName)
	}
	if len(fs.Params) != 1 || conName(fs.Params[0]) != "String" {
		t.Errorf("params = %v, want [String]", fs.Params)
	}
	tup, ok := fs.Result.(*types.Tuple)
	if !ok || conName(tup.Elems[0]) != "Int" {
		t.Errorf("result = %s, want (Int, Option<Error>)", fs.Result)
	}
}

// --- generics ---------------------------------------------------------------

// TestMapConstraint checks the supported Go constraints translate to rei bounds.
func TestMapConstraint(t *testing.T) {
	// any (empty interface) → no bound, supported.
	anyIface := gotypes.NewInterfaceType(nil, nil)
	anyIface.Complete()
	if b, ok := mapConstraint(anyIface); !ok || len(b) != 0 {
		t.Errorf("any → (%v, %v), want (no bound, supported)", b, ok)
	}
	// comparable → Comparable.
	comp := gotypes.Universe.Lookup("comparable").Type().Underlying().(*gotypes.Interface)
	if b, ok := mapConstraint(comp); !ok || len(b) != 1 || b[0].Name != "Comparable" {
		t.Errorf("comparable → (%v, %v), want [Comparable]", b, ok)
	}
}

// TestGenericFunctionSurfaces checks a Go generic function surfaces with its type
// parameters as rei vars and the body using them. Uses a real stdlib generic
// (slices.Contains[S ~[]E, E comparable]) — though its ~[]E constraint is a type
// set, so we verify it surfaces opaque-with-reason rather than being dropped.
func TestGenericFunctionSurfaces(t *testing.T) {
	pkg, err := Load("slices", ".")
	if err != nil {
		t.Skip("cannot load slices: " + err.Error())
	}
	// slices.Max[S ~[]E, E cmp.Ordered] — the ~[]E (S) constraint is a type set
	// with no rei bound, so the function is opaque-with-reason, but still present.
	fs := pkg.Funcs["max"]
	if fs == nil {
		t.Fatal("slices.Max not surfaced")
	}
	if fs.Opaque == "" {
		t.Errorf("slices.Max expected opaque-with-reason for its ~[]E constraint, got concrete")
	}
}

// TestOrderedConstraintSurfaces builds a synthetic generic signature whose single
// type parameter is constrained by cmp.Ordered and checks it maps to an Ord bound.
func TestOrderedConstraintSurfaces(t *testing.T) {
	pkg, err := Load("cmp", ".")
	if err != nil {
		t.Skip("cannot load cmp: " + err.Error())
	}
	// cmp.Compare[T cmp.Ordered](x, y T) int — Ordered → Ord bound.
	fs := pkg.Funcs["compare"]
	if fs == nil {
		t.Fatal("cmp.Compare not surfaced")
	}
	if fs.Opaque != "" {
		t.Fatalf("cmp.Compare opaque: %s", fs.Opaque)
	}
	if len(fs.Vars) != 1 {
		t.Fatalf("cmp.Compare should have 1 type var, got %d", len(fs.Vars))
	}
	bounds := fs.Bounds[fs.Vars[0]]
	if len(bounds) != 1 || bounds[0].Name != "Ord" {
		t.Errorf("cmp.Compare type-var bound = %v, want [Ord]", bounds)
	}
}

// --- named/defined types + methods (real stdlib) ----------------------------

// TestNamedTypeAndMethods loads a real package with a named struct type and method
// set, checking the type is registered nominally and its exported methods surface.
func TestNamedTypeAndMethods(t *testing.T) {
	pkg, err := Load("net/url", ".")
	if err != nil {
		t.Skip("cannot load net/url: " + err.Error())
	}
	// url.Parse(rawURL string) (*url.URL, error) — surfaces the URL named type.
	if pkg.Funcs["parse"] == nil {
		t.Fatal("url.Parse not surfaced")
	}
	ft, ok := pkg.Types["url.URL"]
	if !ok {
		t.Fatal("url.URL named type not registered")
	}
	if ft.PkgName != "url" || ft.ImportPath != "net/url" {
		t.Errorf("url.URL meta = pkg %q path %q, want url / net/url", ft.PkgName, ft.ImportPath)
	}
	// String() is an exported method on *url.URL → surfaced lowercased as "string".
	if ft.Methods["string"] == nil {
		t.Errorf("url.URL.String() method not surfaced (methods: %v)", methodNames(ft))
	}
}

// TestDefinedNumericType checks a defined numeric type (here time.Duration, a
// `type Duration int64`) surfaces as a nominal rei type distinct from Int64, with
// its methods.
func TestDefinedNumericType(t *testing.T) {
	pkg, err := Load("time", ".")
	if err != nil {
		t.Skip("cannot load time: " + err.Error())
	}
	ft, ok := pkg.Types["time.Duration"]
	if !ok {
		t.Fatal("time.Duration not registered as a nominal type")
	}
	if ft.Name != "time.Duration" {
		t.Errorf("Duration nominal name = %q", ft.Name)
	}
	// Duration has many exported methods (Seconds, String, …).
	if len(ft.Methods) == 0 {
		t.Error("time.Duration surfaced no methods")
	}
}

func methodNames(ft *ForeignType) []string {
	out := make([]string, 0, len(ft.Methods))
	for n := range ft.Methods {
		out = append(out, n)
	}
	return out
}

// --- values (consts/vars) ---------------------------------------------------

// TestValuesSurface checks an exported constant surfaces as a ValueSig with its
// rei type. math.Pi is an untyped float const → Float.
func TestValuesSurface(t *testing.T) {
	pkg, err := Load("math", ".")
	if err != nil {
		t.Skip("cannot load math: " + err.Error())
	}
	pi := pkg.Values["pi"]
	if pi == nil {
		t.Fatal("math.Pi not surfaced as a value")
	}
	if conName(pi.Type) != "Float" {
		t.Errorf("math.Pi type = %s, want Float", pi.Type)
	}
	if pi.GoName != "Pi" {
		t.Errorf("math.Pi GoName = %q, want Pi", pi.GoName)
	}
}

// --- lowerFirst -------------------------------------------------------------

// TestLowerFirst checks the leading-capital lowering used on import.
func TestLowerFirst(t *testing.T) {
	cases := map[string]string{
		"Atoi": "atoi", "Read": "read", "URL": "uRL", "X": "x", "": "",
		"already": "already", "ÅNGSTROM": "åNGSTROM",
	}
	for in, want := range cases {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

// errorGoType returns the Go builtin error interface type.
func errorGoType() gotypes.Type {
	return gotypes.Universe.Lookup("error").Type()
}
