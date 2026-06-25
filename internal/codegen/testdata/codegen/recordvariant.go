package main

import (
	"fmt"
)

type Shape interface {
	isShape()
}

type ShapeCircle struct {
	F0 int
}

func (ShapeCircle) isShape() {
}

type ShapeRect struct {
	Width  int
	Height int
}

func (ShapeRect) isShape() {
}

func area(s Shape) int {
	return func() int {
		switch __m1 := s.(type) {
		case ShapeCircle:
			r := __m1.F0
			return 3 * r * r
		case ShapeRect:
			width := __m1.Width
			height := __m1.Height
			return width * height
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
}

func main() {
	fmt.Println(area(ShapeCircle{5}) + area(ShapeRect{Width: 3, Height: 4}))
}
