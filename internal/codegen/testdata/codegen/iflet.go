package main

import (
	"fmt"
)

//line iflet.rei:1:1
type Opt interface{ isOpt() }

type OptHas struct {
	Value int
}

func (OptHas) isOpt() {}

type OptEmpty struct {
}

func (OptEmpty) isOpt() {}

//line iflet.rei:3:1
func unwrap_or(o Opt, d int) int {
	return func() int {
		switch __m1 := o.(type) {
		case OptHas:
			x := __m1.Value
			return x
		default:
			return d
		}
	}()
}

//line iflet.rei:7:1
func set99(r *int) {
	(*r) = 99
}

//line iflet.rei:11:1
func main() {
	n := 10
	set99((&n))
	fmt.Println((unwrap_or(OptHas{7}, 0) + n))
}
