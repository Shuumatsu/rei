package main

import (
	"fmt"
)

type Point struct {
	X int
	Y int
}

func sum(p Point) int {
	return func() int {
		__m1 := p
		x := __m1.X
		y := __m1.Y
		return x + y
	}()
}

func first(p Point) int {
	return func() int {
		__m2 := p
		a := __m2.X
		return a
	}()
}

func main() {
	p := Point{X: 3, Y: 4}
	fmt.Println(sum(p) + first(p))
}
