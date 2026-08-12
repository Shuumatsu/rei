package main

import (
	"fmt"
)

type Tuple1[T0 any] struct{ F0 T0 }

func first(t Tuple1[int]) int {
	__m1 := t
	x := __m1.F0
	_ = x
	return x
}

func main() {
	t := Tuple1[int]{7}
	fmt.Println(first(t) + t.F0)
}
