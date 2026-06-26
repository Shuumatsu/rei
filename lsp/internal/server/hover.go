package server

import (
	"context"
	"fmt"

	"go.lsp.dev/protocol"

	"rei.dev/lsp/internal/workspace"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	types "rei.dev/typesys"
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
	var best ast.Expr
	var bestLen int
	var bestType types.Type
	for expr, typ := range doc.Info.Types {
		start, end := expr.Span()
		if start.Offset != tok.Pos.Offset || offset >= end.Offset {
			continue
		}
		if length := end.Offset - start.Offset; best == nil || length < bestLen {
			best = expr
			bestLen = length
			bestType = typ
		}
	}
	if best == nil || bestType == nil {
		return nil, nil
	}

	msg := fmt.Sprintf("```rei\n%s\n```", types.Force(bestType).String())
	return &protocol.Hover{
		Contents: &protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: msg,
		},
	}, nil
}
