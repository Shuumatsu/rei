package server

import (
	"context"
	"log/slog"
	"os"
	"runtime/debug"
	"sync"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"rei.dev/compiler/base/diag"
	"rei.dev/lsp/internal/workspace"
)

// NewLogger builds the server's structured logger. LSP servers communicate
// framed JSON-RPC on stdout, so diagnostic logging MUST NOT go there — it goes
// to stderr, the channel LSP clients capture and surface in their output panes.
// level defaults to Info when nil. This replaces the old exported *os.File global
// hard-wired to /tmp/reilsp.log (F9).
func NewLogger(level slog.Leveler) *slog.Logger {
	if level == nil {
		level = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// Server implements the subset of protocol.Server we support. Every method we do
// not override is inherited from UnimplementedServer, which returns an error
// carrying the JSON-RPC "method not found" code. For a request the library turns
// that into a -32601 response; for a notification an error would otherwise be
// connection-fatal (jsonrpc2 calls c.fail on a notification-handler error), so
// Handler wraps the chain with notificationSafe to neutralize it. That structural
// guard is what fixes #7: an unhandled notification (e.g. textDocument/didSave)
// can never half-kill the session again, no matter which method it names.
type Server struct {
	protocol.UnimplementedServer

	client protocol.Client
	ws     *workspace.Workspace
	log    *slog.Logger

	// exitFunc is the process-exit hook, injectable so the lifecycle test can
	// observe shutdown/exit without terminating the test binary. Defaults to
	// os.Exit.
	exitFunc func(code int)

	// shutdownReceived records whether a "shutdown" request preceded "exit": the
	// LSP exit code is 0 only when shutdown was received first, else 1 (LSP §exit).
	mu               sync.Mutex
	shutdownReceived bool
}

// compile-time assertion that *Server satisfies the full protocol.Server set.
var _ protocol.Server = (*Server)(nil)

// logger returns the server's logger, falling back to a discard logger when one
// was never injected (e.g. a zero-value Server constructed directly in a test).
// This keeps every log call total — it can never nil-panic — without forcing
// every test to thread a logger through.
func (s *Server) logger() *slog.Logger {
	if s.log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.log
}

// NewServer constructs a Server. logger is injected (no exported global, no
// init()); a nil logger discards output, which keeps tests quiet and guarantees
// nothing is ever written to stdout.
func NewServer(client protocol.Client, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Server{
		client:   client,
		ws:       workspace.New(),
		log:      logger,
		exitFunc: os.Exit,
	}
}

// Handler returns the jsonrpc2 handler for this server. The chain, from the wire
// inward, is:
//
//	notificationSafe( protocol.ServerHandler(s, MethodNotFoundHandler) )
//
// protocol.ServerHandler does the typed routing: it decodes params and dispatches
// to the matching Server method, returns -32601 for an unknown *request*, and
// drops an unknown *notification*. notificationSafe is the belt-and-suspenders
// guard: it swallows any error produced on a notification path (including the
// errNotImplemented returned by an un-overridden standard notification) so the
// connection is never failed by one.
//
// Cancellation (F7) is layered in main via a CancelHandler/Preempter pair so a
// superseded request observes ctx cancellation; the typed handlers below thread
// ctx through to the per-request work.
func (s *Server) Handler() jsonrpc2.Handler {
	inner := protocol.ServerHandler(s, jsonrpc2.MethodNotFoundHandler)
	return s.notificationSafe(s.recoverHandler(inner))
}

// recoverHandler contains a panic in any handler. A panic on an AsyncHandler
// goroutine would otherwise kill the whole process and the client would restart
// us in a crash loop. Log the stack and degrade the one request to an empty
// result so the server stays up.
func (s *Server) recoverHandler(h jsonrpc2.Handler) jsonrpc2.Handler {
	return func(ctx context.Context, req *jsonrpc2.Request) (result any, err error) {
		defer func() {
			if r := recover(); r != nil {
				s.logger().Error("panic handling request", "method", req.Method(), "recover", r, "stack", string(debug.Stack()))
				result, err = nil, nil
			}
		}()
		s.logger().Debug("received request", "method", req.Method())
		return h(ctx, req)
	}
}

// notificationSafe ensures a notification handler never returns a non-nil error:
// jsonrpc2 treats such an error as connection-fatal (c.fail), which is the exact
// mechanism behind #7. Requests keep their error (so -32601 etc. still reach the
// client); only notifications are forced to (result, nil).
func (s *Server) notificationSafe(h jsonrpc2.Handler) jsonrpc2.Handler {
	return func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
		result, err := h(ctx, req)
		if !req.IsCall() {
			if err != nil {
				s.logger().Debug("dropping error on notification", "method", req.Method(), "err", err)
			}
			return result, nil
		}
		return result, err
	}
}

// --- Lifecycle -------------------------------------------------------------

func (s *Server) Initialize(_ context.Context, _ *protocol.InitializeParams) (*protocol.InitializeResult, error) {
	openClose := true
	change := protocol.TextDocumentSyncKindIncremental
	return &protocol.InitializeResult{
		Capabilities: protocol.ServerCapabilities{
			TextDocumentSync: &protocol.TextDocumentSyncOptions{
				OpenClose: &openClose,
				Change:    &change,
			},
			HoverProvider:          protocol.Boolean(true),
			DocumentSymbolProvider: protocol.Boolean(true),
			SemanticTokensProvider: &protocol.SemanticTokensOptions{
				Legend: protocol.SemanticTokensLegend{
					TokenTypes:     semanticTokenTypes,
					TokenModifiers: semanticTokenModifiers,
				},
				Full: protocol.Boolean(true),
			},
		},
	}, nil
}

func (s *Server) Initialized(_ context.Context, _ *protocol.InitializedParams) error {
	return nil
}

func (s *Server) Shutdown(_ context.Context) error {
	s.mu.Lock()
	s.shutdownReceived = true
	s.mu.Unlock()
	return nil
}

// Exit terminates the process per the LSP lifecycle: exit code 0 if a shutdown
// request was received first, else 1. The exit is routed through exitFunc so the
// lifecycle test can assert the code without killing the test binary.
func (s *Server) Exit(_ context.Context) error {
	s.mu.Lock()
	ok := s.shutdownReceived
	s.mu.Unlock()
	if ok {
		s.exitFunc(0)
	} else {
		s.exitFunc(1)
	}
	return nil
}

// --- Document sync ---------------------------------------------------------

func (s *Server) DidOpen(ctx context.Context, params *protocol.DidOpenTextDocumentParams) error {
	doc := s.ws.Update(string(params.TextDocument.URI), params.TextDocument.Text, params.TextDocument.Version)
	s.publishDiagnostics(ctx, doc)
	return nil
}

func (s *Server) DidChange(ctx context.Context, params *protocol.DidChangeTextDocumentParams) error {
	docURI := string(params.TextDocument.URI)
	version := params.TextDocument.Version

	// Apply the (possibly ranged, incremental) edits against the document text we
	// last accepted. We need the prior text to splice partial edits in, so read the
	// stored doc; if it is missing (a didChange before didOpen, which is a protocol
	// violation) we can only honor a whole-document replacement.
	prev, _ := s.ws.Get(docURI)
	var base string
	if prev != nil {
		base = prev.Text
	}
	text, ok := applyContentChanges(base, params.ContentChanges)
	if !ok {
		// A ranged edit with no prior text, or an out-of-range range: nothing safe to
		// apply. Drop it rather than desync the buffer.
		s.logger().Warn("dropping unapplicable didChange", "uri", docURI, "version", version)
		return nil
	}

	// Coalesce per-URI re-checks and drop stale (out-of-order) versions: a burst of
	// didChange keeps only the latest text pending and runs at most one full
	// re-lex+parse+check, publishing diagnostics for whichever version won (F7/F8).
	// The re-check (and the publish) happen on a worker goroutine that outlives this
	// handler, so we must NOT retain the per-request ctx (it is pooled and recycled
	// once the handler returns); DetachContext steps up to the connection-lifetime
	// parent for the publish.
	pubCtx := jsonrpc2.DetachContext(ctx)
	if !s.ws.Schedule(docURI, text, version, func(doc *workspace.Document) {
		s.publishDiagnostics(pubCtx, doc)
	}) {
		s.logger().Debug("dropping stale didChange", "uri", docURI, "version", version)
	}
	return nil
}

// applyContentChanges folds a didChange's content changes onto base in order,
// returning the resulting document text. It supports both sync kinds:
//
//   - a whole-document change (no range) replaces the entire buffer;
//   - a partial change splices its Text over the byte span its UTF-16 Range maps
//     to, using the same UTF-16<->byte conversion as the rest of the server.
//
// LSP applies changes sequentially, each Range relative to the buffer produced by
// the prior change, so we thread the running text through the loop. It returns
// false if a partial change cannot be resolved against the current text (range
// out of bounds), signalling the caller to drop the desynced edit.
func applyContentChanges(base string, changes []protocol.TextDocumentContentChangeEvent) (string, bool) {
	text := base
	for _, ch := range changes {
		switch c := ch.(type) {
		case *protocol.TextDocumentContentChangeWholeDocument:
			text = c.Text
		case *protocol.TextDocumentContentChangePartial:
			start := utf16ToByteOffset(text, c.Range.Start.Line, c.Range.Start.Character)
			end := utf16ToByteOffset(text, c.Range.End.Line, c.Range.End.Character)
			if start < 0 || end < 0 || start > end || end > len(text) {
				return "", false
			}
			text = text[:start] + c.Text + text[end:]
		default:
			return "", false
		}
	}
	return text, true
}

func (s *Server) DidClose(_ context.Context, params *protocol.DidCloseTextDocumentParams) error {
	s.ws.Close(string(params.TextDocument.URI))
	return nil
}

// --- Language features -----------------------------------------------------

func (s *Server) Hover(ctx context.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	s.logger().Debug("hover request", "uri", params.TextDocument.URI, "line", params.Position.Line, "char", params.Position.Character)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, ok := s.ws.Get(string(params.TextDocument.URI))
	if !ok {
		s.logger().Debug("document not found", "uri", params.TextDocument.URI)
		return nil, nil
	}
	h, err := s.hover(ctx, doc, params.Position)
	s.logger().Debug("hover returned", "hasResult", h != nil, "err", err)
	return h, err
}

func (s *Server) DocumentSymbol(ctx context.Context, params *protocol.DocumentSymbolParams) (protocol.DocumentSymbolResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, ok := s.ws.Get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}
	syms, err := s.documentSymbol(ctx, doc)
	if err != nil {
		return nil, err
	}
	if syms == nil {
		return nil, nil
	}
	return protocol.DocumentSymbolSlice(syms), nil
}

