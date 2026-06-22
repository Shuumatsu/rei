package main

import (
	"fmt"
)

//line slice.rei:1:1
func compute() int {
	x := (2 + 3)
	return (x * 7)
}

//line slice.rei:6:1
func main() {
	fmt.Println(compute())
}
