package main

import (
	"context"
	"io"
	"os"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"rei.dev/lsp/internal/server"
)

type stdio struct {
	io.Reader
	io.Writer
}

func (s stdio) Close() error {
	return nil
}

func main() {
	ctx := context.Background()

	stream := jsonrpc2.NewStream(stdio{os.Stdin, os.Stdout})
	conn := jsonrpc2.NewConn(stream)

	client := protocol.ClientDispatcher(conn)
	server := server.NewServer(client)

	conn.Go(ctx, jsonrpc2.AsyncHandler(server.Handler()))

	<-conn.Done()
}
