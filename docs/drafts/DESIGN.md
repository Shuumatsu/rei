# rei — design

> **Status: deprecated — an early discussion draft, kept for history.** It is not a design document, it was never normative, and it is not maintained. The language is defined by [`docs/spec/`](../spec/README.md) and the compiler is described by [`docs/compiler/`](../compiler/README.md); where this draft disagrees with either, assume it is wrong. See [`README.md`](README.md).

---

A transpiler, written in Go, that compiles **rei** (an OCaml-flavored language)
into **readable, idiomatic Go**.

rei adds three things Go lacks:

1. **Pointer safety** — there is no `nil` in rei; absence is `Option<a>`.
2. **Algebraic data types** — sum types + records + exhaustive pattern matching.
3. **Gleam-style `use` expressions** — flatten callback/Result/Option chains into
   straight-line code.

It targets Go because Go gives us, for free, exactly the things that make this
combination cheap to build: a GC (so we need **no borrow checker**), generics
(so ADTs and `Option`/`Result` map almost 1:1), goroutines/channels (concurrency
for free), a vast ecosystem (interop), and `go/ast` + `go/format`
(so generated code is built structurally and printed `gofmt`-clean).

---

## 1. Thesis: why these four features reinforce each other

- ADTs + exhaustive `match` are the *foundation*. `Option` and `Result` are not
  special — they are ordinary ADTs. So one mechanism (sum types) powers error
  handling, optionality, and user data modeling.
- "No `nil`" is just "use `Option`". Pointer safety falls out of the type system
  rather than a separate analysis. The only place `nil` exists is the Go FFI
  boundary, where it is wrapped into `Option`/`Result` automatically.
- The usual *cost* of `Option`/`Result` is verbose unwrapping. `use` removes that
  cost: it turns nested callbacks into flat code, and for the `Result`/`Option`
  cases it lowers to Go's own `if err != nil { return }` idiom.
- Targeting Go means GC handles lifetimes (the user explicitly does **not** want
  borrow checking), and Go generics carry our parametric types straight through.

Each feature pays for the next. That coherence is the design.

---

## 2. Goals / non-goals

**Goals**
- OCaml-family semantics: immutability by default, expression-oriented, ADTs,
  pattern matching, type inference, `Option`/`Result` instead of null/exceptions.
- A surface syntax a Go developer can read without an ML background.
- Emit Go that a human would accept in code review (`gofmt`-clean, idiomatic
  control flow, real Go types).
- Seamless reuse of existing Go packages.
- Panics and compiler errors that point back to `.rei` source lines.

**Non-goals (v1)**
- Borrow checking / ownership / lifetimes (GC handles memory).
- Exceptions (errors are values: `Result`).
- The OCaml module/functor system (replaced by directory-as-package + file-as-namespace + `pub`; specified in `docs/spec/MODULES.md`).
- Typeclasses / ad-hoc polymorphism (parametric generics only for v1).
- A macro system.

---

## 3. Target Usage Pattern

The target usage of the REI language is akin to TypeScript in the JavaScript ecosystem:
- In a Golang project, after adding the `rei` dependency, you can use `rei` for coding (corresponding to TypeScript).
- The code is compiled to Golang (corresponding to JavaScript) and then executed.
- `rei`'s standard library (e.g. `Option`, `Result`) becomes available to the project automatically when `rei` is installed as a dependency.

---

## 4. Surface language: OCaml kept vs. Go-ward adjustments

| OCaml-family trait kept | Go-ward adjustment made |
|---|---|
| ADTs with `\|` variants | Variants carry **positional** `Circle(Float)` or **record** `Rect { width: Float, height: Float }` payloads (no `of`) |
| `match`, pattern matching | `match x { ... }`, arms use `->`; no `with` keyword |
| Immutable `let` by default | `let mut` + place assignment and `&T`/`&mut T` references — **Rust-style**, no `Ref`/`Cell` (§5) |
| Expression-oriented; blocks return values | Blocks delimited by `{ }`; **no** whitespace layout. **No `let … in`** — `let` is a block statement, so let-chaining cannot form (§4) |
| Pipes `\|>` | kept as-is |
| Type inference | **annotations only on top-level `fn` signatures + `type` decls**; everything inside (locals, lambdas) is inferred (§4) |
| Implicit polymorphism (`'a`) | **lowercase = type variable, Uppercase = concrete type**; generic when a signature mentions type vars — **no type-param lists**; type application uses **angle brackets** `Slice<a>`, `Result<a, e>` (§4) |
| Closures (`fun x -> e`) | **Rust-style** `\|x\| x + 1` / `\|a, b\| a + b` / `\|\| expr` / `\|x\| { … }` (§4) |
| snake_case values / CamelCase types | maps directly onto Go's capitalization-based export rule via `pub` |
| `let f x = ...` | named functions use `fn`; type application is prefix `Slice<a>` (not postfix `'a list`) |
| Float vs int ops (`+.`, `*.`) | **dropped** — unified `+ - * /`, resolved by types |

