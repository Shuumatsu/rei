package main

import (
	"fmt"
)

type Point struct {
	X int
	Y int
}

func sum(p Point) int {
	__m1 := p
	{
		x := __m1.X
		_ = x
		y := __m1.Y
		_ = y
		return x + y
	}
}

func first(p Point) int {
	__m2 := p
	{
		a := __m2.X
		_ = a
		return a
	}
}

func main() {
	p := Point{X: 3, Y: 4}
	fmt.Println(sum(p) + first(p))
}
