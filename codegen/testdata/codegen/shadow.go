package main

import (
	"fmt"
)

func f(x int) int {
	x__1 := x + 1
	x__2 := x__1 * 2
	x__3 := x__2 + 100
	return x__3
}

func main() {
	fmt.Println(f(5))
}
