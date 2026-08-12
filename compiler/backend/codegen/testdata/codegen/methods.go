package main

import (
	"fmt"
)

type Point struct {
	X int
	Y int
}

type Area interface {
	Area() int
}

type Shape interface {
	isShape()
	Area() int
}

type ShapeSquare struct {
	F0 int
}

func (ShapeSquare) isShape() {
}

type ShapeWide struct {
	F0 int
	F1 int
}

func (ShapeWide) isShape() {
}

func (self Point) Manhattan() int {
	return self.X + self.Y
}

func reiM_Shape_area(self Shape) int {
	switch __m1 := self.(type) {
	case ShapeSquare:
		s := __m1.F0
		_ = s
		return s * s
	case ShapeWide:
		w := __m1.F0
		_ = w
		h := __m1.F1
		_ = h
		return w * h
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func (self ShapeSquare) Area() int {
	return reiM_Shape_area(self)
}

func (self ShapeWide) Area() int {
	return reiM_Shape_area(self)
}

func main() {
	p := Point{X: 3, Y: 4}
	var sq Shape = ShapeSquare{5}
	fmt.Println(p.Manhattan() + sq.Area())
}
