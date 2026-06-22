package main

import (
	"fmt"
)

type Tuple2[T0 any, T1 any] struct {
	F0 T0
	F1 T1
}

//line tuples.rei:1:1
func divmod(a int, b int) Tuple2[int, int] {
	return Tuple2[int, int]{(a / b), (a % b)}
}

//line tuples.rei:5:1
func main() {
	t := divmod(17, 5)
	__m1 := t
	q := __m1.F0
	_ = q
	r := __m1.F1
	_ = r
	fmt.Println((((q * 100) + r) + t.F0))
}
