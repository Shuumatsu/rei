package main

import (
	"fmt"
	"os"
)

func main() {
	for {
		__m1 := os.Getenv("REI_TAILMAIN")
		if __m1 == "" {
			fmt.Println(0)
			return
		}
		{
			mode := __m1
			_ = mode
			if mode == "again" {
				continue
			}
		}
		continue
	}
}
