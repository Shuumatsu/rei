package main

import (
	"fmt"
)

type P struct {
	X int
}

func get(p *P) int {
	return p.X
}

func (self P) ViaFn() int {
	return get(&self)
}

func (self P) Copy() P {
	return self
}

func (self P) Alias() int {
	s := &self
	return s.X + get(s)
}

func (self P) Later() func() int {
	return func() int {
		return get(&self) + self.X
	}
}

func (self P) Twice() int {
	return self.ViaFn() + self.X
}

type Node struct {
	Val int
}

func (self__1 Node) Walk(other__2 *Node, n__3 int) int {
	for {
		self, other, n := self__1, other__2, n__3
		if n == 0 {
			return self.Val
		} else {
			{
				self__1, other__2, n__3 = *other, &self, n-1
				continue
			}
		}
	}
}

func (self__4 Node) Alias(n__5 int) int {
	for {
		self, n := self__4, n__5
		s := &self
		if n == 0 {
			return s.Val
		} else {
			{
				self__4, n__5 = *s, n-1
				continue
			}
		}
	}
}

func main() {
	p := P{X: 7}
	fmt.Println(p.ViaFn())
	fmt.Println(p.Copy().X)
	fmt.Println(p.Alias())
	fmt.Println(p.Later()())
	fmt.Println(p.Twice())
	a := Node{Val: 1}
	b := Node{Val: 2}
	fmt.Println(a.Walk(&b, 3))
	fmt.Println(a.Walk(&b, 100000000))
	fmt.Println(a.Alias(2))
}
