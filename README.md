# rei

**rei** is a statically-typed, ML/Rust-flavored language that **transpiles to Go
source**. Algebraic data types become sealed Go interfaces, `match` becomes a
type-switch, generics map to Go type parameters, and Go packages can be imported
directly. The language is defined normatively by the specs in
[`docs/spec/`](docs/spec/README.md), which is organized around the two
intermediate representations — [`SURFACE_IR.md`](docs/spec/SURFACE_IR.md) (what was
written) and [`CORE_IR.md`](docs/spec/CORE_IR.md) (what it means) — with
[`SYNTAX.md`](docs/spec/SYNTAX.md) (syntax),
[`TYPING.md`](docs/spec/TYPING.md) (type system) and
[`CODEGEN.md`](docs/spec/CODEGEN.md) (semantics by translation to Go) around them.

The compiler is written in Go (it leans on `go/format`, `go/packages`, and
`go/types`), so a Go toolchain (1.27+) is the only prerequisite for using the
CLI. Repository-wide development commands are run with Task (`go-task`).

---

## Using the toolchain (for rei users)

### Get the CLI

You need [Go 1.27+](https://go.dev/dl/). The CLI lives in the `cli` module, so
run it from the `cli/` directory:

```sh
cd cli
go run ./cmd/rei <command> <file.rei>
```

or build a standalone binary into the repo's `bin/`:

```sh
cd cli
go build -o ../bin/rei ./cmd/rei
../bin/rei <command> <file.rei>
```

The examples below run from `cli/` with `go run ./cmd/rei`; paths to `.rei`
files are therefore relative to `cli/` (hence the `../` prefixes).

### Hello, rei

Create `hello.rei`:

```rei
fn main() -> Unit {
  print_string("hello, rei")
}
```

Run it (from `cli/`):

```sh
$ go run ./cmd/rei run ../hello.rei
hello, rei
```

> **Note.** `print_int` and `print_string` are temporary built-ins so example
> programs can produce output before the standard library is fleshed out. Real
> output goes through the FFI (e.g. `import "fmt"`).

### Commands

| Command | What it does |
|---|---|
| `rei lex <file.rei>` | Print the token stream (one token per line, with positions). |
| `rei parse <file.rei>` | Parse and print the AST as an S-expression. |
| `rei check <file.rei>` | Type-check only; prints diagnostics, exits non-zero on error. |
| `rei build <file.rei>` | Compile and print the generated, `gofmt`-clean Go to stdout. |
| `rei run <file.rei>` | Compile and run the program, forwarding stdout and the exit code. |

A program is runnable (`rei run`) when it defines `fn main() -> Unit`. A file
without a `main` still type-checks and `build`s — it emits a Go library package.

### Diagnostics

Errors are reported with a source span and a caret, mapped to rei positions:

```
$ go run ./cmd/rei check ../broken.rei
broken.rei:2:3: error: non-exhaustive match: missing case(s): Blue
  2 |   match c { .Red -> 1, .Green -> 2 }
    |   ^
```

Front-end errors (parse, type, exhaustiveness) report `.rei` positions directly.
The generated Go is built as a `go/ast` and printed with `go/format`, so it is
`gofmt`-clean; `go build` errors and runtime panics point at the generated `.go`.

### The language at a glance

```rei
import "strconv"

type Tree<a> = Leaf | Node { left: Tree<a>, value: a, right: Tree<a> }

fn sum(t: Tree<Int>) -> Int {
  match t {
    .Leaf -> 0
    .Node { left, value, right } -> sum(left) + value + sum(right)
  }
}

// `use` is the monadic flattener: result.try short-circuits on Err.
fn parse_sum(a: String, b: String) -> Result<Int, Error> {
  use x <- result.try(strconv.atoi(a))
  use y <- result.try(strconv.atoi(b))
  Ok(x + y)
}

fn main() -> Unit {
  let mapped = [1, 2, 3] |> list.map(|n| n * n) |> list.len
  print_int(mapped)
}
```

See [`examples/`](examples/) for a guided, runnable tour — one file per feature
area, indexed by [`examples/README.md`](examples/README.md). Every single-file
program there builds and runs (from `cli/`: `go run ./cmd/rei run
../examples/adts.rei`, `go run ./cmd/rei run ../examples/tree.rei`), and the
directory project [`examples/calc/`](examples/calc/) runs the same way — a
three-module calculator exercising the module system, cross-module matching, and
`Result`/`use` error handling (`go run ./cmd/rei run ../examples/calc`). The full
language is documented in
[`docs/spec/`](docs/spec/README.md); highlights:

- **Records and ADTs** with pattern matching and **exhaustiveness checking**.
- **Generics** with declared `where` bounds (`Comparable`, `Ord`, `Eq`, `Hash`,
  `Show`, `Clone`, or an interface).
- **Interfaces / impls / methods**, and `derive(Eq, Show, …)`.
- `&` / `&mut` references with mutability checking.
- `|>` pipelines, `if let`, and `use` (with idiomatic early-return for
  `result.try` / `option.then`).
- **Modules**: a directory is a project and each `.rei` file is a module
  compiling to its own Go package; `import "mod"` of a sibling surfaces its
  `pub` functions and `pub` types — `mod.fn(…)` calls and `mod.T` types
  (constructed and pattern-matched) across modules, in topological order.
- **Go interop**: `import "pkg"` surfaces a package's exported functions;
  `(T, error)` results marshal to `Result<T, Error>`.

> Importing non-standard-library packages requires that they resolve in the Go
> build environment; the bundled examples use only the standard library.

---

## Working on the compiler (for developers)

### Prerequisites

Go 1.27+ and Task (`go-task`). All other dependencies are fetched by the Go
module tooling (`github.com/urfave/cli/v3` for the CLI,
`github.com/rogpeppe/go-internal` for end-to-end tests, `golang.org/x/tools` for
the FFI loader, and the `go.lsp.dev/*` packages for the language server). The
VSCode extension additionally needs Node.js if you want to package it.

### Workspace shape

The repo is a **multi-module Go workspace** (`go.work`) with **no root module** —
`go build ./...` from the repository root does *not* work. There are seven
modules:

```
surface/    rei.dev/surface    the surface language — what the user wrote
types/      rei.dev/types      the type language
core/       rei.dev/core       the core language, over types
iface/      rei.dev/iface      a module's published interface, over types
compiler/   rei.dev/compiler   the phases that produce and consume them, plus the driver
cli/        rei.dev/cli        the `rei` binary (cli/cmd/rei)
lsp/        rei.dev/lsp        the `reilsp` language server (lsp/cmd/reilsp)
```

plus `layering/`, whose only job is to read the others and assert the dependency
graph.

and, outside the workspace:

```
bootstrap/         the self-host, written in rei (ast, parser, compiler)
editors/vscode/    the VSCode extension (Rei Language Support)
docs/              spec (normative), compiler design, deprecated drafts
examples/          one .rei program per feature (+ calc/, a directory project)
```

A language module depends on nothing but another language module — `surface` and
`types` have an empty `go.mod` — so a program's representation can be built, held,
encoded and compared without a phase's mutable state. `compiler/` is organized by pipeline phase —
`base/`, `syntax/`, `typing/`, `backend/`, `ffi/`, `stdlib/`. The package-level
map, the dependency graph, and which package implements which part of the spec
are in [`docs/compiler/ARCHITECTURE.md`](docs/compiler/ARCHITECTURE.md).

### Build, test, vet

Because there is no root module, workspace commands use explicit package
patterns. A `Taskfile.yml` harness drives the whole workspace; run it from
anywhere:

```sh
task verify     # build + vet + test + e2e
task build      # `go build` over every workspace package
task vet        # `go vet` over every workspace package
task test       # `go test` over every workspace package
task fmt        # `gofmt -w` over every module dir
task lint       # `golangci-lint` over every workspace package
task e2e        # compile-and-run the emitted Go for every example
```

To work on a single module, run the Go commands from inside it, e.g.:

```sh
cd compiler && go build ./... && go vet ./... && go test ./...
```

### Tests

The suite has four tiers ([`docs/compiler/ARCHITECTURE.md`](docs/compiler/ARCHITECTURE.md) §5):

1. **Unit tables** — in-package `*_test.go` files (lexer, parser, typecheck,
   diag, ffi, lsp, …). Run via `task test`, or `cd compiler && go test ./...`.
2. **Golden files** — `.rei` inputs compared to expected output:
   - parser: `compiler/syntax/parser/testdata/parse/*.rei` → `*.sexp`
   - codegen: `compiler/backend/codegen/testdata/codegen/*.rei` → `*.go`

   Regenerate goldens after an intentional change with the `-update` flag:

   ```sh
   cd compiler && go test ./syntax/parser -update
   cd compiler && go test ./backend/codegen -update
   ```
3. **End-to-end (`testscript`)** — `cli/cmd/rei/testdata/script/*.txtar` drive the
   built CLI like a user would, and **compile and run the emitted Go**, asserting
   program output. Run with `cd cli && go test ./cmd/rei`. A broader e2e harness,
   which compiles the emitted Go for *every* example, runs via `task e2e`.
4. **Fuzzing** — the lexer, parser, checker, and LSP semantic tokens must never
   panic:

   ```sh
   cd compiler && go test ./syntax/lexer     -run x -fuzz FuzzLex   -fuzztime 30s
   cd compiler && go test ./syntax/parser    -run x -fuzz FuzzParse -fuzztime 30s
   cd compiler && go test ./typing/typecheck -run x -fuzz FuzzCheck -fuzztime 30s
   cd lsp      && go test ./internal/server  -run x -fuzz FuzzSemanticTokens -fuzztime 30s
   ```

   Crashers found by the fuzzer are saved under each package's `testdata/fuzz/`
   and re-run as ordinary regression tests.

### Editor support / LSP

The `lsp` module provides **`reilsp`**, a Language Server Protocol server for
`.rei` files (`lsp/cmd/reilsp`). It reuses the real front end and checker
(`rei.dev/compiler/syntax`, `rei.dev/compiler/typing/typecheck`, …) rather than
reimplementing them, and currently serves semantic tokens, hover, and
diagnostics. Build it into `bin/`:

```sh
cd lsp
go build -o ../bin/reilsp ./cmd/reilsp
```

A **VSCode extension** lives under [`editors/vscode/`](editors/vscode/) ("Rei
Language Support"). It registers `.rei` syntax highlighting and launches the
language server, which it expects at `bin/reilsp` relative to the repo root, so
build `reilsp` there first (the command above). For local development, open the
`editors/vscode/` folder and run the extension.

### Conventions

- **The spec governs.** Where code and `docs/spec/` disagree, the spec wins; cite
  the relevant `§` in comments (e.g. `SYNTAX.md §7c`).
- **The front end is hand-written** (no parser generator) — the consensus for a
  language with significant-newline and `<>`/`|` context-sensitivity.
- **Code generation builds a `go/ast`**, then runs `go/format.Source`; output
  must be byte-for-byte `gofmt`-clean and must `go build`.
- Keep each commit building in isolation; the milestone history in
  `git log` is a guide to how the compiler is structured.

### Adding a language feature

A feature threads through the pipeline in one order — spec first, then the
package that implements that part of it. The table in
[`docs/compiler/ARCHITECTURE.md`](docs/compiler/ARCHITECTURE.md) §7 says which is
which; in short: `SYNTAX.md` → `syntax/{lexer,parser,ast}` → `TYPING.md` →
`typing/typecheck` → `ELABORATION.md` → `ir/{core,elaborate}` → `CODEGEN.md` →
`backend/codegen`, landing with a parser golden, a codegen golden, and a
`testscript`. The bidirectional checker splits into synthesis (`synthExpr`) and
checking (`checkExpr`); new runtime/prelude support is emitted on demand from
`backend/codegen`.
