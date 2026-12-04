package main

import (
	"fmt"
)

type Counter struct {
	Value int
}

func bump(c *Counter) struct{} {
	c.Value = c.Value + 1
	return struct{}{}
}

func double(x int) int {
	return x * 2
}

func inc(x int) int {
	return x + 1
}

func main() {
	total := 0
	total = total + 5
	total = total * 2
	piped := inc(double(3))
	fmt.Println(total + piped)
}
