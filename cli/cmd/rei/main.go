// Command rei is the rei toolchain CLI: lex, parse, check, build, run, and fmt.
// The CLI layer is intentionally thin — it parses flags, reads files, and
// delegates to the compiler modules, rendering diagnostics through shared/diag.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/urfave/cli/v3"

	"rei.dev/driver"
	"rei.dev/shared/diag"
	"rei.dev/shared/source"
	"rei.dev/shared/token"
	"rei.dev/syntax/ast"
	"rei.dev/syntax/lexer"
	"rei.dev/syntax/parser"
)

func main() {
	// A cancellable root context so Ctrl-C / SIGTERM propagates into `rei run`,
	// which shells out to the Go toolchain and the user's program: cancellation
	// kills those children promptly rather than orphaning them (REVIEW.md M3).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd := &cli.Command{
		Name:                  "rei",
		Usage:                 "the rei toolchain",
		HideHelpCommand:       true,
		EnableShellCompletion: true,
		// Surface the otherwise-hidden `rei completion <bash|zsh|fish|pwsh>` command
		// in `rei --help` and document how to source it, so shell completion is a
		// real, discoverable, tested feature rather than a dangling flag (REVIEW.md
		// L13). The library generates the per-shell scripts; this only un-hides and
		// documents the command.
		ConfigureShellCompletionCommand: func(c *cli.Command) {
			c.Hidden = false
			c.Usage = "output a shell completion script (bash, zsh, fish, pwsh)"
			c.Description = "Source the output to enable `rei` completion in your shell, e.g.\n" +
				"  bash: source <(rei completion bash)\n" +
				"  zsh:  source <(rei completion zsh)\n" +
				"  fish: rei completion fish > ~/.config/fish/completions/rei.fish"
		},
		Commands: []*cli.Command{
			lexCommand(),
			parseCommand(),
			checkCommand(),
			buildCommand(),
			runCommand(),
			fmtCommand(),
		},
	}
	if err := cmd.Run(ctx, os.Args); err != nil {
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
			path, err := oneSourceFileArg(cmd, "lex")
			if err != nil {
				return err
			}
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

// exitOr returns code if it is a meaningful (non-zero) exit status, else def.
// A run setup/internal error carries a reserved code (e.g. the generated-Go
// compile failure's driver.InternalCompileExitCode) that must reach the shell
// rather than being flattened to a generic 1.
func exitOr(code, def int) int {
	if code != 0 {
		return code
	}
	return def
}

// oneFileArg returns the single path argument or a usage error (exit 2). It is the
// shared argument-parsing helper for every command (REVIEW.md L14): check/build/run
// accept either a file or a project directory and dispatch on driver.IsDir; the
// file-only commands (lex/parse/fmt) call oneSourceFileArg, which additionally
// rejects a directory with a clear message.
func oneFileArg(cmd *cli.Command, name string) (string, error) {
	args := cmd.Args().Slice()
	if len(args) != 1 {
		return "", cli.Exit("usage: rei "+name+" <file.rei>", 2)
	}
	return args[0], nil
}

// oneSourceFileArg is oneFileArg for the commands that operate on a single source
// file (lex, parse, fmt): a directory has no single token stream / AST / formatting
// and is rejected with a clear message (exit 2) rather than silently mis-handled —
// unifying the directory-arg policy across the six commands (REVIEW.md L14).
func oneSourceFileArg(cmd *cli.Command, name string) (string, error) {
	path, err := oneFileArg(cmd, name)
	if err != nil {
		return "", err
	}
	if driver.IsDir(path) {
		return "", cli.Exit("rei "+name+": "+path+" is a directory; "+name+" operates on a single .rei file", 2)
	}
	return path, nil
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
		Action: func(ctx context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "run")
			if err != nil {
				return err
			}
			if driver.IsDir(path) {
				code, pr, runErr := driver.RunProject(ctx, path)
				fmt.Fprint(os.Stderr, driver.RenderProjectDiagnostics(pr))
				if runErr != nil {
					return cli.Exit(runErr.Error(), exitOr(code, 1))
				}
				if code != 0 {
					return cli.Exit("", code)
				}
				return nil
			}
			code, res, runErr := driver.Run(ctx, path)
			fmt.Fprint(os.Stderr, driver.RenderDiagnostics(res))
			if runErr != nil {
				return cli.Exit(runErr.Error(), exitOr(code, 1))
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
		Name: "fmt",
		Usage: "format a .rei file (prints to stdout, or rewrites with -w); comments are " +
			"preserved, with one anchored to a construct it sits inside printed multi-line",
		ArgsUsage: "<file.rei>",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "w", Usage: "rewrite the file in place"},
		},
		Action: func(_ context.Context, cmd *cli.Command) error {
			path, err := oneSourceFileArg(cmd, "fmt")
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
			path, err := oneSourceFileArg(cmd, "parse")
			if err != nil {
				return err
			}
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