func (s *Server) SemanticTokensFull(ctx context.Context, params *protocol.SemanticTokensParams) (*protocol.SemanticTokens, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, ok := s.ws.Get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}
	return s.semanticTokens(ctx, doc)
}

// --- Helpers ---------------------------------------------------------------

func (s *Server) publishDiagnostics(ctx context.Context, doc *workspace.Document) {
	var diagnostics []protocol.Diagnostic

	if doc.DiagBag != nil {
		for _, d := range doc.DiagBag.All() {
			severity := protocol.DiagnosticSeverityError
			switch d.Severity {
			case diag.Warning:
				severity = protocol.DiagnosticSeverityWarning
			case diag.Note:
				severity = protocol.DiagnosticSeverityInformation
			}

			startLine := uint32(0)
			if d.Pos.Line > 0 {
				startLine = uint32(d.Pos.Line - 1)
			}
			startCol := utf16Col(doc.Text, d.Pos)

			endLine := startLine
			endCol := startCol + 1
			if d.End.Line > 0 {
				endLine = uint32(d.End.Line - 1)
				endCol = utf16Col(doc.Text, d.End)
			}

			diagnostics = append(diagnostics, protocol.Diagnostic{
				Range: protocol.Range{
					Start: protocol.Position{Line: startLine, Character: startCol},
					End:   protocol.Position{Line: endLine, Character: endCol},
				},
				Severity: severity,
				Message:  protocol.String(d.Msg),
			})
		}
	}

	if s.client == nil {
		return
	}
	_ = s.client.PublishDiagnostics(ctx, &protocol.PublishDiagnosticsParams{
		URI:         uri.URI(doc.URI),
		Diagnostics: diagnostics,
	})
}
