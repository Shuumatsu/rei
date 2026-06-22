package main

import (
	"fmt"
)

//line mutation.rei:1:1
type Counter struct {
	Value int
}

//line mutation.rei:3:1
func bump(c *Counter) {
	c.Value = (c.Value + 1)
}

//line mutation.rei:7:1
func double(x int) int {
	return (x * 2)
}

//line mutation.rei:8:1
func inc(x int) int {
	return (x + 1)
}

//line mutation.rei:10:1
func main() {
	total := 0
	total += 5
	total = (total * 2)
	piped := inc(double(3))
	fmt.Println((total + piped))
}
