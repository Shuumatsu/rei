package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"rei.dev/lsp/internal/server"
)

// logLevel reads the REILSP_LOG_LEVEL env var (debug/info/warn/error,
// case-insensitive) and defaults to info. Logs go to stderr — never stdout,
// which carries framed JSON-RPC only.
func logLevel() slog.Level {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(os.Getenv("REILSP_LOG_LEVEL"))); err != nil {
		return slog.LevelInfo
	}
	return lvl
}

// stdio adapts the process's stdin/stdout to an io.ReadWriteCloser for the
// jsonrpc2 stream. Close must actually close both halves: jsonrpc2's read loop
// only unblocks (and conn.Done() only fires) once the underlying stream is
// closed, so a no-op Close would leave the connection hanging on shutdown.
type stdio struct {
	in  io.ReadCloser
	out io.WriteCloser
}

func (s stdio) Read(p []byte) (int, error)  { return s.in.Read(p) }
func (s stdio) Write(p []byte) (int, error) { return s.out.Write(p) }

func (s stdio) Close() error {
	return errors.Join(s.in.Close(), s.out.Close())
}

func main() {
	ctx := context.Background()

	stream := jsonrpc2.NewStream(stdio{in: os.Stdin, out: os.Stdout})

	// The preempter is installed at NewConn time but its canceller is only known
	// after we wrap the handler, and the handler's server needs the client, which
	// needs the conn. Break the cycle with a lazy preempter whose canceller is set
	// once the handler is built (before Go starts the read loop, so no request can
	// race the assignment).
	lazy := &server.LazyCancelPreempter{}
	conn := jsonrpc2.NewConn(stream, jsonrpc2.WithPreempter(lazy))

	client := protocol.ClientDispatcher(conn)
	srv := server.NewServer(client, server.NewLogger(logLevel()))

	// CancelHandlers wraps the async handler with a $/cancelRequest-aware canceller.
	// The Preempter runs inline on the read loop *before* dispatch, so a cancel is
	// always observed ahead of (or alongside) the request it names: the targeted
	// request's context is canceled and a superseded hover/semanticTokens returns
	// early via ctx.Err() instead of recomputing over a stale buffer (F7).
	handler, canceller := server.CancelHandlers(srv.Handler())
	lazy.SetCanceller(canceller)

	conn.Go(ctx, handler)
	<-conn.Done()
}
