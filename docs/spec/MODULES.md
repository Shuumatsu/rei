# rei — module system

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **module system** of **rei v1**: modules, packages, file namespaces, `::` vs `.` resolution, three-tier visibility, `package.rei` facades, `using` aliases and re-exports, imports, the `.d.rei` package interface, and Go symbol naming.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs.

---

## 1. Three structural units

rei organizes source code into three nested units:

| Unit | Definition | Go counterpart | Role |
|---|---|---|---|
| **module** | directory tree rooted at `go.mod` | Go module | versioning, distribution, import-path root |
| **package** | single directory of `.rei` files | one Go package | compilation unit, dependency node, export boundary |
| **file** | single `.rei` source file | intra-package namespace | encapsulation scope within a package |

---

## 2. Modules and workspaces

A rei module shares `go.mod` with the Go toolchain. Its module path is the `module` directive of the enclosing `go.mod`. Both rei and Go dependencies are declared in `go.mod`.

- **Standalone fallback:** When compiling a directory or single file outside any `go.mod` tree, the compiler assigns the default module path `"reimain"`.
- **Go workspaces (`go.work`):** When an enclosing `go.work` file is present, `use` directives index every rei package across all workspace modules by import path, compiling cross-module dependencies in topological order and rejecting package import cycles statically.

---

## 3. Packages

A **package** consists of the `.rei` files directly inside one directory, compiled together into a single Go package:

- **Import path:** `<modulePath>/<relDir>` (`rei.dev/myapp` + `geom/` ⇒ `rei.dev/myapp/geom`), or `<modulePath>` at the module root.
- **Subdirectories:** Each subdirectory containing `.rei` files is an independent package with its own import path.
- **Test files (`*_test.rei`):** Excluded during production builds and included as sibling files of the package during test builds.
- **Single-language directories:** Each package directory contains either `.rei` sources or `.go` sources; rei and Go packages interoperate across `import` boundaries (§7, `FFI.md`).
- **Synthesized Go `package` clause:** A package declaring `fn main() -> Unit` emits `package main`. A library directory emits `package <lastSegment>`. A mainless standalone file build emits `package reiout`.

---

## 4. Files as intra-package namespaces

Each `.rei` file in a package defines an intra-package namespace named by its **file stem** (filename minus `.rei`):

- Top-level declarations without `pub` are **file-private**, visible exclusively inside their declaring file.
- Top-level `pub` declarations in `stem.rei` are reachable from every sibling file in the same directory as `stem::item` with zero `import` declarations.
- Because all files of a package compile to a single Go package, declarations across sibling files may reference one another in arbitrary order, including mutual recursion.

---

## 5. Compile-time paths (`::`) and value projection (`.`)

`SYNTAX.md` §7d separates compile-time path lookup (`::`) from runtime value projection (`.`):

### 5.1 Resolving `head::member`

- **`head` is `UpperIdent` (a local type `T`):**
  - `T::Variant` (`UpperIdent`) resolves to variant `Variant` of sum type `T`.
  - `T::member` (`lowerIdent`) resolves to an associated function or instance method of `T` (`TYPING.md` §7).
- **`head` is `lowerIdent`:** `head` resolves in the compile-time module namespace to one of:
  1. a predeclared prelude namespace (`option`, `result`, `slice`, `map`, `chan`, `debug`; `PRELUDE.md` §4);
  2. a sibling file stem in the current package (§4);
  3. a package bound by a file-scoped `import` in the current file (§7).

  Binding an `import` to the same name as a sibling file stem is a static error; resolve the clash with `import "..." as alias`. Local variables, parameters, and top-level functions inhabit the value namespace (projected with `.`), keeping variable names disjoint from module and file stems.

---

## 6. Three-tier visibility and `package.rei`

Every top-level named declaration (`fn`, `type`, `using`, `interface`) carries an export level `χ ∈ {file, internal, external}`:

| Tier (`χ`) | How declared | Reachability |
|---|---|---|
| **`file`** | no `pub` modifier | declaring `.rei` file only |
| **`internal`** | `pub` in a non-`package.rei` file of a directory package | declaring file + sibling files in the same directory (`stem::item`) |
| **`external`** | `pub` in `package.rei` (or `pub` in a standalone single-file build) | declaring file, siblings, and external importers (`pkg::item`) |

