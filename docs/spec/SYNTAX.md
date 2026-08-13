# rei — lexical structure and concrete syntax

> **Status: normative.** This document is part of the rei language specification (`README.md`) and defines the **lexical structure and concrete syntax** of the language: the token language, the disambiguation rules a reader needs to tokenize and parse it, and the grammar `parse` accepts. It specifies **rei v1**.
>
> Passages marked **Note** are non-normative. Everything outside `docs/spec/` is non-normative; where such a document disagrees with this specification, this specification governs. Features deferred beyond v1 are not defined here.

This document defines what a rei program may **look like**; `SURFACE_IR.md` defines what one **is**. The two are locked together: the surface IR has one node per production of §9 (`SURFACE_IR.md` §1), so a form this document does not derive is not a rei program.

**Grammar notation.** Terminals are written in `"quotes"`; `( )` groups; `*` is zero-or-more; `+` is one-or-more; `?` is optional; `|` is alternation. The literal pipe token is written `"|"`.

---

## 1. Source text

- Source text is UTF-8. The source file extension is `.rei`.
- Whitespace (space, tab, newline) is insignificant except as a token separator.
- Statements are terminated by `;`; newlines carry no syntactic weight (§7c).

## 2. Comments

```
// line comment, to end of line
/* block comment, /* nestable */ */
/// doc comment (attached to the following declaration)
```

Block comments nest. Comments are trivia and are not tokens, except that a `///` doc comment may be attached by the parser to the declaration that follows it (`SURFACE_IR.md` §2.2).

> **Note.** Attribute syntax (for example, FFI binding hints) is out of scope for this version. The Go boundary requires no annotation (`FFI.md` §1).

## 3. Identifiers and the case convention

```
ident      := (letter | "_") (letter | digit | "_")*
lowerIdent := ident whose first character is a lowercase letter or "_"
UpperIdent := ident whose first character is an uppercase letter
```

Case is **semantically significant in type position**, and only there:

- A `lowerIdent` in a type denotes a **type variable** (e.g. `a`, `k`, `acc`).
- An `UpperIdent` in a type denotes a **concrete or declared type, or a type constructor** (e.g. `Int`, `User`, `Slice`, `Option`).

In value position, a `lowerIdent` denotes a binding, function, field, or module, and an `UpperIdent` denotes a data constructor.

Capitalization is **enforced**: it is a static requirement, not a lint. Types and constructors are `UpperIdent`; values, fields, modules, and type variables are `lowerIdent`. Case never means visibility — that is `pub` (`MODULES.md` §6).

> **Note.** Enforced capitalization is what makes the single path operator `::` unambiguous (§7d). The choice between `snake_case` and `CamelCase` within one class is a lint, not a requirement of this specification.

## 4. Keywords

Keywords with syntax and semantics defined in rei v1:

```
pub  fn  type  interface  impl  derive  where  let  mut  use  using
match  if  else  import  as  self  true  false  unsafe
```

Reserved keywords — recognized by the lexer and illegal as identifiers, but with no syntax or semantics defined in rei v1:

```
union  while  for  in  break  continue  return  loop  trait  mod  test
```

> **Note.** Control flow in v1 is provided by `if`, `match`, blocks (whose value is their final expression, §7c), and `use` (§10). Iteration and early exit (`for` / `while` / `return` / `break` / `continue`) are reserved for future versions.

The following are **not** keywords; they are prelude identifiers and may be shadowed: the types `Int Float String Bool Byte Unit Slice Map Option Result Error Chan`, the interface `Error`, and the constructors `Ok Err Some None True False`. There is no `Ref`: mutability is `let mut` together with `&` / `&mut` (§9.3, `TYPING.md` §10).

## 5. Literals

