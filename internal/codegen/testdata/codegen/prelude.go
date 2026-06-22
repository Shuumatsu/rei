package main

import (
	"fmt"
)

type Option[A any] interface{ isOption() }

type OptionSome[A any] struct {
	Value A
}

func (OptionSome[A]) isOption() {}

type OptionNone[A any] struct {
}

func (OptionNone[A]) isOption() {}

type Result[A any, E any] interface{ isResult() }

type ResultOk[A any, E any] struct {
	Value A
}

func (ResultOk[A, E]) isResult() {}

type ResultErr[A any, E any] struct {
	Error E
}

func (ResultErr[A, E]) isResult() {}

func reilib_list_filter[A any](xs []A, f func(A) bool) []A {
	var out []A
	for _, x := range xs {
		if f(x) {
			out = append(out, x)
		}
	}
	return out
}

func reilib_list_len[A any](xs []A) int { return len(xs) }

func reilib_list_map[A any, B any](xs []A, f func(A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return out
}

func reilib_option_map[A any, B any](o Option[A], f func(A) B) Option[B] {
	return func() Option[B] {
		switch __m1 := o.(type) {
		case OptionSome[A]:
			x := __m1.Value
			return OptionSome[B]{f(x)}
		case OptionNone[A]:
			return OptionNone[B]{}
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
}

//line prelude.rei:1:1
func safe_div(a int, b int) Result[int, string] {
	return func() Result[int, string] {
		if b == 0 {
			return ResultErr[int, string]{"divide by zero"}
		} else {
			return ResultOk[int, string]{(a / b)}
		}
	}()
}

//line prelude.rei:9:1
func describe(o Option[int]) int {
	return func() int {
		switch __m1 := o.(type) {
		case OptionSome[int]:
			x := __m1.Value
			return x
		case OptionNone[int]:
			return (-1)
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
}

//line prelude.rei:16:1
func main() {
	xs := []int{1, 2, 3, 4}
	doubled := reilib_list_map(xs, func(n int) int {
		return (n * 2)
	})
	total := reilib_list_len(reilib_list_filter(doubled, func(n int) bool {
		return (n > 4)
	}))
	r := safe_div(20, 4)
	v := func() int {
		switch __m2 := r.(type) {
		case ResultOk[int, string]:
			n := __m2.Value
			return n
		case ResultErr[int, string]:
			return 0
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
	opt := reilib_option_map(OptionSome[int]{100}, func(n int) int {
		return (n + 1)
	})
	fmt.Println(((total + v) + describe(opt)))
}