### 6.1 Facade root (`package.rei`) vs. standalone single-file mode

- **Directory packages:** `package.rei` is the package's root facade. Its `pub` declarations and `pub using` re-exports constitute the package's entire external interface (`.d.rei`, §8). A directory package without `package.rei` exports an empty `.d.rei` surface (typical of `main` commands).
- **Standalone single-file builds:** When compiling a single `.rei` file directly (`rei check/build/run foo.rei`), that file acts as its own facade, assigning `external` visibility to its `pub` declarations.
- **Methods:** Methods inside `impl T` are reached through values or static paths of `T`; `pub fn m` marks the method `external` and `fn m` marks it `internal`, while code generation always emits exported Go method identifiers so structural interface satisfaction holds uniformly (§9).

### 6.2 Transparent aliases and facade re-exports (`using`)

`using` supports both type aliases and value re-exports (`SYNTAX.md` §9.1):

```rei
pub using Parser<a> = fn(String) -> Option<(a, String)>   // parameterized transparent type alias
pub using Shape     = shape::Shape                        // type facade re-export in package.rei
pub using area      = area::area                          // value facade re-export in package.rei
```

- **Transparent type alias (`using UpperIdent<ā> = Type`):** Substitutes `Type` for every use during checking and elaboration (`CORE_IR.md` §2.2.5). Free type variables outside `<ā>` and alias cycles are static errors.
- **Facade type promotion:** When `package.rei` writes `pub using T = sib::T` for a sibling file's record, ADT, or interface, the package interface promotes `sib::T`'s full structural definition (variants, fields, derives, and `impl` methods) under the external name `T`, allowing downstream importers to construct and pattern-match `pkg::T` directly.
- **Value re-export (`using lowerIdent = target`):** Binds a top-level function scheme from the current file (`item`), a sibling file (`sib::item`), or an imported rei package (`pkg::item`).

### 6.3 Module-private packages (`internal/`)

Any package whose import path contains an `internal` path segment is importable solely by packages rooted at the parent directory of `internal/`, matching Go's module-internal visibility rule.

---

## 7. Imports and transitive dependencies

Cross-package dependencies are declared at the top of each `.rei` file:

```rei
import "rei.dev/myapp/geom"          // binds `geom`
import "rei.dev/myapp/geom" as geo   // binds `geo`
import "rei.dev/std/list"            // binds `list`
import "strconv"                     // binds Go package `strconv`
```

- **File scope:** Each `import` binds its local qualifier exclusively within the `.rei` file that declares it. Default qualifier is the substring after the final `/`.
- **Resolution order:**
  1. In-module or workspace (`go.work`) rei package built from source.
  2. Toolchain-shipped standard library package (`rei.dev/std/list`, `rei.dev/std/step`; `PRELUDE.md` §5.2–§5.3).
  3. External rei dependency resolved via `go.mod` `replace` or module cache (`$GOMODCACHE` / `$GOPATH/pkg/mod`), loaded from `<pkgDir>/<base>.d.rei` (§8).
  4. Go package loaded via `go/packages` (`FFI.md` §2).
- **Transitive rei types:** Direct rei dependencies list their own rei module dependencies in `(dep ...)` entries (§8). Transitively reached `.d.rei` interfaces are loaded **types-only**: values of those types returned by a direct import support field access, method dispatch, capability entailment, and pattern matching without binding an unimported module qualifier in scope.

---

## 8. The `.d.rei` package interface

A compiled rei package's external surface is represented by `rei.dev/iface` and serialized deterministically as whitespace-tolerant S-expressions (with `;` line comments) in `<pkg>.d.rei`:

