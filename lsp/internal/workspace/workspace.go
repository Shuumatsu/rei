package workspace

import (
	"sync"

	"rei.dev/sema"
	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/syntax/lexer"
	"rei.dev/syntax/parser"
)

type Document struct {
	URI     string
	Text    string
	File    *source.File
	Module  *ast.Module
	Info    *sema.Info
	DiagBag *diag.Bag

	// Tokens and Comments are the lexer output for Text, cached so the semantic
	// token provider can reuse the same single-source-of-truth scan instead of
	// re-lexing. Comments are trivia and are not part of Tokens.
	Tokens   []token.Token
	Comments []token.Comment
}

type Workspace struct {
	mu   sync.RWMutex
	docs map[string]*Document
}

func New() *Workspace {
	return &Workspace{
		docs: make(map[string]*Document),
	}
}

func (w *Workspace) Update(uri string, text string) *Document {
	// Do the expensive lex/parse/check on a fresh local Document with NO lock
	// held: concurrent reads (hover/semanticTokens/documentSymbol, for this URI or
	// any other) must not block behind a re-check. The lock guards only the map
	// write — the doc is not visible to other goroutines until it is stored.
	doc := &Document{
		URI:  uri,
		Text: text,
		File: source.New(uri, text),
	}

	// Lex once for the semantic-token provider. The parser re-lexes internally and
	// owns lexical diagnostics, so the lexer bag here is intentionally discarded.
	doc.Tokens, doc.Comments, _ = lexer.TokenizeWithComments(doc.File.Src)

	mod, bag := parser.Parse(doc.File.Src)
	doc.Module = mod

	if mod != nil && !bag.HasErrors() {
		info, sbag := sema.Check(mod)
		doc.Info = info
		bag.Merge(sbag)
	}
	doc.DiagBag = bag

	w.mu.Lock()
	w.docs[uri] = doc
	w.mu.Unlock()
	return doc
}

func (w *Workspace) Close(uri string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.docs, uri)
}

func (w *Workspace) Get(uri string) (*Document, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	doc, ok := w.docs[uri]
	return doc, ok
}
