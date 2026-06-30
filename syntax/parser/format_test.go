package parser

import (
	"reflect"
	"strings"
	"testing"

	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
)

// TestFormatComments checks that `rei fmt` preserves comments (leading, in-body,
// and trailing) and uses 4-space indentation, and that the result is idempotent.
func TestFormatComments(t *testing.T) {
	src := "// header doc\n" +
		"type T = A | B\n\n" +
		"fn f() -> Int {\n" +
		"  // a leading body comment\n" +
		"  let x = 1 // trailing on let\n" +
		"  match x {\n" +
		"    0 -> 0 // zero\n" +
		"    _ -> x\n" +
		"  }\n" +
		"}\n"
	mod, comments, bag := ParseWithComments(src)
	if bag.HasErrors() {
		t.Fatalf("seed did not parse:\n%v", bag.All())
	}
	out := ast.FormatWithComments(mod, comments)
	for _, want := range []string{"// header doc", "// a leading body comment", "// trailing on let", "// zero"} {
		if !strings.Contains(out, want) {
			t.Errorf("comment %q was dropped:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "\n    let x = 1") {
		t.Errorf("expected 4-space indentation:\n%s", out)
	}
	// Idempotence: formatting the output again yields the same text.
	mod2, comments2, bag2 := ParseWithComments(out)
	if bag2.HasErrors() {
		t.Fatalf("formatted output did not re-parse:\n%s\n%v", out, bag2.All())
	}
	if out2 := ast.FormatWithComments(mod2, comments2); out2 != out {
		t.Errorf("format is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", out, out2)
	}
}

// TestFormatCommentsInExpressions is the regression test for REVIEW.md Medium
// (syntax-review #6): `rei fmt` must not drop or relocate a comment that lives
// inside an expression or a single-line construct. Each case places a comment at
// an interior anchor — between record-literal fields, between sum variants,
// inside an inline block expression, and trailing an element — and asserts that
// after parse -> format the comment survives anchored to the right construct, the
// output re-parses, and formatting is idempotent.
func TestFormatCommentsInExpressions(t *testing.T) {
	cases := []struct {
		name string
		src  string
		// want is a substring the formatted output must contain, proving the
		// comment landed on (or adjacent to) the intended anchor.
		want string
	}{
		{
			name: "record literal field",
			src:  "fn f() -> Int { let p = Point { x: 1, // keep x\ny: 2 }\n0 }",
			want: "x: 1, // keep x",
		},
		{
			name: "between sum variants",
			src:  "type T = A // first variant\n| B",
			want: "| A // first variant",
		},
		{
			name: "own-line comment between sum variants",
			src:  "type T = A\n// divider\n| B",
			want: "    // divider",
		},
		{
			name: "inline block statement",
			src:  "fn f() -> Int { let z = { let a = 1 // bind a\na } z }",
			want: "let a = 1 // bind a",
		},
		{
			name: "trailing comment on list element",
			src:  "fn f() -> Int { let xs = [1, // one\n2] 0 }",
			want: "1, // one",
		},
		{
			name: "trailing comment on call argument",
			src:  "fn f() -> Int { g(1, // arg\n2) }",
			want: "1, // arg",
		},
		{
			name: "record update field",
			src:  "fn f(p: Point) -> Point { { ..p, x: 1 // new x\n} }",
			want: "x: 1, // new x",
		},
		{
			name: "match-as-value arm",
			src:  "fn f(n: Int) -> Int { let y = match n { 0 -> 0 // zero\n_ -> 1 } y }",
			want: "0 -> 0 // zero",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mod, comments, bag := ParseWithComments(tc.src)
			if bag.HasErrors() {
				t.Fatalf("seed did not parse:\n%s\n%v", tc.src, bag.All())
			}
			out := ast.FormatWithComments(mod, comments)
			if !strings.Contains(out, tc.want) {
				t.Errorf("comment not anchored as expected; want substring %q in:\n%s", tc.want, out)
			}
			// No comment was dropped: every seed comment's text reappears.
			for _, c := range comments {
				if !strings.Contains(out, c.Text) {
					t.Errorf("comment %q was dropped:\n%s", c.Text, out)
				}
			}
			// The formatted output re-parses, and the comment survives the round
			// trip (re-lexing the formatted text recovers the same comment set).
			mod2, comments2, bag2 := ParseWithComments(out)
			if bag2.HasErrors() {
				t.Fatalf("formatted output did not re-parse:\n%s\n%v", out, bag2.All())
			}
			if len(comments2) != len(comments) {
				t.Errorf("comment count changed across round trip: had %d, got %d:\n%s",
					len(comments), len(comments2), out)
			}
			// Meaning is preserved (parens/associativity unchanged) and the
			// formatting is idempotent.
			if !astEqualIgnorePos(reflect.ValueOf(mod), reflect.ValueOf(mod2)) {
				t.Errorf("round trip changed the parsed AST:\n%s", out)
			}
			if out2 := ast.FormatWithComments(mod2, comments2); out2 != out {
				t.Errorf("format is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", out, out2)
			}
		})
	}
}

// posType is token.Pos; structural AST comparison ignores it because the
// formatter changes source offsets while preserving meaning.
var posType = reflect.TypeFor[token.Pos]()

// unwrapParen strips grouping *ast.Paren wrappers (and the inner-expr value of
// an interface holding one). Parentheses are purely syntactic grouping, so two
// expressions have the same meaning iff they are equal after removing them; the
// formatter's job is to reinsert the *minimum* parens that re-parse to the same
// paren-free structure.
func unwrapParen(v reflect.Value) reflect.Value {
	for {
		x := v
		if x.Kind() == reflect.Interface && !x.IsNil() {
			x = x.Elem()
		}
		if x.Kind() == reflect.Pointer && !x.IsNil() && x.Elem().Kind() == reflect.Struct &&
			x.Type() == reflect.TypeFor[*ast.Paren]() {
			v = x.Elem().FieldByName("X")
			continue
		}
		return v
	}
}

// astEqualIgnorePos deep-compares two AST values for structural equality,
// ignoring token.Pos fields (source positions legitimately move under
// reformatting) and grouping parentheses (purely syntactic). It is the basis for
// the meaning-preservation round-trip check: text idempotence alone misses
// formatter bugs because a corrupted output can be a fixed point, whereas the
// parsed structure cannot lie about meaning.
func astEqualIgnorePos(a, b reflect.Value) bool {
	a, b = unwrapParen(a), unwrapParen(b)
	if a.Type() != b.Type() {
		return false
	}
	if a.Type() == posType {
		return true // positions are not part of meaning
	}
	switch a.Kind() {
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return astEqualIgnorePos(a.Elem(), b.Elem())
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !astEqualIgnorePos(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Slice, reflect.Array:
		if a.Kind() == reflect.Slice && (a.IsNil() || b.IsNil()) {
			if a.Len() == 0 && b.Len() == 0 {
				return true // treat nil and empty slices as equal
			}
		}
		if a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			if !astEqualIgnorePos(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		for _, k := range a.MapKeys() {
			bv := b.MapIndex(k)
			if !bv.IsValid() || !astEqualIgnorePos(a.MapIndex(k), bv) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a.Interface(), b.Interface())
	}
}

// TestFormatPreservesMeaning is the regression test for REVIEW.md Critical #5/#6:
// `rei fmt` must not change a program's meaning. Each case nests a
// lower-precedence operation inside a higher-precedence (or non-associative)
// context behind parentheses; dropping or mis-placing those parentheses yields a
// different — sometimes unparseable — program. We assert the *parsed AST* is
// preserved across parse -> format -> re-parse, which (unlike text idempotence)
// cannot be fooled by a corrupted-but-stable output.
func TestFormatPreservesMeaning(t *testing.T) {
	exprs := []string{
		"(a + b) * c",                 // #5: drop -> a + b * c == a + (b*c)
		"c * (a - b)",                 // #5: drop -> c * a - b == (c*a) - b
		"-(a * b)",                    // #5: drop -> -a * b == (-a) * b
		"!(a && b)",                   // prefix over a looser binary
		"(a || b) && c",               // looser binary inside tighter binary
		"(a |> b) + c",                // pipe (loosest) inside +
		"(if a { 1 } else { 2 }) + 3", // block-form expr as a binary operand
		"(a < b) == (c < d)",          // #6: drop -> a < b == c < d (rejected: no chaining)
		"a + b * c",                   // already-minimal: parens must NOT be added
		"(a + b) - (c + d)",           // both operands need parens under -
		"a - (b - c)",                 // right operand of left-assoc - needs parens
		"(a == b) == c",               // non-assoc: left operand needs parens
		"!(-a)",                       // nested prefix
		"&(a + b)",                    // prefix & over a binary
		"a $ b $ c",                   // $ is right-assoc: no parens added (re-nests right)
		"(a $ b) $ c",                 // left operand of right-assoc $ needs parens
		"(a $ b) + c",                 // $ (loosest) inside +: parens kept
		"f $ a + b",                   // $ looser than +: right operand needs no parens
	}
	for _, e := range exprs {
		src := "fn f() -> Int { " + e + " }"
		mod, bag := Parse(src)
		if bag.HasErrors() {
			t.Fatalf("seed did not parse: %q\n%v", src, bag.All())
		}
		out := ast.Format(mod)

		mod2, bag2 := Parse(out)
		if bag2.HasErrors() {
			t.Errorf("for %q, formatted output did not re-parse:\n%s\nerrors: %v", e, out, bag2.All())
			continue
		}
		if !astEqualIgnorePos(reflect.ValueOf(mod), reflect.ValueOf(mod2)) {
			t.Errorf("for %q, `rei fmt` changed the parsed AST (meaning not preserved):\nformatted to:\n%s", e, out)
		}
	}
}

// TestFormatRoundtrip checks that formatting is idempotent and that formatted
// output re-parses without error (so `rei fmt` is a faithful transformation).
func TestFormatRoundtrip(t *testing.T) {
	srcs := []string{
		"fn add(a: Int, b: Int) -> Int { a + b * 2 - 1 }",
		"type Shape = Circle(Float) | Rect(Float, Float)\npub fn area(s: Shape) -> Float {\n  match s {\n    .Circle(r) -> 3.14159 * r * r\n    .Rect(w, h) -> w * h\n  }\n}",
		"fn f(xs: List<Int>) -> Int { xs |> list.map(|n| n * 2) |> list.len }",
		"fn g(o: Option<Int>) -> Int { if let Some(x) = o { x } else { 0 } }",
		"type Point = { x: Int, y: Int } derive(Eq, Show)",
		"fn h() -> Int { let mut a = 1\n a += 2\n a }",
		"fn keys(m: Map<k, v>) -> Int where k: Comparable { 0 }",
	}
	for _, src := range srcs {
		mod, bag := Parse(src)
		if bag.HasErrors() {
			t.Fatalf("seed did not parse: %q\n%v", src, bag.All())
		}
		out1 := ast.Format(mod)

		mod2, bag2 := Parse(out1)
		if bag2.HasErrors() {
			t.Errorf("formatted output did not re-parse:\n%s\nerrors: %v", out1, bag2.All())
			continue
		}
		out2 := ast.Format(mod2)
		if out1 != out2 {
			t.Errorf("format is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", out1, out2)
		}
	}
}
