package main

import (
	"fmt"
	"rei.dev/std/option"
	"rei.dev/std/result"
	"rei.dev/std/tuple"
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

type Tuple2[T0 any, T1 any] = tuple.Tuple2[T0, T1]

// reilib_result_from_go folds a Go (value, error) pair into a Result.
func reilib_result_from_go[A any](pair Tuple2[A, Option[error]]) Result[A, error] {
	if e, ok := pair.F1.(OptionSome[error]); ok {
		return ResultErr[A, error]{e.F0}
	}
	return ResultOk[A, error]{pair.F0}
}

func parse_and_double(s string) Result[int, error] {
	return result.Try[int, error, int](reilib_result_from_go(func() Tuple2[int, Option[error]] {
		__m1, __m2 := strconv.Atoi(s)
		return Tuple2[int, Option[error]]{__m1, reiOptErr(__m2)}
	}()), func(n int) Result[int, error] {
		return ResultOk[int, error]{n * 2}
	})
}

func main() {
	shout := strings.ToUpper("hello")
	var r int
	switch __m3 := parse_and_double("21").(type) {
	case ResultOk[int, error]:
		v := __m3.F0
		_ = v
		r = v
	case ResultErr[int, error]:
		r = -1
	default:
		panic("unreachable: non-exhaustive match")
	}
	var bad int
	switch __m4 := parse_and_double("xyz").(type) {
	case ResultOk[int, error]:
		v := __m4.F0
		_ = v
		bad = v
	case ResultErr[int, error]:
		bad = -1
	default:
		panic("unreachable: non-exhaustive match")
	}
	fmt.Println(shout)
	fmt.Println(r + bad)
}
