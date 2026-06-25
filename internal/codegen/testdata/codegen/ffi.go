package main

import (
	"fmt"
	"rei.dev/std/option"
	"rei.dev/std/result"
	"strconv"
	"strings"
)

type Option[A any] = option.Option[A]
type OptionSome[A any] = option.OptionSome[A]
type OptionNone[A any] = option.OptionNone[A]

type Result[A any, E any] = result.Result[A, E]
type ResultOk[A any, E any] = result.ResultOk[A, E]
type ResultErr[A any, E any] = result.ResultErr[A, E]

// reiOptErr marshals a Go error into a rei Option<Error> (nil → None).
func reiOptErr(e error) Option[error] {
	if e == nil {
		return OptionNone[error]{}
	}
	return OptionSome[error]{e}
}

type Tuple2[T0 any, T1 any] struct {
	F0 T0
	F1 T1
}

// reilib_result_from_go folds a Go (value, error) pair into a Result.
func reilib_result_from_go[A any](pair Tuple2[A, Option[error]]) Result[A, error] {
	if e, ok := pair.F1.(OptionSome[error]); ok {
		return ResultErr[A, error]{e.Value}
	}
	return ResultOk[A, error]{pair.F0}
}

func parse_and_double(s string) Result[int, error] {
	__m1 := reilib_result_from_go(func() Tuple2[int, Option[error]] {
		__m2, __m3 := strconv.Atoi(s)
		return Tuple2[int, Option[error]]{__m2, reiOptErr(__m3)}
	}())
	if __m4, __is := __m1.(ResultErr[int, error]); __is {
		return ResultErr[int, error]{__m4.Error}
	}
	n := __m1.(ResultOk[int, error]).Value
	_ = n
	return ResultOk[int, error]{n * 2}
}

func main() {
	shout := strings.ToUpper("hello")
	r := func() int {
		switch __m5 := parse_and_double("21").(type) {
		case ResultOk[int, error]:
			v := __m5.Value
			return v
		case ResultErr[int, error]:
			return -1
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
			return -1
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
	fmt.Println(shout)
	fmt.Println(r + bad)
}
