package iface

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// The S-expression data model the `.d.rei` encoding is written in (PROTOCOL.md):
// builders, renderer, a total reader, and guarded destructuring. Nothing here panics
// — malformed input is an error — so the loader is total over arbitrary bytes.

type sexpr interface{ isSexpr() }

type sexprAtom struct{ text string }
type sexprList struct{ items []sexpr }

func (*sexprAtom) isSexpr() {}
func (*sexprList) isSexpr() {}

// sa builds a bare atom; sq builds a quoted-string atom; sl builds a list.
func sa(text string) *sexprAtom    { return &sexprAtom{text: text} }
func sq(text string) *sexprAtom    { return &sexprAtom{text: strconv.Quote(text)} }
func sl(items ...sexpr) *sexprList { return &sexprList{items: items} }

func render(s sexpr) string {
	switch s := s.(type) {
	case *sexprAtom:
		return s.text
	case *sexprList:
		parts := make([]string, len(s.items))
		for i, it := range s.items {
			parts[i] = render(it)
		}
		return "(" + strings.Join(parts, " ") + ")"
	default:
		return ""
	}
}

// parseForms reads every top-level form from text. It is whitespace-tolerant and
// skips `;`-to-end-of-line comments, so a `.d.rei` may be reformatted or annotated
// without breaking.
func parseForms(text string) ([]sexpr, error) {
	r := &reader{s: text}
	var forms []sexpr
	for {
		r.skip()
		if r.eof() {
			return forms, nil
		}
		f, err := r.form()
		if err != nil {
			return nil, err
		}
		forms = append(forms, f)
	}
}

type reader struct {
	s string
	i int
}

func (r *reader) eof() bool { return r.i >= len(r.s) }

func (r *reader) skip() {
	for !r.eof() {
		switch c := r.s[r.i]; c {
		case ' ', '\t', '\n', '\r':
			r.i++
		case ';':
			for !r.eof() && r.s[r.i] != '\n' {
				r.i++
			}
		default:
			return
		}
	}
}

func (r *reader) form() (sexpr, error) {
	if r.eof() {
		return nil, fmt.Errorf(".d.rei: unexpected end of input")
	}
	switch c := r.s[r.i]; c {
	case '(':
		r.i++
		l := &sexprList{}
		for {
			r.skip()
			if r.eof() {
				return nil, fmt.Errorf(".d.rei: unterminated list")
			}
			if r.s[r.i] == ')' {
				r.i++
				return l, nil
			}
			it, err := r.form()
			if err != nil {
				return nil, err
			}
			l.items = append(l.items, it)
		}
	case ')':
		return nil, fmt.Errorf(".d.rei: unexpected ')'")
	case '"':
		return r.str()
	default:
		return r.atom(), nil
	}
}

func (r *reader) str() (sexpr, error) {
	j := r.i + 1
	for j < len(r.s) {
		if r.s[j] == '\\' { // an escaped character is part of the string
			j += 2
			continue
		}
		if r.s[j] == '"' {
			break
		}
		j++
	}
	if j >= len(r.s) {
		return nil, fmt.Errorf(".d.rei: unterminated string")
	}
	tok := r.s[r.i : j+1]
	r.i = j + 1
	return &sexprAtom{text: tok}, nil
}

func (r *reader) atom() *sexprAtom {
	j := r.i
	for j < len(r.s) {
		switch r.s[j] {
		case ' ', '\t', '\n', '\r', '(', ')':
			tok := r.s[r.i:j]
			r.i = j
			return &sexprAtom{text: tok}
		}
		j++
	}
	tok := r.s[r.i:]
	r.i = j
	return &sexprAtom{text: tok}
}

// --- guarded destructuring ---

func asList(s sexpr) (*sexprList, error) {
	if l, ok := s.(*sexprList); ok {
		return l, nil
	}
	return nil, fmt.Errorf(".d.rei: expected a list, got %q", render(s))
}

func asAtomText(s sexpr) (string, error) {
	if a, ok := s.(*sexprAtom); ok {
		return a.text, nil
	}
	return "", fmt.Errorf(".d.rei: expected an atom, got %q", render(s))
}

func (l *sexprList) at(i int) (sexpr, error) {
	if i < 0 || i >= len(l.items) {
		return nil, fmt.Errorf(".d.rei: form %q is missing element %d", render(l), i)
	}
	return l.items[i], nil
}

func (l *sexprList) head() (string, error) {
	if len(l.items) == 0 {
		return "", fmt.Errorf(".d.rei: empty form")
	}
	return asAtomText(l.items[0])
}

// tagged returns the elements after a `(tag …)` form's leading tag atom, erroring on
// an empty list. Every decoder that skips a head tag goes through this, so a
// truncated form is a descriptive error rather than a slice-bounds panic.
func (l *sexprList) tagged() ([]sexpr, error) {
	if len(l.items) == 0 {
		return nil, fmt.Errorf(".d.rei: expected a tagged form, got %q", render(l))
	}
	return l.items[1:], nil
}

func (l *sexprList) atomAt(i int) (string, error) {
	it, err := l.at(i)
	if err != nil {
		return "", err
	}
	return asAtomText(it)
}

func (l *sexprList) listAt(i int) (*sexprList, error) {
	it, err := l.at(i)
	if err != nil {
		return nil, err
	}
	return asList(it)
}

// names extracts the atom names of a list (e.g. a parameter list).
func names(l *sexprList) ([]string, error) {
	out := make([]string, len(l.items))
	for i, it := range l.items {
		n, err := asAtomText(it)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

func unquote(s string) string {
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return s
}

// sortedMapKeys returns a map's keys in sorted order — the single helper every
// deterministic emission uses, so iteration order is never a source of churn.
func sortedMapKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
