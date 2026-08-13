# rei — drafts (deprecated)

> **Status: deprecated. Do not cite these documents, and do not update them.**

These are early **discussion drafts**, kept for history. They are not design documents, they were never normative, and they are no longer maintained. Where a draft and a live document disagree, assume the draft is wrong.

Everything they were once relied on for has a live home:

| For… | Read |
|---|---|
| what a rei program may say and mean | [`docs/spec/`](../spec/README.md) — normative |
| why the language is shaped that way | the **Note** passages inside `docs/spec/`, which carry the rationale beside the rule it explains |
| how the compiler is built | [`docs/compiler/`](../compiler/README.md) |

| Draft | Was | Superseded by |
|---|---|---|
| `DESIGN.md` | the original what/why sketch: pointer safety, ADTs, `use`, the Go boundary, modules, worked examples | `docs/spec/` throughout — `FFI.md` for the Go boundary, `MODULES.md` for packages and visibility |
| `TYPES.md` | a readable account of the type system, with worked examples | `docs/spec/TYPING.md` (the rules) and `docs/spec/CODEGEN.md` §2 (the type mapping) |

A statement in a draft that is still true and still worth keeping belongs in the document that owns the subject, not here. Move it there and delete it from the draft; the drafts shrink toward nothing.
