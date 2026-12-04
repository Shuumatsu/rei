package main

import (
	"fmt"
)

func rebind_param(x int) int {
	x__1 := func() int {
		if x > 0 {
			return x
		} else {
			return 0
		}
	}()
	return x__1
}

func inner_used(c bool) int {
	var x int
	if c {
		{
			x__2 := 1
			x = x__2 + 10
		}
	} else {
		x = 3
	}
	return x
}

func inner_unused(c bool) int {
	var x int
	if c {
		{
			x__3 := 1
			_ = x__3
			x = 2
		}
	} else {
		x = 3
	}
	return x
}

func inner_match(n int) int {
	var y int
	switch n {
	case 0:
		{
			y__4 := 5
			y = y__4
		}
	default:
		{
			y__5 := n * 2
			_ = y__5
			y = 7
		}
	}
	return y
}

func closure_shadow() int {
	x := 1
	_ = x
	f := func(x int) int {
		return x + 1
	}
	return f(41)
}

func main() {
	x := 1
	_ = x
	x__6 := 2
	fmt.Println(x__6)
	fmt.Println(rebind_param(5))
	fmt.Println(inner_used(true))
	fmt.Println(inner_unused(true))
	fmt.Println(inner_match(0) + inner_match(4))
	fmt.Println(closure_shadow())
}
