package server

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

// hoverValue extracts the markdown body from a decoded Hover, whose Contents is a
// HoverContents union (a *MarkupContent in our server's responses).
func hoverValue(t *testing.T, h *protocol.Hover) string {
	t.Helper()
	mc, ok := h.Contents.(*protocol.MarkupContent)
	if !ok {
		t.Fatalf("hover contents type = %T, want *MarkupContent", h.Contents)
	}
	return mc.Value
}

// lifecycleHarness drives a real JSON-RPC connection over an in-process net.Pipe:
// a server conn running the full middleware chain (cancel preempter + async +
// notification-safety + typed routing) and a client conn that issues calls and
// notifications. This is the wire-level coverage whose absence let #7/#20 ship —
// the other tests exercise handlers directly and bypass the connection.
type lifecycleHarness struct {
	t          *testing.T
	srv        *Server
	clientConn jsonrpc2.Conn
	serverConn jsonrpc2.Conn
	exitCodes  chan int
	diags      chan *protocol.PublishDiagnosticsParams
}

func newLifecycleHarness(t *testing.T) *lifecycleHarness {
	t.Helper()
	clientPipe, serverPipe := net.Pipe()

	exitCodes := make(chan int, 4)
	diags := make(chan *protocol.PublishDiagnosticsParams, 16)

	// Same construction as cmd/reilsp: a lazy preempter (installed at NewConn time)
	// whose canceller is set once the handler is built, breaking the
	// conn->client->server->handler->canceller cycle.
	preempter := &LazyCancelPreempter{}
	serverConn := jsonrpc2.NewConn(jsonrpc2.NewStream(serverPipe), jsonrpc2.WithPreempter(preempter))

	// Wire a real client so the server's diagnostics push travels the wire; the
	// client read loop below captures the textDocument/publishDiagnostics it sends.
	// A nil logger discards output (and never writes stdout).
	srv := NewServer(protocol.ClientDispatcher(serverConn), nil)
	// Inject the exit hook so "exit" is observable without terminating the test
	// binary (the real server wires os.Exit).
	srv.exitFunc = func(code int) { exitCodes <- code }

	handler, canceller := CancelHandlers(srv.Handler())
	preempter.SetCanceller(canceller)
	serverConn.Go(context.Background(), handler)

	clientConn := jsonrpc2.NewConn(jsonrpc2.NewStream(clientPipe))
	// The client conn needs a running read loop to receive call responses and the
	// server-initiated publishDiagnostics notifications, which we capture.
	clientConn.Go(context.Background(), func(_ context.Context, req *jsonrpc2.Request) (any, error) {
		if req.Method() == protocol.MethodTextDocumentPublishDiagnostics {
			var p protocol.PublishDiagnosticsParams
			if err := protocol.Unmarshal(req.Params(), &p); err == nil {
				diags <- &p
			}
			return nil, nil
		}
		return jsonrpc2.MethodNotFoundHandler(context.Background(), req)
	})

	h := &lifecycleHarness{
		t:          t,
		srv:        srv,
		clientConn: clientConn,
		serverConn: serverConn,
		exitCodes:  exitCodes,
		diags:      diags,
	}
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
	})
	return h
}

// call issues a request and waits for the response, failing the test on transport
// error. It returns the call error (which may be a JSON-RPC *Error).
func (h *lifecycleHarness) call(method string, params, result any) error {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := h.clientConn.Call(ctx, method, params, result)
	return err
}

func (h *lifecycleHarness) notify(method string, params any) {
	h.t.Helper()
	if err := h.clientConn.Notify(context.Background(), method, params); err != nil {
		h.t.Fatalf("notify %s: %v", method, err)
	}
}

// awaitDiags blocks until the server pushes a diagnostics publish for docURI and
// returns it. This synchronizes on the actual server->client EVENT rather than
// polling a wall clock: every didOpen/didChange that converges publishes exactly
// such a notification, so the test advances the moment the work is observably
// done instead of racing a deadline (deflakes the lifecycle suite). The select
// retains a generous failsafe timeout solely to fail fast on a genuine hang
// rather than block the whole `go test` run.
func (h *lifecycleHarness) awaitDiags(docURI string) *protocol.PublishDiagnosticsParams {
	h.t.Helper()
	for {
		select {
		case p := <-h.diags:
			if p.URI == uri.URI(docURI) {
				return p
			}
		case <-time.After(30 * time.Second):
			h.t.Fatalf("timed out awaiting diagnostics for %s", docURI)
			return nil
		}
	}
}

