package main

import (
	"fmt"
	"rei.dev/std/tuple"
)

type Tuple2[T0 any, T1 any] = tuple.Tuple2[T0, T1]

type Point struct {
	X int
	Y int
}

func fromTuple() int {
	__m1 := Tuple2[int, Point]{4, Point{X: 5, Y: 6}}
	b := __m1.F0
	_ = b
	x := __m1.F1.X
	_ = x
	y := __m1.F1.Y
	_ = y
	return b + x + y
}

func fromRecord() int {
	__m2 := Point{X: 11, Y: 22}
	x := __m2.X
	_ = x
	y := __m2.Y
	_ = y
	return x + y
}

func main() {
	fmt.Println(fromTuple() + fromRecord())
}