```
IntLit    := dec | ("0x"|"0X") hex+ | ("0o"|"0O") oct+ | ("0b"|"0B") bin+   // radix prefix case-insensitive; underscores between digits: 1_000_000; a leading-zero decimal (e.g. 0755) is illegal — write 0o755
FloatLit  := dec "." dec exp? | dec exp                    // 3.14, 1e9, 6.02e23
exp       := ("e" | "E") ("+" | "-")? dec
StringLit := '"' (char | escape)* '"'                      // escapes: \n \t \\ \" \u{...}
RawString := "r\"" ... "\"" | "r#\"" ... "\"#"             // raw, no escapes
ByteLit   := "'" (char | escape) "'"                       // a Byte
BoolLit   := "true" | "false"
UnitLit   := "(" ")"                                       // the Unit value
```

A literal denotes a value, but the two are not the same thing: decoding — escapes, raw strings, digit separators, radix prefixes, range validation — is semantic, and is `ELABORATION.md` §6.3.

## 6. Operators and punctuation

Single-character tokens: `+ - * / % ! & ^ | < > = $ . , : ; ( ) [ ] { } @`

Multi-character tokens (lexed greedily as a single token):

```
->  <-  |>  ..  ..=  ::
==  !=  <=  >=  &&  ||  <<  >>
+=  -=  *=  /=  %=  &=  |=  ^=  <<=  >>=
```

`->` occurs only in function types, closure return types, and match arms. `<-` occurs only in `use`. `::` is the **path operator** (§7d) — distinct from the single `:` of annotations and bounds, and lexed greedily as one token. None is a general operator.

## 7. Disambiguation rules

### 7a. `<` as type-argument bracket vs. less-than

- **Type position.** `<` always opens a type-argument list. No comparison operators occur in types, so there is no ambiguity: `Map<k, Slice<v>>` is a map type.
- **Glued-token splitting.** When the type parser expects a closing `>` but the next token is a glued `>>`, `>=`, or `>>=`, it consumes a single `>` and re-emits the remainder (`>`, `=`, `>=`) into the token stream. Thus the trailing `>>` in `Slice<Option<Int>>` closes both argument lists.
- **Expression position.** `<` is always a binary comparison operator. rei has no turbofish and no expression-position type instantiation: type arguments are recovered by inference, or supplied by ascription `(e : τ)`. Consequently `a < b` is unambiguously a comparison, and `f<T>(x)` is not a valid expression.

### 7b. Closures (`|`)

- A `|` token at the start of an expression opens a closure parameter list, closed by the matching `|`. A `||` token at the start of an expression is a zero-parameter closure.
- A `|` or `||` token in infix position is bitwise-or or logical-or, respectively.
- A closure **body** is parsed at the lowest binding power and extends as far right as possible, stopping only at an enclosing delimiter (`)`, `]`, `}`) or a separating `,`. Thus `f(|x| a + b, c)` parses as `f((|x| a + b), c)`.
- A closure with a declared return type uses a block body: `|x| -> Int { x * x }`.

### 7c. Statement termination (`;`)

Newlines are insignificant whitespace. A statement inside a block is terminated by `;`. A block's **value** is its final expression, written with **no** trailing `;`; a trailing `;` — or a final statement that is not an expression — makes the block evaluate to `Unit`. Top-level declarations are **self-delimiting**: each begins with a keyword (`pub` / `fn` / `type` / `interface` / `impl` / `using` / `import`), so no separator is required between them. `match` arms are separated by `,` (§9.4).

Because a statement runs until its `;` (or the enclosing `}`), an expression spans lines freely — there is no line-continuation rule to reason about:
> ```rei
> let areas = shapes
>     |> slice::filter(|s| visible(s))
>     |> slice::map(|s| area(s));
> ```
>
> **Note.** A leading unary operator therefore always begins its own operand: after a terminated statement, a line starting with `&` (take-reference), `-`, or `*` is a prefix form, never infix continuation of the previous statement.

### 7d. Paths (`::`) and projection (`.`)

rei has two member operators, kept apart by `::` vs `.` and by case (§3); `MODULES.md` §5 gives full resolution.

**`::` is the path operator** — it joins names resolved at compile time. In `X::Y`:

