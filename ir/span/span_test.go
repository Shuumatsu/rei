package span

import "testing"

// TestPosString checks the line:col rendering.
func TestPosString(t *testing.T) {
	cases := []struct {
		pos  Pos
		want string
	}{
		{Pos{Offset: 0, Line: 1, Col: 1}, "1:1"},
		{Pos{Offset: 42, Line: 3, Col: 17}, "3:17"},
		{Pos{Offset: 100, Line: 10, Col: 1}, "10:1"},
	}
	for _, tc := range cases {
		if got := tc.pos.String(); got != tc.want {
			t.Errorf("Pos%+v.String() = %q, want %q", tc.pos, got, tc.want)
		}
	}
}

// TestPosOrderingByOffset documents that Offset is the canonical span unit used
// for ordering: an earlier token has a smaller Offset.
func TestPosOrderingByOffset(t *testing.T) {
	a := Pos{Offset: 5, Line: 1, Col: 6}
	b := Pos{Offset: 12, Line: 2, Col: 3}
	if a.Offset >= b.Offset {
		t.Errorf("expected a (%v) to precede b (%v) by Offset", a, b)
	}
	// Same offset compares equal regardless of line/col bookkeeping.
	c := Pos{Offset: 5, Line: 99, Col: 99}
	if a.Offset != c.Offset {
		t.Errorf("equal-offset positions must compare equal by Offset")
	}
}
