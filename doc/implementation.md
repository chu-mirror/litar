# Implementation

This document describes the Go implementation of `litar`: its package layout, data model,
parser, scope and specialization analyzer, composer loader, evaluator, filter execution,
command-line interface, and MCP server.
See [syntax.md](syntax.md) for the archive language and `composer.json` specification.

# Layout

The Go module `litar` (Go 1.25, formatted with `gofmt`) lives under `src/` and is generated
from `Project@/litar` in `litar/`:

- `cmd/litar/main.go`: entry point that passes parsed CLI flags to `litar.Main`.
- `internal/litar/`: single package containing the implementation, split by concern:
  - `types.go`: core syntax tree, modularized label/chunk/item/mapping types, and formatting helpers
  - `parse.go`: archive and command-line expression parser
  - `scope.go`: `.meta` extraction, module scope visibility, four-step specialization inference,
    cross-level `@=` overriding, and per-scope file conflict checking
  - `compose.go`: `composer.json` loader, grounds, node graph, mappings, and archive compaction
  - `eval.go`: specialization chain expansion, cycle detection, and filter pipeline execution
  - `list.go`: block and tree listings (`-l`, `-e`, `-d`, `-r`, modules, chunks, items)
  - `filter.go`: scoped `@+`/`@-` view resolution, tangling, and shebang filter execution
  - `cache.go`: on-disk filter output cache keyed by script, input, and archive view files
  - `fuse.go`: shared FUSE daemon and two-layer filter view filesystem (`mappedFileNode`, `hostNode`,
    `readOnlyNode`, `fileNode`, `dirNode`, and `overlayNode`)
  - `fuse_linux.go`, `fuse_darwin.go`: OS-specific FUSE mount, detach, and availability helpers
  - `cli.go`: command-line flag validation, `-m` mapping parsing, and mode dispatch
  - `mcp.go`: MCP stdio server, resources, tools, and notifications
  - `rewrite.go`: cross-node chunk, module, and item renames, `rm`/`mv` file operations, and
    single-block override, deletion, and move

External dependencies are limited to `github.com/hanwen/go-fuse/v2` (for filter view mounts),
`github.com/modelcontextprotocol/go-sdk` (for the MCP server), and
`github.com/google/jsonschema-go` (for MCP tool input schemas).

The browser interface `litar-web` is a separate project (`Project@/litar-web`) in the same
composition, with its own Go module (`litar-web`, managed in `litar/litar-web/mod/` and requiring
only `github.com/modelcontextprotocol/go-sdk`) and Preact/TypeScript/Vite client under
`Project@/litar-web@/Client` (`litar/litar-web/lock/`). It is not synced into `src/`.

At the repository root, the `Makefile` evaluates the node `Litar Build` (`litar/build.la`),
based on the node `Litar`:

- `make litar` evaluates `.@/commands` in `-s 'Project@/litar@/Build'` (`@+cmd@+internal@+mod@+bin`),
  compiling `bin/litar` via the writable mapped directory `Project@/litar@/bin/`.
- `make litar-web` evaluates `.@/commands` in `-s 'Project@/litar-web@/Build'` (`@+cmd@+mod@+bin`),
  bundling the Preact client into `cmd/litar-web/index.html` and compiling `bin/litar-web`
  via `Project@/litar-web@/bin/` (`make` runs both `litar` and `litar-web`).
- `make sync` evaluates `.@/source files` in `-s 'Project@/litar@/Build'` (`@+cmd@+internal@+mod@+src`),
  writing the 15 production Go files of `litar` plus `go.mod` and `go.sum` into `src/`. Because unit
  test files (`*_test.go`), `testdata` mappings, and acceptance fixtures live in `Project@/litar@/Tests`
  as un-exported (`@.`) entries, they are outside `Scope(Project@/litar@/Build)` and excluded automatically.
- `make mod` evaluates `.@/module file report` in `-s 'Project@/litar@/Build'` to update `litar/mod/go.mod`
  and `litar/mod/go.sum`; `make mod-web` evaluates `.@/module file report` in `-s 'Project@/litar-web@/Build'`
  to update `litar/litar-web/mod/go.mod` and `litar/litar-web/mod/go.sum`; `make lock-web` updates
  `litar/litar-web/lock/pnpm-lock.yaml` in `-s 'Project@/litar-web@/Client'`.
- `make test-litar` evaluates `.@/go test report` in `-s 'Project@/litar@/Tests'`
  (running `go test ./...` in `Scope(Project@/litar@/Tests)` where `*_test.go` and mapped
  `testdata/` are visible) followed by `.@/acceptance report`.
