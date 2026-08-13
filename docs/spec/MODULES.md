# rei — module system

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **module system**: modules, packages, files, namespaces, the `::`/`.` distinction, visibility, imports, the package interface, and their translation to Go. It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

---

## 1. Three layers

rei organizes code in three nested units. The first two are **Go's** units; the third is rei's own.

| Unit | Is | Maps to Go | Role |
|---|---|---|---|
| **module** | a tree of packages rooted at a `go.mod` | a Go module | distribution, dependency, identity |
| **package** | a **directory** of `.rei` files | one Go package | compilation, import, the export boundary |
| **file** | one `.rei` file | (no Go unit) | intra-package **namespace** |

The defining choices: a **package is a directory** (Go's rule, not "one file = one module"), and a **file is a namespace** within its package (ML's rule, not Go's flat package scope). Visibility is controlled by the `pub` keyword, **never** by identifier case (case marks type-vs-value only; `SYNTAX.md` §3).

---

## 2. Modules

A rei module **is** a Go module. Its **module path** is the `module` directive of the `go.mod` at the module root; rei reads no separate manifest, and both rei and Go dependencies are declared in that one `go.mod`. A source tree with no `go.mod` (e.g. a single-file `rei run foo.rei`) is given a synthesized default module path.

> **Note.** rei code therefore lives inside an ordinary Go module and compiles into it, alongside whatever Go the module already contains.

---

## 3. Packages

A **package** is a directory. **Every `.rei` file directly in that directory** belongs to the one package, which compiles to exactly **one Go package**.

- The package's **import path** is the module path joined with the directory's path relative to the module root (`rei.dev/myapp` + `geom/` ⇒ `rei.dev/myapp/geom`).
- The package's **name** is the last path segment, **except** a package that defines `fn main`, which is Go `package main` (an executable/command).
- A directory is authored in **rei or Go, not both**: a rei package emits its own Go package, and rei↔Go interop is by *import* (§7), never by sharing one Go package.
- rei source has **no `package` clause** — the directory determines the package and its name; code generation emits the Go `package` declaration (§9).

Subdirectories are **separate packages**, addressed by their own import paths. Package discovery is automatic: there is no file- or package-listing declaration (Go's rule).

---

## 4. Files and namespaces

Each file is a **namespace**. A top-level declaration is **file-private by default** (visible only within its own file).

Files of one package share that package, so a file's **non-private** declarations are reachable from sibling files **by the file's stem**: a `pub fn pi` in `shape.rei` is `shape::pi` elsewhere in the package (§5, §6). **Siblings are implicit** — a file uses a sibling with no intra-package import. Because the package is a single Go compilation unit, declarations across files may reference one another freely, **including mutual recursion**; there is no intra-package import cycle to forbid.

A declaration's defining file is part of its identity, not only of its visibility: §9's naming rules read it.

One file may be named **`package.rei`** — the package's *root module* (§6).

> **Note.** This is the OCaml/Rust shape (file = module/namespace), not Go's (all files share one flat scope). It restores per-file encapsulation while keeping the whole directory as one Go package, so the old `file = module` costs (no multi-file packages, cross-file mutual reference being an import cycle) do not arise.

---

## 5. Paths and projection — `::` vs `.`

rei has two member operators (`SYNTAX.md` §6, §7d, §8 give the tokens, resolution, and precedence):

- **`::` is the path operator** — it joins names resolved at **compile time**: a package/file to a member; a package/file to a type; a type to a constructor/variant; a type to an associated function or static member. `strconv::atoi`, `shape::Shape`, `Shape::Circle`, `geom::Shape::Circle`, `Counter::start`.
- **`.` is value projection** — it reaches into a **runtime value**: field access, positional projection, and method call. `point.x`, `t.0`, `xs.map(f)`, `Counter::make().count`.
- A leading **`.Variant`** (no left operand) is a **contextual constructor** whose owning type is inferred from the expected type (`TYPING.md` §7, `C-DotCon`): `.Circle(r)`, `let c: Color = .Red`. It keeps `.` and is neither a path nor a projection.

Which of the two was written is a syntactic distinction only: once a name is resolved the two reach the same value, and the meaning of a program never depends on which operator was used to reach it (`ELABORATION.md` §6.1).

### 5.1 Resolution of a path head

For a path `x::…`:

- **`x` an `UpperIdent`** (a type `T`): `T::C` is a constructor/variant of `T`; `T::f` is an associated function or static member of `T`.
- **`x` a `lowerIdent`**: `x` resolves to **exactly one** of
  1. a **sibling file** whose stem is `x` (implicit, §4), or
  2. a **package** bound to `x` by an `import` in this file (§7).

  If both a sibling file and an imported package would bind `x`, it is a **static error**; resolve it by aliasing the import (`import "…/x" as y`, §7). A lowerIdent **value** (local, parameter, top-level binding) lives in the **`.` world**, not the `::` world, so a value `x` and a file/package `x` **never compete** — this is why the `::`/`.` split makes file-name ↔ variable-name collisions structurally impossible.

Subsequent segments resolve within the namespace selected by the prefix. A path resolves to a value or function; `.` may then project it (`geom::origin.x`).

> **Note.** rei has no expression-position type instantiation or turbofish (`SYNTAX.md` §7a), so `::` introduces no `a < b` vs. `f::<T>` ambiguity.

---

## 6. Visibility

Visibility is the `pub` keyword applied to a top-level declaration (`SYNTAX.md` §9.1), plus the role of `package.rei`. There are **three tiers**, all hard-enforced:

1. **file-private** — a declaration with no `pub`. Visible only within its own file.
2. **package-internal** — `pub` on a declaration in a **regular** file. Visible to sibling files (as `file::item`), but **not** part of the package's external surface.
3. **external** — a declaration that is `pub` in **`package.rei`** (including a `pub using` alias, §6.2). This is the package's public API: importable by other packages.

A **regular file cannot make a name external on its own**; the package's external surface is exactly what `package.rei` declares. Because a Go package is **flat**, the external surface is flat: regular files are internal namespaces, not externally addressable (there is no `geom::shape::pi` from outside `geom`).

### 6.1 `package.rei` — the package root

`package.rei` is an ordinary module file (§4) with a distinguished role: it is the package's **root**, and its `pub` declarations form the package's **external surface**. It may contain anything a file may — type, `using` alias, function, interface, and `impl` declarations, plus the package doc comment. A package with no `package.rei` has no external surface (it is usable only as an entry/`main` package or internally).

> **Note.** This is the `lib.rs`/`mod.rs` (Rust) and exposed-modules (Haskell) shape: a curated facade over internal files.

### 6.2 Aliases (`using`)

A `using` declaration is a **transparent alias** (`SYNTAX.md` §9.1), for both **types and values**, and follows the three tiers like any declaration: `pub using` in a regular file is package-internal; in `package.rei` it is external. A type or value defined in a regular file thus reaches the external surface by being aliased in `package.rei`:

```rei
pub using Shape = shape::Shape     // export an alias to an internal type
pub using area  = area::area       // export an alias to an internal value or function
```

The alias is transparent: `geom::Shape` *is* `shape::Shape` — one identity, with the type's constructors and methods reachable through it. Consumers see `geom::Shape`, `geom::area`. A *use* of an alias is expanded during elaboration; the alias **declaration** survives into core so that an importing package can be shown it (`CORE_IR.md` §2.2.5).

### 6.3 Module-private packages — `internal/`

A whole package may be restricted to its **module** (not just its file or package) by placing it under an `internal/` directory. This is **Go's built-in rule**, honored by rei 1:1 with **no rei-specific annotation**: a package whose import path contains a path element `internal` is importable only by code rooted at the parent of that `internal` directory, and the Go toolchain enforces it (§9).

`package.rei` (item-level: *what* a package exports) and `internal/` (package-level: *who* may import a package) are independent axes; use either or both.

---

## 7. Imports

A **cross-package** dependency is named with an `import` (`SYNTAX.md` §9.1):

```rei
import "rei.dev/myapp/geom"          // binds `geom`  → geom::area
import "rei.dev/myapp/geom" as geo   // binds `geo`   → geo::area
import "fmt"                         // a Go package  → fmt::println
```

- The string is the **import path** — a full module-rooted Go import path (the external *address*). It binds a **local name**: the `as` alias, or by default the last path segment. All in-code access of that package uses `::` (§5).
- Imports are **file-scoped**: an `import` binds only in the file that writes it, exactly as in Go. Declarations remain package-scoped (§4).
- **Sibling files require no import** (§4); `import` is only for *other packages*.

### 7.1 Import resolution

An import path resolves to one of:

- a **rei package** in the same module (by relative path), or an **external rei dependency** resolved through the module's `go.mod` and that dependency's published interface (§8); or
- a **Go package**, loaded and surfaced by the boundary of `FFI.md` §2.

In each case the package's **external surface** is surfaced for `::` access. A bound import name that collides with a sibling file stem is a static error (§5.1); alias the import.

---

## 8. The package interface

A package's **external surface** (§6) — its exported functions, types, interfaces, methods, and aliases — is its **interface**, and it is all a dependent may refer to. Importing a package makes exactly this visible under `::`; nothing else about the package is reachable, including from a sibling package in the same module.

The interface is therefore what a package's source must be reduced to before it can be depended upon. It is **the same interface** whether a dependent reads a package in its own module or a published dependency it has no source for, which is what lets a rei package be distributed as a Go module.

---

## 9. Translation to Go

- A **package** (directory) becomes **one Go package** at its import path; the Go `package` clause is the last path segment, or `main` for an entry package.
- A package under `internal/` is emitted under the matching `internal/` path, so the Go toolchain enforces module-private access (§6.3).
- **Names.** An **external** declaration becomes an **exported** (capitalized) Go identifier with a **clean** name; external names are unique per package (a clash is a static error) and are **never** mangled. A **package-internal** or **file-private** declaration becomes an **unexported** Go identifier with its clean name, **file-qualified only on collision** — when two files declare the same private name, each is prefixed by its file stem (`shape_deg`, `area_deg`); **never** a numeric suffix. An internal-only *type* (always capitalized in rei) likewise emits an unexported, file-qualified Go name.
- **Visibility is `pub`/facade-driven**; Go's case is derived from the rei tier. rei source never uses case to mean visibility.
- **`::`** lowers to the Go qualified form (`pkg.Fn`, a constructor composite literal, etc.); **`.`** lowers to Go field/method access (`CODEGEN.md` §2–§4).
- **Exported alias** (`pub using`): when the target is in the **same package**, code generation *promotes* the underlying declaration to its exported Go name (no extra Go is emitted); when the target is in **another package** (e.g. an `internal/` sub-package), it emits a Go alias (`type X = pkg.X`) or a thin forwarding wrapper.

---

## 10. Worked example

```
rei.dev/myapp                        module (go.mod: module rei.dev/myapp)
  geom/                              package geom
    shape.rei                         module `shape`
    area.rei                          module `area`
    package.rei                       the root / external face
  main.rei                           package main
```

```rei
// geom/shape.rei
pub type Shape = | Circle(Float) | Rect { width: Float, height: Float }
pub fn pi() -> Float { 3.14159 }     // package-internal: sibling-visible as shape::pi
fn deg(rad: Float) -> Float { rad * 57.2958 }   // file-private

// geom/area.rei
pub fn area(s: shape::Shape) -> Float {
  match s {
    .Circle(r)              -> shape::pi() * r * r
    .Rect { width, height } -> width * height
  }
}
fn deg(d: Float) -> Float { d / 57.2958 }        // file-private; same name as shape::deg

// geom/package.rei  (the external surface)
pub using Shape = shape::Shape
pub using area  = area::area

// main.rei
import "rei.dev/myapp/geom"
fn main() -> Unit { print_float(geom::area(geom::Shape::Circle(2.0))) }
```

Compiles to one Go `package geom`: exported `Shape`/`Circle`/`Rect` and `Area`; unexported `pi`; the colliding private `deg`s become `shape_deg` and `area_deg`. `package.rei` emits no Go of its own (its alias exports promote the underlying declarations). The consumer's `geom::area(geom::Shape::Circle(2.0))` lowers to `geom.Area(geom.Circle{F0: 2.0})`.
