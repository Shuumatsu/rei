package main

import (
	"fmt"
)

//line records.rei:1:1
type Point struct {
	X int
	Y int
}

//line records.rei:3:1
type Box[A any] struct {
	Value A
	Tag   string
}

//line records.rei:5:1
func Shift(p Point, dx int) Point {
	return func() Point { __u := p; __u.X = (p.X + dx); return __u }()
}

//line records.rei:9:1
func main() {
	p := Point{X: 1, Y: 2}
	q := Shift(p, 10)
	b := Box[int]{Value: q.Y, Tag: "hi"}
	fmt.Println((q.X + b.Value))
}
