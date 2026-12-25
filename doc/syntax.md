# Syntax

This document defines the syntax and static semantics of litar archives (`.la`),
the `composer.json` file, and command-line expressions.
See [implementation.md](implementation.md) for the command-line options, evaluator,
FUSE filter views, and MCP server.

# Scan

An archive is a sequence of bytes scanned one byte at a time.
It consists of **expressions** (chunk blocks and file blocks) and **comments** (all bytes outside expressions).
Bytes at or above 128 are ordinary text.

An `@` introduces a control sequence depending on the byte that follows it:

- **Control (`@` + ASCII non-letter):** When `@` is followed by an ASCII byte outside
  `A`–`Z` and `a`–`z`, those two bytes form a control.
- **Escape (`@@`):** Two `@` bytes represent a single literal `@`. An escape neither starts
  nor ends an expression; inside a name, body, or comment it decodes to one `@`. To write the literal
  text `@<kept@>`, write `@@<kept@@>`.
- **Ordinary text (`@` + letter or non-ASCII):** When `@` is followed by an ASCII letter
  (`A`–`Z`, `a`–`z`) or a byte at or above 128, both bytes stay as ordinary text.
  `@word` needs no escape.
- **Exported end control (`@` + whitespace or EOF):** `@` followed by a single space, tab,
  carriage return (`\r`), or line feed (`\n`)—or a final `@` at the end of the input—closes
  an **exported** block expression. The `@` and that single whitespace byte are consumed as the
  delimiter and are not part of the preceding name or content. When `@` is followed by `\r\n`,
  `@\r` is the end control and `\n` remains outside the expression.
- **Un-exported end control (`@.`):** `@.` closes an **un-exported** block expression
  (visible only within its own module and descendant submodules).

All controls are listed below:

