package main

import (
	"fmt"
	"rei.dev/std/result"
)

type Result[A any, E any] = result.Result[A, E]
type ResultOk[A any, E any] = result.ResultOk[A, E]
type ResultErr[A any, E any] = result.ResultErr[A, E]

func reilib_slice_append[A any](xs []A, x A) []A { return append(xs, x) }

func reilib_slice_len[A any](xs []A) int { return len(xs) }

func count(n__1 int, acc__2 int) int {
	for {
		n, acc := n__1, acc__2
		if n == 0 {
			return acc
		} else {
			{
				n__1, acc__2 = n-1, acc+1
				continue
			}
		}
	}
}

func collect(i__3 int, acc__4 []func() int) []func() int {
	for {
		i, acc := i__3, acc__4
		if i >= 3 {
			return acc
		} else {
			{
				i__3, acc__4 = i+1, reilib_slice_append[func() int](acc, func() int {
					return i
				})
				continue
			}
		}
	}
}

func swap(a__5 int, b__6 int, n__7 int) int {
	for {
		a, b, n := a__5, b__6, n__7
		if n == 0 {
			return a*10 + b
		} else {
			{
				a__5, b__6, n__7 = b, a, n-1
				continue
			}
		}
	}
}

func unused(n__8 int, ignored__9 int) int {
	for {
		n := n__8
		if n == 0 {
			return 0
		} else {
			{
				n__8, ignored__9 = n-1, n
				continue
			}
		}
	}
}

func shadowed(n__11 int, x__12 int) int {
	for {
		n := n__11
		x__10 := n * 2
		if n == 0 {
			return x__10
		} else {
			{
				n__11, x__12 = n-1, x__10
				continue
			}
		}
	}
}

func spin(n__13 int) struct{} {
	for {
		n := n__13
		if n > 0 {
			{
				n__13 = n - 1
				continue
			}
		} else {
			return struct{}{}
		}
	}
}

func last[A any](xs__14 []A, fallback__15 A) A {
	for {
		xs, fallback := xs__14, fallback__15
		__m1 := xs
		if len(__m1) >= 1 {
			x := __m1[0]
			_ = x
			rest := __m1[1:]
			_ = rest
			xs__14, fallback__15 = rest, x
			continue
		}
		return fallback
	}
}

func evens(n__16 int, found__17 int) int {
	for {
		n, found := n__16, found__17
		__m2 := n
		if __m2 == 0 {
			return found
		}
		{
			k := __m2
			_ = k
			if k%2 == 0 {
				n__16, found__17 = k-1, found+1
				continue
			}
		}
		{
			k := __m2
			_ = k
			n__16, found__17 = k-1, found
			continue
		}
	}
}

func digits(n__18 int, acc__19 int) int {
	for {
		n, acc := n__18, acc__19
		switch n {
		case 0:
			return acc
		default:
			n__18, acc__19 = n/10, acc+1
			continue
		}
	}
}

type Counter struct {
	Value int
	Step  int
}

func (self *Counter) AdvanceBy(times__20 int) struct{} {
	for {
		times := times__20
		if times > 0 {
			{
				self.Value = self.Value + self.Step
				times__20 = times - 1
				continue
			}
		} else {
			return struct{}{}
		}
	}
}

func (self Counter) SumTo(n__21 int, acc__22 int) int {
	for {
		n, acc := n__21, acc__22
		if n == 0 {
			return acc + self.Value
		} else {
			{
				n__21, acc__22 = n-1, acc+n
				continue
			}
		}
	}
}

func (self__23 Counter) Drain(acc__24 int) int {
	for {
		self, acc := self__23, acc__24
		if self.Value == 0 {
			return acc
		} else {
			{
				rest := Counter{Value: self.Value - 1, Step: self.Step}
				self__23, acc__24 = rest, acc+self.Step
				continue
			}
		}
	}
}

func (self__25 *Counter) Pass(other__26 *Counter, n__27 int) struct{} {
	for {
		self, other, n := self__25, other__26, n__27
		if n > 0 {
			{
				self.Value = self.Value + 1
				self__25, other__26, n__27 = other, self, n-1
				continue
			}
		} else {
			return struct{}{}
		}
	}
}

