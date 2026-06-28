package main

import (
	"cmp"
	"fmt"
)

func less[A cmp.Ordered](x A, y A) bool {
	return x < y
}

func eq[A comparable](x A, y A) bool {
	return x == y
}

func add8(x int8, y int8) int8 {
	return x + y
}

func mulf(x float32, y float32) float32 {
	return x * y
}

func band(x byte, y byte) byte {
	return x & y
}

func main() {
	_ = add8(1, 2)
	_ = mulf(1.0, 2.0)
	_ = band(1, 2)
	_ = less[int](1, 2)
	_ = eq[int](1, 2)
	fmt.Println(0)
}
