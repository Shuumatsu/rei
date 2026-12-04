package main

import (
	"fmt"
)

type Opt interface {
	isOpt()
}

type OptHas struct {
	F0 int
}

func (OptHas) isOpt() {
}

type OptEmpty struct {
}

func (OptEmpty) isOpt() {
}

func unwrap_or(o Opt, d int) int {
	switch __m1 := o.(type) {
	case OptHas:
		x := __m1.F0
		_ = x
		return x
	default:
		return d
	}
}

func set99(r *int) struct{} {
	*r = 99
	return struct{}{}
}

func main() {
	n := 10
	set99(&n)
	fmt.Println(unwrap_or(OptHas{7}, 0) + n)
}