Visibility uses Gleam's `pub` (simpler than ML signatures) and maps to Go export:
`pub fn find_user` → Go `FindUser`; private `find_user` → Go `findUser`. The full model —
file-private / package-internal / external tiers and the `package.rei` facade — is in
`docs/spec/MODULES.md` §6.

### A taste

```rei
import "strconv"

pub type Shape =
  | Circle(Float)
  | Rect { width: Float, height: Float }

pub fn area(s: Shape) -> Float {
  match s {
    .Circle(r)              -> 3.14159 * r * r
    .Rect { width, height } -> width * height
  }
}

pub fn parse(s: String) -> Result<Int, String> {
  match strconv::atoi(s) {       // Go's (int, error) arrives as Result<Int, Error>
    Ok(n)  -> Ok(n)
    Err(_) -> Err("not a number")
  }
}

// implicitly generic over `a`, `b` — no type-param list
pub fn map(xs: Slice<a>, f: fn(a) -> b) -> Slice<b> {
  // ...
}

pub fn areas(shapes: Slice<Shape>) -> Slice<Float> {
  shapes
  |> slice::map(|s| area(s))       // Rust-style closure
  |> slice::filter(|x| x > 0.0)
}
```

---

## 4. Type system

- **Primitives**: `Int`→`int`, `Float`→`float64`, `String`→`string`, `Bool`→`bool`,
  `Byte`→`byte`, `Unit`→`struct{}`.
- **Collections**: `Slice<a>`→`[]T`, `Map<k, v>`→`map[K]V`. (Go's nil slice maps to an
  empty `Slice`; see §9 for nil rules.) `Slice` is the built-in sequence: O(1) index
  (`xs[i]`) and length, range sub-slices (`xs[lo..hi]`, `xs[lo..=hi]`, open-ended
  forms) that share the backing array, and `&mut` views. A functional cons list is
  **not** a builtin — it is the ordinary rei library `rei.dev/std/list` (`Nil | Cons`,
  O(1) prepend), with `list::from_slice`/`list::to_slice` bridging the two.
- **Tuples**: `(a, b)` → generated `Tuple2[A, B]` structs. Go multi-returns map to
  rei tuples at the FFI boundary.
- **Functions**: first-class, → Go `func` values / closures.
- **Records**: product types → Go structs.
- **ADTs**: sum types → sealed interfaces (see §6).

### Inference: top-level annotations only

The rule, exactly:

- **Required**: annotations on **top-level `fn` signatures** (params + return) and
  **top-level `type` declarations**. Nothing else.
- **Inferred**: every local `let`, every lambda parameter and result, every
  intermediate expression. Inference is Hindley–Milner unification *within* each
  top-level body, with expected types **pushed down** into lambdas (bidirectional),
  so a lambda handed to `slice::map` gets its parameter types for free.
- **Local bindings are monomorphic** — only top-level definitions generalize. This
  maps cleanly to Go (no generic closures) and keeps inference fast and errors local.

Inside a function you write essentially no types; that is where the OCaml brevity
lives. Top-level signatures double as the module's documented contract and give
errors a precise place to land. **Decided: all top-level `fn`s are annotated**
(both `pub` and private) — the grammar makes params and return type mandatory there.

### Lambdas (Rust-style closures)

Closures use Rust's pipe-delimited syntax; parameter types are inferred from context:

```rei
let inc = |x| x + 1                     // one param
let add = |a, b| a + b                  // multiple params
let job = || spawn(work)                // zero params
let f   = |x| { let y = x + 1; y * y }  // block body when statements are needed
slice::map(xs, |x| x * x)                 // the common case: a closure argument
slice::map(xs, |x: Int| x * x)            // annotate a param only when you want to
```

A closure begins only in expression position, so `|x| …` is never confused with the
bitwise-or operator `a | b`, the variant separator in a `type` declaration, or the
pipe `|>` — none of those can start an expression. (This is exactly how Rust
disambiguates `|`.)

No `_` placeholder shorthand for now — closures cover the cases.

### Generics: implicit, angle brackets

One unifying convention drives all polymorphism:

- **lowercase identifier in type position = a type variable; Uppercase = a concrete
  or declared type.**
