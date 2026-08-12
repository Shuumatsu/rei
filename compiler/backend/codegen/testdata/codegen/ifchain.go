package main

import (
	"fmt"
	"rei.dev/std/option"
)

type Option[A any] = option.Option[A]
type OptionSome[A any] = option.OptionSome[A]
type OptionNone[A any] = option.OptionNone[A]

type Color interface {
	isColor()
}

type ColorRed struct {
}

func (ColorRed) isColor() {
}

type ColorGreen struct {
}

func (ColorGreen) isColor() {
}

type ColorBlue struct {
}

func (ColorBlue) isColor() {
}

func classify(c Color, flag bool) int {
	__m1 := c
	__m2, __m3 := __m1.(ColorRed)
	_ = __m2
	if __m3 {
		return 1
	}
	__m4, __m5 := __m1.(ColorGreen)
	_ = __m4
	if __m5 {
		if flag {
			return 2
		}
	}
	__m6, __m7 := __m1.(ColorGreen)
	_ = __m6
	if __m7 {
		return 3
	}
	{
		other := __m1
		_ = other
		if flag {
			return 4
		}
	}
	return 5
}

func sum_head(xs []int) int {
	__m8 := xs
	if len(__m8) >= 1 {
		h := __m8[0]
		_ = h
		t := __m8[1:]
		_ = t
		return h
	}
	return 0
}

type Flag interface {
	isFlag()
}

type FlagOn struct {
}

func (FlagOn) isFlag() {
}

type FlagOff struct {
}

func (FlagOff) isFlag() {
}

func nested(o Option[Flag]) int {
	__m9 := o
	__m10, __m11 := __m9.(OptionSome[Flag])
	_ = __m10
	__m12, __m13 := __m10.F0.(FlagOn)
	_ = __m12
	if __m11 && __m13 {
		return 1
	}
	__m14, __m15 := __m9.(OptionSome[Flag])
	_ = __m14
	if __m15 {
		return 2
	}
	__m16, __m17 := __m9.(OptionNone[Flag])
	_ = __m16
	if __m17 {
		return 0
	}
	panic("unreachable: non-exhaustive match")
}

func main() {
	fmt.Println(classify(ColorGreen{}, true) + sum_head([]int{1, 2, 3}) + nested(OptionSome[Flag]{FlagOn{}}))
}
