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
	"unicode/utf8"

	"rei.dev/compiler/base/source"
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

// Diagnostic is a single problem at a source span, as byte offsets into the file
// it is rendered against. End <= Pos means no span, and the caret is a single
// column at Pos.
type Diagnostic struct {
	Pos      int
	End      int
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
func (b *Bag) Errorf(pos int, format string, args ...any) {
	b.Add(Diagnostic{Pos: pos, Severity: Error, Msg: fmt.Sprintf(format, args...)})
}

// ErrorAt reports an error spanning [pos, end).
func (b *Bag) ErrorAt(pos, end int, format string, args ...any) {
	b.Add(Diagnostic{Pos: pos, End: end, Severity: Error, Msg: fmt.Sprintf(format, args...)})
}

// Warnf reports a warning at a single position. A warning does not make a check
// fail (HasErrors stays false); it surfaces a non-fatal issue such as a dead
// match arm.
func (b *Bag) Warnf(pos int, format string, args ...any) {
	b.Add(Diagnostic{Pos: pos, Severity: Warning, Msg: fmt.Sprintf(format, args...)})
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
	line, col := 0, 0
	if f != nil {
		line, col = f.Position(d.Pos)
	}
	fmt.Fprintf(&b, "%s:%d:%d: %s: %s\n", name, line, col, d.Severity, d.Msg)

	if f != nil {
		text := f.LineText(line)
		gutter := fmt.Sprintf("%d", line)
		pad := strings.Repeat(" ", len(gutter))
		fmt.Fprintf(&b, "  %s | %s\n", gutter, text)

		// The caret prefix is built from the actual source-line prefix so it
		// lines up under the span in the terminal regardless of tabs or
		// multibyte runes: copy the leading bytes up to the span, keeping each
		// tab as a tab (so terminal tab stops match) and replacing every other
		// rune with a single space. Col is a 1-based byte column (token.go), so
		// Col-1 is the byte offset of the span within the line.
		prefix := caretPrefix(text, col-1)
		width := caretWidth(text, f, d, line, col)
		caret := prefix + strings.Repeat("^", width)
		fmt.Fprintf(&b, "  %s | %s\n", pad, caret)
	}

	for _, n := range d.Notes {
		fmt.Fprintf(&b, "  = note: %s\n", n)
	}
	return b.String()
}

// caretPrefix builds the run of leading whitespace that positions the caret
// under the span. byteCol is the byte offset of the span within line. Each tab
// in the prefix is preserved so terminal tab stops line up with the source
// line; every other rune (single- or multibyte) is replaced by exactly one
// space, so the prefix occupies the same number of display cells as the source
// prefix. A byteCol past the end of the line (e.g. EOF) is clamped to the line.
func caretPrefix(line string, byteCol int) string {
	if byteCol < 0 {
		byteCol = 0
	}
	if byteCol > len(line) {
		byteCol = len(line)
	}
	var b strings.Builder
	for _, r := range line[:byteCol] {
		if r == '\t' {
			b.WriteByte('\t')
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// caretWidth returns the number of '^' to draw, measured in runes (display
// cells) rather than bytes. A single position (no End, or End == Pos) yields 1.
// For a span on a single line the width is the rune count between the start and
// end byte columns. For a multi-line span the underline extends to the end of
// the first line, rustc-style, since a single caret cannot span lines.
func caretWidth(text string, f *source.File, d Diagnostic, line, col int) int {
	startByte := min(max(col-1, 0), len(text))

	endByte := startByte
	if d.End > d.Pos {
		endLine, endCol := f.Position(d.End)
		switch {
		case endLine == line:
			endByte = endCol - 1
		case endLine > line:
			// Multi-line span: underline from the start to end of this line.
			endByte = len(text)
		}
	}
	if endByte > len(text) {
		endByte = len(text)
	}

	w := max(utf8.RuneCountInString(text[startByte:endByte]), 1)
	return w
}

// RenderAll renders every diagnostic in the bag, sorted by source position.
func RenderAll(f *source.File, b *Bag) string {
	ds := append([]Diagnostic(nil), b.list...)
	sort.SliceStable(ds, func(i, j int) bool {
		return ds[i].Pos < ds[j].Pos
	})
	var out strings.Builder
	for _, d := range ds {
		out.WriteString(Render(f, d))
	}
	return out.String()
}
