package main

import (
	"fmt"
)

type Point struct {
	X int
	Y int
}

type Box[A any] struct {
	Value A
	Tag   string
}

func Shift(p Point, dx int) Point {
	return func() Point {
		__m1 := p
		__m1.X = p.X + dx
		return __m1
	}()
}

func main() {
	p := Point{X: 1, Y: 2}
	q := Shift(p, 10)
	b := Box[int]{Value: q.Y, Tag: "hi"}
	fmt.Println(q.X + b.Value)
}
