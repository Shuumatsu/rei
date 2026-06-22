package main

import (
	"cmp"
	"fmt"
)

//line generics.rei:1:1
func id[A any](x A) A {
	return x
}

//line generics.rei:5:1
func first[A any, B any](p A, q B) A {
	return p
}

//line generics.rei:9:1
func max3[T cmp.Ordered](a T, b T, c T) T {
	return a
}

//line generics.rei:13:1
func main() {
	fmt.Println(id(42))
}
