module rei.dev/lsp

go 1.27

require (
	go.lsp.dev/jsonrpc2 v1.0.0
	go.lsp.dev/protocol v1.0.0
	go.lsp.dev/uri v1.0.0
	rei.dev/compiler v0.0.0
	rei.dev/surface v0.0.0
)

require (
	github.com/go-json-experiment/json v0.0.0-20260601182631-00ed12fed2a6 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
	rei.dev/iface v0.0.0 // indirect
	rei.dev/types v0.0.0 // indirect
)

replace rei.dev/compiler => ../../compiler

replace rei.dev/surface => ../../ir/surface

replace rei.dev/types => ../../ir/types

replace rei.dev/core => ../../ir/core

replace rei.dev/iface => ../../ir/iface
