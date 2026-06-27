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
	__m1 := safe_div(a, b)
	if __m2, __is := __m1.(ResultErr[int, string]); __is {
		return ResultErr[int, string]{__m2.F0}
	}
	x := __m1.(ResultOk[int, string]).F0
	_ = x
	__m3 := safe_div(x, c)
	if __m4, __is := __m3.(ResultErr[int, string]); __is {
		return ResultErr[int, string]{__m4.F0}
	}
	y := __m3.(ResultOk[int, string]).F0
	_ = y
	return ResultOk[int, string]{y + 1}
}

func main() {
	var r int
	switch __m5 := compute(100, 5, 2).(type) {
	case ResultOk[int, string]:
		v := __m5.F0
		_ = v
		r = v
	case ResultErr[int, string]:
		r = -1
	default:
		panic("unreachable: non-exhaustive match")
	}
	var bad int
	switch __m6 := compute(100, 0, 2).(type) {
	case ResultOk[int, string]:
		v := __m6.F0
		_ = v
		bad = v
	case ResultErr[int, string]:
		bad = -99
	default:
		panic("unreachable: non-exhaustive match")
	}
	fmt.Println(r + bad)
}
