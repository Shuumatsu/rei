package main

import (
	"fmt"
)

func reilib_slice_len[A any](xs []A) int { return len(xs) }

func fill(s []int) struct{} {
	s[0] = 99
	return struct{}{}
}

func ranges(xs []int) int {
	a := xs[1:3]
	b := xs[0 : 2+1]
	c := xs[2:]
	d := xs[:2]
	e := xs[:]
	return reilib_slice_len[int](a) + reilib_slice_len[int](b) + reilib_slice_len[int](c) + reilib_slice_len[int](d) + reilib_slice_len[int](e)
}

func main() {
	xs := []int{10, 20, 30, 40}
	fill(xs[1:3])
	fmt.Println(ranges(xs) + xs[1])
}
