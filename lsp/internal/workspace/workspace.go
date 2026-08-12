package workspace

import (
	"sync"

	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/source"
	"rei.dev/compiler/base/token"
	"rei.dev/compiler/syntax/ast"
	"rei.dev/compiler/syntax/lexer"
	"rei.dev/compiler/syntax/parser"
	"rei.dev/compiler/typing/typecheck"
)

type Document struct {
	URI     string
	Text    string
	File    *source.File
	Module  *ast.Module
	Info    *typecheck.Info
	DiagBag *diag.Bag

	// Version is the LSP document version of Text (the version carried by the
	// didOpen/didChange that produced it). It is monotonically non-decreasing per
	// URI; the server uses it to drop out-of-order (older) changes (F8).
	Version int32

	// Tokens and Comments are the lexer output for Text, cached so the semantic
	// token provider can reuse the same single-source-of-truth scan instead of
	// re-lexing. Comments are trivia and are not part of Tokens.
	Tokens   []token.Token
	Comments []token.Comment
}

type Workspace struct {
	mu   sync.RWMutex
	docs map[string]*Document

	// pending coalesces a burst of edits per URI: it holds only the latest text
	// waiting to be (re)checked. A single worker goroutine per URI drains it, so
	// N didChange notifications collapse into at most one extra full re-check on
	// the final text instead of N concurrent ones (F7). pending is guarded by mu.
	pending map[string]*pendingEdit

	// version records the highest LSP document version seen per URI, independent of
	// whether the corresponding text has finished checking. The didChange path
	// consults it to drop out-of-order (older or equal) changes before they ever
	// reach the debounce/coalesce machinery (F8). Guarded by mu.
	version map[string]int32
}

// pendingEdit is the coalescing slot for one URI. text/dirty are the latest
// queued edit; running marks that a worker goroutine is draining this URI.
type pendingEdit struct {
	text    string
	version int32
	dirty   bool
	running bool
}

func New() *Workspace {
	return &Workspace{
		docs:    make(map[string]*Document),
		pending: make(map[string]*pendingEdit),
		version: make(map[string]int32),
	}
}

// checkMu serializes typecheck.Check across the whole process. The type checker uses
// process-global mutable state for speculative (trial) unification
// (typesys.activeTrial), so it is NOT safe to run two checks concurrently — doing
// so races on, and cross-contaminates, that global. The Workspace runs at most
// one worker per URI, but distinct URIs (and the synchronous didOpen Update) can
// otherwise check in parallel; this lock makes the check phase exclusive. Lexing
// and parsing are pure and stay outside the lock, as do all reads (hover /
// semanticTokens / documentSymbol), which never call Check — so the lock-free
// read path is preserved and only the expensive, already-coalesced checks
// serialize.
var checkMu sync.Mutex

// check performs the expensive lex/parse/check on a fresh local Document with NO
// workspace lock held: concurrent reads (hover/semanticTokens/documentSymbol, for
// this URI or any other) must not block behind a re-check. The returned doc is
// not visible to other goroutines until the caller stores it.
func check(uri string, text string, version int32) *Document {
	doc := &Document{
		URI:     uri,
		Text:    text,
		Version: version,
		File:    source.New(uri, text),
	}

	// Lex once for the semantic-token provider. The parser re-lexes internally and
	// owns lexical diagnostics, so the lexer bag here is intentionally discarded.
	doc.Tokens, doc.Comments, _ = lexer.TokenizeWithComments(doc.File.Src)

	mod, bag := parser.Parse(doc.File.Src)
	doc.Module = mod

	if mod != nil && !bag.HasErrors() {
		checkMu.Lock()
		info, sbag := typecheck.Check(mod)
		checkMu.Unlock()
		doc.Info = info
		bag.Merge(sbag)
	}
	doc.DiagBag = bag
	return doc
}

