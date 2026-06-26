// Command rei is the rei toolchain CLI: lex, parse, check, build, run, and fmt.
// The CLI layer is intentionally thin — it parses flags, reads files, and
// delegates to the compiler packages (internal/driver, internal/parser, …),
// rendering any diagnostics through internal/diag.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"

	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/syntax/lexer"
	"rei.dev/syntax/parser"
	"rei/internal/driver"
)

func main() {
	cmd := &cli.Command{
		Name:                  "rei",
		Usage:                 "the rei toolchain",
		HideHelpCommand:       true,
		EnableShellCompletion: true,
		Commands: []*cli.Command{
			lexCommand(),
			parseCommand(),
			checkCommand(),
			buildCommand(),
			runCommand(),
			fmtCommand(),
		},
	}
	if err := cmd.Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "rei:", err)
		os.Exit(1)
	}
}

func lexCommand() *cli.Command {
	return &cli.Command{
		Name:      "lex",
		Usage:     "tokenize a .rei file and print the token stream",
		ArgsUsage: "<file.rei>",
		Action: func(_ context.Context, cmd *cli.Command) error {
			args := cmd.Args().Slice()
			if len(args) != 1 {
				return cli.Exit("usage: rei lex <file.rei>", 2)
			}
			path := args[0]
			src, err := os.ReadFile(path)
			if err != nil {
				return cli.Exit(err.Error(), 1)
			}

			file := source.New(path, string(src))
			toks, bag := lexer.Tokenize(file.Src)
			for _, t := range toks {
				if t.Kind == token.EOF {
					break
				}
				fmt.Printf("%-8s %s\n", t.Pos, t)
			}
			if bag.Count() > 0 {
				fmt.Fprint(os.Stderr, diag.RenderAll(file, bag))
			}
			if bag.HasErrors() {
				return cli.Exit("", 1)
			}
			return nil
		},
	}
}

// oneFileArg returns the single file argument or a usage error.
func oneFileArg(cmd *cli.Command, name string) (string, error) {
	args := cmd.Args().Slice()
	if len(args) != 1 {
		return "", cli.Exit("usage: rei "+name+" <file.rei>", 2)
	}
	return args[0], nil
}

func checkCommand() *cli.Command {
	return &cli.Command{
		Name:      "check",
		Usage:     "type-check a .rei file without generating code",
		ArgsUsage: "<file.rei>",
		Action: func(_ context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "check")
			if err != nil {
				return err
			}
			if driver.IsDir(path) {
				pr := driver.BuildProject(path)
				fmt.Fprint(os.Stderr, driver.RenderProjectDiagnostics(pr))
				if driver.ProjectHasErrors(pr) {
					return cli.Exit("", 1)
				}
				return nil
			}
			res := driver.Check(path)
			fmt.Fprint(os.Stderr, driver.RenderDiagnostics(res))
			if res.Bag.HasErrors() {
				return cli.Exit("", 1)
			}
			return nil
		},
	}
}

func buildCommand() *cli.Command {
	return &cli.Command{
		Name:      "build",
		Usage:     "compile a .rei file and print the generated Go to stdout",
		ArgsUsage: "<file.rei>",
		Action: func(_ context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "build")
			if err != nil {
				return err
			}
			if driver.IsDir(path) {
				pr := driver.BuildProject(path)
				fmt.Fprint(os.Stderr, driver.RenderProjectDiagnostics(pr))
				if driver.ProjectHasErrors(pr) {
					return cli.Exit("", 1)
				}
				for _, m := range pr.Modules {
					fmt.Printf("// === %s ===\n%s", m.GoPath, m.Go)
					if m.DRei != "" {
						fmt.Printf("// === %s.d.rei ===\n%s", m.Name, m.DRei)
					}
				}
				return nil
			}
			res := driver.Build(path)
			fmt.Fprint(os.Stderr, driver.RenderDiagnostics(res))
			if res.Bag.HasErrors() {
				return cli.Exit("", 1)
			}
			fmt.Print(res.Go)
			return nil
		},
	}
}

func runCommand() *cli.Command {
	return &cli.Command{
		Name:      "run",
		Usage:     "compile and run a .rei file",
		ArgsUsage: "<file.rei>",
		Action: func(_ context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "run")
			if err != nil {
				return err
			}
			if driver.IsDir(path) {
				code, pr, runErr := driver.RunProject(path)
				fmt.Fprint(os.Stderr, driver.RenderProjectDiagnostics(pr))
				if runErr != nil {
					return cli.Exit(runErr.Error(), 1)
				}
				if code != 0 {
					return cli.Exit("", code)
				}
				return nil
			}
			code, res, runErr := driver.Run(path)
			fmt.Fprint(os.Stderr, driver.RenderDiagnostics(res))
			if runErr != nil {
				return cli.Exit(runErr.Error(), 1)
			}
			if code != 0 {
				return cli.Exit("", code)
			}
			return nil
		},
	}
}

func fmtCommand() *cli.Command {
	return &cli.Command{
		Name:      "fmt",
		Usage:     "format a .rei file (prints to stdout, or rewrites with -w)",
		ArgsUsage: "<file.rei>",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "w", Usage: "rewrite the file in place"},
		},
		Action: func(_ context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "fmt")
			if err != nil {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return cli.Exit(err.Error(), 1)
			}
			file := source.New(path, string(src))
			mod, comments, bag := parser.ParseWithComments(file.Src)
			if bag.HasErrors() {
				fmt.Fprint(os.Stderr, diag.RenderAll(file, bag))
				return cli.Exit("", 1)
			}
			out := ast.FormatWithComments(mod, comments)
			if cmd.Bool("w") {
				if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
					return cli.Exit(err.Error(), 1)
				}
				return nil
			}
			fmt.Print(out)
			return nil
		},
	}
}

func parseCommand() *cli.Command {
	return &cli.Command{
		Name:      "parse",
		Usage:     "parse a .rei file and print its AST as an S-expression",
		ArgsUsage: "<file.rei>",
		Action: func(_ context.Context, cmd *cli.Command) error {
			args := cmd.Args().Slice()
			if len(args) != 1 {
				return cli.Exit("usage: rei parse <file.rei>", 2)
			}
			path := args[0]
			src, err := os.ReadFile(path)
			if err != nil {
				return cli.Exit(err.Error(), 1)
			}
			file := source.New(path, string(src))
			mod, bag := parser.Parse(file.Src)
			fmt.Print(ast.Print(mod))
			if bag.Count() > 0 {
				fmt.Fprint(os.Stderr, diag.RenderAll(file, bag))
			}
			if bag.HasErrors() {
				return cli.Exit("", 1)
			}
			return nil
		},
	}
}
