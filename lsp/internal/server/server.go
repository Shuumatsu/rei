package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"rei.dev/lsp/internal/workspace"
	"rei.dev/shared/diag"
)

var LogFile *os.File

func init() {
	f, err := os.OpenFile("/tmp/reilsp.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err == nil {
		LogFile = f
	}
}

func logf(format string, args ...any) {
	if LogFile != nil {
		fmt.Fprintf(LogFile, format+"\n", args...)
	}
}

type Server struct {
	client protocol.Client
	ws     *workspace.Workspace
}

func NewServer(client protocol.Client) *Server {
	return &Server{
		client: client,
		ws:     workspace.New(),
	}
}

func (s *Server) Handler() jsonrpc2.Handler {
	return func(ctx context.Context, req *jsonrpc2.Request) (result any, err error) {
		// A panic in any handler runs on an AsyncHandler goroutine; unrecovered, it
		// would kill the whole process and the client would restart us in a crash
		// loop (until it gives up and all features go dark). Contain it per request:
		// log the stack for diagnosis and return an empty result so the one feature
		// degrades while the server stays up.
		defer func() {
			if r := recover(); r != nil {
				logf("PANIC handling %s: %v\n%s", req.Method(), r, debug.Stack())
				result, err = nil, nil
			}
		}()
		logf("Received request: %s", req.Method())
		switch req.Method() {
		case protocol.MethodInitialize:
			// We don't unmarshal InitializeParams because it has generic Optional[T] fields
			// which can cause json.Unmarshal to fail on some go.lsp.dev/protocol versions.
			// Since we just return our capabilities unconditionally, we can skip it.
			return map[string]any{
				"capabilities": map[string]any{
					"textDocumentSync": map[string]any{
						"openClose": true,
						"change":    1, // Full
					},
					"hoverProvider":          true,
					"documentSymbolProvider": true,
					"semanticTokensProvider": map[string]any{
						"legend": map[string]any{
							"tokenTypes":     semanticTokenTypes,
							"tokenModifiers": semanticTokenModifiers,
						},
						"full": true,
					},
				},
			}, nil

		case protocol.MethodInitialized:
			return nil, nil

		case protocol.MethodShutdown:
			return nil, nil

		case protocol.MethodTextDocumentDidOpen:
			var params protocol.DidOpenTextDocumentParams
			if err := json.Unmarshal(req.Params(), &params); err != nil {
				return nil, err
			}
			doc := s.ws.Update(string(params.TextDocument.URI), params.TextDocument.Text)
			s.publishDiagnostics(ctx, doc)
			return nil, nil

		case protocol.MethodTextDocumentDidChange:
			var params struct {
				TextDocument   protocol.VersionedTextDocumentIdentifier `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			if err := json.Unmarshal(req.Params(), &params); err != nil {
				return nil, err
			}
			if len(params.ContentChanges) > 0 {
				text := params.ContentChanges[len(params.ContentChanges)-1].Text
				doc := s.ws.Update(string(params.TextDocument.URI), text)
				s.publishDiagnostics(ctx, doc)
			}
			return nil, nil

		case protocol.MethodTextDocumentDidClose:
			var params protocol.DidCloseTextDocumentParams
			if err := json.Unmarshal(req.Params(), &params); err != nil {
				return nil, err
			}
			s.ws.Close(string(params.TextDocument.URI))
			return nil, nil

		case protocol.MethodTextDocumentHover:
			var params protocol.HoverParams
			if err := json.Unmarshal(req.Params(), &params); err != nil {
				logf("Hover unmarshal error: %v", err)
				return nil, err
			}
			logf("Hover request for %s at line %d, char %d", params.TextDocument.URI, params.Position.Line, params.Position.Character)
			doc, ok := s.ws.Get(string(params.TextDocument.URI))
			if !ok {
				logf("Document not found: %s", params.TextDocument.URI)
				return nil, nil
			}
			h, err := s.hover(ctx, doc, params.Position)
			logf("Hover returned: %v (error: %v)", h, err)
			return h, err

		case protocol.MethodTextDocumentDocumentSymbol:
			var params protocol.DocumentSymbolParams
			if err := json.Unmarshal(req.Params(), &params); err != nil {
				return nil, err
			}
			doc, ok := s.ws.Get(string(params.TextDocument.URI))
			if !ok {
				return nil, nil
			}
			return s.documentSymbol(ctx, doc)

		case protocol.MethodTextDocumentSemanticTokensFull:
			// Unmarshal only the document URI: SemanticTokensParams embeds
			// WorkDoneProgressParams whose Optional[T] fields trip json.Unmarshal on
			// this protocol version (same reason didChange uses a minimal struct).
			var params struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			if err := json.Unmarshal(req.Params(), &params); err != nil {
				return nil, err
			}
			doc, ok := s.ws.Get(params.TextDocument.URI)
			if !ok {
				return nil, nil
			}
			return s.semanticTokens(doc)

		case "$/cancelRequest", "$/setTrace", "$/logTrace":
			// Notifications we don't act on. Acknowledge without an error so the
			// framework never tries to error-reply to a notification.
			return nil, nil

		default:
			return nil, jsonrpc2.ErrMethodNotFound
		}
	}
}

func (s *Server) publishDiagnostics(ctx context.Context, doc *workspace.Document) {
	var diagnostics []protocol.Diagnostic

	if doc.DiagBag != nil {
		for _, d := range doc.DiagBag.All() {
			severity := protocol.DiagnosticSeverityError
			if d.Severity == diag.Warning {
				severity = protocol.DiagnosticSeverityWarning
			} else if d.Severity == diag.Note {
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

	_ = s.client.PublishDiagnostics(ctx, &protocol.PublishDiagnosticsParams{
		URI:         uri.URI(doc.URI),
		Diagnostics: diagnostics,
	})
}
