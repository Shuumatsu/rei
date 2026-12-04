# rei — prelude and standard library

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **ambient prelude** and **standard library** of **rei v1**: built-in scalar and composite types, ambient algebraic and interface types, bare constructors, prelude namespaces, built-in functions, and `rei.dev/std`.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

Every identifier defined in §1–§4 is predeclared in the ambient scope of every `.rei` file without an `import`. Prelude identifiers are ordinary names (`SYNTAX.md` §4) and may be shadowed by local bindings or top-level declarations. Packages in §5.2–§5.4 are reached by explicit `import`.

---

## 1. Built-in types

### 1.1 Scalar types

| rei type | Kind | Go representation (`CODEGEN.md` §2) |
|---|---|---|
| `Int`, `Int8`, `Int16`, `Int32`, `Int64` | signed integers (`Int` is word-sized) | `int`, `int8`, `int16`, `int32`, `int64` |
| `Uint`, `Uint8`, `Uint16`, `Uint32`, `Uint64` | unsigned integers (`Uint` is word-sized) | `uint`, `uint8`, `uint16`, `uint32`, `uint64` |
| `Byte` | 8-bit byte | `byte` |
| `Float`, `Float32` | IEEE-754 binary64 and binary32 floats | `float64`, `float32` |
| `String` | immutable UTF-8 byte sequence | `string` |
| `Bool` | boolean (`true`, `false`) | `bool` |
| `Unit` | singleton unit type (`()`) | `struct{}` |
| `Dynamic` | boxed dynamic value (`FFI.md` §6) | `any` |

Capability membership for scalar types is specified in `TYPING.md` §5.

### 1.2 Built-in type constructors

| Type constructor | Arity & bounds | Semantics |
|---|---|---|
| `Slice<a>` | 1, unbounded | Contiguous view backed by a Go slice `[]a` |
| `Map<k, v> where k: Comparable` | 2, `k: Comparable` | Hash map backed by Go `map[k]v` (`TYPING.md` §4) |
| `Chan<a>` | 1, unbounded | Typed concurrent channel backed by Go `chan a` |

---

## 2. Ambient algebraic and interface types

### 2.1 `Option` and `Result`

```rei
pub type Option<a>    = Some(a) | None
pub type Result<a, e> = Ok(a) | Err(e)
```

`Option` and `Result` are authored in rei (`rei.dev/std/option` and `rei.dev/std/result`, §5.1) and predeclared in every file.

Their four variant constructors are the sole **bare constructors** in the language (`SYNTAX.md` §7d):

```
Some : fn(a) -> Option<a>
None : Option<a>
Ok   : fn(a) -> Result<a, e>
Err  : fn(e) -> Result<a, e>
```

Qualified (`Option::Some(v)`, `Result::Ok(v)`) and contextual (`.Some(v)`, `.Ok(v)`) spellings are valid alongside the bare forms.

### 2.2 `Error`

```rei
pub interface Error {
    fn error(&self) -> String
}
```

`Error` is the ambient open error interface. Its Go representation is Go's built-in `error` interface (`CODEGEN.md` §2, `FFI.md` §3). Any type declaring `fn error(&self) -> String` satisfies `Error` structurally (`TYPING.md` §5, `E-Iface`).

---

## 3. Built-in functions

Two monomorphic output functions are predeclared in the value namespace:

```
print_int    : fn(Int) -> Unit
print_string : fn(String) -> Unit
```

Each writes its argument followed by a newline to standard output.

---

## 4. Ambient prelude namespaces

Six module namespaces are predeclared for `::` path access without an `import`. A local variable of the same name lives in the value namespace and remains distinct from the `::` path head (`MODULES.md` §5.1).

### 4.1 `option`

```
option::map     : fn(Option<a>, fn(a) -> b) -> Option<b>
option::then    : fn(Option<a>, fn(a) -> Option<b>) -> Option<b>
option::or      : fn(Option<a>, a) -> a
option::from_ok : fn((a, Bool)) -> Option<a>
```

`option::map` transforms `Some(x)` to `Some(f(x))` and preserves `None`. `option::then` chains an `Option`-producing continuation (usable with `use`, `ELABORATION.md` §4). `option::or` unwraps `Some(x)` or returns the fallback argument. `option::from_ok` folds a Go comma-ok tuple (`FFI.md` §7).

### 4.2 `result`

```
result::map      : fn(Result<a, e>, fn(a) -> b) -> Result<b, e>
result::try      : fn(Result<a, e>, fn(a) -> Result<b, e>) -> Result<b, e>
result::map_err  : fn(Result<a, e>, fn(e) -> g) -> Result<a, g>
result::from_go  : fn((a, Option<Error>)) -> Result<a, Error>
result::from_err : fn(Option<Error>) -> Result<Unit, Error>
```

`result::map` transforms `Ok(x)` and preserves `Err(e)`. `result::try` chains a `Result`-producing continuation (usable with `use`, `ELABORATION.md` §4). `result::map_err` transforms `Err(e)` and preserves `Ok(x)`. `result::from_go` and `result::from_err` fold nil-safe Go error shapes into `Result` (`FFI.md` §7).

### 4.3 `slice`

```
slice::map    : fn(Slice<a>, fn(a) -> b) -> Slice<b>
slice::filter : fn(Slice<a>, fn(a) -> Bool) -> Slice<a>
slice::len    : fn(Slice<a>) -> Int
```

### 4.4 `map`

Every `map` operation constrains the key parameter `k` by `Comparable`:

