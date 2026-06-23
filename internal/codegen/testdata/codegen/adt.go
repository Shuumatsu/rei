package main

import (
	"fmt"
)

type Shape interface {
	isShape()
}

type ShapeCircle struct {
	Radius float64
}

func (ShapeCircle) isShape() {
}

type ShapeRect struct {
	W float64
	H float64
}

func (ShapeRect) isShape() {
}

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

func Area(s Shape) float64 {
	return func() float64 {
		switch __m1 := s.(type) {
		case ShapeCircle:
			r := __m1.Radius
			return 3.14159 * r * r
		case ShapeRect:
			w := __m1.W
			h := __m1.H
			return w * h
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
}

func name(c Color) int {
	return func() int {
		switch c.(type) {
		case ColorRed:
			return 1
		case ColorGreen:
			return 2
		case ColorBlue:
			return 3
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
}

func main() {
	s := ShapeCircle{2.0}
	_ = s
	fmt.Println(name(ColorGreen{}))
}
