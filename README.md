# rei

**rei** is a statically-typed, ML/Rust-flavored language that **transpiles to Go
source**. Algebraic data types become sealed Go interfaces, `match` becomes a
type-switch, generics map to Go type parameters, and Go packages can be imported
directly. The language is defined normatively by the specs in
[`docs/spec/`](docs/spec/): [`GRAMMAR.md`](docs/spec/GRAMMAR.md) (syntax),
[`STATICS.md`](docs/spec/STATICS.md) (type system), and
[`DYNAMICS.md`](docs/spec/DYNAMICS.md) (semantics by translation to Go).

The compiler is written in Go (it leans on `go/format`, `go/packages`, and
`go/types`), so a Go toolchain (1.26+) is the only prerequisite for using the
CLI. Repository-wide development commands are run with Task (`go-task`).

---

## Using the toolchain (for rei users)

### Get the CLI

You need [Go 1.26+](https://go.dev/dl/). The CLI lives in the `cli` module, so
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
| `rei fmt <file.rei>` | Format the source to stdout; `-w` rewrites the file in place. |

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

See [`examples/`](examples/) for runnable programs — every single-file program
there builds and runs (from `cli/`: `go run ./cmd/rei run ../examples/shape.rei`,
`go run ./cmd/rei run ../examples/tree.rei`), and the directory projects run the
same way: [`examples/modules/`](examples/modules/) is a multi-module project, and
[`examples/showcase/`](examples/showcase/) is one project exercising the whole
module system at once — a sibling module's `pub` type, the rei-sourced prelude
(`Option`/`option.map`), and an external rei library consumed through its `.d.rei`
(`go run ./cmd/rei run ../examples/showcase`). The full language is documented in
[`docs/spec/`](docs/spec/); highlights:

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

Go 1.26+ and Task (`go-task`). All other dependencies are fetched by the Go
module tooling (`github.com/urfave/cli/v3` for the CLI,
`github.com/rogpeppe/go-internal` for end-to-end tests, `golang.org/x/tools` for
the FFI loader, and the `go.lsp.dev/*` packages for the language server). The
VSCode extension additionally needs Node.js if you want to package it.

### Workspace shape

The repo is a **multi-module Go workspace** (`go.work`) with **no root module** —
`go build ./...` from the repository root does *not* work. Each component is its
own module under `rei.dev/…`, wired together by `go.work`. The modules are:

```
shared syntax typesys ffi stdlib sema codegen driver cli lsp
```

The local `replace` directives in `go.work` are **load-bearing**: they point each
`rei.dev/* v0.0.0` requirement at its sibling directory, which a bare `use` set
does not satisfy for unpublished `v0.0.0` modules.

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
cd sema && go build ./... && go vet ./... && go test ./...
```

### Repository layout

Each top-level directory below is its own Go module (`module rei.dev/<name>`),
joined by `go.work`:

```
shared/      rei.dev/shared    token kinds & positions, loaded source + line index,
                               diagnostics + caret rendering
syntax/      rei.dev/syntax    surface AST + S-expression printer + `rei fmt`
                               formatter, hand-written lexer, recursive-descent +
                               Pratt parser
typesys/     rei.dev/typesys   type representation + first-order unification
ffi/         rei.dev/ffi       Go package introspection via go/packages + go/types
stdlib/      rei.dev/stdlib    embedded rei prelude/stdlib sources + prelude parsing
sema/        rei.dev/sema      name resolution, bidirectional type checking, bound
                               entailment, places, Maranget exhaustiveness, `use`
codegen/     rei.dev/codegen   core → go/ast → go/format
driver/      rei.dev/driver    orchestrates parse → check → codegen → run, project
                               & multi-module workspace builds
cli/         rei.dev/cli       the CLI binary (cli/cmd/rei; thin, delegates to driver)
lsp/         rei.dev/lsp       the `reilsp` language server (lsp/cmd/reilsp)

bootstrap/   rei.bootstrap/*   the AST/parser bootstrap projects written in rei itself
editors/vscode/                the VSCode extension (Rei Language Support)
docs/spec/                     the normative language specification (source of truth)
examples/                      sample .rei programs (+ modules/ and showcase/, directory projects)
```

The compile pipeline is a left-to-right dependency chain across the compiler-core
modules:

```
shared → syntax ─┐
                 ├→ sema → codegen → go/format → .go
ffi ─────────────┤
typesys ─────────┤
stdlib ──────────┘
```

`driver` orchestrates the pipeline; `cli` and `lsp` are the two top-level
consumers (`cli` shells the full build/run flow, `lsp` reuses the front end and
checker). Nothing in the compiler core depends on `cli` or `lsp`.

### Tests

The suite has four tiers:

1. **Unit tables** — in-package `*_test.go` files (lexer, parser, sema, diag,
   ffi, lsp, …). Run via `task test`, or per module (`cd sema && go test ./...`).
2. **Golden files** — `.rei` inputs compared to expected output:
   - parser: `syntax/parser/testdata/parse/*.rei` → `*.sexp`
   - codegen: `codegen/testdata/codegen/*.rei` → `*.go`

   Regenerate goldens after an intentional change with the `-update` flag (from
   each module's directory):

   ```sh
   cd syntax && go test ./parser -update
   cd codegen && go test ./... -update
   ```
3. **End-to-end (`testscript`)** — `cli/cmd/rei/testdata/script/*.txtar` drive the
   built CLI like a user would, and **compile and run the emitted Go**, asserting
   program output. Run with `cd cli && go test ./cmd/rei`. A broader e2e harness,
   which compiles the emitted Go for *every* example, runs via `task e2e`.
4. **Fuzzing** — the lexer, parser, checker, and LSP semantic tokens must never
   panic:

   ```sh
   cd syntax && go test ./lexer  -run x -fuzz FuzzLex   -fuzztime 30s
   cd syntax && go test ./parser -run x -fuzz FuzzParse -fuzztime 30s
   cd sema   && go test .        -run x -fuzz FuzzCheck -fuzztime 30s
   cd lsp    && go test ./internal/server -run x -fuzz FuzzSemanticTokens -fuzztime 30s
   ```

   Crashers found by the fuzzer are saved under each package's `testdata/fuzz/`
   and re-run as ordinary regression tests.

### Editor support / LSP

The `lsp` module provides **`reilsp`**, a Language Server Protocol server for
`.rei` files (`lsp/cmd/reilsp`). It reuses the real front end and checker
(`rei.dev/syntax`, `rei.dev/sema`, …) rather than reimplementing them, and
currently serves semantic tokens, hover, and diagnostics. Build it into `bin/`:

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
  the relevant `§` in comments (e.g. `GRAMMAR.md §7c`).
- **The front end is hand-written** (no parser generator) — the consensus for a
  language with significant-newline and `<>`/`|` context-sensitivity.
- **Code generation builds a `go/ast`**, then runs `go/format.Source`; output
  must be byte-for-byte `gofmt`-clean and must `go build`.
- Keep each commit building in isolation; the milestone history in
  `git log` is a guide to how the compiler is structured.

### Adding a language feature

A feature typically threads through the pipeline in this order: extend the
`ast` node set (`syntax`) → parse it (`syntax/parser`) → type it (`sema`, with
`typesys`) → translate it (`codegen`) → add a golden and a `testscript`. The
bidirectional checker splits into synthesis (`synthExpr`) and checking
(`checkExpr`); new runtime/prelude support is emitted on demand from `codegen`.