- `X` an `UpperIdent` (a type) ⇒ `X::Y` is a **constructor/variant** when `Y` is an `UpperIdent` (`Shape::Circle`), or a **static member** — an associated function, or a method with its receiver as the first parameter (`Counter::get : fn(Counter) -> …`) — when `Y` is a `lowerIdent`. Unapplied, both are first-class **function values** (`slice::map(Counter::get)`, `slice::map(Shape::Circle)`); applied, `X::Y(ā)` is the call — uniform function call, `Counter::get(c) ≡ c.get()` (`TYPING.md` §7). A constructor names the function only without its parentheses (`Shape::Circle` is `fn(Int) -> Shape`; a niladic `Color::Red` is the value itself).
- `X` a `lowerIdent` ⇒ `X` is a **package** (bound by an `import`, §9.1) or a **sibling file** (by its stem, `MODULES.md` §4); `X::Y` is that namespace's member (`strconv::atoi`, `shape::pi`, the type `geom::Shape`). A `lowerIdent` **value** is never the head of a `::` path — values are reached with `.` — so a value and a package/file of the same name never collide (`MODULES.md` §5.1).

Paths chain (`geom::Shape::Circle`); a path may resolve to a value or function, after which `.` projects it (`Counter::make().count`).

**`.` is value projection** — `e.Y` reaches into the runtime value `e`: `e.f` is a field and `e.m(ā)` is a method call (`point.x`, `point.dist(q)`); the receiver is auto-`&`/`*`'d (§9.3, `TYPING.md` §10, `ELABORATION.md` §5.1).

A leading **`.Y` with no left side** is a **contextual constructor** whose owning type is supplied by the expected type (`let c: Color = .Red`; the match arm `.Circle(r) ->`). Bare `Y` constructors are reserved for the prelude (`Ok`, `Err`, `Some`, `None`); a user-defined constructor is written `Type::Variant` or `.Variant`.

### 7e. Tuple projection (`.0`)

`.` followed by an `IntLit` is **positional projection** into a tuple (§9.4), not a field access: `t.0` is the first component. The index is a plain decimal literal.

**Glued-token splitting.** A chained projection `t.0.1` reaches the parser as `t`, `.`, and the single `FloatLit` `0.1`, because the lexer cannot know that the leading `.` was a projector. A `FloatLit` in projection position of the form *dec* `.` *dec* — no exponent, both parts present — is split into two projections, mirroring the `>>` split of §7a. A `FloatLit` with an exponent, or with a missing integer part, is not a projection chain.

## 8. Operator precedence and associativity

From highest (binds tightest) to lowest.

| # | Operators | Assoc | Notes |
|---|---|---|---|
| 1 | `::` paths, literals, `(…)`, `[…]`, `{…}` | — | atoms; `::` binds tightest |
| 2 | `f(…)` call, `a[i]` index, `.field`, `.0`, `.method(…)` | left | postfix |
| 3 | unary `-` `!` `*` (deref) `&` `&mut` | — | prefix |
| 4 | `*` `/` `%` | left | |
| 5 | `+` `-` | left | |
| 6 | `<<` `>>` | left | bit shifts |
| 7 | `&` | left | bitwise and |
| 8 | `^` | left | bitwise xor |
| 9 | `\|` | left | bitwise or |
| 10 | `==` `!=` `<` `>` `<=` `>=` | none | comparison does not chain (parentheses required) |
| 11 | `&&` | left | |
| 12 | `\|\|` | left | |
| 13 | `\|>` | left | pipe; binds looser than all of the above |
| 14 | `$` | right | low-precedence function application: `f $ x` is `f(x)`; binds looser than every other expression operator |
| 15 | `=` `+=` `-=` `*=` `/=` `%=` `&=` `\|=` `^=` `<<=` `>>=` | right | assignment; only to a `mut` l-value |
| 16 | closure `\|…\| body` | — | lowest; body extends right |

