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

func pick(o Opt, x int) int {
	switch __m1 := o.(type) {
	case OptHas:
		x := __m1.F0
		_ = x
		return x + x
	default:
		return x
	}
}

func main() {
	fmt.Println(pick(OptHas{3}, 100) + pick(OptEmpty{}, 100))
}
