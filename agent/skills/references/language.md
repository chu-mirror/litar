# litar archive language

An archive (`.la`) is a list of expressions; bytes between expressions are comments.
A comment right before a block belongs to it.

## Controls

`@` plus an ASCII non-letter is a control; `@` plus a letter (`@word`) is text.
`@@` is a literal `@`, so text `@<x@>` or `@=` in a body or comment is written `@@<x@@>` or `@@=`.

- An **exported** block ends at `@` followed by space, tab, CR, LF, or end of input.
- An **un-exported** block ends at `@.` (visible only inside its own module and descendant submodules).

## Names and modules

- A name is trimmed at both ends; interior spaces stay (`@<Module 1@/my chunk@=`).
- Qualified name: `[ModA@/]label2@:[ModB@/]label1@:[ModC@/]chunk`.
  Labels come first (leftmost is most specific), then the base chunk.
- **Module omission rules:**
  - Base chunk without `@/` is in the root module `/`.
  - In a **block header**: a first label without `@/` is in `/`; each following label without `@/`
    inherits the preceding label's module (use `@/label` to reset to `/`).
  - In a **block body or filter**: a first label without `@/` defaults to the **enclosing block's module**;
    each following label without `@/` inherits the preceding label's module (use `@/label` for `/`).
- **Relative modules (`.` and `..`):** Allowed at any component of a module path inside block bodies,
  filters, and `@~` item references (resolving from the enclosing block's module when leading).
  Disallowed in block headers and CLI expressions.
- **Block's module:** `@<Mod@/chunk@=` and `@[Mod@/path@=` belong to `Mod`; a specialized block
  `@<Mod@/label@:...@=` belongs to its leftmost label's module (`Mod`).

## Blocks

```
Comment explaining a decision.
@<module@/chunk@=
content
@
```

- `@=` sets the chunk; `@+` extends it.
- Layout: one line break right after `@=` / `@+` and one right before the closing `@` or `@.`
  (or `@|`, `@~`, `@?`) are not content. Leave an empty line before `@` to end content with `\n`.
- An `@+` block whose content ended with a line break is joined to non-empty earlier text with `\n`.
- Body references:
  - `@<chunk@>`, `@<label@:Module@/chunk@>`, `@<.@/sub@>` — inherits unmatched outer specialization
    labels from the chunk expansion automatically.
  - `` @`@<Helper@/chunk@> `` — stops outer specialization propagation onto this reference.
  - `@!@<.@/slot@>` (or `@!@<.@/preset@:Target@>`) — evaluates normally AND declares the existence
    of that chunk/preset in the block's module so callers see it in scope.
- Indented reference (preceded on its line only by spaces/tabs): indents every non-empty line after
  the first of its expanded text.
- Pipeline: `@|filter1@|filter2` after content filters this block's text; `@<chunk@|filter@>` filters
  one reference. Filters never inherit specialization labels.

## Scope, `.meta`, and specialization

- **`.meta`:** Each module may define `@<Mod@/.meta@=\n{"description": "…", "exported": true}\n@.`
  (`@=` only, literal JSON, `"exported"` defaults to `false`).
  An exported (`@`) block in a direct submodule of `M` is visible in `Scope(M)`; setting `"exported": true`
  on a nested submodule's `.meta` exports its exported blocks upward through its parent module recursively.
- **Overriding:** Matching blocks apply in node-chain order. A later `@=` block on `Base` (or `spec1@:Base`)
  also overrides earlier blocks on more-specialized `spec2@:spec1@:Base` and excludes them from scopes.
  Place default `@<slot@=@` blocks **before** specialized blocks.
- **Inference:** Within each `Scope(M)`, litar infers specialization chains from headers, `@!` declarations,
  upward/downward template containment, and own-module body/filter references. Every `(label, base chunk)`
  in a scope must have a unique specialization chain.

## Files and scoped path views

```
@[cmd/hello/main.go@=
@<Project@/hello@/cli@:@/command@:Language@/Go@/File@/file@>
@

@[Project@/hello@/Tests@/internal/hello_test.go@=
@<..@/hello test@:hello@:Language@/Go@/File@/file@>
@.
```

- `@[[Mod@/]path@=` defines a regular file; `@([Mod@/]path@=` defines an executable file (`@=` only, no labels).
- A filter sees an empty directory unless given `@+`/`@-` path operations after its name:
  `@+/` adds all files and mapped directories in the **evaluated chunk's** scope, `@-/` clears the view,
  `@+src` adds file/directory `src` (or everything under `src/`), `@-.clang-format` removes `.clang-format`.
- Archive files are read-only in FUSE; mapped files and directories preserve `origin` write permissions
  except mappings from a `ground` composition, which are forced read-only (`EROFS`).

## Items

```
@<Project@/hello@/cli@:Language@/C@/Module@/functions@+
void greet(void) { times++; }
@? function-greet @~ .@/variable-times @
```

- Items are single names bound to a module (`[Mod@/]name`, named `<kind>-<name>` by convention).
- `@? name` defines `blockMod@/name` (no `@/` allowed in `@?`).
- `@~ [Mod@/]name` refers to an item (`/` if `@/` is omitted; `.` and `..` allowed) and requires a
  visible `@?` block for that item in the block's scope.

## Compositions

A composition is a directory with `composer.json`: `description`, `ground` (library name, relative path
starting with `.` or `..`, or `null`), and `nodes` (`name`, `archive`, `description`, `mappings`, `base`).
Each mapping has `path` (`[Mod@/]rel/path[/]`, trailing `/` for directories), `origin` (relative to
`composer.json`), and optional boolean `exported` (default `false`).
