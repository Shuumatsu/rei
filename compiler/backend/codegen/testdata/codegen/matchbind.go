package main

import (
	"fmt"
)

func double_or_one(n int) int {
	__m1 := n
	switch __m1 {
	case 0:
		return 1
	default:
		k := __m1
		_ = k
		return k * 2
	}
}

func label(s string) string {
	__m2 := s
	switch __m2 {
	case "":
		return "empty"
	default:
		other := __m2
		_ = other
		return other
	}
}

func upper_a(c byte) byte {
	__m3 := c
	switch __m3 {
	case 97:
		return 65
	default:
		other := __m3
		_ = other
		return other
	}
}

func main() {
	fmt.Println(double_or_one(0) + double_or_one(4))
	fmt.Println(label(""))
	fmt.Println(label("named"))
	fmt.Println(func() int {
		if upper_a(97) == 65 && upper_a(122) == 122 {
			return 1
		} else {
			return 0
		}
	}())
}
