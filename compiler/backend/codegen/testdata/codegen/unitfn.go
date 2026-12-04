package main

import (
	"fmt"
)

func reilib_slice_map[A any, B any](xs []A, f func(A) B) []B {
	out := make([]B, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return out
}

type Shape interface {
	isShape()
	Show() struct{}
}

type ShapeCircle struct {
	F0 int
}

func (ShapeCircle) isShape() {
}

type ShapeSquare struct {
	F0 int
}

func (ShapeSquare) isShape() {
}

func reiM_Shape_show(self Shape) struct{} {
	switch __m1 := self.(type) {
	case ShapeCircle:
		r := __m1.F0
		_ = r
		fmt.Println(r)
		return struct{}{}
	case ShapeSquare:
		s := __m1.F0
		_ = s
		fmt.Println(s * s)
		return struct{}{}
	default:
		panic("unreachable: non-exhaustive match")
	}
}

func (self ShapeCircle) Show() struct{} {
	return reiM_Shape_show(self)
}

func (self ShapeSquare) Show() struct{} {
	return reiM_Shape_show(self)
}

type Shower interface {
	Show() struct{}
}

type Counter struct {
	N int
}

func (self Counter) Show() struct{} {
	fmt.Println(self.N)
	return struct{}{}
}

func (self *Counter) Bump() struct{} {
	self.N = self.N + 1
	return struct{}{}
}

func work() struct{} {
	fmt.Println("work")
	return struct{}{}
}

func twice(f func() struct{}) struct{} {
	f()
	return f()
}

func apply[A any, B any](f func(A) B, x A) B {
	return f(x)
}

func pick(loud bool) func(int) struct{} {
	if loud {
		return func(__a0 int) struct{} {
			fmt.Println(__a0)
			return struct{}{}
		}
	} else {
		return func(n int) struct{} {
			return struct{}{}
		}
	}
}

func show_all(xs []Shower) struct{} {
	_ = reilib_slice_map[Shower, struct{}](xs, func(x Shower) struct{} {
		return x.Show()
	})
	return struct{}{}
}

func main() {
	twice(work)
	u := work()
	v := apply[int, struct{}](pick(true), 3)
	var w struct{}
	if u == v {
		{
			fmt.Println("same")
			w = struct{}{}
		}
	} else {
		w = struct{}{}
	}
	c := Counter{N: 1}
	c.Bump()
	show_all([]Shower{c, ShapeSquare{2}})
	hooks := []func() struct{}{work, func() struct{} {
		fmt.Println("closure")
		return struct{}{}
	}}
	_ = reilib_slice_map[func() struct{}, struct{}](hooks, func(h func() struct{}) struct{} {
		return h()
	})
	_ = w
}
