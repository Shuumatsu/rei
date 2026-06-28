package main

import (
	"cmp"
	"fmt"
)

func id[A any](x A) A {
	return x
}

func first[A any, B any](p A, q B) A {
	return p
}

func max3[T cmp.Ordered](a T, b T, c T) T {
	return a
}

func main() {
	fmt.Println(id[int](42))
}
