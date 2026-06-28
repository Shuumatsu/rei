package main

import (
	"fmt"
	"rei.dev/std/result"
)

type Result[A any, E any] = result.Result[A, E]
type ResultOk[A any, E any] = result.ResultOk[A, E]
type ResultErr[A any, E any] = result.ResultErr[A, E]

func classify(r Result[bool, string]) int {
	__m1 := r
	__m2, __m3 := __m1.(ResultOk[bool, string])
	_ = __m2
	if __m3 && __m2.F0 == true {
		return 1
	}
	__m4, __m5 := __m1.(ResultOk[bool, string])
	_ = __m4
	if __m5 && __m4.F0 == false {
		return 2
	}
	__m6, __m7 := __m1.(ResultErr[bool, string])
	_ = __m6
	if __m7 {
		return 3
	}
	panic("unreachable: non-exhaustive match")
}

func main() {
	fmt.Println(classify(ResultOk[bool, string]{true}) + classify(ResultOk[bool, string]{false}) + classify(ResultErr[bool, string]{"no"}))
}
