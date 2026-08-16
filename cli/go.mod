module rei.dev/cli

go 1.27

require (
	github.com/rogpeppe/go-internal v1.15.0
	github.com/urfave/cli/v3 v3.10.0
	rei.dev/compiler v0.0.0
	rei.dev/surface v0.0.0
)

require (
	golang.org/x/mod v0.37.0 // indirect
	golang.org/x/sync v0.21.0 // indirect
	golang.org/x/sys v0.46.0 // indirect
	golang.org/x/tools v0.46.0 // indirect
	rei.dev/core v0.0.0 // indirect
	rei.dev/iface v0.0.0 // indirect
	rei.dev/types v0.0.0 // indirect
)

replace rei.dev/compiler => ../compiler

replace rei.dev/surface => ../surface

replace rei.dev/types => ../types

replace rei.dev/core => ../core

replace rei.dev/iface => ../iface
