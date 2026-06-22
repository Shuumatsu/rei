package main

import (
	"fmt"
)

type Result[A any, E any] interface{ isResult() }

type ResultOk[A any, E any] struct {
	Value A
}

func (ResultOk[A, E]) isResult() {}

type ResultErr[A any, E any] struct {
	Error E
}

func (ResultErr[A, E]) isResult() {}

//line use_result.rei:1:1
func safe_div(a int, b int) Result[int, string] {
	return func() Result[int, string] {
		if b == 0 {
			return ResultErr[int, string]{"div by zero"}
		} else {
			return ResultOk[int, string]{(a / b)}
		}
	}()
}

//line use_result.rei:5:1
func compute(a int, b int, c int) Result[int, string] {
	__m1 := safe_div(a, b)
	if __m2, __is := __m1.(ResultErr[int, string]); __is {
		return ResultErr[int, string]{__m2.Error}
	}
	x := __m1.(ResultOk[int, string]).Value
	_ = x
	__m3 := safe_div(x, c)
	if __m4, __is := __m3.(ResultErr[int, string]); __is {
		return ResultErr[int, string]{__m4.Error}
	}
	y := __m3.(ResultOk[int, string]).Value
	_ = y
	return ResultOk[int, string]{(y + 1)}
}

//line use_result.rei:11:1
func main() {
	r := func() int {
		switch __m5 := compute(100, 5, 2).(type) {
		case ResultOk[int, string]:
			v := __m5.Value
			return v
		case ResultErr[int, string]:
			return (-1)
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
	bad := func() int {
		switch __m6 := compute(100, 0, 2).(type) {
		case ResultOk[int, string]:
			v__1 := __m6.Value
			return v__1
		case ResultErr[int, string]:
			return (-99)
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
	fmt.Println((r + bad))
}