> **Note.** `|>` is placed below `||` so that the whole left side forms one value before being piped: `x + 1 |> f` is `(x + 1) |> f`. `$` sits one step looser still — the loosest of the expression operators — and is right-associative, so `f $ g $ x` is `f(g(x))` and `print $ a + b` is `print(a + b)`. There is no `?` operator; error and option propagation is `use` (§10). The range operators `..` / `..=` and the control-flow forms `return` / `break` / `continue` are reserved (§4) and have no v1 productions.

---

## 9. Grammar (EBNF)

### 9.1 Modules and declarations

```
Module     := Import* Decl*                          // one source FILE; a package is all files in a directory (MODULES.md §3)

Import     := "import" StringLit ("as" lowerIdent)?     // a cross-package dependency; sibling files need no import (MODULES.md §7)

Decl       := "pub"? (TypeDecl | UsingDecl | InterfaceDecl | ImplDecl | FnDecl)

TypeDecl   := "type" UpperIdent TypeParams? WhereClause? "=" (SumBody | RecordBody | Type) DeriveClause?
UsingDecl  := "using" UpperIdent TypeParams? "=" Type   // transparent type alias; `pub using` in package.rei exports it (MODULES.md §6.2)
            | "using" lowerIdent "=" Path                // value alias; `pub using area = area::area` in package.rei exports it
TypeParams := "<" lowerIdent ("," lowerIdent)* ">"
DeriveClause := "derive" "(" UpperIdent ("," UpperIdent)* ")"   // derive(Eq, Ord, Show, Hash, Clone)

SumBody    := "|"? Variant ("|" Variant)*       // constructor ADT; variants are namespaced under the type
Variant    := UpperIdent (PosPayload | RecordBody)?   // nullary C, positional C(T,…), or record C { f: T,… }
PosPayload := "(" Type ("," Type)* ","? ")"     // positional fields: types only, no labels
RecordBody := "{" FieldList "}"
FieldList  := Field ("," Field)* ","?
Field      := lowerIdent ":" Type

InterfaceDecl := "interface" UpperIdent TypeParams? (":" IfaceRef ("+" IfaceRef)*)? "{" MethodSig* "}"
IfaceRef   := QualName ("<" Type ("," Type)* ">")?   // a (possibly generic) interface to embed
MethodSig  := "fn" lowerIdent "(" Receiver ("," Param)* ")" "->" Type
Receiver   := "self" | "&" "self" | "&" "mut" "self"

ImplDecl   := "impl" QualName TypeParams? "{" Method* "}"         // methods on a type: impl Shape {} or impl Box<a> {}; satisfaction is structural (no impl I for T)
Method     := "pub"? "fn" lowerIdent "(" MethodParams? ")" "->" Type Block   // no where-clause: a method's own type params (if any) are unbounded
MethodParams := Receiver ("," Param)* ","?    // a method (receiver first), or…
            | ParamList                       // …an associated function (no receiver)

FnDecl     := "fn" lowerIdent "(" ParamList? ")" "->" Type WhereClause? Block
ParamList  := Param ("," Param)* ","?
Param      := lowerIdent ":" Type          // top-level parameters must be annotated

WhereClause:= "where" Bound ("," Bound)*
Bound      := lowerIdent ":" ConstraintRef ("+" ConstraintRef)*
ConstraintRef := QualName ("<" Type ("," Type)* ">")?   // a built-in (Comparable Ord Eq Hash Show Clone) or a (possibly generic) interface
```

Top-level annotation is enforced by the grammar: `FnDecl` provides no optional parameter type and no optional return type. (Closure parameters and `let` bindings, below, make their types optional; those are inferred.)

A `type` declaration with a `SumBody` introduces fresh **constructors owned by the type** (`Color::Red`, `Shape::Circle`). A `where` clause does not introduce a type-parameter list — type variables are introduced implicitly by appearing as a `lowerIdent` in type position; `where` only constrains them. `self`-receiver methods occur only in `impl` and `interface` blocks.