```
map::empty    : fn() -> Map<k, v>                  where k: Comparable
map::set      : fn(Map<k, v>, k, v) -> Map<k, v>   where k: Comparable
map::get      : fn(Map<k, v>, k) -> Option<v>      where k: Comparable
map::len      : fn(Map<k, v>) -> Int               where k: Comparable
map::contains : fn(Map<k, v>, k) -> Bool           where k: Comparable
```

`map::set` updates the underlying Go map in place and returns it. `map::get` returns `Some(v)` when present and `None` when absent.

### 4.5 `chan`

```
chan::recv     : fn(Chan<a>) -> a
chan::send     : fn(Chan<a>, a) -> Unit
chan::try_recv : fn(Chan<a>) -> Option<a>
```

`chan::recv` blocks until a value arrives. `chan::send` transmits a value on the channel. `chan::try_recv` performs a non-blocking receive, returning `Some(v)` when a value is immediately available and `None` when the channel is empty or closed.

### 4.6 `debug`

`debug` provides two compiler intrinsics for diagnostic rendering to standard error:

- `debug::print(e)` — accepts a single expression `e` of any type, formats its runtime value in rei surface notation, writes the result followed by `\n` to standard error, and evaluates to `Unit`.
- `debug::printf(fmt, e₁, …, eₙ)` — requires `fmt` to be a string literal (`StringLit` or `RawString`, `SYNTAX.md` §5) containing `n` interpolation holes written `{}`. Doubled braces `{{` and `}}` denote literal `{` and `}` characters. A hole count mismatch or non-literal format argument is a static error. Each `eᵢ` is formatted in rei surface notation, interleaved with the decoded literal segments (`ELABORATION.md` §6.2), and written to standard error, evaluating to `Unit`.

> **Note.** `debug::print` and `debug::printf` accept arguments of unconstrained type, including generic type variables without a `Show` bound.

---

## 5. Standard library (`rei.dev/std`)

The toolchain ships the Go module `rei.dev/std`, comprising prelude backing packages, explicitly imported rei packages, and Go-side FFI helpers.

### 5.1 Prelude backing packages (`rei.dev/std/option`, `rei.dev/std/result`)

Compiled rei packages alias `Option` and `Result` (together with their variant structs) to `rei.dev/std/option` and `rei.dev/std/result` (`CODEGEN.md` §2), giving every compiled package a single shared Go type identity for `Option` and `Result`.

### 5.2 `rei.dev/std/list`

Imported explicitly via `import "rei.dev/std/list"`, binding `list`:

```rei
pub type List<a> = Nil | Cons(a, List<a>)
```

Exported functions:

```
list::empty      : fn() -> List<a>
list::cons       : fn(a, List<a>) -> List<a>
list::is_empty   : fn(List<a>) -> Bool
list::head       : fn(List<a>) -> Option<a>
list::tail       : fn(List<a>) -> Option<List<a>>
list::len        : fn(List<a>) -> Int
list::map        : fn(List<a>, fn(a) -> b) -> List<b>
list::filter     : fn(List<a>, fn(a) -> Bool) -> List<a>
list::foldl      : fn(List<a>, b, fn(b, a) -> b) -> b
list::foldr      : fn(List<a>, b, fn(a, b) -> b) -> b
list::reverse    : fn(List<a>) -> List<a>
list::append     : fn(List<a>, List<a>) -> List<a>
list::concat     : fn(List<List<a>>) -> List<a>
list::zip        : fn(List<a>, List<b>) -> List<(a, b)>
list::find       : fn(List<a>, fn(a) -> Bool) -> Option<a>
list::contains   : fn(List<a>, a) -> Bool                  where a: Comparable
list::take       : fn(List<a>, Int) -> List<a>
list::drop       : fn(List<a>, Int) -> List<a>
list::from_slice : fn(Slice<a>) -> List<a>
list::to_slice   : fn(List<a>) -> Slice<a>
```

### 5.3 `rei.dev/std/step`

Imported explicitly via `import "rei.dev/std/step"`, binding `step`:

```rei
pub type Step<s, r> = Continue(s) | Done(r)
```

Exported functions:

```
step::iterate : fn(s, fn(s) -> Step<s, r>) -> r
step::try     : fn(Result<a, e>, fn(a) -> Step<s, Result<b, e>>) -> Step<s, Result<b, e>>
step::then    : fn(Option<a>, fn(a) -> Step<s, Option<b>>) -> Step<s, Option<b>>
```

`step::iterate(init, f)` applies `f` to the current state, starting from `init`: `Continue(next)` makes `next` the current state and `Done(result)` ends the iteration with `result`. It runs in constant stack space for any number of steps (`CODEGEN.md` §4.5).

`step::try` and `step::then` chain a `Result`- or `Option`-producing computation into a step function: `Ok(x)` and `Some(x)` continue with `f(x)`, while `Err(z)` and `None` end the iteration with `Done(Err(z))` and `Done(None)`.

Each function takes its continuation last, so all three compose with `use` (`SYNTAX.md` §10):

```rei
fn half(n: Int) -> Result<Int, String> {
    if n % 2 == 0 { Ok(n / 2) } else { Err("odd") }
}

fn halvings(n: Int) -> Result<Int, String> {
    use state <- step::iterate((n, 0));
    let (k, count) = state;
    if k == 1 {
        step::Step::Done(Ok(count))
    } else {
        use h <- step::try(half(k));
        step::Step::Continue((h, count + 1))
    }
}
```

### 5.4 `rei.dev/std/goffi`

`rei.dev/std/goffi` is a Go package providing conversion helpers (`goffi.ToGo`, `goffi.Ok`, `goffi.Err`) for Go callers interoperating with exported rei functions that use `Result<T, Error>` (`FFI.md` §8).