// TestLifecycle_InitializeCapabilities asserts initialize returns the
// capabilities we advertise (#20 part: a working lifecycle entry point).
func TestLifecycle_InitializeCapabilities(t *testing.T) {
	h := newLifecycleHarness(t)

	var res protocol.InitializeResult
	if err := h.call(protocol.MethodInitialize, &protocol.InitializeParams{}, &res); err != nil {
		t.Fatalf("initialize call failed: %v", err)
	}

	caps := res.Capabilities
	if b, ok := caps.HoverProvider.(protocol.Boolean); !ok || !bool(b) {
		t.Errorf("hoverProvider = %v, want Boolean(true)", caps.HoverProvider)
	}
	if b, ok := caps.DocumentSymbolProvider.(protocol.Boolean); !ok || !bool(b) {
		t.Errorf("documentSymbolProvider = %v, want Boolean(true)", caps.DocumentSymbolProvider)
	}
	sync, ok := caps.TextDocumentSync.(*protocol.TextDocumentSyncOptions)
	if !ok {
		t.Fatalf("textDocumentSync type = %T, want *TextDocumentSyncOptions", caps.TextDocumentSync)
	}
	if sync.OpenClose == nil || !*sync.OpenClose {
		t.Errorf("openClose = %v, want true", sync.OpenClose)
	}
	if sync.Change == nil || *sync.Change != protocol.TextDocumentSyncKindIncremental {
		t.Errorf("change = %v, want Incremental", sync.Change)
	}
	st, ok := caps.SemanticTokensProvider.(*protocol.SemanticTokensOptions)
	if !ok {
		t.Fatalf("semanticTokensProvider type = %T, want *SemanticTokensOptions", caps.SemanticTokensProvider)
	}
	if len(st.Legend.TokenTypes) != len(semanticTokenTypes) {
		t.Errorf("legend tokenTypes = %d, want %d", len(st.Legend.TokenTypes), len(semanticTokenTypes))
	}
}

// TestLifecycle_UnknownNotificationDoesNotKillSession is the DIRECT regression
// test for #7: an unknown/unhandled notification (textDocument/didSave, which
// VSCode sends on every save) must NOT fail the connection. A subsequent
// textDocument/hover must still be answered.
func TestLifecycle_UnknownNotificationDoesNotKillSession(t *testing.T) {
	h := newLifecycleHarness(t)

	const docURI = "file:///live.rei"
	const src = "fn twice(n: Int) -> Int { n + n }\n"

	if err := h.call(protocol.MethodInitialize, &protocol.InitializeParams{}, &protocol.InitializeResult{}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	h.notify(protocol.MethodTextDocumentDidOpen, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri.URI(docURI), LanguageID: "rei", Version: 1, Text: src},
	})

	// hover issues one textDocument/hover and returns the markup body (empty when
	// the response carries no contents).
	hover := func() string {
		var hov protocol.Hover
		err := h.call(protocol.MethodTextDocumentHover, &protocol.HoverParams{
			TextDocumentPositionParams: protocol.TextDocumentPositionParams{
				TextDocument: protocol.TextDocumentIdentifier{URI: uri.URI(docURI)},
				Position:     protocol.Position{Line: 0, Character: 26}, // the first `n` use in `{ n + n }`
			},
		}, &hov)
		if err != nil {
			t.Fatalf("hover call failed: %v", err)
		}
		if hov.Contents == nil {
			return ""
		}
		return hoverValue(t, &hov)
	}
	// didOpen is a notification dispatched concurrently with later requests
	// (AsyncHandler), so a hover issued immediately may race the workspace store.
	// didOpen publishes diagnostics synchronously in its handler, so awaiting that
	// publish EVENT proves the document is stored — a deterministic happens-before
	// for the hover with no wall-clock polling.
	h.awaitDiags(docURI)
	before := hover()

	// The notification that used to half-kill the session.
	h.notify(protocol.MethodTextDocumentDidSave, &protocol.DidSaveTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri.URI(docURI)},
	})
	// And a genuinely unknown notification, to prove the whole class is safe.
	h.notify("$/madeUpNotification", map[string]any{"x": 1})

	// Hover must STILL be answered after didSave — this is the zombie-fixed proof.
	after := hover()

	if before == "" {
		t.Fatal("expected a non-empty hover before didSave")
	}
	if after != before {
		t.Fatalf("hover after didSave = %q, want unchanged %q", after, before)
	}

	// The server connection must still be alive (not failed by c.fail).
	select {
	case <-h.serverConn.Done():
		t.Fatalf("server connection terminated after didSave (zombie): %v", h.serverConn.Err())
	default:
	}
}

