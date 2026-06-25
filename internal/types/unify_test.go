package types

import (
	"strings"
	"testing"
)

// TestUnifyMismatchNamesActualType guards against a regression where Unify's
// structural cases shadowed `b` with a failed type assertion, so a kind mismatch
// reported a nil pointer that rendered as "<nil>" instead of the real type.
func TestUnifyMismatchNamesActualType(t *testing.T) {
	cases := []struct {
		name     string
		a, b     Type
		wantText string
	}{
		{"con-vs-tuple", Int, &Tuple{Elems: []Type{Int, Int}}, "(Int, Int)"},
		{"tuple-vs-con", &Tuple{Elems: []Type{Int, Int}}, Int, "Int"},
		{"con-vs-fn", Int, &Fn{Params: []Type{Int}, Result: Int}, "fn(Int) -> Int"},
		{"con-vs-ref", Int, &Ref{Elem: Int}, "&Int"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Unify(tc.a, tc.b)
			if err == nil {
				t.Fatalf("expected a mismatch for %s vs %s", tc.a, tc.b)
			}
			if strings.Contains(err.Error(), "<nil>") {
				t.Errorf("mismatch rendered <nil> instead of the real type: %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("mismatch should mention %q, got: %v", tc.wantText, err)
			}
		})
	}
}