- A definition is generic *implicitly* whenever its signature mentions type
  variables — there is **no type-parameter list** in rei source (no `[T]`, no `<T>`
  declaration; you just *use* the variable).
- Type application uses **angle brackets**: `Slice<a>`, `Option<a>`, `Result<a, e>`,
  `Map<k, v>`, `Tree<a>`. Argument/parameter lists and tuples keep `()`; list
  literals keep `[]`. Angle brackets mean *generic application*, nothing else.

```rei
pub fn map(xs: Slice<a>, f: fn(a) -> b) -> Slice<b> { ... }

pub type Tree<a> =
  | Leaf
  | Node { left: Tree<a>, value: a, right: Tree<a> }
```

Codegen still emits ordinary Go generics underneath:

```go
func Map[A, B any](xs []A, f func(A) B) []B { ... }
```

Constraints are **declared** with a `where` clause (Rust-style; it adds *no* type-param
list — vars stay implicit). **Every** bound is explicit — including `Comparable` for a
`Map` key; nothing is inferred or implied. Using a capability you didn't declare is an
error that names the fix. See `TYPES.md` §5.

```rei
pub fn keys(m: Map<k, v>) -> Slice<k> where k: Comparable { ... }   // map key: declared
// → func Keys[K comparable, V any](m map[K]V) []K { ... }

pub fn largest(xs: Slice<a>) -> Option<a> where a: Ord { ... }
// → func Largest[A cmp.Ordered](xs []A) Option[A] { ... }
```

**rei's generics and interfaces follow Go's rules exactly — only the syntax is rei's.**
Satisfaction, method sets, instantiation, dispatch, and receiver rules are Go's; rei just doesn't
write Go's syntax (no `[T]` parameter lists, no `func (r R) M()`). One consequence already shows up
here: a Go method cannot declare type parameters of its own, so a **generic operation is a free
function**, not a method — `map`/`filter`/`fold` are free functions (`slice::map(xs, f)`), and a
method uses only its receiver type's parameters (§7).

When inference genuinely needs a hand (e.g. a bare `None` with no context), use
**type ascription**:

```rei
let n  = (None : Option<Int>)
let xs = ([]   : Slice<Int>)
```

**Parsing `<>`** — the classic angle-bracket questions, resolved the Rust way:
- In **type position** no comparison operators occur, so `<` unambiguously opens a
  type-argument list.
- A nested application like `Slice<Option<Int>>` produces a `>>`; the lexer splits a
  trailing `>>` into two `>` tokens while parsing types.
- In **expression position** rei never needs explicit instantiation (inference +
  ascription cover it), so there is no turbofish and no `a < b` vs. `f<T>` clash.

### No `let … in`: blocks are expressions

rei has no `let … in` form, so OCaml's `in`-cascade cannot arise. `let` is a block
statement scoped to the rest of its block, and a block's value is its last
expression:

```rei
fn area(s: Shape) -> Float {
  let r  = radius(s);       // sequential statements, never nested lets
  let pi = 3.14159;
  pi * r * r                // the block's value (no trailing `;`)
}
```

A scoped sub-computation inline is just a block expression — still no `in`:

