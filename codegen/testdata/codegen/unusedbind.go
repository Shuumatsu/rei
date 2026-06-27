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
}

func (TB) isT() {
}

type Pair interface {
	isPair()
}

type PairTwo struct {
	F0 int
	F1 int
}

func (PairTwo) isPair() {
}

type PairZero struct {
}

func (PairZero) isPair() {
}

type Box interface {
	isBox()
}

type BoxCell struct {
	Value int
	Tag   int
}

func (BoxCell) isBox() {
}

type BoxEmpty struct {
}

func (BoxEmpty) isBox() {
}

func unused(t T) int {
	switch __m1 := t.(type) {
	case TA:
		n := __m1.F0
		_ = n
		return 5
	case TB:
		return 6
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func used(t T) int {
	switch __m2 := t.(type) {
	case TA:
		n := __m2.F0
		_ = n
		return n + 1
	case TB:
		return 0
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func mixed(p Pair) int {
	switch __m3 := p.(type) {
	case PairTwo:
		x := __m3.F0
		_ = x
		y := __m3.F1
		_ = y
		return x
	case PairZero:
		return 0
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func record_unused(b Box) int {
	switch __m4 := b.(type) {
	case BoxCell:
		value := __m4.Value
		_ = value
		tag := __m4.Tag
		_ = tag
		return value
	case BoxEmpty:
		return 0
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func nested(t T, p Pair) int {
	switch __m5 := t.(type) {
	case TA:
		n := __m5.F0
		_ = n
		switch __m6 := p.(type) {
		case PairTwo:
			x := __m6.F0
			_ = x
			y := __m6.F1
			_ = y
			return x
		case PairZero:
			return 0
		default:
			panic("unreachable: non-exhaustive match")
		}
	case TB:
		return 0
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func main() {
	fmt.Println(unused(TA{1}) + used(TA{2}) + mixed(PairTwo{3, 4}))
	fmt.Println(record_unused(BoxCell{Value: 7, Tag: 9}) + nested(TA{1}, PairTwo{5, 6}))
}