```
InterfaceFile := ModuleForm DepForm* ADTForm* RecordForm* IfaceForm* AliasForm* FnForm* ImplForm*

ModuleForm    := "(" "module" QuotedImportPath QuotedGoPkgName ")"
DepForm       := "(" "dep" QuotedImportPath ")"

ADTForm       := "(" "adt" Name "(" Name* ")" ParamBounds Derives VariantForm* ")"
VariantForm   := "(" "variant" Name TypeForm* ")"
               | "(" "variant" Name "(" "record" ("(" Name TypeForm ")")* ")" ")"

RecordForm    := "(" "record" Name "(" Name* ")" ParamBounds Derives ("(" "field" Name TypeForm ")")* ")"
ParamBounds   := "(" "parambounds" ("(" TypeForm* ")")* ")"
Derives       := "(" "derives" Name* ")"

IfaceForm     := "(" "interface" Name "(" Name* ")" "(" "embeds" TypeForm* ")" MethodForm* ")"
ImplForm      := "(" "impl" OwnerName MethodForm* ")"
MethodForm    := "(" "method" Name RecvAtom "(" TypeForm* ")" TypeForm ")"
RecvAtom      := "self" | "ref" | "refmut" | "none"

AliasForm     := "(" "alias" Name "(" Name* ")" TypeForm ")"
FnForm        := "(" "fn" Name "(" Name* ")" TypeForm BoundsForm? ")"
BoundsForm    := "(" "bounds" ("(" Name TypeForm+ ")")* ")"
```

Solved `rei.dev/types` values encode as:
- Nullary constructor or scalar type: bare atom (`Int`, `Option`, `geom.Shape`)
- Applied constructor: `(con Name TypeForm+)`
- Function type: `(fn (TypeForm*) ResultForm)`
- Tuple type: `(tuple TypeForm+)`
- Reference type: `(ref imm TypeForm)` or `(ref mut TypeForm)`
- Type parameter: `(var Name)`

Each top-level section is emitted in lexicographic name order, satisfying round-trip identity `Load(Emit(M)) == M` (`docs/compiler/PROTOCOL.md`).

---

## 9. Go symbol naming

Code generation (`CODEGEN.md` §3) maps rei declarations in a package to Go identifiers within one Go package:

- **PascalCase export (`exported`):** Splits `snake_case` on `_` and capitalizes each segment (`parse_sum` → `ParseSum`, `map_err` → `MapErr`). Used for `external` functions and value re-exports, record and record-variant struct fields, Go type parameters, and method names.
- **Go keyword escaping (`goSafe`):** Appends `_` when an unexported identifier matches a Go keyword (`type` → `type_`, `func` → `func_`).
- **Cross-file collision qualification:**
  - When a top-level function or value re-export name is unique across all `.rei` files of the package, `external` emits `exported(name)` and `internal`/`file` emits `goSafe(name)`. When two or more files in the package declare the same function name, each emits `goSafe(stem + "_" + name)`.
  - When a declared type, interface, or type alias name `D` is unique across the package, it emits `D`. When declared in multiple files of the package, each emits `goSafe(stem) + "_" + D`.
- **Aliases and value re-exports:** `alias` emits `type Name[Ā] = Target`. `reexport` emits `var GoName = targetExpr`.

---

## 10. Worked example

```
rei.dev/myapp                      (go.mod: module rei.dev/myapp)
  geom/
    shape.rei                      sibling stem `shape`
    area.rei                       sibling stem `area`
    package.rei                    external facade of `rei.dev/myapp/geom`
  main.rei                         executable entry package
```

```rei
// geom/shape.rei
pub type Shape = | Circle(Float) | Rect { width: Float, height: Float }
pub fn pi() -> Float { 3.14159 }
fn scale(x: Float) -> Float { x * 2.0 }

// geom/area.rei
pub fn area(s: shape::Shape) -> Float {
    match s {
        .Circle(r)              -> shape::pi() * r * r,
        .Rect { width, height } -> width * height
    }
}
fn scale(x: Float) -> Float { x * 0.5 }

// geom/package.rei
pub using Shape = shape::Shape
pub using area  = area::area

// main.rei
import "rei.dev/myapp/geom"

fn main() -> Unit {
    debug::printf("{}\n", geom::area(geom::Shape::Circle(2.0)))
}
```

`geom/` compiles to Go `package geom`: `Shape` (`ShapeCircle`, `ShapeRect`) is promoted into `geom.d.rei`; `area::area` is exported via `var Area = area`; `pi` remains unexported; the two file-private `scale` functions emit as `shape_scale` and `area_scale`.
