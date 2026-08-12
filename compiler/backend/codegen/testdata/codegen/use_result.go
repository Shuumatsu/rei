package main

import (
	"fmt"
	"rei.dev/std/result"
)

type Result[A any, E any] = result.Result[A, E]
type ResultOk[A any, E any] = result.ResultOk[A, E]
type ResultErr[A any, E any] = result.ResultErr[A, E]

func safe_div(a int, b int) Result[int, string] {
	if b == 0 {
		return ResultErr[int, string]{"div by zero"}
	} else {
		return ResultOk[int, string]{a / b}
	}
}

func compute(a int, b int, c int) Result[int, string] {
	return result.Try[int, string, int](safe_div(a, b), func(x int) Result[int, string] {
		return result.Try[int, string, int](safe_div(x, c), func(y int) Result[int, string] {
			return ResultOk[int, string]{y + 1}
		})
	})
}

func main() {
	var r int
	switch __m1 := compute(100, 5, 2).(type) {
	case ResultOk[int, string]:
		v := __m1.F0
		_ = v
		r = v
	case ResultErr[int, string]:
		r = -1
	default:
		panic("unreachable: non-exhaustive match")
	}
	var bad int
	switch __m2 := compute(100, 0, 2).(type) {
	case ResultOk[int, string]:
		v := __m2.F0
		_ = v
		bad = v
	case ResultErr[int, string]:
		bad = -99
	default:
		panic("unreachable: non-exhaustive match")
	}
	fmt.Println(r + bad)
}
