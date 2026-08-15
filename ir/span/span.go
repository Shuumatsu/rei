// Package span is the source extent a surface node covers (SURFACE_IR.md §2.1).
//
// The surface IR is the one positioned representation in the pipeline, because it
// is the one every diagnostic is reported against: a message names `f $ x`, not
// its expansion. A position is what the surface tree carries, not what a lexer
// happens to produce, so it is stated here rather than beside a token.
package span

import "fmt"

// Pos is a byte offset into a source file together with the 1-based line and
// column it falls on. Col is counted in bytes, which preserves the invariant
// Offset-(Col-1) == lineStart that a line table relies on (SYNTAX.md §1: UTF-8).
type Pos struct {
	Offset int
	Line   int
	Col    int
}

func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }
