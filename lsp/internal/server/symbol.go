package server

import (
	"context"

	"go.lsp.dev/protocol"
	"rei.dev/ir/surface"
	"rei.dev/lsp/internal/workspace"
)

func (s *Server) documentSymbol(ctx context.Context, doc *workspace.Document) ([]protocol.DocumentSymbol, error) {
	if doc.Module == nil {
		return nil, nil
	}
	idx := newLineIndex(doc.Text)

	var symbols []protocol.DocumentSymbol

	for _, decl := range doc.Module.Decls {
		start, end := decl.Span()
		rng := protocol.Range{
			Start: idx.position(start),
			End:   idx.position(end),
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
					Start: idx.position(ms),
					End:   idx.position(me),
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
