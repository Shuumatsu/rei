package reiout

func inc(x int) int {
	return x + 1
}

func double(x int) int {
	return x * 2
}

func apply_once(n int) int {
	return inc(n)
}

func apply_twice(n int) int {
	return inc(double(n))
}

func WithExpr(a int, b int) int {
	return double(a + b)
}
