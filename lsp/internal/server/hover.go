package server

import (
	"context"
	"fmt"

	"go.lsp.dev/protocol"
	"rei.dev/lsp/internal/workspace"
	"rei.dev/syntax/ast"
	types "rei.dev/typesys"
)

func (s *Server) hover(ctx context.Context, doc *workspace.Document, pos protocol.Position) (*protocol.Hover, error) {
	if doc.Info == nil {
		return nil, nil
	}

	offset := utf16ToByteOffset(doc.Text, pos.Line, pos.Character)
	if offset < 0 {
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
