# rei examples

Runnable tour of the rei language. Each file exercises one feature area specified in [`docs/spec/`](../docs/spec/README.md). Every single-file program and the multi-file [`calc/`](calc/) package are compiled and executed by [`scripts/e2e.sh`](../scripts/e2e.sh) (`task e2e`).

Run any example from the repository root:

```sh
go run ./tooling/cli/cmd/rei run examples/<file>.rei      # single-file program
go run ./tooling/cli/cmd/rei run examples/calc            # multi-file directory package
```

---

## Coverage map

### Lexical & expression basics

| File | Feature | Specification |
|---|---|---|
| [`literals.rei`](literals.rei) | int (dec/hex/oct/bin, `_` separators), float, byte, bool, unit, string escapes, raw strings, comments | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §2, §5 |
| [`operators.rei`](operators.rei) | arithmetic, comparison, logical, bitwise, bit shifts, unary prefix, precedence | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §6, §8 |
| [`bindings.rei`](bindings.rei) | `let`, `let mut`, place assignment, compound assignment, lexical shadowing, block-as-value, type ascription `(e : T)` | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §9, [`TYPING.md`](../docs/spec/TYPING.md) §8 |
| [`control_flow.rei`](control_flow.rei) | `if`/`else if`/`else` and `match` expressions | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §9, [`TYPING.md`](../docs/spec/TYPING.md) §7 |
| [`pipes.rei`](pipes.rei) | `\|>` pipelines, `$` application, multi-line expressions | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §7–§8, [`ELABORATION.md`](../docs/spec/ELABORATION.md) §3.3 |

### Functions & closures

| File | Feature | Specification |
|---|---|---|
| [`functions.rei`](functions.rei) | `fn` declarations, recursion, higher-order functions, `Unit`-returning functions, methods and constructors as first-class function values | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §9, [`TYPING.md`](../docs/spec/TYPING.md) §7 |
| [`closures.rei`](closures.rei) | `\|x\| e`, typed-return block body, zero-arg `\|\|`, lexical capture, bidirectional parameter inference | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §7, §9, [`TYPING.md`](../docs/spec/TYPING.md) §7.5 |

### Data structures & pattern matching

| File | Feature | Specification |
|---|---|---|
| [`tuples.rei`](tuples.rei) | n-tuples, 1-tuple `(x,)`, destructuring, `.0`/`.1` positional projection | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §7e, §9, [`TYPING.md`](../docs/spec/TYPING.md) §7 |
| [`list.rei`](list.rei) | `rei.dev/std/list` functional cons-lists (`list::map`, `list::filter`, `list::len`) | [`PRELUDE.md`](../docs/spec/PRELUDE.md) §5.2, [`MODULES.md`](../docs/spec/MODULES.md) §7 |
| [`slices.rei`](slices.rei) | slice literals, spread `[x, ..rest]`, indexing, range sub-slicing, `slice::*` combinators | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §9, [`PRELUDE.md`](../docs/spec/PRELUDE.md) §4.3 |
| [`records.rei`](records.rei) | record types, construction, `.field` projection, `{ ..base }` updates, field punning, mutable fields | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §9, [`TYPING.md`](../docs/spec/TYPING.md) §7, §10 |
| [`maps.rei`](maps.rei) | `Map<k, v>` (`Comparable` keys): `map::empty`, `map::set`, `map::get`, `map::len`, `map::contains` | [`PRELUDE.md`](../docs/spec/PRELUDE.md) §4.4, [`TYPING.md`](../docs/spec/TYPING.md) §4 |
| [`adts.rei`](adts.rei) | sum types: niladic, positional, and record variants; `Type::Variant` and contextual `.Variant` | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §7d, §9, [`TYPING.md`](../docs/spec/TYPING.md) §7 |
| [`tree.rei`](tree.rei) | recursive generic ADT and structural recursion | [`TYPING.md`](../docs/spec/TYPING.md) §4, §9 |
| [`patterns.rei`](patterns.rei) | wildcards, literals, binders, constructor/record/tuple/slice patterns, `\|` or-patterns, `@` as-patterns, guards, `if let` | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §9.5, [`TYPING.md`](../docs/spec/TYPING.md) §9 |

### Types & abstraction

| File | Feature | Specification |
|---|---|---|
| [`generics.rei`](generics.rei) | implicit type parameters, `where` bounds (`Ord`, `Comparable`, `+`), generic ADTs, generic methods | [`TYPING.md`](../docs/spec/TYPING.md) §4–§7, [`CODEGEN.md`](../docs/spec/CODEGEN.md) §3 |
| [`interfaces.rei`](interfaces.rei) | structural interfaces, interface embedding, generic interfaces, static & dynamic dispatch | [`TYPING.md`](../docs/spec/TYPING.md) §5–§7 |
| [`methods.rei`](methods.rei) | `impl` blocks, `self`/`&self`/`&mut self` receivers, associated functions, UFCS (`Counter::get(c)`) | [`TYPING.md`](../docs/spec/TYPING.md) §7.4, §10, [`CODEGEN.md`](../docs/spec/CODEGEN.md) §3.3 |
| [`references.rei`](references.rei) | `&T`, `&mut T`, `*` dereference, mutable places, `unsafe` blocks | [`TYPING.md`](../docs/spec/TYPING.md) §10, [`CORE_IR.md`](../docs/spec/CORE_IR.md) §3 |
| [`aliases.rei`](aliases.rei) | transparent `using` aliases and parameterized aliases | [`SYNTAX.md`](../docs/spec/SYNTAX.md) §9.1, [`MODULES.md`](../docs/spec/MODULES.md) §6.2 |
| [`derive.rei`](derive.rei) | `derive(Eq, Ord, Show)` — structural equality, lexicographic ordering, and debug rendering | [`TYPING.md`](../docs/spec/TYPING.md) §5, [`CODEGEN.md`](../docs/spec/CODEGEN.md) §3.2 |

### Effects & Go interop

| File | Feature | Specification |
|---|---|---|
| [`option_result.rei`](option_result.rei) | `Option<a>`, `Result<a, e>`, `option::*` and `result::*` combinators, `use` continuations | [`PRELUDE.md`](../docs/spec/PRELUDE.md) §2, §4, [`ELABORATION.md`](../docs/spec/ELABORATION.md) §4 |
| [`dynamic.rei`](dynamic.rei) | `Dynamic` upcast coercion and checked downcast `as<T>(d)` | [`FFI.md`](../docs/spec/FFI.md) §6, [`TYPING.md`](../docs/spec/TYPING.md) §6 |
| [`ffi.rei`](ffi.rei) | Go package imports, nil-safe `Option` wrapping, `result::from_go`, variadic `fmt` calls, Go `func()` callbacks | [`FFI.md`](../docs/spec/FFI.md) |

### Multi-file package

| Project | Feature | Specification |
|---|---|---|
| [`calc/`](calc/) | multi-file directory package (`pub` sibling namespaces, `::` qualification, `Result` + `use` pipelines) | [`MODULES.md`](../docs/spec/MODULES.md) |
