package main

import (
	"fmt"
	"sync"
)

func work() struct{} {
	fmt.Println("work")
	return struct{}{}
}

func make_worker(tag string) func() struct{} {
	return func() struct{} {
		fmt.Println(tag)
		return struct{}{}
	}
}

func spawn(wg *sync.WaitGroup, f func() struct{}) struct{} {
	wg.Go(func(__m1 func() struct{}) func() {
		return func() {
			__m1()
		}
	}(f))
	return struct{}{}
}

func main() {
	wg := sync.WaitGroup{}
	wg.Go(func() {
		work()
	})
	wg.Go(func() {
		func() struct{} {
			{
				tag := "closure"
				fmt.Println(tag)
				return struct{}{}
			}
		}()
	})
	wg.Go(func(__m2 func() struct{}) func() {
		return func() {
			__m2()
		}
	}(make_worker("made")))
	spawn(&wg, work)
	job := work
	wg.Go(func(__m3 func() struct{}) func() {
		return func() {
			__m3()
		}
	}(job))
	job = make_worker("reassigned")
	wg.Go(func(__m4 func() struct{}) func() {
		return func() {
			__m4()
		}
	}(job))
	waited := func() struct{} {
		wg.Wait()
		return struct{}{}
	}()
	once := func(__m5 func()) func() struct{} {
		return func() struct{} {
			__m5()
			return struct{}{}
		}
	}(sync.OnceFunc(func() {
		work()
	}))
	once()
	once()
	_ = waited
}
