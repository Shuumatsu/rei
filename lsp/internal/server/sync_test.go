package server

import (
	"context"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

// captureClient records every PublishDiagnostics onto a channel so a test can
// synchronize on the diagnostic EVENT instead of polling. All other client
// methods are the no-op UnimplementedClient inheritance.
type captureClient struct {
	protocol.UnimplementedClient
	diags chan *protocol.PublishDiagnosticsParams
}

func (c *captureClient) PublishDiagnostics(_ context.Context, p *protocol.PublishDiagnosticsParams) error {
	c.diags <- p
	return nil
}

// awaitPublish blocks for the next diagnostics publish for docURI.
func awaitPublish(t *testing.T, ch chan *protocol.PublishDiagnosticsParams, docURI string) *protocol.PublishDiagnosticsParams {
	t.Helper()
	for {
		select {
		case p := <-ch:
			if p.URI == uri.URI(docURI) {
				return p
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("timed out awaiting diagnostics for %s", docURI)
			return nil
		}
	}
}

// partial builds a ranged (incremental) content change replacing the UTF-16 span
// [startLine:startChar, endLine:endChar) with text.
func partial(startLine, startChar, endLine, endChar uint32, text string) protocol.TextDocumentContentChangeEvent {
	return &protocol.TextDocumentContentChangePartial{
		Range: protocol.Range{
			Start: protocol.Position{Line: startLine, Character: startChar},
			End:   protocol.Position{Line: endLine, Character: endChar},
		},
		Text: text,
	}
}

// TestApplyContentChanges_Incremental covers the F8 ranged-edit application: each
// change splices its text over the byte span its UTF-16 range maps to, threaded
// in order over the running buffer.
func TestApplyContentChanges_Incremental(t *testing.T) {
	tests := []struct {
		name    string
		base    string
		changes []protocol.TextDocumentContentChangeEvent
		want    string
		wantOK  bool
	}{
		{
			name:    "insert at start",
			base:    "world",
			changes: []protocol.TextDocumentContentChangeEvent{partial(0, 0, 0, 0, "hello ")},
			want:    "hello world",
			wantOK:  true,
		},
		{
			name:    "replace middle",
			base:    "abc def ghi",
			changes: []protocol.TextDocumentContentChangeEvent{partial(0, 4, 0, 7, "XYZ")},
			want:    "abc XYZ ghi",
			wantOK:  true,
		},
		{
			name:    "delete a range",
			base:    "keep DROP keep",
			changes: []protocol.TextDocumentContentChangeEvent{partial(0, 5, 0, 10, "")},
			want:    "keep keep",
			wantOK:  true,
		},
		{
			name: "multiline replace",
			base: "line1\nline2\nline3\n",
			// Replace from line1 col5 through line2 col5 ("\nline2") with "X".
			changes: []protocol.TextDocumentContentChangeEvent{partial(0, 5, 1, 5, "X")},
			want:    "line1X\nline3\n",
			wantOK:  true,
		},
		{
			name: "sequential edits compound",
			base: "ab",
			changes: []protocol.TextDocumentContentChangeEvent{
				partial(0, 1, 0, 1, "X"), // ab -> aXb
				partial(0, 0, 0, 0, "Y"), // aXb -> YaXb
			},
			want:   "YaXb",
			wantOK: true,
		},
		{
			name: "whole document overrides",
			base: "old",
			changes: []protocol.TextDocumentContentChangeEvent{
				&protocol.TextDocumentContentChangeWholeDocument{Text: "brand new"},
			},
			want:   "brand new",
			wantOK: true,
		},
		{
			name: "unicode range counts utf16 units",
			// "héllo" — é is one UTF-16 unit, so units are h0 é1 l2 l3 o4; replacing
			// units [3,4) targets the second 'l'. This proves the range is measured in
			// UTF-16 units (byte offset 3 would land mid-'é').
			base:    "héllo",
			changes: []protocol.TextDocumentContentChangeEvent{partial(0, 3, 0, 4, "L")},
			want:    "hélLo",
			wantOK:  true,
		},
		{
			name:    "out-of-range end is rejected",
			base:    "short",
			changes: []protocol.TextDocumentContentChangeEvent{partial(0, 0, 9, 0, "x")},
			wantOK:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := applyContentChanges(tc.base, tc.changes)
			if ok != tc.wantOK {
				t.Fatalf("applyContentChanges ok = %v, want %v (got %q)", ok, tc.wantOK, got)
			}
			if ok && got != tc.want {
				t.Fatalf("applyContentChanges = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDidChange_IncrementalUpdatesText drives the server's DidChange with a ranged
// edit against an opened document and asserts the workspace converges on the
// spliced text — the end-to-end F8 incremental path. It synchronizes on the
// diagnostics publish EVENT (the worker fires it once the re-check completes), so
// the assertion never races a wall clock.
func TestDidChange_IncrementalUpdatesText(t *testing.T) {
	cc := &captureClient{diags: make(chan *protocol.PublishDiagnosticsParams, 16)}
	srv := NewServer(cc, nil)
	const docURI = "file:///inc.rei"

	if err := srv.DidOpen(context.Background(), &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri.URI(docURI), Version: 1, Text: "fn f() -> Int { 0 }\n"},
	}); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	awaitPublish(t, cc.diags, docURI) // the synchronous didOpen publish

	// Replace the literal `0` (col 16) with `42`.
	if err := srv.DidChange(context.Background(), &protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: uri.URI(docURI)},
			Version:                2,
		},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{partial(0, 16, 0, 17, "42")},
	}); err != nil {
		t.Fatalf("DidChange: %v", err)
	}
	awaitPublish(t, cc.diags, docURI) // the coalesced didChange re-check publish

	const want = "fn f() -> Int { 42 }\n"
	doc, ok := srv.ws.Get(docURI)
	if !ok {
		t.Fatal("document missing after didChange")
	}
	if doc.Text != want {
		t.Fatalf("document text = %q, want %q", doc.Text, want)
	}
	if doc.Version != 2 {
		t.Fatalf("document version = %d, want 2", doc.Version)
	}
}

// TestDidChange_DropsStaleVersion asserts an out-of-order (older-version) change
// never overwrites a newer document (F8 version guard).
func TestDidChange_DropsStaleVersion(t *testing.T) {
	cc := &captureClient{diags: make(chan *protocol.PublishDiagnosticsParams, 16)}
	srv := NewServer(cc, nil)
	const docURI = "file:///stale.rei"

	if err := srv.DidOpen(context.Background(), &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri.URI(docURI), Version: 5, Text: "fn current() {}\n"},
	}); err != nil {
		t.Fatalf("DidOpen: %v", err)
	}
	awaitPublish(t, cc.diags, docURI)

	// A change at version 3 (older than the open's version 5) must be dropped.
	if err := srv.DidChange(context.Background(), &protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: uri.URI(docURI)},
			Version:                3,
		},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{
			&protocol.TextDocumentContentChangeWholeDocument{Text: "fn stale() {}\n"},
		},
	}); err != nil {
		t.Fatalf("DidChange: %v", err)
	}

	// The stale change schedules no work, so it publishes nothing; assert no further
	// publish arrives and the document stays at the opened text/version.
	select {
	case p := <-cc.diags:
		t.Fatalf("stale change unexpectedly published diagnostics: %+v", p)
	case <-time.After(100 * time.Millisecond):
	}
	doc, ok := srv.ws.Get(docURI)
	if !ok {
		t.Fatal("document missing after stale change")
	}
	if doc.Text != "fn current() {}\n" || doc.Version != 5 {
		t.Fatalf("doc = (%q, v%d), want unchanged (%q, v5)", doc.Text, doc.Version, "fn current() {}\n")
	}
}
