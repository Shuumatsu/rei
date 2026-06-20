// Command rei is the rei toolchain CLI.
//
// Only `rei lex` is wired up so far (M0); `build`/`run`/`fmt` arrive with the
// parser and codegen.
package main

import (
	"fmt"
	"os"

	"rei/internal/lexer"
	"rei/internal/token"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "lex":
		os.Exit(cmdLex(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "rei: unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: rei lex <file.rei>")
}

func cmdLex(args []string) int {
	if len(args) != 1 {
		usage()
		return 2
	}
	src, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "rei: %v\n", err)
		return 1
	}
	toks, errs := lexer.Tokenize(string(src))
	for _, t := range toks {
		if t.Kind == token.EOF {
			break
		}
		fmt.Printf("%-8s %s\n", t.Pos, t)
	}
	for _, e := range errs {
		fmt.Fprintf(os.Stderr, "%s: %s\n", args[0], e)
	}
	if len(errs) > 0 {
		return 1
	}
	return 0
}
