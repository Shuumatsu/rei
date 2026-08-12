package server

import (
	"context"
	"fmt"

	"go.lsp.dev/protocol"

	"rei.dev/compiler/base/token"
	"rei.dev/compiler/syntax/ast"
	types "rei.dev/compiler/typing/types"
	"rei.dev/lsp/internal/workspace"
)

// tokenAt returns the lexer token whose span covers byte offset, if any.
func tokenAt(toks []token.Token, offset int) (token.Token, bool) {
	for _, t := range toks {
		if offset >= t.Pos.Offset && offset < t.End.Offset {
			return t, true
		}
	}
	return token.Token{}, false
}

// hoverableKind reports whether a token kind names a value or type worth a type
// hover: identifiers, literals, and the leaf value-keywords (self/true/false).
// Keywords that head a compound expression (match/if/unsafe), operators, and
// punctuation are excluded so hover never reports a larger expression's type.
func hoverableKind(k token.Kind) bool {
	switch k {
	case token.IDENT, token.UIDENT, token.INT, token.FLOAT, token.STRING, token.BYTE,
		token.SELF, token.TRUE, token.FALSE:
		return true
	}
	return false
}

// lessHoverCandidate reports whether candidate (len,end,str) should beat the
// current best (bestLen,bestEnd,bestStr) under the total order used to pick a
// hover target: smallest span first, then smallest end offset, then the
// lexicographically smaller rendered type. The final key guarantees the result
// is independent of map iteration order.
func lessHoverCandidate(length, end int, str string, bestLen, bestEnd int, bestStr string) bool {
	if length != bestLen {
		return length < bestLen
	}
	if end != bestEnd {
		return end < bestEnd
	}
	return str < bestStr
}

func (s *Server) hover(ctx context.Context, doc *workspace.Document, pos protocol.Position) (*protocol.Hover, error) {
	if doc.Info == nil {
		return nil, nil
	}
	offset := utf16ToByteOffset(doc.Text, pos.Line, pos.Character)
	if offset < 0 {
		return nil, nil
	}
	tok, ok := tokenAt(doc.Tokens, offset)
	if !ok || !hoverableKind(tok.Kind) {
		return nil, nil
	}

	// Describe the expression that BEGINS at this token — the value the token
	// names. Anchoring to the token's start (rather than any expression that
	// merely contains the offset) keeps hover off non-expression tokens such as a
	// `let` binder, a type annotation, or a pattern name, which would otherwise
	// fall through to the enclosing block's type (e.g. reporting Unit).
	//
	// doc.Info.Types is a map, so iteration order is non-deterministic; the
	// smallest-span winner must be chosen by a TOTAL order, not "first seen wins on
	// a tie" (F10). We rank by (span length, end offset, rendered type) — the last
	// key makes the choice fully deterministic even if two distinct expressions
	// share the exact same span.
	var best ast.Expr
	var bestEnd int
	var bestLen int
	var bestStr string
	var bestType types.Type
	for expr, typ := range doc.Info.Types {
		start, end := expr.Span()
		if start.Offset != tok.Pos.Offset || offset >= end.Offset {
			continue
		}
		length := end.Offset - start.Offset
		str := types.Force(typ).String()
		if best == nil || lessHoverCandidate(length, end.Offset, str, bestLen, bestEnd, bestStr) {
			best = expr
			bestLen = length
			bestEnd = end.Offset
			bestStr = str
			bestType = typ
		}
	}
	if best == nil || bestType == nil {
		return nil, nil
	}

	msg := fmt.Sprintf("```rei\n%s\n```", bestStr)
	return &protocol.Hover{
		Contents: &protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: msg,
		},
	}, nil
}
