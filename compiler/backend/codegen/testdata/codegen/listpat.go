package main

import (
	"fmt"
)

func reilib_slice_len[A any](xs []A) int { return len(xs) }

func classify(xs []int) int {
	__m1 := xs
	if len(__m1) == 0 {
		return 0
	}
	if len(__m1) == 1 {
		x := __m1[0]
		_ = x
		return x
	}
	if len(__m1) >= 2 {
		x := __m1[0]
		_ = x
		y := __m1[1]
		_ = y
		rest := __m1[2:]
		_ = rest
		return x + y + reilib_slice_len[int](rest)
	}
	return 99
}

func main() {
	fmt.Println(classify([]int{}) + classify([]int{7}) + classify([]int{2, 3, 4, 5}))
}