| Control | Meaning |
| --- | --- |
| `@@` | literal `@` |
| `@` + space, tab, `\r`, `\n`, or EOF | end an exported block expression |
| `@.` | end an un-exported block expression |
| `@<` | start a block header, or start a chunk reference in a body |
| `@[` | start a regular file block header |
| `@(` | start an executable file block header |
| `@>` | end a chunk reference in a body |
| `@=` | set (replace) a chunk or define a file |
| `@+` | extend (append to) a chunk, or add a file/directory path prefix in a view |
| `@-` | subtract a file/directory path prefix in a view |
| `@/` | separate module path components, or separate module from label, chunk, file, or item |
| `@:` | attach a specialization label |
| <code>@&#124;</code> | start a filter pipeline or separate filters |
| `@~` | attach an item the block refers to |
| `@?` | attach an item the block defines (bound to the block's module) |
| `@!` | immediately before `@<`: declare the existence of the referenced chunk in the block's module |
| `` @` `` | immediately before `@<`: stop specialization propagation into that reference |

At the top level of an archive:

- `@<` starts a chunk block expression;
- `@[` starts a regular file block expression;
- `@(` starts an executable file block expression;
- `@@` is literal `@` in a comment.

Any other control at the top level (such as a bare `@|`, `@~`, `@?`, `@.`, or end control) is an error.
To write `@<`, `@[`, `@(`, or any other `@` control inside a comment, escape the `@` (for example, `@@<` or `@@=`).

# Names

A **name** is a span of bytes running from the current scan position up to the next control:

1. Leading and trailing spaces, tabs, carriage returns, and line feeds are trimmed.
2. Each `@@` inside the trimmed span is decoded to a single `@`.
3. Interior whitespace—including spaces and line breaks between words—is preserved.

For example, `@< Module 1 @/ chunk @=` names the chunk `chunk` in the module `Module 1`,
and `@< @@ @=` names the chunk `@`.

A name that is empty after trimming is an **empty name**.
Empty names are an error for labels, module components, chunk names, filter names, file paths,
view paths, and items, with two exceptions:

- a leading `@/` in a module path (such as `@/chunk`, `@/label@:...`, or `Mod@/a@:@/b@:...`),
  which explicitly names the root module `/`;
- an omitted chunk name in a filtered reference (`@<@|filter@>`), which passes empty input
  to the pipeline.

# Modules and qualified names

Modules form a directory-like tree. Both chunks and specialization labels belong to modules:

```
ModA@/label2@:label1@:ModB@/Sub@/chunk
```

A **qualified name** consists of:

1. **Labels (optional):** Zero or more modularized labels `[ModulePath@/]labelName`, each followed
   by `@:`. The leftmost label is the most specific specialization.
2. **Base chunk:** `[ModulePath@/]chunkName`.

## Module omission rules

- **Chunk module:** Omitting `@/` before the chunk name (as in `chunk` or `Mod@/label@:chunk`)
  places the base chunk in the root module `/`. A leading `@/` (as in `@/chunk`) also names `/`.
- **Label modules in a block header:**
  - If the first (leftmost) label omits `@/`, its module is the root module `/`.
  - Any subsequent label that omits `@/` inherits the module of the **immediately preceding label**
    (so in `@<Project@/app@/cli@:common@:Language@/Go@/File@/file@=`, both `cli` and `common`
    belong to `Project@/app`).
  - To place a subsequent label in the root module `/`, prefix it with `@/`
    (as in `@<Project@/app@/cli@:@/command@:Language@/Go@/File@/file@=`).
- **Label modules inside a block body or filter pipeline:**
  - If the first (leftmost) label omits `@/`, its module defaults to the **enclosing block's module**.
  - Any subsequent label that omits `@/` inherits the module of the immediately preceding label.
  - A leading `@/` explicitly places the label in the root module `/`.

## Relative module components (`.` and `..`)

Inside a block body (chunk references, `@!` declarations, `` @` `` references), filter pipelines,
`@~` item references, and scope-aware command-line expressions (`-p`, `-l`, `-e`, `-d`, `-r`, `-m`
with `-s`/`--scope`), `.` and `..` may appear at any module component:

- When `.` or `..` is the first component (without a leading `@/`), resolution starts at the
  enclosing block's module (or the active `-s`/`--scope` module on the command line): `.` stays at
  the current module; `..` moves to its parent, failing if it walks above the root module `/`.
- Mid-path `.` and `..` (such as `A@/B@/..@/C`) normalize against the path accumulated so far.
- `.` and `..` are rejected in block headers and in `-s`/`--scope` itself.

## Block module ownership

Every block belongs to a single module:

- An unspecialized chunk block `@<Mod@/chunk@=` belongs to `Mod` (or `/` if omitted).
- A specialized chunk block `@<Mod@/label@:...@=` belongs to the module of its **leftmost label** (`Mod`).
- A file block `@[Mod@/rel/path@=` (or `@(Mod@/rel/path@=`) belongs to `Mod` (or `/` if omitted).

# Block

A chunk block sets (`@=`) or extends (`@+`) a chunk, closing with `@` (exported) or `@.` (un-exported):

```
@<module@/exported chunk@=
content
@

@<module@/internal chunk@=
content
@.
```

A block header cannot contain a filter pipeline (`@|` in the header is an error).
Reaching the end of input without a closing `@` or `@.` is an unterminated-block error.

## Body layout and line breaks

The body begins immediately after `@=` or `@+`:

- **Leading line break:** At most one `\n`, `\r\n`, or `\r` right after `@=` or `@+` is
  stripped as layout, not content.
- **Trailing line break:** At most one `\n` or `\r\n` at the end of the content—immediately
  before the closing `@`, `@.`, `@|`, `@~`, or `@?`—is stripped as layout, and records that the
  block's content ended with a line break.

To include a trailing newline in the stored content, leave an empty line before the closing `@` or `@.`.

## References, `@!`, and `` @` `` in a body

The content of a block may contain ordinary text, `@@` escapes, and chunk references:

```
@<qualified name@>
@<qualified name@|filter1@|filter2@>
@!@<.@/slot@>
@`@<Helper@/fixed@>
```

- **Declaration (`@!@<...@>`):** Evaluates identically to `@<...@>` while also binding the
  existence of that chunk (or preset specialization) to the enclosing block, so every scope
  that sees the block also knows the chunk exists. An unspecialized `@!@<C@>` must belong to
  the enclosing block's module; a specialized `@!@<L@:Target@>` must have its leftmost label
  `L` in the enclosing block's module.
- **Stop-propagation (`` @`@<...@> ``):** Evaluates `@<...@>` as written without propagating
  any outer specialization labels from the enclosing chunk expansion onto it.
- **Indented references:** When only spaces and tabs of the block precede a reference on its line,
  that whitespace is added before every non-empty line after the first of the reference's expanded
  (and filtered) text. Indentation accumulates across nested indented references.

## Block pipeline and items

After the content, a block body may optionally include a filter pipeline and items before the
closing `@` or `@.`:

```
@<Project@/hello@/greeting@=
int times = 1;
@|format
@? variable-times @~ .@/function-main @
```

- **Filter pipeline (`@|`):** `@|` at the top level of the body ends the content and starts
  a filter pipeline transforming this block's expanded content.
- **Items (`@?` and `@~`):** Items are single names bound to a module (`[ModulePath@/]itemName`):
  - `@? name` defines item `blockMod@/name` in the enclosing block's module (writing `@/` inside
    a `@?` item is an error).
  - `@~ [ModulePath@/]name` refers to an item (`/` when `@/` is omitted; `.` and `..` resolve
    relative to `blockMod`). A non-overridden block in module `M` may refer to `@~ item` only
    when at least one non-overridden `@?` block defining `item` is visible in `Scope(M)`.

# Scope, `.meta`, and specialization inference

## Overriding across specialization levels

Blocks are applied in node-chain order (from root base node down to the current node, and top
to bottom within each archive).
Consistent with block-order application, a later `@=` block on `Base` (or `spec1@:Base`) overrides
not only earlier blocks on the same specialization chain, but also earlier blocks on **more-specialized**
chains `spec2@:spec1@:Base` whose resolved chain has the `@=` block's chain as a suffix.
Overridden blocks are excluded from all module scopes.

## Module scopes and `.meta`

Each module `M` sees a block set `Scope(M)`. A non-overridden block (or mapping) belonging to
module `I` is in `Scope(M)` if:

- `I` is `M` or an ancestor of `M` (including `@.` un-exported blocks of `M` and its ancestors),
- `I` is a direct submodule of `M` or of an ancestor of `M`, and the block is exported (`@`), or
- `I` is a deeper descendant submodule whose block is exported (`@`) and every intermediate
  submodule along the path up to a direct child of `LCP(M, I)` has `"exported": true` in its `.meta`.

Each module may define a reserved metadata chunk `.meta`:

```
@<Language@/C@/Module@/.meta@=
{
    "description": "Structures and formatting filters for C source and header files.",
    "exported": true
}
@.
```

- `.meta` must be set only with `@=` (never `@+`, specialized, filtered, referred to, or containing
  chunk references). Its effective `@=` block applies whether closed with `@` or `@.`.
- Its body must be a literal JSON object with optional `"description"` (string, default `""`)
  and `"exported"` (boolean, default `false`).

## Four-step specialization inference

Within each `Scope(M)`, litar infers all valid chunks and specialization chains in four steps:

1. **Collect base chunks:** Gather every ordinary chunk (excluding `.meta` and file chunks)
   declared by an unspecialized block header or an unspecialized `@!@<B...@>` in `Scope(M)`.
2. **Close explicit specializations** to a fixed point using blocks in `Scope(M)`:
   - **Headers (`L@:Target`):** Specialized headers and `@!@<L@:Target...@>` whose `Target`
     resolves to `T_chain @: B` assign `(L, B)` the chain `L @: T_chain`.
   - **Upward containment:** If `(L, C)` has chain `Chain` and an unspecialized block on `P`
     in `Scope(M)` (not blocked by a later `@=` on `P` with leftmost label `L` or suffix of `Chain`)
     contains an unspecialized propagating reference `@<C...@>`, assign `(L, P)` the chain `Chain`.
   - **Downward propagation:** Whenever `(L, P)` has chain `Chain`, propagate non-empty suffixes
     `R'` of `R` across effective matching blocks of `Chain @: P` in `Scope(M)` to every reference
     without `` @` `` (excluding `@|filter`s).
3. **Instantiate own-module references:** Inside blocks in `Scope(M)` belonging to `N` (where `N`
   is `M` or an ancestor of `M`), instantiate specialized body references `@<N@/L@:Target...@>`
   and specialized filters `@|N@/L@:Target...` whose leftmost label belongs to `N`—first closing
   specialized `Target`s, then processing unspecialized base `Target`s outermost-first along the
   unspecialized propagation graph of `Scope(M)`.
4. **Validate:** Every `(label, base chunk)` in `Scope(M)` must have a unique specialization chain
   (without duplicate labels, and consistent across all scopes), and every non-overridden block
   belonging to `M` must have all of its header targets, body references, `@!` declarations,
   filters, and `@~` items valid in `Scope(M)`.

## Evaluation and propagation

When evaluating `Chain @: B`:

- All non-overridden blocks in the chain whose resolved header `H @: B` is a suffix of `Chain`
  match in order (`@=` replaces, `@+` appends with `\n` when the `@+` block ended with a layout
  line break and accumulated text is non-empty).
- Inside an effective block `H @: B`, the unmatched specialization prefix
  `L_rem = Chain[:len(Chain)-len(H)]` propagates onto every body reference `@<R...@>` that does
  **not** carry `` @` `` (evaluating `L_rem @: R_chain @: C`).
- Filter invocations `@|filter` do **not** inherit specialization labels from the chunk or
  reference they filter.
- Evaluating a chunk with zero effective blocks (for example, a `@!@<slot@>` with no default
  `@<slot@=@` block and no specialized block) fails with `chunk '…' is not defined`.

# Files and filter views

## File blocks

`@[` defines a regular file and `@(` defines an executable file, optionally scoped to a module:

```
@[cmd/hello/main.go@=
@<hello@:command@:Language@/Go@/File@/file@>
@

@(Project@/app@/Tests@/scripts/check.sh@=
#!/bin/sh
exit 0
@.
```

- In `@[Mod@/rel/path@=`, `@/` separates module components, and the final name `rel/path` is
  the relative file path (using `/` for subdirectories).
- A file block must use `@=` (never `@+` or `@:` labels), cannot use `.meta` as its path,
  cannot share a name with an ordinary chunk in the same module, and cannot be invoked as a filter.
- Within any single `Scope(M)`, two distinct files (or mapped directories) cannot have the same
  relative path, and no file path may lie beneath another file's path as a directory prefix.

## Scoped path views (`@+` and `@-`)

By default, a filter invocation sees an empty working directory.
A **view** is a sequence of `@+` and `@-` path operations attached after a filter's name:

| Operation | Operand | Effect |
| --- | --- | --- |
| `@+` | `/` | add every file and mapped directory in the evaluated chunk's scope |
| `@-` | `/` | clear all selected files and mapped directories |
| `@+` | `rel/path` | add the matching file/mapped directory, or every file/mapped directory under prefix `rel/path/` |
| `@-` | `rel/path` | remove the matching file/mapped directory, or every file/mapped directory under prefix `rel/path/` |

For example, `@+/@-.clang-format` selects every visible file except `.clang-format`,
and `@+src@+include@-src/experimental` selects `src/` (minus `src/experimental/`) and `include/`.

- **Scope searched:** Views search the scope of **the evaluated chunk**—for both block-level
  filters (`@<M@/out@=...@|filter@+src@`) and reference-attached filters
  (`@<Other@/data@|filter@+src@>` or `@<@|list@+src@>`), this is the module scope of the
  enclosing chunk being evaluated whose block invokes the filter (`Base.Module` if unspecialized,
  or `Chain[0].Module` if specialized).
- Every operand other than `/` must match at least one file, mapped directory, or directory
  prefix in that scope, or evaluation fails with `file '…' is not defined`.

# Composer file

A **composition** is a directory containing `composer.json`:

```json
{
    "description": "An example composition",
    "ground": "standard",
    "nodes": [
        {
            "name": "App",
            "archive": "app.la",
            "description": "Application source and internal tests.",
            "mappings": [
                {
                    "path": "mod/",
                    "origin": "./mod",
                    "exported": true
                },
                {
                    "path": "Project@/app@/Tests@/testdata/",
                    "origin": "./testdata"
                }
            ],
            "base": ["Standard"]
        }
    ]
}
```

## Ground

`ground` is `null`, a relative path starting with `.` or `..` (resolved from `composer.json`'s
directory), or a library name searched in `.`, `$LITAR_LIBRARY`, `$HOME/.litar`,
`$HOME/.local/share/litar`, `/usr/local/share/litar`, and `/usr/share/litar`.
Ground nodes precede local nodes, cannot be edited through the dependent composition, and have
all of their mappings forced read-only (`EROFS`).

## Nodes and mappings

Each node entry has `name`, `archive`, `description`, `mappings`, and `base` (`[]` for the single
root node, or the ancestor path from root to parent).

Each mapping entry in `mappings` maps a host file or directory into filter views:

- `path`: `[ModulePath@/]rel/path[/]` — optional module prefix plus relative view path. A trailing
  `/` designates a directory mapping (even if `origin` does not exist yet on disk) and is stripped
  from the relative path for view matching.
- `origin`: path to the host file or directory, relative to `composer.json`.
- `exported` (optional boolean, default `false`): whether the mapping is exported from its module
  following the same `Scope(M)` rules as `@` vs `@.` blocks.

Directory mappings are treated as whole units in view selection (`@+`/`@-`) and conflict checking
(their host subdirectories are not walked into the file catalog). A child node inherits its base
nodes' mappings, and a child mapping with the same `(module, relPath)` overrides the inherited one.

In the two-layer FUSE filter filesystem:

- Archive files are strictly read-only (`0444` or `0555`, `EROFS`).
- Mapped files and mapped directories preserve `origin`'s host write permissions for placed writes,
  except mappings inherited from a `ground` composition, which are forced read-only (`EROFS`).
- Unplaced files and directories created by a filter go to a temporary overlay directory discarded
  when the filter exits.

# Command-line name

Command-line arguments take qualified names, expressions, or items directly, without surrounding
`@<` and `@>` or a trailing end control, evaluated or inspected strictly within the active scope
`-s`/`--scope MODULE` (default `/`):

- **Scope-aware module resolution:** `.@/` and `..@/` resolve relative to `-s`/`--scope`; a bare
  chunk, file, mapping path, or item remains in the root module `/`; a bare leftmost specializing
  label defaults to `-s`/`--scope` (use `@/` to place it in `/`).
- **`-s` / `--scope` (`MODULE`):** Absolute module path (or `/` for root) defining the active
  `Scope(MODULE)` for `-p`, `-l`, `-e`, `-d`, `-r`, `--list`, `-c`, and `-m` (disallowed with `-a`).
- **`-p` / `--print` (`EXPRESSION`):** Qualified name with an optional `@|` filter pipeline and
  `@+`/`@-` views, or a pipeline with an empty chunk name (`@|filter@+/`). Top-level filters and
  their views always run in `Scope(MODULE)`, and ad-hoc specialization is allowed only when the
  leftmost label belongs to `MODULE` or an ancestor.
- **`-l` / `--literal`, `-e` / `--effective`, `-d` / `--depend` (`CHUNK_REFERENCE`):**
  Qualified name without a pipeline, resolved strictly in `Scope(MODULE)` and returning only blocks
  in `Scope(MODULE)`.
- **`-r` / `--reference` (`ITEM`):** `[ModulePath@/]itemName` (without `@~`, `@?`, or closing `@`);
  prints every non-overridden block in `Scope(MODULE)` carrying (`@?` or `@~`) that item when the
  item is defined in `Scope(MODULE)`.
- **`--list` (`modules|chunks|blocks|files|items`):** Lists descendant modules, visible chunks,
  direct module blocks (`b.Module() == MODULE`), visible files (`@+/`), or visible items in
  `Scope(MODULE)`.
