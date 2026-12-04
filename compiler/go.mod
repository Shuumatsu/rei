module rei.dev/compiler

go 1.27

require (
	golang.org/x/mod v0.43.0
	golang.org/x/tools v0.53.0
	rei.dev/core v0.0.0
	rei.dev/iface v0.0.0
	rei.dev/surface v0.0.0
	rei.dev/types v0.0.0
)

require (
	github.com/google/go-cmp v0.7.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
)

replace rei.dev/surface => ../ir/surface

replace rei.dev/types => ../ir/types

replace rei.dev/core => ../ir/core

replace rei.dev/iface => ../ir/iface
