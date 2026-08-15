package server

import (
	"context"

	"go.lsp.dev/protocol"
	"rei.dev/ir/surface"
	"rei.dev/ir/token"
	"rei.dev/lsp/internal/workspace"
)

func posToProtocol(text string, pos token.Pos) protocol.Position {
	line := uint32(0)
	if pos.Line > 0 {
		line = uint32(pos.Line - 1)
	}
	return protocol.Position{Line: line, Character: utf16Col(text, pos)}
}

func (s *Server) documentSymbol(ctx context.Context, doc *workspace.Document) ([]protocol.DocumentSymbol, error) {
	if doc.Module == nil {
		return nil, nil
	}

	var symbols []protocol.DocumentSymbol

	for _, decl := range doc.Module.Decls {
		start, end := decl.Span()
		rng := protocol.Range{
			Start: posToProtocol(doc.Text, start),
			End:   posToProtocol(doc.Text, end),
		}

		switch d := decl.(type) {
		case *surface.FnDecl:
			symbols = append(symbols, protocol.DocumentSymbol{
				Name:           d.Name,
				Kind:           protocol.SymbolKindFunction,
				Range:          rng,
				SelectionRange: rng,
			})
		case *surface.TypeDecl:
			symbols = append(symbols, protocol.DocumentSymbol{
				Name:           d.Name,
				Kind:           protocol.SymbolKindStruct,
				Range:          rng,
				SelectionRange: rng,
			})
		case *surface.UsingDecl:
			symbols = append(symbols, protocol.DocumentSymbol{
				Name:           d.Name,
				Kind:           protocol.SymbolKindClass,
				Range:          rng,
				SelectionRange: rng,
			})
		case *surface.InterfaceDecl:
			symbols = append(symbols, protocol.DocumentSymbol{
				Name:           d.Name,
				Kind:           protocol.SymbolKindInterface,
				Range:          rng,
				SelectionRange: rng,
			})
		case *surface.ImplDecl:
			if d.Type == nil || d.Type.Name == "" {
				break // parser recovery can leave an impl with no type name; skip it
			}
			sym := protocol.DocumentSymbol{
				Name:           "impl " + d.Type.Name,
				Kind:           protocol.SymbolKindObject,
				Range:          rng,
				SelectionRange: rng,
			}
			for _, m := range d.Methods {
				ms, me := m.Span()
				mrng := protocol.Range{
					Start: posToProtocol(doc.Text, ms),
					End:   posToProtocol(doc.Text, me),
				}
				sym.Children = append(sym.Children, protocol.DocumentSymbol{
					Name:           m.Name,
					Kind:           protocol.SymbolKindMethod,
					Range:          mrng,
					SelectionRange: mrng,
				})
			}
			symbols = append(symbols, sym)
		}
	}

	return symbols, nil
}
