# rei examples

A runnable tour of the language. **Each file demonstrates one feature area**, and
together they cover the syntax, type system, and semantics defined in
[`docs/spec/`](../docs/spec/). Every single-file program below `check`s, `build`s,
and `run`s; the [`calc/`](calc/) directory project is a multi-file build. The whole
set is exercised by [`scripts/e2e.sh`](../scripts/e2e.sh) (`task e2e`).

Run any example from the `cli/` module:

```sh
cd cli
go run ./cmd/rei run ../examples/<file>.rei      # a single-file program
go run ./cmd/rei run ../examples/calc             # a directory project
```

## Coverage map

Read top-to-bottom for a guided tour; each file is self-contained and
cross-references the others.

### Lexical & expression basics
| File | Feature | Spec |
|---|---|---|
| [`literals.rei`](literals.rei) | int (dec/hex/oct/bin, `_` separators), float, byte, bool, unit, string escapes, raw strings; line/block/doc comments | GRAMMAR §2, §5 |
| [`operators.rei`](operators.rei) | arithmetic, comparison (non-chaining), logical, bitwise, shifts, unary; precedence | GRAMMAR §6, §8 |
| [`bindings.rei`](bindings.rei) | `let`, `let mut`, assignment, compound assignment, shadowing, block-as-value, type ascription `(e : T)` | GRAMMAR §9.3, §9.4, STATICS §8 |
| [`control_flow.rei`](control_flow.rei) | `if`/`else if`/`else` and `match` as expressions | GRAMMAR §9.4, STATICS §7 |
| [`pipes.rei`](pipes.rei) | the `\|>` pipe operator, precedence, multi-line continuation | GRAMMAR §7c, §8 |

### Functions & closures
| File | Feature | Spec |
|---|---|---|
| [`functions.rei`](functions.rei) | `fn` declarations, recursion, higher-order, function values, **methods & constructors as first-class functions** | GRAMMAR §9.1, §7d |
| [`closures.rei`](closures.rei) | `\|x\| e`, typed-return block body, zero-arg `\|\|`, capture, inference in call position | GRAMMAR §7b, §9.4 |

### Data
| File | Feature | Spec |
|---|---|---|
| [`tuples.rei`](tuples.rei) | n-tuples, the 1-tuple `(x,)`, destructuring, `.0`/`.1` projection | GRAMMAR §9.2, §9.4 |
| [`lists.rei`](lists.rei) | list literals, indexing, spread tail, `list.map`/`filter`/`len`, list patterns | GRAMMAR §9.4, §9.5 |
| [`records.rei`](records.rei) | record types, construction, field access, update `{ ..base }`, punning, mutable fields | GRAMMAR §9.1, §9.4 |
| [`maps.rei`](maps.rei) | `Map<k, v>` (Comparable keys): `map.empty`/`set`/`get`/`len`/`contains` | DYNAMICS §2 |
| [`adts.rei`](adts.rei) | sum types: niladic/positional/record variants, qualified & contextual constructors | GRAMMAR §9.1 |
| [`tree.rei`](tree.rei) | a recursive, generic ADT and recursion over it | GRAMMAR §9.1, STATICS §9 |
| [`patterns.rei`](patterns.rei) | wildcards, literals, bindings, constructor/record/tuple/list patterns, or-, as-, guards, `if let` | GRAMMAR §9.5, STATICS §9 |

### Types & abstraction
| File | Feature | Spec |
|---|---|---|
| [`generics.rei`](generics.rei) | implicit type variables, `where` bounds (`Ord`/`Comparable`/`+`), generic ADTs, **generic methods** | STATICS §4–§5, §7 |
| [`interfaces.rei`](interfaces.rei) | structural interfaces, embedding, generic interfaces, static vs. dynamic dispatch | STATICS §5–§6 |
| [`methods.rei`](methods.rei) | `impl` blocks, `self`/`&self`/`&mut self` receivers, **associated functions**, **uniform function call** (`Counter.get(c)`) | STATICS §7, §10 |
| [`references.rei`](references.rei) | `&` / `&mut`, `*` deref, mutable places, mutation through a reference, `unsafe` blocks | STATICS §10 |
| [`aliases.rei`](aliases.rei) | transparent `using` aliases, parameterized aliases, the nominal `type X = T` contrast | GRAMMAR §9.1 |
| [`derive.rei`](derive.rei) | `derive(Eq, Show, Ord)` — equality, value rendering, and lexicographic ordering | STATICS §5 |

### Effects & interop
| File | Feature | Spec |
|---|---|---|
| [`option_result.rei`](option_result.rei) | `Option`/`Result`, the `option`/`result` combinators, and the `use` monadic flattener | GRAMMAR §10, DYNAMICS §5 |
| [`dynamic.rei`](dynamic.rei) | `Dynamic` coercion and the checked downcast `as<T>` | DYNAMICS §6 |
| [`ffi.rei`](ffi.rei) | importing Go, the nil-safe boundary, `result.from_go`, variadic `fmt` calls | DYNAMICS §6 |

### Multi-file project
| Project | Feature | Spec |
|---|---|---|
| [`calc/`](calc/) | a three-module calculator (`pub` types/functions across module boundaries, `import … as`, cross-module matching, `Result` + `use` error handling) | — |

## Notes

- Output uses the temporary built-ins `print_int` / `print_string` and the
  `debug.print` / `debug.printf("…{}…", v)` intrinsics (which render any value,
  including ADTs). Real output goes through the FFI (`import "fmt"`), shown in
  [`ffi.rei`](ffi.rei).
- v1 has no loops or early `return`; iteration is recursion plus the `list`
  combinators (those keywords are reserved — GRAMMAR §4).
- Two surface forms are recognized but not exercised here: a `Chan<T>` value needs
  concurrency to be observable (no goroutine-spawn form in v1), and a nominal
  `type X = T` over a base type has no v1 construction (it is meant for FFI-surfaced
  nominal types). Both are noted where they would naturally appear.
