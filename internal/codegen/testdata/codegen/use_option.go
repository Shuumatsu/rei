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

//line use_option.rei:1:1
func half(n int) Option[int] {
	return func() Option[int] {
		if (n % 2) == 0 {
			return OptionSome[int]{(n / 2)}
		} else {
			return OptionNone[int]{}
		}
	}()
}

//line use_option.rei:5:1
func chain(n int) Option[int] {
	__m1 := half(n)
	if _, __is := __m1.(OptionNone[int]); __is {
		return OptionNone[int]{}
	}
	a := __m1.(OptionSome[int]).Value
	_ = a
	__m2 := half(a)
	if _, __is := __m2.(OptionNone[int]); __is {
		return OptionNone[int]{}
	}
	b := __m2.(OptionSome[int]).Value
	_ = b
	return OptionSome[int]{(b + 1)}
}

//line use_option.rei:11:1
func with_cb(x int, k func(int) int) int {
	return k((x + 10))
}

//line use_option.rei:15:1
func general(n int) int {
	return with_cb(n, func(v int) int {
		return func() int {
			return (v * 2)
		}()
	})
}

//line use_option.rei:20:1
func main() {
	r := func() int {
		switch __m3 := chain(8).(type) {
		case OptionSome[int]:
			v := __m3.Value
			return v
		case OptionNone[int]:
			return (-1)
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
	fmt.Println((r + general(5)))
}
