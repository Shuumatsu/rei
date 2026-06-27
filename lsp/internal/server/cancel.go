package server

import (
	"context"
	"sync"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

// CancelHandlers builds the LSP request-cancellation middleware for inner.
//
// It returns:
//   - a handler that releases every request for concurrent handling (so a slow
//     request never blocks the read loop) and wires each in-flight request's id
//     to a cancelable context, and
//   - the canceller that cancels an in-flight request by id, to be driven from a
//     "$/cancelRequest" preempter (see [LazyCancelPreempter]).
//
// The async release preserves the existing lock-free-work + locked-map-swap
// design in the workspace: requests run concurrently and reads never block behind
// a re-check, which keeps the whole pipeline -race clean.
func CancelHandlers(inner jsonrpc2.Handler) (jsonrpc2.Handler, func(id jsonrpc2.ID)) {
	return jsonrpc2.CancelHandler(jsonrpc2.AsyncHandler(inner))
}

// cancelByID maps a "$/cancelRequest" notification onto a canceller. It is the
// shared Preempt logic behind the preempter, factored to take the raw method and
// params so it is unit-testable without constructing a jsonrpc2.Request (whose
// fields are unexported).
func cancelByID(cancel func(id jsonrpc2.ID), method string, params jsonrpc2.RawMessage) (any, error) {
	if method != protocol.MethodCancelRequest {
		// Not ours: fall through to the regular handler chain.
		return nil, jsonrpc2.ErrNotHandled
	}
	if cancel == nil {
		return nil, nil
	}

	var p protocol.CancelParams
	if err := protocol.Unmarshal(params, &p); err != nil {
		// A malformed cancel is harmless to ignore; never fail the connection over a
		// notification.
		return nil, nil
	}

	switch id := p.ID.(type) {
	case protocol.Integer:
		cancel(jsonrpc2.NewNumberID(int64(id)))
	case protocol.String:
		cancel(jsonrpc2.NewStringID(string(id)))
	}
	return nil, nil
}

// LazyCancelPreempter is a [jsonrpc2.Preempter] whose canceller is set after the
// connection is created. It exists to break the construction cycle: the preempter
// must be installed via WithPreempter at NewConn time, but the canceller comes
// from wrapping the server handler, whose server needs the client built from the
// connection. SetCanceller must be called before the read loop starts.
//
// The Preempter runs inline on the read loop ahead of dispatch, so a cancel is
// always observed before (or alongside) the request it targets.
type LazyCancelPreempter struct {
	mu     sync.RWMutex
	cancel func(id jsonrpc2.ID)
}

// SetCanceller installs the canceller. Safe for concurrent use, though in
// practice it is called once before Go starts the read loop.
func (p *LazyCancelPreempter) SetCanceller(cancel func(id jsonrpc2.ID)) {
	p.mu.Lock()
	p.cancel = cancel
	p.mu.Unlock()
}

// Preempt implements [jsonrpc2.Preempter].
func (p *LazyCancelPreempter) Preempt(_ context.Context, req *jsonrpc2.Request) (any, error) {
	p.mu.RLock()
	cancel := p.cancel
	p.mu.RUnlock()
	return cancelByID(cancel, req.Method(), req.Params())
}
