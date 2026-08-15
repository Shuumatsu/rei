// Package source models a loaded .rei source file and the line table needed to
// render positions as line:col and to extract source snippets for diagnostics
// (base/diag).
//
// The line index is the only place a byte offset becomes a line and column. A
// position elsewhere in the compiler is an offset, so there is no second copy of
// this mapping to keep in step.
package source

import "sort"

// File is an in-memory source file with a precomputed line index.
type File struct {
	Name string // path as the user named it, used in diagnostics
	Src  string // the full source text (UTF-8)

	// lineStarts[i] is the byte offset at which line i+1 begins. lineStarts[0]
	// is always 0; an entry is appended after every '\n'.
	lineStarts []int
}

// New builds a File and its line index.
func New(name, src string) *File {
	f := &File{Name: name, Src: src, lineStarts: []int{0}}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			f.lineStarts = append(f.lineStarts, i+1)
		}
	}
	return f
}

// Lines reports the number of lines in the file (a trailing newline does not add
// an empty final line for the purpose of this count's typical use).
func (f *File) Lines() int { return len(f.lineStarts) }

// LineText returns the text of the given 1-based line without its line
// terminator. It returns "" for an out-of-range line.
func (f *File) LineText(line int) string {
	if line < 1 || line > len(f.lineStarts) {
		return ""
	}
	start := f.lineStarts[line-1]
	end := len(f.Src)
	if line < len(f.lineStarts) {
		end = f.lineStarts[line] - 1 // drop the '\n'
	}
	if end > start && f.Src[end-1] == '\r' {
		end-- // drop a trailing '\r' from CRLF
	}
	return f.Src[start:end]
}

// Position maps a byte offset to its 1-based line and 1-based byte column. An
// offset past the end of the file resolves against the last line.
func (f *File) Position(offset int) (line, col int) {
	if offset < 0 {
		offset = 0
	}
	i := sort.Search(len(f.lineStarts), func(i int) bool { return f.lineStarts[i] > offset }) - 1
	if i < 0 {
		i = 0
	}
	return i + 1, offset - f.lineStarts[i] + 1
}

// LineStart returns the byte offset at which a 1-based line begins, or -1 for an
// out-of-range line.
func (f *File) LineStart(line int) int {
	if line < 1 || line > len(f.lineStarts) {
		return -1
	}
	return f.lineStarts[line-1]
}
