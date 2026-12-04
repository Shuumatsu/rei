package main

import (
	"fmt"
	"rei.dev/std/tuple"
)

type Tuple2[T0 any, T1 any] = tuple.Tuple2[T0, T1]

func reilib_slice_len[A any](xs []A) int { return len(xs) }

func reilib_slice_map[A any, B any](xs []A, f func(A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return out
}

func apply2(f func(Tuple2[int, int]) int, p Tuple2[int, int]) int {
	return f(p)
}

func main() {
	add := func(__p0 Tuple2[int, int]) int {
		{
			__m1 := __p0
			a := __m1.F0
			_ = a
			b := __m1.F1
			_ = b
			return a + b
		}
	}
	pairs := []Tuple2[int, int]{Tuple2[int, int]{1, 2}, Tuple2[int, int]{3, 4}}
	sums := reilib_slice_map[Tuple2[int, int], int](pairs, func(__p0 Tuple2[int, int]) int {
		{
			__m2 := __p0
			a := __m2.F0
			_ = a
			b := __m2.F1
			_ = b
			return a + b
		}
	})
	fmt.Println(apply2(add, Tuple2[int, int]{10, 20}) + reilib_slice_len[int](sums))
}
