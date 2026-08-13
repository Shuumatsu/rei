# rei — language specification

> **Status: normative.** The documents in this directory define **rei v1**: what a program may say, and what it means. Where code and this specification disagree, this specification governs. Passages marked **Note** are non-normative, as is everything outside this directory.

rei is pre-v1. A change to the language is a change **here first**.

---

## 1. The shape of the language

rei has two abstract syntaxes, and the language is defined across both. The first holds a program as it was written; the second holds what it means, with every choice the syntax leaves open already made. A program's meaning is the behavior of the Go program the second one denotes.

```
   source text
        │
        │  parse              SYNTAX.md        what a program may look like
        ▼
   surface IR                 SURFACE_IR.md    a program as written
        │
        │  check              TYPING.md        which programs are well-typed
        │  elaborate          ELABORATION.md   what each written form means
        ▼
   core IR                    CORE_IR.md       a program with nothing left implicit
        │
        │  translate          CODEGEN.md       what a core program does
        ▼
   Go source ──go build──▶ binary
```

Two documents cut across it:

- `MODULES.md` — what a program is *composed of*: modules, packages, files, visibility, imports, and what a package exports.
- `FFI.md` — the shim layer between rei and Go: what a Go package looks like from rei, how values cross, and what rei exports back.

Every question about a program has one document that answers it: how it may be written (`SYNTAX.md`), what it is (`SURFACE_IR.md`), whether it is legal (`TYPING.md`, `MODULES.md`), and what it does (`ELABORATION.md`, `CORE_IR.md`, `CODEGEN.md`).

---

## 2. The documents

| Document | Defines |
|---|---|
| [`SYNTAX.md`](SYNTAX.md) | lexical structure, disambiguation, the grammar |
| [`SURFACE_IR.md`](SURFACE_IR.md) | the abstract syntax of rei as written, and program identity |
| [`TYPING.md`](TYPING.md) | static semantics: well-formedness, bounds, subsumption, typing rules |
| [`ELABORATION.md`](ELABORATION.md) | what every written form means, in terms of the core IR |
| [`CORE_IR.md`](CORE_IR.md) | the core IR: its syntax, its type language, and when it is well-formed |
| [`CODEGEN.md`](CODEGEN.md) | the dynamic semantics, by translation to Go |
| [`MODULES.md`](MODULES.md) | modules, packages, files, visibility, imports, the package interface |
| [`FFI.md`](FFI.md) | the Go boundary, in both directions |

**Reading order.** As a user meets the language: `SYNTAX.md`, `TYPING.md`, `MODULES.md`, `FFI.md`. As a semantics: `SURFACE_IR.md`, `TYPING.md`, `ELABORATION.md`, `CORE_IR.md`, `CODEGEN.md`.

---

## 3. Conventions

- **Grammar notation** is `SYNTAX.md`'s; **judgment notation** is `TYPING.md` §1's, with core's additions in `CORE_IR.md`'s preamble.
- `e ⇝ e'` is an elaboration step (`ELABORATION.md`); `⟦·⟧` is the translation to Go (`CODEGEN.md`).
- A **Note** is commentary. It explains a choice; it does not make one.

---

## 4. Not yet specified

Referenced by the documents above, but not themselves defined in v1:

- **The prelude and standard library.** The names `SYNTAX.md` §4 lists as prelude identifiers, the capability facts `TYPING.md` §5 draws on, and the folding functions of `FFI.md` §7 are used throughout, but the library's own surface has no document. The one place a library name is load-bearing for the language is pinned: `CODEGEN.md` §5 names the recognized `use` combinators exactly.
- **Diagnostics.** Which programs are rejected is specified; what an implementation says about them is not.