```rei
let label = {
  let n = count(xs);
  int::to_string(n)
};

Statements are terminated by `;`, Rust-style; newlines are insignificant whitespace.
An earlier design made newlines significant with a line-continuation rule, but that rule
had to *guess* statement boundaries — and it mis-guessed a line that begins with a
prefix-capable operator, silently gluing `&record` (take-reference) to the previous line
as infix bitwise-and. Making `;` the terminator removes the guessing entirely: an
expression simply runs until its `;` or the enclosing `}`, so multi-line pipelines and
method chains need no special continuation rule, and a leading `&`/`-`/`*` after a
terminated statement is unambiguously a prefix. With no layout to normalize, rei ships no
formatter (`rei fmt` was removed).

`use` is the monadic counterpart of this same flat style — that is precisely why it
exists, and it is the let-chaining answer for the `Option`/`Result` case.

### Checks performed before codegen

Type inference, exhaustiveness of `match`, no-nil discipline (§5), and import/name
resolution (including Go imports via `go/packages`). No monomorphization step is
needed — rei generics lower directly to Go generics (we target Go 1.26).

---

## 5. Pointer safety & mutability

There is no `nil`, no null, and no `Ref`/`Cell` wrapper. Mutability is **Rust-style**
— a property of bindings and places, not a type.

1. **No `nil` literal.** Every value is fully initialized and valid.
2. **Absence is explicit**: a maybe-absent value has type `Option<a>` (an ordinary
   ADT, `Some(a) | None`). There is no unchecked deref — you `match` it.
3. **Mutation is `let mut` + assignment.** `let` binds immutably; `let mut` binds
   mutably and permits `x = e` / `x += e` and place assignment (`p.x = 5`,
   `xs[0] = 9`).
4. **References are `&T` / `&mut T`** — `&T` a shared read-only view, `&mut T` a
   read-write one. Form them from an existing place (`&x`, `&mut p`); deref is
   automatic through `.` and explicit as `*r`. Both lower to ordinary Go pointers.
5. **References are non-nil.** You can only take a reference *of something*, so a
   reference is always valid — that is the pointer-safety guarantee. An optional
   reference is `Option<&T>`; a possibly-absent link is `Option<&mut Node>`, never a
   nullable pointer.
6. **The only source of `nil` is Go.** At the FFI boundary nilable Go values
   (pointers, interfaces, maps, channels, `error`) are wrapped into `Option`/`Result`
   (§9). Inside rei nothing is nilable.

**What the compiler checks — and what it does not.** Because there is **no borrow
checker** (GC handles memory), rei enforces *mutability* but not *exclusivity*:

- *Enforced* (local, type-directed): no write through a `&T` or an immutable binding;
  no `&mut` taken of an immutable place.
- *Not enforced*: aliasing — several `&mut` to one cell may coexist. This is exactly
  Go's pointer model (and C++'s `T&` vs. `const T&`): memory-safe under GC, but
  without Rust's data-race/aliasing guarantees.

Why no dedicated cell type: in Rust, `Cell`/`RefCell` exist *only* to get shared
mutation past the borrow checker. rei has no borrow checker, so `let mut` + `&mut`
already cover everything an OCaml `ref` would — a separate cell would be redundant.

Consequence: **a well-typed rei program cannot produce a nil-pointer dereference.**
Any nil panic comes from inside a Go library you called — its contract surfaced
honestly, not a hole in rei.

Optional sugar (post-v1): `if let Some(x) = opt { … } else { … }`.

---

## 6. ADTs & pattern matching → Go

**Encoding: sealed interface + one struct per variant.** This is the readable,
idiomatic encoding, and it makes **recursive** types work for free (the interface
holds an internal pointer, so `Tree` need not be infinite-size).

```rei
pub type Shape =
  | Circle(Float)
  | Rect { width: Float, height: Float }
```

→

```go
type Shape interface{ isShape() }

type Circle struct{ F0 float64 }   // positional → F0, F1, …
type Rect struct {                 // record → named fields
	Width  float64
	Height float64
}

func (Circle) isShape() {}
func (Rect) isShape()   {}
```

`match` → type switch:

```rei
match s {
  .Circle(r)              -> 3.14159 * r * r
  .Rect { width, height } -> width * height
}
```

→

```go
switch s := s.(type) {
case Circle:
	return 3.14159 * s.Radius * s.Radius
case Rect:
	return s.Width * s.Height
default:
	panic("unreachable: non-exhaustive match")
}
```

Notes:
- **Exhaustiveness** is checked by rei before codegen. The `default: panic` arm is
  emitted only to satisfy Go's "missing return" flow analysis; rei has already
  proven it is unreachable. A wildcard `_ ->` arm replaces it when the user writes one.
- **Generic ADTs** lower to generic interfaces:

  ```go
  type Option[T any] interface{ isOption() }
  type Some[T any] struct{ Value T }
  type None[T any] struct{}
  func (Some[T]) isOption() {}
  func (None[T]) isOption() {}
  ```

  Two Go-generics wrinkles the codegen must handle (both manageable, but real):
  - Type-switch cases need the instantiation: emit `case Some[T]:`, never `case Some:`.
    Inside a generic function this uses the in-scope type parameter `T`.
  - There is no single universal `None`; codegen infers the concrete `T` from context
    and emits `None[ConcreteT]{}`. (We always know `T` because we typecheck first.)

Trade-off considered and rejected for v1: a single tagged-union struct
(`struct{ tag int; ... }`). It avoids interface boxing but reads poorly and needs
explicit pointers for recursion. Readability wins per the chosen codegen goal.

---

## 7. Interfaces, methods & deriving

ADTs (§6) give *closed* polymorphism — a fixed set of variants dispatched by `match`.
Interfaces give *open* polymorphism — an extensible set of types sharing a behavior,
dispatched dynamically. **rei interfaces _are_ Go interfaces**; that is what makes
interop seamless. More broadly, **rei's interfaces and generics follow Go's rules exactly**
— generic interfaces, embedding, structural satisfaction, method sets, pointer receivers —
differing only in surface syntax.

### Interfaces and `impl`

```rei
pub interface Show {
  fn show(self) -> String
}

