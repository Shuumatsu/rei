// Package strlit decodes rei string literals and parses interpolation-format
// holes. It is the single source of truth for turning a lexer-validated string
// literal's source text into the string it denotes — shared by the type checker
// (format hole-count validation) and codegen (string-literal and debug-format
// emission) so the two never disagree on raw strings, escapes, or hole counting.
package strlit

import (
	"strconv"
	"strings"
)

// Decode returns the string denoted by a rei string literal's source text (quotes
// included). A raw string (r"…" / r#"…"#) takes its body verbatim; an interpreted
// string ("…") processes rei's escapes, including the Rust-style \u{HEX} code-point
// escape that Go does not understand. The lexer has already validated the literal's
// shape, so the indexing here is safe; an unrecognized escape is passed through as
// its literal character.
func Decode(lit string) string {
	if strings.HasPrefix(lit, "r") {
		hashes := 0
		for 1+hashes < len(lit) && lit[1+hashes] == '#' {
			hashes++
		}
		return lit[2+hashes : len(lit)-1-hashes] // between the opening " and its closer
	}
	return decodeEscapes(lit[1 : len(lit)-1]) // strip the surrounding quotes
}

// DecodeByte returns the byte denoted by a rei byte literal's source text (quotes
// included), and whether it denotes exactly one byte. The lexer has already checked
// that the literal holds a single character or escape (SYNTAX.md §5); a multi-byte
// character such as 'é' passes that check but does not fit a Byte, and the second
// result is what reports it.
func DecodeByte(lit string) (byte, bool) {
	if len(lit) < 2 {
		return 0, false
	}
	s := decodeEscapes(lit[1 : len(lit)-1])
	if len(s) != 1 {
		return 0, false
	}
	return s[0], true
}

// decodeEscapes processes rei's escapes over a literal's body — the text inside
// the quotes — shared by the string and byte forms so they cannot disagree.
func decodeEscapes(body string) string {
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			b.WriteByte(body[i])
			continue
		}
		i++
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '0':
			b.WriteByte(0)
		case 'u': // \u{HEX} — body[i+1] is '{', then hex digits, then '}'
			j := i + 2
			for j < len(body) && body[j] != '}' {
				j++
			}
			if cp, err := strconv.ParseInt(body[i+2:j], 16, 32); err == nil {
				b.WriteRune(rune(cp))
			}
			i = j
		default: // \\ \" \' and any other escaped char: keep the character itself
			b.WriteByte(body[i])
		}
	}
	return b.String()
}

// FormatSegments splits a format literal's source text into the literal text
// around its `{}` interpolation holes: n holes yield n+1 segments (so the hole
// count is len(FormatSegments(lit)) - 1). Escaped braces `{{` / `}}` are literal;
// a lone `{` or `}` is kept verbatim. The literal is decoded first (Decode), so
// raw strings and escapes are handled uniformly with every other string literal.
func FormatSegments(lit string) []string {
	s := Decode(lit)
	var segs []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '{':
			if i+1 < len(s) && s[i+1] == '{' {
				cur.WriteByte('{')
				i++
			} else if i+1 < len(s) && s[i+1] == '}' {
				segs = append(segs, cur.String())
				cur.Reset()
				i++
			} else {
				cur.WriteByte(c) // lone '{' kept literally
			}
		case '}':
			if i+1 < len(s) && s[i+1] == '}' {
				cur.WriteByte('}')
				i++
			} else {
				cur.WriteByte(c)
			}
		default:
			cur.WriteByte(c)
		}
	}
	return append(segs, cur.String())
}
