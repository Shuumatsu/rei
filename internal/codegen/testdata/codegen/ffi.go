package main

import (
	"fmt"
	"rei.dev/std/result"
	"strconv"
	"strings"
)

type Result[A any, E any] = result.Result[A, E]
type ResultOk[A any, E any] = result.ResultOk[A, E]
type ResultErr[A any, E any] = result.ResultErr[A, E]

//line ffi.rei:4:1
func parse_and_double(s string) Result[int, error] {
	__m1 := func() Result[int, error] {
		__m2, __m3 := strconv.Atoi(s)
		if __m3 != nil {
			return ResultErr[int, error]{__m3}
		}
		return ResultOk[int, error]{__m2}
	}()
	if __m4, __is := __m1.(ResultErr[int, error]); __is {
		return ResultErr[int, error]{__m4.Error}
	}
	n := __m1.(ResultOk[int, error]).Value
	_ = n
	return ResultOk[int, error]{(n * 2)}
}

//line ffi.rei:9:1
func main() {
	shout := strings.ToUpper("hello")
	r := func() int {
		switch __m5 := parse_and_double("21").(type) {
		case ResultOk[int, error]:
			v := __m5.Value
			return v
		case ResultErr[int, error]:
			return (-1)
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
	bad := func() int {
		switch __m6 := parse_and_double("xyz").(type) {
		case ResultOk[int, error]:
			v__1 := __m6.Value
			return v__1
		case ResultErr[int, error]:
			return (-1)
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
	fmt.Println(shout)
	fmt.Println((r + bad))
}
