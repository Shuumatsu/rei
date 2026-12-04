# rei

**rei** is a statically-typed, functional-first language that **compiles to Go 1.27 source**. Algebraic data types lower to sealed Go interfaces, pattern matching lowers with Maranget exhaustiveness checking, generics and structural interfaces map to Go 1.27 type parameters and generic methods, and Go packages import directly across a nil-safe FFI boundary.

The language is defined normatively in [`docs/spec/`](docs/spec/README.md) across two intermediate representations — [`SURFACE_IR.md`](docs/spec/SURFACE_IR.md) and [`CORE_IR.md`](docs/spec/CORE_IR.md) — accompanied by [`SYNTAX.md`](docs/spec/SYNTAX.md), [`PRELUDE.md`](docs/spec/PRELUDE.md), [`MODULES.md`](docs/spec/MODULES.md), [`FFI.md`](docs/spec/FFI.md), [`TYPING.md`](docs/spec/TYPING.md), [`ELABORATION.md`](docs/spec/ELABORATION.md), and [`CODEGEN.md`](docs/spec/CODEGEN.md). Compiler architecture is documented in [`docs/compiler/`](docs/compiler/README.md).

---

## Using the toolchain

### Prerequisites and CLI

Requires [Go 1.27+](https://go.dev/dl/). Run the CLI directly from [`tooling/cli`](tooling/cli/cmd/rei/main.go):

```sh
go run ./tooling/cli/cmd/rei <command> <target>
```

or build a standalone binary into `bin/`:

```sh
go build -o bin/rei ./tooling/cli/cmd/rei
./bin/rei <command> <target>
```

### Hello, rei

Create `hello.rei`:

```rei
fn main() -> Unit {
    print_string("hello, rei")
}
```

Run it from the repository root:

```sh
$ go run ./tooling/cli/cmd/rei run hello.rei
hello, rei
```

### Commands

| Command | Action |
|---|---|
| `rei lex <file.rei>` | Print the lexical token stream with byte positions. |
| `rei parse <file.rei>` | Parse source into the surface IR and print its S-expression tree. |
| `rei check <target>` | Type-check a `.rei` file or package directory; exit non-zero on error. |
| `rei build <target>` | Compile a `.rei` file or package directory and print `gofmt`-formatted Go 1.27 source to stdout. |
| `rei run <target>` | Compile and execute a `.rei` file or package directory, forwarding stdout, stderr, and exit code. |

A target is executable (`rei run`) when it declares `fn main() -> Unit`; mainless files and directories compile as Go library packages.

### Diagnostics

Front-end diagnostics (lexical, syntactic, typing, capability entailment, exhaustiveness) report `.rei` spans directly:

```
$ go run ./tooling/cli/cmd/rei check broken.rei
broken.rei:2:3: error: non-exhaustive match: missing case(s): Blue
  2 |   match c { .Red -> 1, .Green -> 2 }
    |   ^
```

### The language at a glance

```rei
import "strconv"
import "rei.dev/std/list"

type Tree<a> = Leaf | Node { left: Tree<a>, value: a, right: Tree<a> }

fn sum(t: Tree<Int>) -> Int {
    match t {
        .Leaf -> 0,
        .Node { left, value, right } -> sum(left) + value + sum(right)
    }
}

fn parse_sum(a: String, b: String) -> Result<Int, Error> {
    use x <- result::try(result::from_go(strconv::atoi(a)));
    use y <- result::try(result::from_go(strconv::atoi(b)));
    Ok(x + y)
}

fn main() -> Unit {
    let xs = list::from_slice([1, 2, 3]);
    let mapped = xs |> list::map(|n| n * n) |> list::len;
    print_int(mapped)
}
```

See [`examples/`](examples/README.md) for runnable single-file tours and the multi-file [`examples/calc/`](examples/calc/) package (`go run ./tooling/cli/cmd/rei run examples/adts.rei`, `go run ./tooling/cli/cmd/rei run examples/calc`). Core capabilities defined in [`docs/spec/`](docs/spec/README.md):

- **Records and sum types (ADTs)** with positional and record variants, field punning, `{ ..base }` updates, and Maranget **exhaustiveness and redundancy checking** ([`TYPING.md`](docs/spec/TYPING.md) §9).
- **Rank-1 generics** with explicit `where` capability bounds (`Comparable`, `Ord`, `Eq`, `Hash`, `Show`, `Clone`, and structural interfaces; [`TYPING.md`](docs/spec/TYPING.md) §4–§5).
- **Structural interfaces, `impl` blocks, generic methods, UFCS, and `derive(Eq, Ord, Show, …)`** ([`TYPING.md`](docs/spec/TYPING.md) §5–§7, [`CODEGEN.md`](docs/spec/CODEGEN.md) §3).
- **Shared `&T` and mutable `&mut T` references** with static place-mutability verification ([`TYPING.md`](docs/spec/TYPING.md) §10, [`CORE_IR.md`](docs/spec/CORE_IR.md) §3).
- **Pipelines (`|>`), low-precedence application (`$`), `if let`, and `use` continuations** ([`ELABORATION.md`](docs/spec/ELABORATION.md) §3–§4).
- **Three-tier module system**: directory packages, file-stem sibling namespaces (`stem::item`), `package.rei` external facades, `using` aliases/re-exports, and `.d.rei` compiled interfaces ([`MODULES.md`](docs/spec/MODULES.md)).
- **Nil-safe Go FFI**: `import "pkg"` surfaces exported Go functions, constants, structs, and interfaces; nilable `*T` and `error` results wrap in `Option`, `(T, error)` surfaces as `(T, Option<Error>)` folded explicitly via `result::from_go`, and variadic calls pass directly ([`FFI.md`](docs/spec/FFI.md)).

---

## Working on the compiler

### Prerequisites

Go 1.27+ and [Task (`go-task`)](https://taskfile.dev/). Packaging the VSCode extension requires Node.js.

### Repository layout

```
ir/                        closed language & protocol value modules (leaf layer)
  surface/                 rei.dev/surface    positioned surface IR (SURFACE_IR.md)
  types/                   rei.dev/types      immutable solved type language (CORE_IR.md §2)
  core/                    rei.dev/core       typed core IR + core.Lint (CORE_IR.md)
  iface/                   rei.dev/iface      compiled package interfaces (.d.rei, MODULES.md §8)

compiler/                  rei.dev/compiler   phases (base, syntax, typing, backend, ffi, stdlib) + driver
  layering/                rei.dev/layering   workspace dependency DAG test suite

tooling/                   executable consumers and editor integrations
  cli/                     rei.dev/cli        `rei` CLI binary (tooling/cli/cmd/rei)
  lsp/                     rei.dev/lsp        `reilsp` language server (tooling/lsp/cmd/reilsp)
  vscode/                                     VSCode extension (Rei Language Support)

examples/                                     runnable feature examples + multi-file calc/
docs/                                         normative language spec (spec/) and compiler design (compiler/)
experimental/bootstrap/                       post-v1 self-hosting compiler in rei (outside go.work)
```

See [`docs/compiler/ARCHITECTURE.md`](docs/compiler/ARCHITECTURE.md) for the package-level dependency DAG and specification mapping.

### Build, test, and verification commands

`Taskfile.yml` runs tasks across all workspace modules from the repository root:

```sh
task verify     # build + vet + test + e2e
task build      # go build across every workspace module
task vet        # go vet across every workspace module
task test       # go test across every workspace module + uncached layering check
task fmt        # gofmt -w across every module directory
task lint       # golangci-lint across every workspace module
task e2e        # compile and execute every program in examples/
```

### Testing tiers

1. **Unit suites** — `*_test.go` across `ir/*`, `compiler/*`, and `tooling/*` (`task test`).
2. **Golden snapshots** — parser (`compiler/syntax/parser/testdata/parse/*.sexp`) and codegen (`compiler/backend/codegen/testdata/codegen/*.go`), updated via `-update`:
   ```sh
   go test ./compiler/syntax/parser -update
   go test ./compiler/backend/codegen -update
   ```
3. **End-to-end (`testscript`)** — `tooling/cli/cmd/rei/testdata/script/*.txtar` (`go test ./tooling/cli/cmd/rei`) plus `task e2e`.
4. **Fuzzing** — `FuzzLex`, `FuzzParse`, `FuzzCheck`, and `FuzzSemanticTokens`:
   ```sh
   cd compiler/syntax/lexer         && go test -run x -fuzz FuzzLex            -fuzztime 30s .
   cd compiler/syntax/parser        && go test -run x -fuzz FuzzParse          -fuzztime 30s .
   cd compiler/typing/typecheck     && go test -run x -fuzz FuzzCheck          -fuzztime 30s .
   cd tooling/lsp/internal/server   && go test -run x -fuzz FuzzSemanticTokens -fuzztime 30s .
   ```

### Editor support (`reilsp` & VSCode)

Build the language server into `bin/reilsp`:

```sh
go build -o bin/reilsp ./tooling/lsp/cmd/reilsp
```

The VSCode extension in [`tooling/vscode/`](tooling/vscode/) provides `.rei` TextMate grammars and connects to `bin/reilsp` for diagnostics, hover types, document symbols, and semantic tokens.