// Update synchronously re-checks uri at the given LSP version and stores the
// result, returning the new Document. Use it for didOpen and from tests, where
// the caller wants the result immediately. For the high-frequency didChange path
// prefer Schedule, which coalesces bursts. The recorded high-water version is
// advanced so subsequent stale Schedules are dropped.
func (w *Workspace) Update(uri string, text string, version int32) *Document {
	doc := check(uri, text, version)
	w.mu.Lock()
	w.docs[uri] = doc
	if version > w.version[uri] {
		w.version[uri] = version
	}
	w.mu.Unlock()
	return doc
}

// Schedule queues a re-check of uri at the given text and LSP version,
// coalescing a burst of edits so only the latest text is ever checked and at
// most one worker runs per URI. A change whose version is not strictly greater
// than the highest version already seen for this URI is out of order (older or a
// duplicate) and is dropped before it reaches the debounce/coalesce path (F8);
// Schedule reports false in that case and never touches pending state.
//
// onChecked, if non-nil, is called with the stored Document after each re-check
// completes (used to publish diagnostics). It runs the work off the read loop so
// a rapid stream of keystrokes never spawns a pile of concurrent re-checks; the
// lock-free-work + locked-map-swap design of Update is preserved.
func (w *Workspace) Schedule(uri string, text string, version int32, onChecked func(*Document)) bool {
	w.mu.Lock()
	if version <= w.version[uri] {
		// Stale: an equal or newer version was already accepted for this URI. Drop
		// it so the debounce path never re-checks a superseded buffer.
		w.mu.Unlock()
		return false
	}
	w.version[uri] = version

	p := w.pending[uri]
	if p == nil {
		p = &pendingEdit{}
		w.pending[uri] = p
	}
	p.text = text
	p.version = version
	p.dirty = true
	if p.running {
		// A worker is already draining this URI; it will pick up the text we just
		// stored, so we coalesce into it rather than starting a second worker.
		w.mu.Unlock()
		return true
	}
	p.running = true
	w.mu.Unlock()

	go w.drain(uri, p, onChecked)
	return true
}

// drain repeatedly checks the latest pending text for uri until the queue is
// empty, then exits. Because Schedule overwrites the slot's text in place, a
// burst that arrives mid-check collapses to a single follow-up on the final text.
//
// The worker owns a specific *pendingEdit instance, not the URI string. Close
// deletes the slot from the map, and a later Schedule creates a fresh instance
// (with its own worker); this worker, bound to the old instance, observes that it
// is no longer the registered slot and exits — so there is always at most one
// worker per live slot and a closed-then-reopened URI never grows two workers.
func (w *Workspace) drain(uri string, p *pendingEdit, onChecked func(*Document)) {
	for {
		w.mu.Lock()
		if w.pending[uri] != p {
			// Our slot was retired (didClose, or replaced by a newer Schedule's slot).
			// Stop without touching the live state.
			w.mu.Unlock()
			return
		}
		if !p.dirty {
			// Nothing left to do; clear running and exit. A Schedule racing here
			// either set dirty before we read it (handled above) or will see
			// running==false and start a fresh worker.
			p.running = false
			w.mu.Unlock()
			return
		}
		text := p.text
		version := p.version
		p.dirty = false
		w.mu.Unlock()

		doc := check(uri, text, version)

		w.mu.Lock()
		// Only publish/store if our slot is still the live one: a didClose may have
		// retired it under us, in which case drop the stale result.
		live := w.pending[uri] == p
		if live {
			w.docs[uri] = doc
		}
		w.mu.Unlock()

		if live && onChecked != nil {
			onChecked(doc)
		}
	}
}

func (w *Workspace) Close(uri string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.docs, uri)
	// Drop any pending edit so an in-flight drain stops re-checking a closed doc.
	// The worker observes the missing slot on its next loop and exits.
	delete(w.pending, uri)
	// Forget the version high-water so a later reopen (didOpen restarts at its own
	// version, which the editor may reset) is accepted rather than seen as stale.
	delete(w.version, uri)
}

func (w *Workspace) Get(uri string) (*Document, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	doc, ok := w.docs[uri]
	return doc, ok
}