func (self__28 Counter) Peek(other__29 *Counter, n__30 int) int {
	for {
		self, other, n := self__28, other__29, n__30
		if n == 0 {
			return self.Value
		} else {
			{
				self__28, other__29, n__30 = *other, other, n-1
				continue
			}
		}
	}
}

type Chain interface {
	isChain()
	Total(int) int
}

type ChainEnd struct {
}

func (ChainEnd) isChain() {
}

type ChainLink struct {
	F0 int
	F1 Chain
}

func (ChainLink) isChain() {
}

func reiM_Chain_total(self__31 Chain, acc__32 int) int {
	for {
		self, acc := self__31, acc__32
		switch __m3 := self.(type) {
		case ChainEnd:
			return acc
		case ChainLink:
			n := __m3.F0
			_ = n
			rest := __m3.F1
			_ = rest
			self__31, acc__32 = rest, acc+n
			continue
		default:
			panic("unreachable: non-exhaustive match")
		}
	}
}

func (self ChainEnd) Total(acc int) int {
	return reiM_Chain_total(self, acc)
}

func (self ChainLink) Total(acc int) int {
	return reiM_Chain_total(self, acc)
}

func Chain_build(n__33 int, acc__34 Chain) Chain {
	for {
		n, acc := n__33, acc__34
		if n == 0 {
			return acc
		} else {
			{
				n__33, acc__34 = n-1, ChainLink{n, acc}
				continue
			}
		}
	}
}

func factorial(n int) int {
	if n <= 1 {
		return 1
	} else {
		return n * factorial(n-1)
	}
}

func all_positive(xs []int, i int) bool {
	return i >= reilib_slice_len[int](xs) || xs[i] > 0 && all_positive(xs, i+1)
}

func in_closure(n int) int {
	f := func(k int) int {
		if k == 0 {
			return 0
		} else {
			return in_closure(k - 1)
		}
	}
	return f(n)
}

func in_let(n int) int {
	var r int
	if n == 0 {
		r = 0
	} else {
		r = in_let(n - 1)
	}
	return r
}

func half(n int) Result[int, string] {
	if n%2 == 0 {
		return ResultOk[int, string]{n / 2}
	} else {
		return ResultErr[int, string]{"odd"}
	}
}

func halve(n int, steps int) Result[int, string] {
	if n == 1 {
		return ResultOk[int, string]{steps}
	} else {
		return result.Try[int, string, int](half(n), func(h int) Result[int, string] {
			return halve(h, steps+1)
		})
	}
}

func widen[A any](x A, n int) int {
	if n == 0 {
		return 0
	} else {
		return widen[int](n, n-1)
	}
}

func main() {
	fs := collect(0, []func() int{})
	c := Counter{Value: 0, Step: 2}
	c.AdvanceBy(3)
	d := Counter{Value: 100, Step: 1}
	c.Pass(&d, 4)
	spin(3)
	var halved int
	switch __m4 := halve(64, 0).(type) {
	case ResultOk[int, string]:
		v := __m4.F0
		_ = v
		halved = v
	case ResultErr[int, string]:
		halved = -1
	default:
		panic("unreachable: non-exhaustive match")
	}
	fmt.Println(count(5, 0) + fs[0]()*100 + fs[1]()*10 + fs[2]())
	fmt.Println(swap(1, 2, 3) + unused(5, 0) + shadowed(3, 9))
	fmt.Println(last[int]([]int{1, 2, 3}, 0) + evens(10, 0) + digits(12345, 0))
	fmt.Println(c.Value*1000 + d.Value + c.SumTo(4, 0))
	fmt.Println(Counter{Value: 3, Step: 5}.Drain(0) + c.Peek(&d, 2))
	fmt.Println(Chain_build(4, ChainEnd{}).Total(0))
	fmt.Println(factorial(5) + in_closure(3) + in_let(3) + halved + widen[string]("s", 3))
	fmt.Println(func() int {
		if all_positive([]int{1, 2, 3}, 0) {
			return 1
		} else {
			return 0
		}
	}())
}
