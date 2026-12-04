package server

import (
	"context"
	"testing"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"rei.dev/lsp/internal/workspace"
)

// TestCancelledContext_ShortCircuits asserts the request handlers bail with
// ctx.Err() when their context is already cancelled, which is how a superseded
// request avoids recomputing over a stale buffer (F7).
func TestCancelledContext_ShortCircuits(t *testing.T) {
	const uri = "file:///c.rei"
	const src = "fn twice(n: Int) -> Int { n + n }\n"
	ws := workspace.New()
	ws.Update(uri, src, 1)
	srv := &Server{ws: ws}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := srv.Hover(ctx, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: uri},
			Position:     protocol.Position{Line: 0, Character: 26},
		},
	}); err == nil {
		t.Error("Hover with a cancelled context should return ctx.Err()")
	}

	if _, err := srv.SemanticTokensFull(ctx, &protocol.SemanticTokensParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	}); err == nil {
		t.Error("SemanticTokensFull with a cancelled context should return ctx.Err()")
	}

	if _, err := srv.DocumentSymbol(ctx, &protocol.DocumentSymbolParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	}); err == nil {
		t.Error("DocumentSymbol with a cancelled context should return ctx.Err()")
	}
}

// TestCancelByID routes a $/cancelRequest to the canceller (cancelling the
// in-flight request's context) and defers every other method to the handler.
func TestCancelByID(t *testing.T) {
	cancelled := make(chan jsonrpc2.ID, 1)
	cancel := func(id jsonrpc2.ID) { cancelled <- id }

	// A non-cancel method must be deferred to the handler.
	got, err := cancelByID(cancel, "textDocument/hover", nil)
	if got != nil || err != jsonrpc2.ErrNotHandled {
		t.Fatalf("non-cancel = (%v, %v), want (nil, ErrNotHandled)", got, err)
	}

	// A $/cancelRequest must invoke the canceller with the named id and be handled.
	b, err := protocol.Marshal(&protocol.CancelParams{ID: protocol.Integer(42)})
	if err != nil {
		t.Fatalf("marshal cancel params: %v", err)
	}
	got, err = cancelByID(cancel, protocol.MethodCancelRequest, jsonrpc2.RawMessage(b))
	if got != nil || err != nil {
		t.Fatalf("cancel = (%v, %v), want (nil, nil)", got, err)
	}
	select {
	case id := <-cancelled:
		if n, ok := id.Number(); !ok || n != 42 {
			t.Fatalf("cancelled id = %v, want number 42", id)
		}
	default:
		t.Fatal("expected the canceller to be invoked for $/cancelRequest")
	}

	// A nil canceller must be a safe no-op (not panic).
	if got, err := cancelByID(nil, protocol.MethodCancelRequest, jsonrpc2.RawMessage(b)); got != nil || err != nil {
		t.Fatalf("nil-canceller cancel = (%v, %v), want (nil, nil)", got, err)
	}
}