- `make test-web` evaluates `.@/typecheck report` in `-s 'Project@/litar-web@/Client'` and
  `.@/go check report` in `-s 'Project@/litar-web@/Tests'` (`make test` runs both `test-litar` and `test-web`).

# Data and parsing

- **`Block` (`types.go`):** Preserves `Comment` (preceding raw comment bytes), `Raw` (exact block
  text including closing `@` or `@.`), `Exported` (`true` for `@`, `false` for `@.`), `EndsLine`,
  `IsFile`, `Executable`, `Ref` (modularized `Labels`, `Module`, `Chunk`), body `Parts` (text or
  `Ref` with `Declare` for `@!` and `NoPropagate` for `` @` ``), `Filters`, `Items`, and `Defines`.
- **`Mapping` (`types.go`):** Stores `PathSpec`, `Module`, `RelPath`, `TrailingSlash`, `Exported`,
  `Origin`, `OriginSpec`, and `ReadOnly` (set on mappings inherited from a `ground`).
- **`parse.go`:** Scans controls directly without regular expressions, enforcing header vs. body
  label-module omission rules, mid-path `.`/`..` normalization in body/filter/item references,
  single-name module-bound `@?`/`@~` items, and `@+`/`@-` view operands.

# Scope and specialization analysis

`scope.go` analyzes a node's block chain and mappings (`analyzeNode`):

1. **`.meta` extraction and `@=` overriding:** Parses and validates `.meta` JSON blocks (enforcing
   `@=`-only, no labels, no filters, no inner references, and boolean/string field types), computes
   recursive `"exported": true` module chains, and marks overridden blocks—including earlier
   specialized blocks `spec2@:spec1@:Base` followed by a later `@=` block on `spec1@:Base` or `Base`
   whose scope sees and resolves the earlier block's chain.
2. **Scope construction (`buildScope`):** Builds `Scope(M)` for each active module `M` (deduplicating
   identical visible block/mapping sets via `scopeFingerprint`), checks per-scope file collisions
   and directory-prefix conflicts (treating directory mappings as whole units), and runs the four-step
   inference algorithm (base chunks -> fixed-point header/upward/downward closure -> own-module
   reference instantiation along condensed SCC propagation tiers -> uniqueness and cross-scope
   consistency validation).
3. **Lexical block validation:** Verifies every non-overridden block in `M` against `Scope(M)`
   (header specialization target, body references, `@!` same-module ownership, filter references,
   and visible `@?` definitions for every `@~` item).

# Composer

`compose.go` loads `composer.json` and grounds recursively:

- Ground nodes precede local nodes and have all mappings forced `ReadOnly = true`.
- Child mappings inherit along `base` and override an inherited mapping when `(Module, RelPath)` matches.
- `FindArchive` walks upward from `-f ARCHIVE` to find the nearest `composer.json` declaring it as
  a local node.

# Evaluation and FUSE filter views

- **`eval.go`:** Resolves top-level expressions against `nodeAnalysis`, expands matching non-overridden
  blocks in chain order, propagates unmatched specialization prefixes `L_rem` onto body references
  without `` @` `` (never onto `@|filter`s), caches evaluated archive files per process by dependency
  digest, and detects reference/file cycles.
- **`filter.go`:** Evaluates `@+`/`@-` path view operations against `Scope(evalMod)`, where `evalMod`
  is the module of the enclosing chunk being evaluated (`Chain[0].Module` if specialized, else
  `Base.Module`)—including on reference-attached filters `@<Other@/data@|filter@+src@>` and `@<@|list@+src@>`.
- **`fuse.go` (`fuseProtoVersion = 6`):** Serves filter views via an on-demand per-user FUSE daemon
  at `<TempDir>/litar-<uid>/mnt/<slot>`:
  - Archive files are served by in-memory `fileNode`s (`0444`/`0555`, `EROFS`).
  - Single mapped files are served by `mappedFileNode`s backed directly by the host file: writable
    when `!ReadOnly` and permitted by `origin`, or `EROFS` with `0222` masked for ground mappings.
  - Mapped directories are served by loopback `hostNode`s (or `readOnlyNode` returning `EROFS` for
    ground mappings).
  - Unplaced creations, modifications, and `mkdir`s in virtual directories go to a per-invocation
    temporary overlay directory (`overlayNode`) discarded on unmount.

# Command line

```
Usage: litar [-a] [-f ARCHIVE] [-s MODULE] [-l CHUNK_REFERENCE] [-e CHUNK_REFERENCE] [-d CHUNK_REFERENCE] [-r ITEM] [--list KIND] [-p EXPRESSION] [-c COMMAND] [-m PATH=ORIGIN]...

-h, --help: print the usage
-a, --agent: open an MCP server to handle the requests from agents
-f, --file ARCHIVE: specify the archive file, find the composition and the node corresponding
-s, --scope MODULE: evaluate or inspect in the scope of MODULE (default /)
-l, --literal CHUNK_REFERENCE: print the blocks applied to CHUNK_REFERENCE literally
-e, --effective CHUNK_REFERENCE: print the effective blocks of CHUNK_REFERENCE
-d, --depend CHUNK_REFERENCE: list all blocks that depend on CHUNK_REFERENCE
-r, --reference ITEM: list all blocks that refer to ITEM
--list KIND: list visible modules, chunks, blocks, files, or items in the scope
-p, --print EXPRESSION: evaluate EXPRESSION, and print it
-c, --command COMMAND: run shell COMMAND under a view of all files
-m, --map PATH=ORIGIN: map host file or directory ORIGIN at PATH in the view
```

`-s, --scope` sets the active `Scope(MODULE)` (default `/`, disallowed with `-a`) for `-p`, `-l`,
`-e`, `-d`, `-r`, `--list`, `-c`, and `-m`. Relative `.@/` and `..@/` module paths resolve against
`-s` while bare chunks/files/items remain in `/` and a bare leftmost specializing label defaults to
`-s`. `-c, --command` runs `/bin/sh -c COMMAND` in a `Scope(MODULE)` view (`@+/`) plus any
`-m PATH=ORIGIN` mappings (`PATH` supports optional `[Module@/]`, `.@/`, `..@/` prefix and trailing
`/` for directories).

# MCP

`litar -a` serves the MCP protocol over `stdio`.

## Resources and templates

| URI | MIME type | Content |
| --- | --- | --- |
| `list://composition` | `application/json` | imported compositions |
| `tree://node/{composition}` | `application/json` | node tree of the composition (`readOnly: true` on ground nodes) |
| `tree://chunk/{composition}/{node}` | `application/json` | module and exported chunk/file tree (`kind`, `exported`, `fromGround`, `readOnly`, descriptions from `.meta`; omits unexported chunks and `.meta`) |
| `tree://item/{composition}/{node}` | `application/json` | item tree by module (items carried by blocks under their module branches; module descriptions from `.meta` and leaf summaries from `@?` defining block comments) |
| `tree://file/{composition}/{node}` | `application/json` | file tree by directory (mapped directories appear as whole entries without walking host subdirectories) |
| `tree://specialization/{composition}/{node}` | `application/json` | resolved specialization label paths from general to specific |
| `blocks://node/{composition}/{node}` | `application/json` | the node's own blocks (`Own`) |
| `blocks://module/{composition}/{node}/{module}` | `application/json` | direct non-overridden non-`.meta` blocks belonging to that module (`b.Module() == M`) |
| `blocks://subtree/{composition}/{node}/{module}` | `application/json` | non-overridden non-`.meta` blocks belonging to that module and its submodules |
| `blocks://apply/{composition}/{node}/{chunk}/{specialization}` | `application/json` | matching blocks (`-l`) |
| `blocks://effective/{composition}/{node}/{chunk}/{specialization}` | `application/json` | effective blocks (`-e`) |
| `blocks://depend/{composition}/{node}/{chunk}/{specialization}` | `application/json` | non-overridden dependent blocks (`-d`) |
| `blocks://refer/{composition}/{node}/{item}` | `application/json` | non-overridden blocks carrying that item (`-r`) |
| `blocks://define/{composition}/{node}/{item}` | `application/json` | non-overridden blocks defining that item (`@?`) |
| `blocks://specialization/{composition}/{node}/{labels}` | `application/json` | non-overridden blocks whose resolved header chain equals that label path |
| `scope://{composition}/{node}/{module}` | `application/json` | module `.meta` (`description`, `exported`), block counts, direct submodules (with ground provenance and subtree block/item counts), mappings, own chunks (including private `@.` chunks), own specialization labels, defined items (with summaries), and visible files/chunks/items/specs (with ground provenance) |
| `specializations://{composition}/{node}/{chunk}` | `application/json` | chunk metadata (`kind`, `exported`, `module`) and resolved specialization chains (including unexported chunks) |
| `file://{composition}/{node}/{path}` | `text/plain` or `application/octet-stream` | evaluated bytes of that file (accepts legacy file refs, modularized archive file chunk refs, and mapping refs) |

Every `blocks://*` entry includes server-resolved metadata (`module`, `exported`, `readOnly`,
`header` with dependent block count `usedBy`, `refs`, and `items` with defining comment `description`)
derived from `nodeAnalysis`. Internal ref lookups (`chunkByRef`,
`rename`, `delete_chunk`, `blocks://*`, `specializations://`) use a full analyzed catalog so
unexported chunks remain navigable, expandable, renameable, and deletable even though
`tree://chunk` omits them server-side.

## Tools

| Tool | Arguments | Effect |
| --- | --- | --- |
| `import_composition` | `path` | Load or reload a composition directory or `composer.json`; return its ref. |
| `create_composition` | `path`, `ground`, `description` (optional) | Create `path/composer.json`, import it, and return its ref. |
| `create_node` | `composition`, `name`, `archive`, `description`, `base` (parent ref or `null`), `mappings` (optional `{path, origin, exported}`) | Create an empty `.la` archive, add the node to `composer.json`, and return its ref. |
| `map_file` | `composition`, `node`, `path`, `origin`, `exported` (optional) | Add a host file or directory mapping to the node. |
| `delete_node` | `composition`, `node` | Delete the node, descendant nodes, and their archive files. |
| `delete_chunk` | `composition`, `node`, `chunk` | Remove the node's own blocks for that base chunk across all specializations and compact. |
| `delete_file` | `composition`, `node`, `file` | Remove the node's own file block(s) for that path and compact. |
| `rename` | `composition`, `node`, `object`, `to` | Rename a chunk, module (including `.meta`, modularized labels, file modules, mappings, and items), or item across the node and local descendants. |
| `operate_files` | `composition`, `node`, `command` | `rm [-r] [-f] PATH...` or `mv [-f] SOURCE... TARGET` across file blocks, mappings, and `@+`/`@-` view operands. |
| `evaluate_expression` | `composition`, `node`, `expression`, `scope` (optional, default `"/"`) | Evaluate a `-p` expression strictly in `Scope(scope)` (supporting `.@/` and `..@/`). |
| `apply_block` | `composition`, `node`, `text`, `overrides` (optional) | Append `text` (or replace `overrides` in place) and compact the archive. |
| `delete_block` | `composition`, `node`, `block` | Remove one own block and compact. |
| `move_block` | `composition`, `node`, `block`, `to` | Move one own block (with comment) to another local node and compact both. |
| `describe` | `composition`, `node` (optional), `description` | Update the node's or composition's description in `composer.json`. |
| `search_blocks` | `composition`, `node`, `text`, `scope` (optional) | Search non-overridden block comments and texts across the node chain or restricted to `Scope(scope)` (max 100 matches). |

## Compaction

Every archive mutation compacts the edited node's `Own` blocks:

1. **Drop overridden own blocks:** Drops any block in `Own` overridden by a later `@=` block in `Own`
   on the same resolved chunk or a less-specialized suffix of it.
2. **Order by inclusion:** Moves each remaining block after blocks in `Own` whose body references its
   base chunk, preserving relative order among blocks on the same base chunk.

# Grounds and examples

- `standard`: one node `Standard` providing `Tool`, `Language@/C@/Module`, `Language@/C@/Project`,
  `Language@/Go@/File`, `Language@/Go@/Package`, `Language@/Go@/Module`, `Language@/Python@/File`,
  `Language@/Python@/Project`, `Language@/TypeScript@/File`, `Language@/TypeScript@/Project`,
  `UI@/Command Line`, `Framework@/Light`, `Framework@/Preact`, and `Framework@/Zephyr`.
- `litar`: grounds on `standard` and defines `Litar` (`litar.la`) and `Litar Build` (`build.la`),
  hosting two decoupled projects under `Project`: `Project@/litar` (`overview`, `concepts`, and
  submodules `Syntax`, `Composition`, `Evaluation`, `Rewrite`, `CLI`, `MCP`, `Tests`, and `Build`)
  and `Project@/litar-web` (`overview`, the HTTP-to-MCP command `litar-web`, and submodules `Client`,
  `Tests`, and `Build`).
- `examples/c`: `Program Hello` and `Test Light`.
- `examples/go`: `Program Hello` and `Project Hello`.