impl Shape {                          // methods on Shape — the only `impl` form
  fn area(self) -> Float {
    match self {
      Circle(r)  -> 3.14159 * r * r
      Rect(w, h) -> w * h
    }
  }

  fn show(self) -> String {           // gives Shape a `show` method …
    match self {
      Circle(_)  -> "circle"
      Rect(_, _) -> "rect"
    }
  }
}
// … so Shape satisfies `Show` automatically — no declaration needed.
```

- A method's first parameter is `self`, `&self`, or `&mut self` — receiver
  mutability per §5. `&mut self` → a Go **pointer** receiver; the others → value
  receivers.
- `impl T { … }` is the **only** method form — it adds methods to `T`. A type satisfies
  any interface whose method set it covers; there is no separate "implements"
  declaration (see below). Methods may be added only to types declared in the current
  module (Go's rule) — wrap a foreign type to give it methods.
- Calls are `value.method(args)`, auto-dereferencing through `&` (§5).

Generated Go:

```go
type Show interface{ Show() string }

func (c Circle) Area() float64 { … }
func (r Rect) Area() float64   { … }
func (c Circle) Show() string  { … }
func (r Rect) Show() string    { … }
```

For a sum type, codegen emits one shared free function and thin per-variant methods
that delegate to it (a later pass may specialize each method to its variant for even
more idiomatic output).

### Satisfaction is structural (Go)

Go is structural, so any type with the right method set already satisfies an
interface. rei is the same — satisfaction is **never declared**:

- A type satisfies an interface `I` exactly when the methods defined for it (via
  `impl T`) cover `I`'s signatures. No `impl … for`, no registration: define the
  methods and the type *is* an `I`.
- A Go interface imported from a package **is** a rei interface: give your type the
  matching methods and pass it where Go expects `io.Reader`, `error`, `fmt.Stringer`,
  … — and Go values flow back as rei interfaces the same way.
- An interface is still a *named* type (it has identity for unification); only the
  concrete-type → interface relationship is structural.
- For a sum type, the ADT's Go interface **embeds the signatures of the methods
  defined on it**, so a `Shape` value is usable wherever those methods (e.g. `Show`)
  are wanted:

  ```go
  type Shape interface{ isShape(); Show() string }
  ```

### One interface, two uses: dynamic type and generic bound

Exactly as in Go, a single `interface` declaration serves both:

```rei
// dynamic dispatch — heterogeneous list, resolved at runtime
fn show_all(xs: Slice<Show>) -> Slice<String> { slice::map(xs, |x| x.show()) }

// static bound — declared in `where` (calling x.show() without it is an error)
fn announce(x: a) -> String  where a: Show { "got " + x.show() }
// → func Announce[T Show](x T) string { … }
```

The static-bound form ties into §4: a declared `where a: Show` becomes a Go type-param
constraint (a named interface, or `comparable`/`cmp.Ordered` for the built-ins). v1
*declares* these bounds; they are never inferred from usage.

A concrete value enters an interface-typed slot (argument, binding, list element) by Go's
**assignability** — no cast, checked per element where the type is known. As in Go this is
not general subtyping and does not lift to composites: `Slice<Circle>` is *not* a
`Slice<Show>`; a heterogeneous `Slice<Show>` is built by coercing each element.

### Generic interfaces and embedding

Interfaces may be generic and may embed other interfaces — the Go rules, in rei syntax:

```rei
interface Iterator<a> {
  fn next(&mut self) -> Option<a>
}

interface ReadWriter: Reader + Writer {   // embeds both method sets
  fn flush(&mut self) -> Result<Unit, Error>
}
```

A generic interface is usable as a bound (`where it: Iterator<a>` → `[A any, It Iterator[A]]`) and
as a boxed value type (`Iterator<Int>` → `Iterator[int]`); satisfaction is checked against its
methods instantiated at the given arguments. A method never introduces type parameters of its own
(Go forbids it), so generic operations are free functions (§4), and a method carries no `where`
clause — a type's parameter bounds live on its `type`/`interface` decl and are inherited.

### Deriving

Most impls are mechanical, so `derive` generates them — the FP `deriving` idea mapped
to generated Go methods:

```rei
pub type Color =
  | Red | Green | Blue
  derive(Eq, Ord, Show, Hash)

pub type Point = { x: Int, y: Int }
  derive(Eq, Show, Clone)
