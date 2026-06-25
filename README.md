# rei

**rei** is a statically-typed, ML/Rust-flavored language that **transpiles to Go
source**. Algebraic data types become sealed Go interfaces, `match` becomes a
type-switch, generics map to Go type parameters, and Go packages can be imported
directly. The language is defined normatively by the specs in
[`docs/spec/`](docs/spec/): [`GRAMMAR.md`](docs/spec/GRAMMAR.md) (syntax),
[`STATICS.md`](docs/spec/STATICS.md) (type system), and
[`DYNAMICS.md`](docs/spec/DYNAMICS.md) (semantics by translation to Go).

The compiler is written in Go (it leans on `go/format`, `go/packages`, and
`go/types`), so a Go toolchain (1.26+) is the only prerequisite.

---

## Using the toolchain (for rei users)

### Get the CLI

You need [Go 1.26+](https://go.dev/dl/). From the repository root you can either
run the CLI directly:

```sh
go run ./cmd/rei <command> <file.rei>
```

or build a standalone binary:

```sh
go build -o bin/rei ./cmd/rei
./bin/rei <command> <file.rei>
```

The examples below use `go run ./cmd/rei`.

### Hello, rei

Create `hello.rei`:

```rei
fn main() -> Unit {
  print_string("hello, rei")
}
```

Run it:

```sh
$ go run ./cmd/rei run hello.rei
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
$ go run ./cmd/rei check broken.rei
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
there builds and runs (`rei run examples/shape.rei`, `rei run examples/tree.rei`),
and the directory projects run the same way: [`examples/modules/`](examples/modules/)
is a multi-module project, and [`examples/showcase/`](examples/showcase/) is one
project exercising the whole module system at once — a sibling module's `pub`
type, the rei-sourced prelude (`Option`/`option.map`), and an external rei library
consumed through its `.d.rei` (`rei run examples/showcase`). The full language is
documented in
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

Go 1.26+. All other dependencies are fetched by the Go module tooling
(`github.com/urfave/cli/v3` for the CLI, `github.com/rogpeppe/go-internal` for
end-to-end tests, `golang.org/x/tools` for the FFI loader).

### Build, test, vet

```sh
go build ./...        # build everything
go test ./...         # unit tables, golden files, and testscript E2E
go vet ./...
gofmt -l internal cmd # should print nothing
```

### Repository layout

```
cmd/rei/              the CLI (thin; delegates to internal/driver)
internal/
  token/              token kinds, positions
  source/             loaded files + line index
  diag/               diagnostics + caret rendering
  lexer/              hand-written scanner
  ast/                surface AST + S-expression printer + `rei fmt` formatter
  parser/             recursive-descent + Pratt parser
  types/              type representation + first-order unification
  sema/               name resolution, bidirectional type checking,
                      bound entailment, places, Maranget exhaustiveness, `use`
  codegen/            core → go/ast → go/format
  ffi/                Go package introspection via go/packages + go/types
  driver/             orchestrates parse → check → codegen → run
docs/spec/            the normative language specification (source of truth)
examples/             sample .rei programs (+ modules/ and showcase/, directory projects)
```

The compile pipeline is a left-to-right dependency chain:

```
source → lexer → parser → ast ─┐
                                ├→ sema → codegen → go/format → .go
ffi ────────────────────────────┘
```

### Tests

The suite has four tiers:

1. **Unit tables** — in-package `*_test.go` files (lexer, parser, sema, diag).
2. **Golden files** — `.rei` inputs compared to expected output:
   - parser: `internal/parser/testdata/parse/*.rei` → `*.sexp`
   - codegen: `internal/codegen/testdata/codegen/*.rei` → `*.go`

   Regenerate goldens after an intentional change with the `-update` flag:

   ```sh
   go test ./internal/parser ./internal/codegen -update
   ```
3. **End-to-end (`testscript`)** — `cmd/rei/testdata/script/*.txtar` drive the
   built CLI like a user would, and **compile and run the emitted Go**, asserting
   program output. Run with `go test ./cmd/rei`.
4. **Fuzzing** — the lexer, parser, and checker must never panic:

   ```sh
   go test ./internal/lexer  -run x -fuzz FuzzLex   -fuzztime 30s
   go test ./internal/parser -run x -fuzz FuzzParse -fuzztime 30s
   go test ./internal/sema   -run x -fuzz FuzzCheck -fuzztime 30s
   ```

   Crashers found by the fuzzer are saved under `testdata/fuzz/` and re-run as
   ordinary regression tests.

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
`ast` node set → parse it (`parser`) → type it (`sema`, with `types`) → translate
it (`codegen`) → add a golden and a `testscript`. The bidirectional checker
splits into synthesis (`synthExpr`) and checking (`checkExpr`); new
runtime/prelude support is emitted on demand from `internal/codegen`.
