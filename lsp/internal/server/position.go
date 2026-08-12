package server

import (
	"strings"
	"unicode/utf8"

	"rei.dev/compiler/base/token"
)

// The LSP protocol measures Position.Character and semantic-token lengths in
// UTF-16 code units by default (LSP §3.17 "Position"), while rei source
// positions (token.Pos.Col / Offset) are byte-based. These helpers bridge the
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

// utf16Col returns the 0-based LSP Character (UTF-16 code units from the start
// of the line) for a byte-based source position. token.Pos.Col is 1-based and
// counted in bytes, which is not what LSP wants on non-ASCII lines.
func utf16Col(text string, pos token.Pos) uint32 {
	lineStart := pos.Offset - (pos.Col - 1)
	end := min(pos.Offset, len(text))
	if lineStart < 0 || lineStart > end {
		return 0
	}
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