```

- `Eq` → a **deep structural** `eq(self, other) -> Bool` (Go's `==` is unusable on
  slices/maps/funcs; the derived method does it correctly).
- `Ord` → `cmp(self, other) -> Order` (enables `<`, sorting).
- `Show` → `show(self) -> String` for printing/debugging.
- `Hash` → a hash so the type is usable as a `Map` key.
- `Clone` → an explicit deep copy.

`derive` is the single biggest boilerplate-saver, and it is *why* structural
`Eq`/`Hash` on user types "just work" as map keys and in comparisons.

---

## 8. The `use` expression

### Semantics (Gleam)

`use` is sugar for callback-passing. Within a block:

```rei
use p <- f(a, b)
rest…
```

desugars to the call `f` with the *rest of the block* appended as its final
argument (a closure binding `p`):

```rei
f(a, b, |p| { rest… })
```

`use` therefore requires that:
- it is **not** the last statement in its block (it needs a continuation), and
- the right-hand side is a call whose last parameter is a callback returning the
  block's type.

It generalizes over any "takes a continuation" function: `Result` chaining,
`Option` chaining, resource acquisition (defer-like), list iteration, etc.

### Codegen — two lowerings

**(a) General form (any callback-shaped function): nested closures.**

```rei
pub fn get_email(id: Int) -> Result<String, Error> {
  use user  <- result::try(find_user(id));
  use email <- result::try(primary_email(user));
  Ok(email)
}
```

→

```go
func GetEmail(id int) Result[string, Error] {
	return result.Try(FindUser(id), func(user User) Result[string, Error] {
		return result.Try(PrimaryEmail(user), func(email string) Result[string, Error] {
			return Ok[string, Error](email)
		})
	})
}
```

with the combinator in the runtime:

```go
func Try[A, B, E any](r Result[A, E], k func(A) Result[B, E]) Result[B, E] {
	if r.IsOk() {
		return k(r.Value())
	}
	return Err[B, E](r.Err())
}
```

Correct and general, for *any* `use`.

**(b) Optimized form (recognized combinators): idiomatic early return.**

When the RHS is a known stdlib combinator (`result::try`, `option::then`, …), codegen
flattens the closures into Go's native straight-line error handling:

```go
func GetEmail(id int) Result[string, Error] {
	r0 := FindUser(id)
	if !r0.IsOk() {
		return Err[string, Error](r0.Err())
	}
	user := r0.Value()

	r1 := PrimaryEmail(user)
	if !r1.IsOk() {
		return Err[string, Error](r1.Err())
	}
	email := r1.Value()

	return Ok[string, Error](email)
}
```

This is the payoff of "readable Go": the most common `use` (error propagation)
compiles to exactly what a Go programmer would have written by hand.

> Extra polish: when the error type `E` is Go's own `error` interface, the optimized
> form can specialize further to `v, err := …; if err != nil { return … }`.

**Plan**: ship the general closure form first (works everywhere), then add the
recognized-combinator optimization. Anything not recognized always has the correct
closure fallback.

---

## 9. Go interop (FFI)

The constraint "reuse the Go ecosystem" forces codegen toward **real Go types** and
makes the **nil boundary** the central interop problem. Strategy:

### Binding is fully automatic — zero annotation

**`import "go/pkg"` requires no manual setup of any kind.** During the build the
compiler loads the package's exported API via `go/packages` + `go/types` and maps it to
rei signatures + marshaling shims on the fly (cached). You never write a binding file
and never annotate a Go type — their types come from Go's own type information. Every Go
construct has a **deterministic default mapping** (below), so calling Go is exactly like
calling rei. An exotic type that doesn't map cleanly becomes **opaque** (holdable/
passable, not inspectable) — the import still succeeds; nothing ever *requires* a manual
annotation. (`rei bind` exists only to *inspect/cache* a mapping, never as a required
step.)

The single place you ever write a type touching Go is when **Go itself** erased it to
`any` — then you assert the concrete type (`as<T>(d) -> Option<T>`), exactly as Go code
must. That is *using a dynamic value*, not configuring a binding.

### Type mapping (Go → rei), all automatic

The **canonical, normative mapping** — every Go construct's rei correspondence and its
nil/marshaling behavior — lives in the specification, `docs/spec/FFI.md` ("the Go
boundary"); that document is authoritative and is not duplicated here. In summary:
primitives, slices/maps, pointers, `(T, error)`, channels, structs, defined types,
methods, and Go generics each map to their natural rei counterpart, and every nilable Go
form (`*T`, `error`, an interface, `(T, error)`) is wrapped into `Option`/`Result` at the
boundary so that no `nil` enters rei. A Go export's leading capital is lowercased
(`Read`→`read`, `X`→`x`); codegen maps it back.

Example shim (auto-generated):

```go
func reiStrconvAtoi(s string) result.Result[int, error] {
	v, err := strconv.Atoi(s)
	if err != nil {
		return result.Err[int, error](err)
	}
	return result.Ok[int, error](v)
}

