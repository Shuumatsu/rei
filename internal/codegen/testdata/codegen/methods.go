package main

import (
	"fmt"
	"reflect"
)

//line methods.rei:1:1
type Point struct {
	X int
	Y int
}

func (self Point) Show() string { return fmt.Sprintf("%v", self) }

func (self Point) Eq(o Point) bool { return reflect.DeepEqual(self, o) }

//line methods.rei:3:1
type Area interface {
	Area() int
}

//line methods.rei:7:1
type Shape interface {
	isShape()
	Area
}

type ShapeSquare struct {
	Side int
}

func (ShapeSquare) isShape() {}

type ShapeWide struct {
	W int
	H int
}

func (ShapeWide) isShape() {}

//line methods.rei:10:3
func (self *Point) Manhattan() int {
	return (self.X + self.Y)
}

//line methods.rei:16:3
func reimethod_Shape_area(self Shape) int {
	return func() int {
		switch __m1 := self.(type) {
		case ShapeSquare:
			s := __m1.Side
			return (s * s)
		case ShapeWide:
			w := __m1.W
			h := __m1.H
			return (w * h)
		default:
			panic("unreachable: non-exhaustive match")
		}
	}()
}
func (self ShapeSquare) Area() int {
	return reimethod_Shape_area(self)
}
func (self ShapeWide) Area() int {
	return reimethod_Shape_area(self)
}

//line methods.rei:24:1
func main() {
	p := Point{X: 3, Y: 4}
	sq := ShapeSquare{5}
	fmt.Println((p.Manhattan() + sq.Area()))
}
