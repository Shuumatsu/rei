package main

import (
	"fmt"
)

type T interface {
	isT()
}

type TA struct {
	F0 int
}

func (TA) isT() {
}

type TB struct {
	F0 int
}

func (TB) isT() {
}

type TC struct {
}

func (TC) isT() {
}

func shadow(s T, x int) int {
	switch __m1 := s.(type) {
	case TA:
		x := __m1.F0
		_ = x
		return x + x
	case TB:
		y := __m1.F0
		_ = y
		return y + x
	case TC:
		return x
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func siblings(s T) int {
	switch __m2 := s.(type) {
	case TA:
		n := __m2.F0
		_ = n
		return n + 1
	case TB:
		n := __m2.F0
		_ = n
		return n + 2
	case TC:
		return 0
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func vswitch(b bool) int {
	switch __m3 := b; __m3 {
	case true:
		return 1
	case false:
		return 2
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func main() {
	fmt.Println(shadow(TA{3}, 100) + siblings(TB{5}) + vswitch(true))
}