func reiSomePtr[T any](p *T) option.Option[T] {
	if p == nil {
		return option.None[T]{}
	}
	return option.Some[T]{Value: *p}
}
```

### Errors across the boundary (both directions)

rei uses `Result<T, E>` internally (Rust-like) but speaks Go's `(T, error)` at the
edges. `Error` is the **prelude interface mirroring Go's `error`** — open (any type with
a message), so you can carry/print it but not exhaustively `match` it.

**Go → rei.** `(T, error)` becomes `Result<T, Error>` (table above). To get *closed*,
exhaustive handling, **translate at the boundary** into your own ADT, with a
catch-all wrapping the rest:

```rei
type DbError = NotFound | Conflict | Other(Error)

fn classify(e: Error) -> DbError {
  if errors::is(e, sql::err_no_rows) { DbError.NotFound }   // sentinel → errors.Is
  else { DbError.Other(e) }
}
```

`errors::is` (sentinels) and `errors::as` (by type) are stdlib, wrapping Go's `errors.Is`
and `errors.As`.

**rei → Go.** `Result<T, E>` is **unconstrained in `E`** (Rust-like) — `Error` is only
the *export* ABI contract, never a constraint on `Result` itself. An exported
`pub fn … -> Result<T, E>`:
- **`E: Error`** (a single error type, or an ADT whose variants all implement it) →
  idiomatic `func F(…) (T, error)`; the boundary converts `Ok(v) → (v, nil)` and
  `Err(e) → (zero, e)`. Such error types just need an `Error() string` method —
  defined via `impl …` or bridged from `derive(Show)`.
- **`E` not a Go error** → emits the `Result[T, E]` **struct** (Go callers use
  `.IsOk()`/`.Value()`/`.Err()`). Valid Go, just not the `(T, error)` convention.

The `Result` struct stays the internal representation either way.

```rei
pub fn lookup(id: Int) -> Result<User, AppError> { … }   // AppError members: Error
// → func Lookup(id int) (User, error)
```

So: Rust-style `Result`/`use` inside, Go's `(T, error)` ABI at the seams —
converted in the shim, never leaked into rei code.

### Escape hatch

`unsafe { … }` / `assume_some(x)` for when the programmer knows a Go value is
non-nil and wants to skip the wrap. Explicit, greppable, rare.

---

## 10. Codegen strategy

- **Build a `go/ast` and print it with `go/format`.** Each rei construct becomes a
  real Go syntax node; `go/printer` supplies exactly the parentheses an expression
  tree needs, and the final `go/format.Source` pass canonicalizes the output to be
  `gofmt`-clean. (The static runtime prelude — `reiShow`, the `Option`/`Result`
  aliases, `TupleN`, list combinators — stays as vetted Go source text spliced in
  before the generated declarations.)
- **No `//line` directives.** Generated Go reports its own positions in `go build`
  errors and runtime panics; front-end diagnostics report `.rei` positions
  directly (internal/diag).
- **Naming**: snake_case→exported/unexported Go per `pub`; constructors keep
  CamelCase; record fields → exported Go fields. A **mangling** pass renames
  identifiers that collide with Go keywords (`range`, `type`, `func`, `chan`, …),
  e.g. append `_`.
- **Shadowing → alpha-rename.** OCaml-style `let` shadowing is legal in rei but illegal
  in a Go block, so shadowed bindings get distinct Go names (`x`, `x__2`, …); `_`
  discards lower to Go's `_` (or an unused-safe throwaway).
- **Tuples → `TupleN[…]` structs** (first-class, storable); Go multi-returns convert
  to/from them at the FFI seam (§9).
- **One rei package (a directory) = one Go package.** A rei *module* is a Go module
  (`go.mod`); `rei build` shells out to `go build`. The module system — packages, files as
  namespaces, the `::` path operator, visibility tiers, and imports — is specified
  normatively in `docs/spec/MODULES.md`.
- **Two IRs, one boundary.** Codegen does not consume the surface IR directly: the
  compiler is `surface IR ──elaborate──▶ core IR (typed) ──translate──▶ Go`, where
  `elaborate` removes all sugar and resolves every type-directed choice, and `translate` is
  a total fold over the small core calculus. Both are **part of the language
  specification**, not implementation details, and the specification is organized around
  them: `docs/spec/SURFACE_IR.md` defines the surface IR (as the image of the grammar, plus
  the fidelity it must keep) and `docs/spec/CORE_IR.md` defines the core IR (its syntax, type
  language, well-formedness, and the contracts of both transforms);
  `docs/compiler/PROTOCOL.md` gives the form they are written in and the laws that make the
  boundaries testable, and `docs/spec/ELABORATION.md` and `docs/spec/CODEGEN.md` define the
  transforms themselves. `docs/compiler/IR.md` is the non-normative rationale and records
  where the implementation does not yet conform.

