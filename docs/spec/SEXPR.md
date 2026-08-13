# rei — the canonical external form

> **Status: normative.** This document is part of the rei language specification. It
> defines the **external form** shared by rei's protocols: the textual encoding a
> representation is written in when it leaves the process that built it, and the laws that
> encoding must satisfy. It specifies **rei v1**. Together with `GRAMMAR.md`, `AST.md`,
> `STATICS.md`, `CORE.md`, `DYNAMICS.md` and `MODULES.md` it is the authoritative
> definition of the language.
>
> Passages marked **Note** are non-normative. Companion design and rationale documents are
> non-normative; where such a document disagrees with this specification, this
> specification governs.

Three of rei's representations are **protocols** — a producer and a consumer meet at each,
and neither may know the other:

| Protocol | Defined by | Producer → consumer |
|---|---|---|
| surface tree | `AST.md` | `parse` → checking and elaboration; and the language server |
| core | `CORE.md` | `elaborate` → `translate` |
| package interface | `MODULES.md` §8 | a compiled package → a downstream package's checker |

A protocol whose subject cannot leave one process cannot be conformed to by two
implementations, and cannot be shown to be decoupled. This document is what makes both
checkable, once, for all three.

---

## 1. Encoding

A node is written as a parenthesized form whose head is the node's name and whose
remaining elements are its fields, in the **canonical order** the protocol's own document
lists:

```
form  ::= "(" head element* ")"
head  ::= symbol                       the node's name, lowercase
element ::= atom | form | vector
vector ::= "(" element* ")"            a sequence field
atom  ::= symbol | string | integer | "#f"
```

- **symbol** — a bare identifier: `[A-Za-z_][A-Za-z0-9_.:*/-]*`.
- **string** — double-quoted, with the escapes `\"` `\\` `\n` `\t` `\r` `\xNN`. A string
  atom carries a **value**, never a source lexeme, except where the protocol's document
  says a field is a lexeme (`AST.md` §2.4).
- **integer** — decimal, optionally preceded by `-`.
- **`#f`** — an absent optional field. An optional field is always present as an element,
  so a form's arity is fixed by its head.

Whitespace between elements is insignificant; a form is written on one line unless the
producer chooses to indent nested forms.

Because the encoding is a function of a protocol's node inventory and field order, it
cannot drift from the representation it encodes: changing a node changes the encoding,
visibly, in the same commit.

### 1.1 Elision

A form may be written with a declared **elision set**: a set of field names replaced by
`#f` rather than emitted. Eliding a field is a property of the *output*, not a second
encoding — the elided form is exactly the full form with those atoms replaced.

One elision set is specified: **`spans`**, which elides every source-position field
(`AST.md` §2.1). It exists because positions dominate the size of a surface tree and change
under every edit above them, so they defeat the two uses a text form is otherwise good for
— reading a tree, and diffing one against a recorded expectation.

A decoder accepts an elided form and yields a representation equal to the original **up to
the elided fields**. The laws of §2 are stated for the un-elided form.

---

## 2. Laws

Let `enc` and `dec` be a protocol's encoder and decoder. An implementation must satisfy:

1. **Round-trip.** `dec ∘ enc = id` on well-formed values — the decoded value is *equal*
   to the original, not merely equivalent. Structural equality must be available, which
   means the representation may hold no pointer identity and no state belonging to another
   phase.
2. **Canonicity.** `enc ∘ dec = id` on well-formed encodings: a value has exactly one
   encoding, so encodings may be compared and used as recorded expectations.
3. **Consumer invariance.** For every consumer `C` of the protocol,
   `C(dec(enc(M))) = C(M)`. A consumer may depend on nothing the external form does not
   carry.

Law 1 is the test for the two properties that make a representation a value rather than a
view. Law 3 is the test for decoupling, and is the reason this document exists: for core,
`C` is `translate` and equality is byte-for-byte identical Go (`CORE.md` §4.2); for the
surface tree, `C` is elaboration; for a package interface, `C` is a downstream checker.

> **Note.** Law 3 subsumes the usual reasons to distrust a "decoupled" layering. A field
> carrying a pointer into a producer's mutable state cannot be encoded at all, so law 1
> fails; a fact a consumer needs but the form omits changes that consumer's output, so law
> 3 fails. Neither can be argued away in review.

---

## 3. Conformance obligations

An implementation conforms iff, for each protocol of the table above:

1. Both an encoder and a decoder exist. An encoder alone is a debugging aid, not an
   external form, and discharges none of §2.
2. The three laws of §2 hold, and are tested rather than asserted.
3. One codec serves all three protocols. The encoding is defined here exactly once, so
   more than one implementation of it in a toolchain is a defect in that toolchain.
