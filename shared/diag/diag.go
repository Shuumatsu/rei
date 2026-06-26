// Package diag is the cross-cutting diagnostics facility. Every compiler pass
// (lexer, parser, type checker, code generator) reports problems into a Bag, and
// the driver renders them against the source.File with a caret pointing at the
// offending span — the hand-rolled equivalent of rustc's source diagnostics
// (there is no mature Go library for this; cmd/compile hand-rolls it too).
package diag

import (
	"fmt"
	"sort"
	"strings"

	"rei.dev/shared/source"
	"rei.dev/shared/token"
)

// Severity classifies a diagnostic.
type Severity int

const (
	Error Severity = iota
	Warning
	Note
)

func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	default:
		return "note"
	}
}

// Diagnostic is a single problem at a source span. End may be the zero Pos, in
// which case the caret is a single column at Pos.
type Diagnostic struct {
	Pos      token.Pos
	End      token.Pos
	Severity Severity
	Msg      string
	Notes    []string
}

// Bag collects diagnostics in report order.
type Bag struct {
	list []Diagnostic
}

// Add appends a diagnostic.
func (b *Bag) Add(d Diagnostic) { b.list = append(b.list, d) }

// Errorf reports an error at a single position.
func (b *Bag) Errorf(pos token.Pos, format string, args ...any) {
	b.Add(Diagnostic{Pos: pos, Severity: Error, Msg: fmt.Sprintf(format, args...)})
}

// ErrorAt reports an error spanning [pos, end).
func (b *Bag) ErrorAt(pos, end token.Pos, format string, args ...any) {
	b.Add(Diagnostic{Pos: pos, End: end, Severity: Error, Msg: fmt.Sprintf(format, args...)})
}

// All returns the collected diagnostics.
func (b *Bag) All() []Diagnostic { return b.list }

// Merge appends all diagnostics from other into b.
func (b *Bag) Merge(other *Bag) {
	if other != nil {
		b.list = append(b.list, other.list...)
	}
}

// Count returns the number of diagnostics.
func (b *Bag) Count() int { return len(b.list) }

// HasErrors reports whether any diagnostic has Error severity.
func (b *Bag) HasErrors() bool {
	for _, d := range b.list {
		if d.Severity == Error {
			return true
		}
	}
	return false
}

// Render formats a single diagnostic against f, e.g.:
//
//	shape.rei:3:10: error: unexpected character '$'
//	  3 |   let x = $
//	    |           ^
//	    = note: …
func Render(f *source.File, d Diagnostic) string {
	var b strings.Builder
	name := "<input>"
	if f != nil {
		name = f.Name
	}
	fmt.Fprintf(&b, "%s:%s: %s: %s\n", name, d.Pos, d.Severity, d.Msg)

	if f != nil && d.Pos.Line >= 1 {
		line := f.LineText(d.Pos.Line)
		gutter := fmt.Sprintf("%d", d.Pos.Line)
		pad := strings.Repeat(" ", len(gutter))
		fmt.Fprintf(&b, "  %s | %s\n", gutter, line)

		width := 1
		if d.End.Line == d.Pos.Line && d.End.Col > d.Pos.Col {
			width = d.End.Col - d.Pos.Col
		}
		caret := strings.Repeat(" ", max(d.Pos.Col-1, 0)) + strings.Repeat("^", width)
		fmt.Fprintf(&b, "  %s | %s\n", pad, caret)
	}

	for _, n := range d.Notes {
		fmt.Fprintf(&b, "  = note: %s\n", n)
	}
	return b.String()
}

// RenderAll renders every diagnostic in the bag, sorted by source position.
func RenderAll(f *source.File, b *Bag) string {
	ds := append([]Diagnostic(nil), b.list...)
	sort.SliceStable(ds, func(i, j int) bool {
		return ds[i].Pos.Offset < ds[j].Pos.Offset
	})
	var out strings.Builder
	for _, d := range ds {
		out.WriteString(Render(f, d))
	}
	return out.String()
}
