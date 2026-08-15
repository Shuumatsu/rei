module rei.dev/compiler

go 1.27

require (
	golang.org/x/mod v0.37.0
	golang.org/x/tools v0.46.0
	rei.dev/ir v0.0.0
)

require golang.org/x/sync v0.21.0 // indirect

replace rei.dev/ir => ../ir
