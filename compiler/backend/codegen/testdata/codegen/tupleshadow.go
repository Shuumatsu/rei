package main

import (
	"fmt"
	"rei.dev/std/tuple"
)

type Tuple2[T0 any, T1 any] = tuple.Tuple2[T0, T1]

func classify(t Tuple2[int, int], a int) int {
	__m1 := t
	if __m1.F0 == 0 {
		b := __m1.F1
		_ = b
		return b + a
	}
	if __m1.F1 == 0 {
		a := __m1.F0
		_ = a
		return a
	}
	{
		a := __m1.F0
		_ = a
		b := __m1.F1
		_ = b
		return a + b
	}
}

func main() {
	fmt.Println(classify(Tuple2[int, int]{0, 7}, 100) + classify(Tuple2[int, int]{3, 0}, 100) + classify(Tuple2[int, int]{2, 4}, 100))
}