// TestLifecycle_DidChangePublishesDiagnostics drives a burst of didChange and
// asserts the coalesced re-check publishes diagnostics for the final text over
// the wire (covers the F7 debounce path end-to-end, including the server->client
// push). The final text is well-formed, so its diagnostics must be empty.
func TestLifecycle_DidChangePublishesDiagnostics(t *testing.T) {
	h := newLifecycleHarness(t)

	const docURI = "file:///edit.rei"
	if err := h.call(protocol.MethodInitialize, &protocol.InitializeParams{}, &protocol.InitializeResult{}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	h.notify(protocol.MethodTextDocumentDidOpen, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri.URI(docURI), LanguageID: "rei", Version: 1, Text: "fn f("},
	})

	// A burst of edits; the final one is a clean program.
	clean := "fn f() -> Int { 1 }\n"
	for i, text := range []string{"fn f(", "fn f() ", "fn f() -> Int {", clean} {
		h.notify(protocol.MethodTextDocumentDidChange, &protocol.DidChangeTextDocumentParams{
			TextDocument: protocol.VersionedTextDocumentIdentifier{
				TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: uri.URI(docURI)},
				Version:                int32(i + 2),
			},
			ContentChanges: []protocol.TextDocumentContentChangeEvent{
				&protocol.TextDocumentContentChangeWholeDocument{Text: text},
			},
		})
	}

	// Synchronize on the publish EVENT, not a wall clock: drain diagnostics publishes
	// for this URI until the coalesced re-check has converged on the clean final
	// text (earlier broken versions may also publish). awaitDiags blocks on the
	// server->client notification, so this advances exactly when the work is
	// observably done — no polling deadline to flake under parallel load.
	for {
		p := h.awaitDiags(docURI)
		// The clean final program has no diagnostics. Confirm the workspace
		// converged on the clean text, then accept an empty publish.
		doc, ok := h.srv.ws.Get(docURI)
		if ok && doc.Text == clean && len(p.Diagnostics) == 0 {
			return
		}
	}
}

// TestLifecycle_UnknownRequestReturnsMethodNotFound asserts an unknown *request*
// gets a proper -32601 error (correct for a request, unlike a notification).
func TestLifecycle_UnknownRequestReturnsMethodNotFound(t *testing.T) {
	h := newLifecycleHarness(t)

	err := h.call("textDocument/somethingUnsupported", map[string]any{}, nil)
	if err == nil {
		t.Fatal("expected an error for an unknown request")
	}
	var rpcErr *jsonrpc2.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error type = %T (%v), want *jsonrpc2.Error", err, err)
	}
	if rpcErr.Code != jsonrpc2.MethodNotFound {
		t.Fatalf("error code = %d, want %d (MethodNotFound/-32601)", rpcErr.Code, jsonrpc2.MethodNotFound)
	}
	if !errors.Is(err, jsonrpc2.ErrMethodNotFound) {
		t.Fatalf("error %v should match jsonrpc2.ErrMethodNotFound", err)
	}

	// The session is still usable after the rejected request.
	if err := h.call(protocol.MethodInitialize, &protocol.InitializeParams{}, &protocol.InitializeResult{}); err != nil {
		t.Fatalf("initialize after unknown request: %v", err)
	}
}

// TestLifecycle_ShutdownThenExit asserts the shutdown->exit handshake terminates
// with exit code 0 (shutdown received first). Directly covers #20.
func TestLifecycle_ShutdownThenExit(t *testing.T) {
	h := newLifecycleHarness(t)

	if err := h.call(protocol.MethodShutdown, nil, nil); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	h.notify(protocol.MethodExit, nil)

	// Block on the exit-code EVENT; the timeout is only a failsafe against a hang.
	select {
	case code := <-h.exitCodes:
		if code != 0 {
			t.Fatalf("exit code = %d, want 0 (shutdown received before exit)", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("server did not call exitFunc after shutdown+exit")
	}
}

// TestLifecycle_ExitWithoutShutdown asserts that exit without a prior shutdown
// terminates with code 1 (LSP §exit). Exercises the other branch of #20.
func TestLifecycle_ExitWithoutShutdown(t *testing.T) {
	h := newLifecycleHarness(t)

	h.notify(protocol.MethodExit, nil)

	// Block on the exit-code EVENT; the timeout is only a failsafe against a hang.
	select {
	case code := <-h.exitCodes:
		if code != 1 {
			t.Fatalf("exit code = %d, want 1 (no shutdown before exit)", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("server did not call exitFunc on exit")
	}
}
