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

	"rei.dev/compiler"
	"rei.dev/compiler/base/diag"
	"rei.dev/compiler/base/source"
	"rei.dev/compiler/syntax/lexer"
	"rei.dev/compiler/syntax/parser"
	"rei.dev/compiler/syntax/token"
	"rei.dev/core"
	"rei.dev/surface"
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
			coreCommand(),
			buildCommand(),
			runCommand(),
			testCommand(),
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
				line, col := file.Position(t.Pos)
				fmt.Printf("%-8s %s\n", fmt.Sprintf("%d:%d", line, col), t)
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
// compile failure's compiler.InternalCompileExitCode) that must reach the shell
// rather than being flattened to a generic 1.
func exitOr(code, def int) int {
	if code != 0 {
		return code
	}
	return def
}

// oneFileArg returns the single path argument or a usage error (exit 2). It is the
// shared argument-parsing helper for every command (REVIEW.md L14): check/build/run
// accept either a file or a project directory and dispatch on compiler.IsDir; the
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
	if compiler.IsDir(path) {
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
			if compiler.IsDir(path) {
				pr := compiler.BuildProject(path)
				fmt.Fprint(os.Stderr, compiler.RenderProjectDiagnostics(pr))
				if compiler.ProjectHasErrors(pr) {
					return cli.Exit("", 1)
				}
				return nil
			}
			res := compiler.Check(path)
			fmt.Fprint(os.Stderr, compiler.RenderDiagnostics(res))
			if res.Bag.HasErrors() {
				return cli.Exit("", 1)
			}
			return nil
		},
	}
}

func coreCommand() *cli.Command {
	return &cli.Command{
		Name:      "core",
		Usage:     "elaborate a .rei file or package directory and print its typed core IR as S-expressions",
		ArgsUsage: "<target>",
		Action: func(_ context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "core")
			if err != nil {
				return err
			}
			if compiler.IsDir(path) {
				pr := compiler.BuildProject(path)
				fmt.Fprint(os.Stderr, compiler.RenderProjectDiagnostics(pr))
				if compiler.ProjectHasErrors(pr) {
					return cli.Exit("", 1)
				}
				for _, m := range pr.Modules {
					if m.Core != nil {
						fmt.Print(core.Emit(m.Core))
					}
				}
				return nil
			}
			res := compiler.Build(path)
			fmt.Fprint(os.Stderr, compiler.RenderDiagnostics(res))
			if res.Bag.HasErrors() {
				return cli.Exit("", 1)
			}
			if res.Core != nil {
				fmt.Print(core.Emit(res.Core))
			}
			return nil
		},
	}
}

func buildCommand() *cli.Command {
	return &cli.Command{
		Name:      "build",
		Usage:     "compile a .rei file and print the generated Go to stdout (or compile an executable with -o)",
		ArgsUsage: "<file.rei>",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "output",
				Aliases: []string{"o"},
				Usage:   "compile executable binary to `FILE`",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "build")
			if err != nil {
				return err
			}
			outBin := cmd.String("output")
			if compiler.IsDir(path) {
				if outBin != "" {
					code, pr, buildErr := compiler.BuildProjectBinary(ctx, path, outBin)
					fmt.Fprint(os.Stderr, compiler.RenderProjectDiagnostics(pr))
					if buildErr != nil {
						return cli.Exit(buildErr.Error(), exitOr(code, 1))
					}
					if code != 0 {
						return cli.Exit("", code)
					}
					return nil
				}
				pr := compiler.BuildProject(path)
				fmt.Fprint(os.Stderr, compiler.RenderProjectDiagnostics(pr))
				if compiler.ProjectHasErrors(pr) {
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
			res := compiler.Build(path)
			fmt.Fprint(os.Stderr, compiler.RenderDiagnostics(res))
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
		ArgsUsage: "<file.rei> [args...]",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			args := cmd.Args().Slice()
			if len(args) < 1 {
				return cli.Exit("usage: rei run <file.rei>", 2)
			}
			path, progArgs := args[0], args[1:]
			if compiler.IsDir(path) {
				code, pr, runErr := compiler.RunProject(ctx, path, progArgs...)
				fmt.Fprint(os.Stderr, compiler.RenderProjectDiagnostics(pr))
				if runErr != nil {
					return cli.Exit(runErr.Error(), exitOr(code, 1))
				}
				if code != 0 {
					return cli.Exit("", code)
				}
				return nil
			}
			code, res, runErr := compiler.Run(ctx, path, progArgs...)
			fmt.Fprint(os.Stderr, compiler.RenderDiagnostics(res))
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

func testCommand() *cli.Command {
	return &cli.Command{
		Name:      "test",
		Usage:     "compile and run a package directory with its *_test.rei files",
		ArgsUsage: "<dir>",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			path, err := oneFileArg(cmd, "test")
			if err != nil {
				return err
			}
			if !compiler.IsDir(path) {
				return cli.Exit("rei test: "+path+" is not a directory; test operates on a package directory", 2)
			}
			code, pr, runErr := compiler.RunProjectTests(ctx, path)
			fmt.Fprint(os.Stderr, compiler.RenderProjectDiagnostics(pr))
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
			fmt.Print(surface.Print(mod))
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
