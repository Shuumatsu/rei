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

// hoverableToken reports whether the token at byte offset is one a type hover
// should describe — a name or literal. Hovering a keyword, operator, or bracket
// must NOT surface the type of the enclosing expression (e.g. the `match`
// keyword reporting the match's result type), so those return false.
func hoverableToken(toks []token.Token, offset int) bool {
	for _, t := range toks {
		if offset >= t.Pos.Offset && offset < t.End.Offset {
			switch t.Kind {
			// Names, literals, and the leaf value-keywords (self/true/false) ARE
			// expressions worth describing. Keywords that head a compound expression
			// (match/if/unsafe) are deliberately excluded so they don't report the
			// whole expression's type.
			case token.IDENT, token.UIDENT, token.INT, token.FLOAT, token.STRING, token.BYTE,
				token.SELF, token.TRUE, token.FALSE:
				return true
			default:
				return false
			}
		}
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

	// Only describe a name/literal the cursor is actually on; otherwise the
	// smallest-enclosing-expression search below leaks a larger expression's type
	// onto keywords/operators/punctuation.
	if !hoverableToken(doc.Tokens, offset) {
		return nil, nil
	}

	var best ast.Expr
	var bestLen int
	var bestType types.Type

	for expr, typ := range doc.Info.Types {
		start, end := expr.Span()
		if offset >= start.Offset && offset < end.Offset {
			length := end.Offset - start.Offset
			if best == nil || length < bestLen {
				best = expr
				bestLen = length
				bestType = typ
			}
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