A `using` declaration introduces a **transparent alias**: `using X = T` makes `X` fully interchangeable with `T` (it resolves to `T` during checking and lowers to a Go alias `type X = T`). This contrasts with a `type X = T` declaration, whose body is a fresh **nominal** type. An alias may be **parameterized** — `using Parser<a> = fn(State) -> Result<Parsed<a>, ParseError>` — and an application `Parser<Int>` resolves to the body with its parameters substituted (lowering to a Go generic alias `type Parser[A any] = …`). The body may reference only the alias's own parameters; a free type variable is an error.

An `impl` on a generic type names its parameters positionally (`impl Box<a>`): they are the type's own parameters, carrying the same declared bounds. A method **may** introduce further type variables of its own — a **generic method** (e.g. `fn map(&self, f: fn(a) -> b) -> Box<b>`, whose `b` is the method's). It still takes no `where` clause, so a method's own type variables are **unbounded**; bounds belong to a free function. Because a Go method cannot declare type parameters, a generic method lowers to a free function that takes the receiver as its first argument, with the method's own parameters erased to `any` on the Go method itself (`TYPING.md` §7, `CODEGEN.md` §3). A method whose first parameter is **not** a receiver (`self`/`&self`/`&mut self`) is an **associated function** — it is called on the type, `Counter::start(0)` not `c.start(0)` (§7d), and lowers to a namespaced free function (no receiver value). An **interface** method, by contrast, may still mention only the interface's own parameters (a Go interface method cannot be generic). An interface may **embed** other interfaces after `:` (`interface ReadWriter: Reader + Writer`); its method set is its own signatures plus those of the embedded interfaces (instantiated at the given type arguments), and embedding must be acyclic.

> **Note.** Bounds are *declared*, not inferred from usage: every bound — including `Comparable` for a `Map` key — is written explicitly, and using a capability that was not declared is a static error. See `TYPING.md` §4–§5.

### 9.2 Types

```
Type       := RefType | FnType | TupleType | AppType | TypeVar | "(" Type ")"
RefType    := "&" "mut"? Type                   // &T shared-read, &mut T read-write
FnType     := "fn" "(" (Type ("," Type)*)? ")" "->" Type
TupleType  := "(" Type "," ")" | "(" Type ("," Type)+ ","? ")"   // (T,) 1-tuple; (T1, T2, …) n-tuple
AppType    := QualName ("<" Type ("," Type)* ">")?
TypeVar    := lowerIdent
QualName   := (lowerIdent "::")? UpperIdent     // Slice, Option, http::Client, geom::Shape
```

A `TypeVar` may not be applied (`a<…>` is illegal): there are no higher-kinded types in v1.

A type written here is **syntax**: a name that resolves to a type, with module qualification and alias expansion pending (`SURFACE_IR.md` §1.2). Resolution to the semantic type language happens in checking (`TYPING.md` §4).

### 9.3 Statements and blocks

```
Block      := "{" (Stmt ";")* Expr? "}"   // a trailing Expr with no `;` is the block's value; otherwise the block is Unit

Stmt       := LetStmt | UseStmt | AssignStmt | Expr
LetStmt    := "let" "mut"? Pattern (":" Type)? "=" Expr
UseStmt    := "use" Pattern ("," Pattern)* "<-" Expr      // must not be the block's last statement (§10)
AssignStmt := LValue AssignOp Expr                        // LValue must be a `mut` place or behind `&mut`
LValue     := "*"? lowerIdent (("." lowerIdent) | ("[" Expr "]"))*   // `*r = e` assigns through a &mut; a tuple component is not an assignment target
AssignOp   := "=" | "+=" | "-=" | "*=" | "/=" | "%=" | "&=" | "|=" | "^=" | "<<=" | ">>="
```

### 9.4 Expressions

Operators are parsed by precedence (§8). The atoms and non-operator forms are:

