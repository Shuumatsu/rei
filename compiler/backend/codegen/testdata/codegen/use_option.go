package main

import (
	"fmt"
	"rei.dev/std/option"
)

type Option[A any] = option.Option[A]
type OptionSome[A any] = option.OptionSome[A]
type OptionNone[A any] = option.OptionNone[A]

func half(n int) Option[int] {
	if n%2 == 0 {
		return OptionSome[int]{n / 2}
	} else {
		return OptionNone[int]{}
	}
}

func chain(n int) Option[int] {
	return option.Then[int, int](half(n), func(a int) Option[int] {
		return option.Then[int, int](half(a), func(b int) Option[int] {
			return OptionSome[int]{b + 1}
		})
	})
}

func with_cb(x int, k func(int) int) int {
	return k(x + 10)
}

func general(n int) int {
	return with_cb(n, func(v int) int {
		return v * 2
	})
}

func main() {
	var r int
	switch __m1 := chain(8).(type) {
	case OptionSome[int]:
		v := __m1.F0
		_ = v
		r = v
	case OptionNone[int]:
		r = -1
	default:
		panic("unreachable: non-exhaustive match")
	}
	fmt.Println(r + general(5))
}