---

## 11. Worked example, end to end

`user.rei`:

```rei
import "strconv"

pub type User =
  | Guest
  | Member(Int, String)

pub type LookupError =
  | NotFound
  | Invalid(String)

fn parse_id(s: String) -> Result<Int, LookupError> {
  match strconv::atoi(s) {
    Ok(n)  -> Ok(n)
    Err(_) -> Err(Invalid("not a number"))
  }
}

fn find(id: Int) -> Result<User, LookupError> {
  match id {
    1 -> Ok(Member(1, "rei"))
    _ -> Err(NotFound)
  }
}

pub fn lookup(s: String) -> Result<String, LookupError> {
  use id   <- result::try(parse_id(s));
  use user <- result::try(find(id));
  match user {
    Member(_, nm) -> Ok(nm),
    Guest         -> Ok("guest"),
  }
}
```

Generated `user.go` (optimized `use`, `gofmt`-clean):

```go
package user

import (
	"strconv"

	"rei/runtime/result"
)

type User interface{ isUser() }

type Guest struct{}
type Member struct {
	Id   int
	Name string
}

func (Guest) isUser()  {}
func (Member) isUser() {}

type LookupError interface{ isLookupError() }

type NotFound struct{}
type Invalid struct{ Reason string }

func (NotFound) isLookupError() {}
func (Invalid) isLookupError()  {}

func parseId(s string) result.Result[int, LookupError] {
	v, err := strconv.Atoi(s)
	if err != nil {
		return result.Err[int, LookupError](Invalid{Reason: "not a number"})
	}
	return result.Ok[int, LookupError](v)
}

func find(id int) result.Result[User, LookupError] {
	switch id {
	case 1:
		return result.Ok[User, LookupError](Member{Id: 1, Name: "rei"})
	default:
		return result.Err[User, LookupError](NotFound{})
	}
}

func Lookup(s string) result.Result[string, LookupError] {
	r0 := parseId(s)
	if !r0.IsOk() {
		return result.Err[string, LookupError](r0.Err())
	}
	id := r0.Value()

	r1 := find(id)
	if !r1.IsOk() {
		return result.Err[string, LookupError](r1.Err())
	}
	user := r1.Value()

	switch user := user.(type) {
	case Member:
		return result.Ok[string, LookupError](user.Name)
	case Guest:
		_ = user
		return result.Ok[string, LookupError]("guest")
	default:
		panic("unreachable: non-exhaustive match")
	}
}
```

---

## 12. v1 scope & forward-compatibility

v1 defers exactly one feature, a **conservative later addition** — every v1-valid program
stays valid and compiles identically if it lands.

**Deferred:**
- **Let-polymorphism.** Locals stay monomorphic; hoist to a top-level `fn` for
  polymorphism. Generalization is a conservative checker add-on, and Go's lack of generic
  closures means it may stay deferred indefinitely.

---

## 13. Open questions / known hard parts

- **Go generics edges**: type switches on generic interface variants (`case Some[T]:`),
  the absence of a universal `None`, no covariance. Encodings above handle these but
  the codegen must be disciplined.
- **ADT method embedding**: collecting every method defined for a sum type
  module-wide and embedding their signatures into that type's Go interface before
  codegen. Plus `derive` codegen for deeply nested/recursive types. (Structural
  satisfaction means there are no overlapping-`impl` coherence conflicts to resolve.)
- **Inference quality**: HM error messages are famously confusing; mandatory
  signatures + good span tracking mitigate, but diagnostics need real care.
- **FFI surface is enormous**: nil semantics differ across `*T` / interface / slice /
  map / chan / `error`. Rules are tabled in §9; the `unsafe` hatch covers the rest.
- **`use` optimization scope**: only recognized combinators get idiomatic output;
  everything else stays (correct) closures. Document which is which.
- **Tuples**: Go has no tuples → generated `TupleN` structs; multi-return Go funcs map
  to rei tuples only at the boundary.
- **Closure capture & goroutines**: desugared `use` closures must capture by the right
  semantics; immutability-by-default helps a lot here.
- **Exhaustiveness vs. Go flow analysis**: emit `default: panic` arms to satisfy Go's
  "missing return", even when rei has proven totality.