```
Atom       := Literal | Path | Grouped | TupleLit | Block | SliceLit | RecordLit | RecordUpd
            | Closure | MatchExpr | IfExpr | UnsafeExpr | Downcast | Constructor

Literal    := IntLit | FloatLit | StringLit | RawString | ByteLit | BoolLit | UnitLit
Path       := lowerIdent ("::" lowerIdent)*         // x, pkg::func, shape::pi
            | TypeName "::" lowerIdent              // static member or associated function: Counter::get, http::Client::connect (§7d); a variant is a ConPath (below); fields/methods are postfix . (below)
Grouped    := "(" Expr (":" Type)? ")"              // grouping, or type ascription
TupleLit   := "(" Expr "," ")" | "(" Expr ("," Expr)+ ","? ")"   // (a,) 1-tuple; (a, b), (a, b, c, …)
SliceLit   := "[" (Expr ("," Expr)*)? ("," ".." Expr)? "]"   // a Slice literal; optional spread tail [x, ..rest]

Closure    := ClParams ("->" Type Block | Expr)
ClParams   := "||" | "|" (ClParam ("," ClParam)*)? "|"
ClParam    := Pattern (":" Type)?                   // parameter type optional (inferred)

MatchExpr  := "match" Expr "{" (Arm ("," Arm)* ","?)? "}"   // arms are comma-separated, trailing comma allowed
Arm        := Pattern ("if" Expr)? "->" Expr        // optional pattern guard

IfExpr     := "if" Expr Block ("else" (IfExpr | Block))?
            | "if" "let" Pattern "=" Expr Block ("else" (IfExpr | Block))?   // sugar (ELABORATION.md §3.4)

UnsafeExpr := "unsafe" Block
Downcast   := "as" "<" Type ">" "(" Expr ")"        // checked downcast of a Dynamic → Option<T> (FFI.md §6)

Constructor:= ConPath (("(" ArgList? ")") | RecordArgs)?   // positional Shape::Rect(3, 4) / .Circle(1.0), or record-form .Rect { width: 3, height: 4 }
RecordArgs := "{" (FieldInit ("," FieldInit)*)? ","? "}"   // record-form payload (a record variant)
ConPath    := TypeName "::" UpperIdent              // qualified:  Shape::Circle, geom::Shape::Circle
            | "." UpperIdent                        // contextual: .Circle   (type known from context)
            | UpperIdent                            // bare: prelude constructors only (Ok Err Some None)
TypeName   := (lowerIdent "::")? UpperIdent         // Shape, json::Value, geom::Shape
ArgList    := Expr ("," Expr)* ","?

RecordLit  := TypeName "{" (FieldInit ("," FieldInit)*)? ","? "}"   // Point { x: 1, y: 2 }
RecordUpd  := "{" ".." Expr ("," FieldInit)* ","? "}"              // { ..base, x: 5 }; type inferred from base
FieldInit  := lowerIdent ":" Expr | lowerIdent                     // explicit, or field-punning shorthand (x ≡ x: x)
```

A `RecordLit`'s leading `{` collides with a block in a control-flow head, so a bare record literal must be **parenthesized** in an `if` / `match` head: `if (Foo { … }).ok { … }`. A `RecordUpd` begins with `{ ..`, which a block or statement never does, so it is always unambiguous.

The `(` forms are disambiguated by the token following the first expression: `)` ⇒ `UnitLit` `()`; `e )` ⇒ `Grouped`; `e :` ⇒ ascription; `e ,` ⇒ `TupleLit`. A 1-tuple is written `(e,)` with a trailing comma; `(e)` without it is always grouping.

The postfix forms are applied by the precedence parser at level 2:

```
Call       := Expr "(" ArgList? ")"
Index      := Expr "[" Expr "]"                      // element access `xs[i]`
Slice      := Expr "[" Expr? (".." | "..=") Expr? "]" // range slice (Slice only): xs[lo..hi], xs[lo..=hi], xs[lo..], xs[..hi], xs[..]
Field      := Expr "." lowerIdent                   // field access on a value
TupleField := Expr "." IntLit                       // positional projection into a tuple (§7e)
Method     := Expr "." lowerIdent "(" ArgList? ")"  // method call on a value
```

### 9.5 Patterns

