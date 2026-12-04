package server

import (
	"sort"
	"strings"
	"unicode/utf8"

	"go.lsp.dev/protocol"
)

// The LSP protocol measures Position.Character and semantic-token lengths in
// UTF-16 code units by default (LSP §3.17 "Position"), while rei source
// positions are byte offsets. These helpers bridge the
// two encodings so highlighting and hover line up on non-ASCII source.

// utf16Len returns the number of UTF-16 code units in s. Runes outside the BMP
// (>= U+10000) are encoded as a surrogate pair and count as two units.
func utf16Len(s string) uint32 {
	var n uint32
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// lineIndex maps a byte offset to a 0-based LSP line. It is built once per text
// so a per-token conversion does not rescan the file.
type lineIndex struct {
	text   string
	starts []int // starts[i] is the byte offset at which 0-based line i begins
}

func newLineIndex(text string) *lineIndex {
	idx := &lineIndex{text: text, starts: []int{0}}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			idx.starts = append(idx.starts, i+1)
		}
	}
	return idx
}

// line returns the 0-based LSP line containing offset.
func (x *lineIndex) line(offset int) uint32 {
	off := min(max(offset, 0), len(x.text))
	i := sort.Search(len(x.starts), func(i int) bool { return x.starts[i] > off }) - 1
	if i < 0 {
		i = 0
	}
	return uint32(i)
}

// position converts a byte offset to an LSP position.
func (x *lineIndex) position(offset int) protocol.Position {
	return protocol.Position{Line: x.line(offset), Character: utf16Col(x.text, offset)}
}

// utf16Col returns the 0-based LSP Character (UTF-16 code units from the start
// of the line) for a byte offset into text.
func utf16Col(text string, offset int) uint32 {
	end := min(max(offset, 0), len(text))
	lineStart := strings.LastIndexByte(text[:end], '\n') + 1
	return utf16Len(text[lineStart:end])
}

// utf16ToByteOffset returns the byte offset into text of the LSP position
// (line, char), where line is 0-based and char is a count of UTF-16 code units
// from the start of that line. It returns -1 when the line is out of range; a
// char past the end of the line clamps to the line's end.
func utf16ToByteOffset(text string, line, char uint32) int {
	off := 0
	for range line {
		nl := strings.IndexByte(text[off:], '\n')
		if nl < 0 {
			return -1
		}
		off += nl + 1
	}
	var units uint32
	for off < len(text) && units < char {
		r, size := utf8.DecodeRuneInString(text[off:])
		if r == '\n' {
			break
		}
		w := uint32(1)
		if r >= 0x10000 {
			w = 2 // encoded as a UTF-16 surrogate pair
		}
		if units+w > char {
			// char points inside this character (at a low surrogate); clamp to the
			// character's start rather than advancing past it.
			break
		}
		units += w
		off += size
	}
	return off
}