```
Pattern    := "_"                                   // wildcard
            | Literal                               // literal pattern
            | lowerIdent                            // binding (or "_" to ignore)
            | ConPath (("(" PatFields? ")") | RecordPat)?   // constructor pattern: .Circle(r) (positional) or .Rect { width, height } (record)
            | RecordPat                             // record destructuring: { x, y } / { x: p }
            | (lowerIdent "@")? Pattern             // as-pattern: whole @ Shape::Circle(r)
            | "(" Pattern "," ")" | "(" Pattern ("," Pattern)+ ","? ")"   // tuple pattern; (p,) is the 1-tuple
            | "[" (Pattern ("," Pattern)*)? ("," ".." lowerIdent?)? "]"  // list, optional ..rest
            | Pattern "|" Pattern                   // or-pattern
PatFields  := Pattern ("," Pattern)* ","?           // positional, by field order
RecordPat  := "{" (FieldPat ("," FieldPat)*)? ","? "}"
FieldPat   := lowerIdent (":" Pattern)?             // punning { f } binds f; { f: p } matches p against the field
```

Or-patterns use the same `|`; it is unambiguous because patterns occur only in pattern position (`match` arms, `let`, parameters), never where a closure could start.

`_` is a pattern that binds nothing: it may appear any number of times (`let (_, _, c) = t`), cannot be read, and is legal wherever a pattern is. `_name` is an ordinary binding that suppresses the "unused" lint.

A later `let` may reuse a name already bound in the same scope; it introduces a new, independent binding (possibly of a different type) that shadows the earlier one for subsequent code. This is distinct from assignment (`x = e`, which requires `let mut` and keeps the binding's type). The typing of shadowing is given in `TYPING.md` §8.

---

## 10. `use` — grammar and static requirements

```
UseStmt := "use" Pattern ("," Pattern)* "<-" Expr
```

`use p₁, …, pₙ <- CALL` takes the rest of its enclosing block as a continuation. Two conditions the grammar cannot express are required, and are checked statically:

1. A `use` is **not** the last statement of its block — it would have no continuation.
2. `CALL` is a call whose **final parameter** is a closure `fn(τ₁,…,τₙ) -> β`, where `β` is the block's result type.

The meaning of the form — the rewrite that passes the continuation as a trailing closure — is `ELABORATION.md` §4, and its code shape is `CODEGEN.md` §5.

---

## 11. Structural conditions beyond the grammar

The grammar of §9 is context-free; three well-formedness conditions on syntax are not, and are checked with the surface IR in hand rather than during parsing:

- the two `use` conditions of §10;
- an or-pattern's alternatives bind the same names at the same types (`TYPING.md` §9.1, `P-Or`);
- the binders within one pattern are distinct (`TYPING.md` §9.1).

Everything else about a program's well-formedness is typing (`TYPING.md`) or the module system (`MODULES.md`).

---

## 12. Examples (non-normative)

```
Map<k, Slice<v>>          // type: < opens args; trailing >> splits into > >
xs |> f |> g             // pipe chain, left-assoc; one statement, may span lines until `;`
|x| x * 2                // leading | ⇒ closure; body `x * 2` (greedy)
|| work()                // leading || ⇒ zero-arg closure
a | b                    // infix | ⇒ bitwise-or
a || b                   // infix || ⇒ logical-or
a < b                    // expression: < is comparison (never type args)
&mut p                   // prefix &mut ⇒ take a read-write reference
*r                       // explicit deref (usually implicit through `.`)
p.x = 5                  // place assignment (p must be a mut place)
t.0.1                    // chained tuple projection (§7e)
(None : Option<Int>)     // ascription supplies the type argument (no turbofish)
[head, ..tail]           // slice literal with spread tail
strconv::atoi(s)         // package member via `::` (a path)
shape::pi()              // sibling-file member (same package, no import)
point.x                  // value projection (field) — stays `.`
Shape::Circle(1)         // namespaced constructor (qualified)
let c: Color = .Green    // leading-dot contextual constructor (type from context)
Ok(5)                    // bare ⇒ prelude constructor only
match s { .Circle(r) -> r, .Rect(w, h) -> w * h }   // leading-dot constructor patterns
```
