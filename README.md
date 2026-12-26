# About the project

This project proposes a system named litar,
which is defined in [litar.md](design/litar.md):
its Syntax and Composing sections define the archive language and compositions—chunks,
specialization, module scopes, items, files, filter views, and node graphs—its Authoring section
gives principles for structuring and naming chunks, and its Category section gives the strategy to
classify modules, chunks, items, and files.
[implementation.md](doc/implementation.md) describes the command line tool for handling litar archives,
including the MCP server it opens for agents.

# Directories

- design: design files describing what litar should be from a human's view;
- doc: references for the language and the implementation plan;
- litar: the composition holding two separate projects under `Project`: `Project@/litar`
  (the core `litar` tool, source of everything in `src`) and `Project@/litar-web`
  (the standalone browser interface with its own Go module in `litar/litar-web/mod` and
  Preact client lockfile in `litar/litar-web/lock`); the node `Litar Build`, based on `Litar`,
  builds and tests both;
- src: the Go module of `litar` alone, synced from `Project@/litar` for bootstrapping:
  - src/cmd/litar: the `litar` command;
  - src/internal/litar: the Go implementation;
- standard: the standard library, a composition that other compositions ground on;
- examples: example programs, composed by `examples/c/composer.json` and `examples/go/composer.json`;
- agent: distributable agent plugin (Antigravity, Claude Code, and Cursor) bundling the `litar` MCP
  server configuration (`litar -a` from `PATH`) and skills (`litar-task` for editing,
  `litar-port` for porting a project, `litar-explain` for explaining), with their references.
  In this workspace, `.agents/plugins/litar` links the same plugin metadata and skills while
  pointing MCP to `bin/litar`.

# Build and install

Prerequisites:

- Go 1.25 or later.
- Node.js and [pnpm](https://pnpm.io/), only for `litar-web` (`make litar-web`, `make lock-web`,
  `make test-web`, or default `make`/`make test`). Bootstrapping, building, syncing, and testing
  `litar` itself (`make boot`, `make litar`, `make mod`, `make sync`, `make test-litar`) need no
  Node.js or `pnpm`.
- Python 3.10 or later, for the text processing filters of the grounds,
  which read their configuration as Jsonnet and validate it with pydantic.
  When `python3` cannot import `pydantic` and `jsonnet`, the filters run through
  [uv](https://docs.astral.sh/uv/), which downloads them on the first run.
  The filters run in a background Python process that loads them once.
- FUSE (`/dev/fuse` on Linux, or [macFUSE](https://macfuse.io/) on macOS) for filter views
  and the view tests. Those tests skip when it is absent.

The `Makefile` at the root builds litar from the composition `litar`.
The build itself is the node `Litar Build` of that composition, based on the node `Litar`:
it maps `bin` and `src` of the repository into the filter views,
and each target evaluates one of its chunks.

- `make` compiles both `bin/litar` (`make litar`) and `bin/litar-web` (`make litar-web`) from their
  separate projects in the composition.
  With no `bin/litar` yet, it first compiles `tmp/boot/litar` from `src` to do the evaluation.
- `make sync` writes the production files of `Project@/litar`, except the Go test files, into `src`,
  with `litar/mod/go.mod` and `litar/mod/go.sum`.
- `make mod` runs `go mod edit` and `go mod tidy` on `litar/mod/go.mod` and `litar/mod/go.sum`
  for `Project@/litar`; `make mod-web` does the same on `litar/litar-web/mod/go.mod` and
  `litar/litar-web/mod/go.sum` for `Project@/litar-web`.
- `make lock-web` (alias `make lock`) updates `litar/litar-web/lock/pnpm-lock.yaml` from the
  `litar-web` client's `package.json`.
- `make test` runs `make test-litar` (Go unit tests and CLI acceptance cases for `litar`) and
  `make test-web` (TypeScript typechecking and Go vet/test checks for `litar-web`), each in a filter view.
- `make web` opens the node `Litar` in `bin/litar-web` at <http://127.0.0.1:8080/> (`WEB_ADDR` changes it).
- `make install` installs `bin/litar` and `bin/litar-web` into `$(PREFIX)/bin`
  and the grounds under `$(PREFIX)/share/litar`; `PREFIX` defaults to `/usr/local`.
  It does not build, so run `make && sudo make install`.
- `make install-cursor`, `make install-claude`, and `make install-antigravity` then install the
  plugin in `agent` for each tool (giving it the `litar` MCP server from `PATH` and skills in every
  workspace):
  - `install-cursor` copies it into `~/.cursor/plugins/local/litar` (`CURSOR_DIR` changes `~/.cursor`).
  - `install-claude` stages a local marketplace under `~/.claude/local-marketplaces/litar`
    (`CLAUDE_DIR` changes `~/.claude`) and installs `litar@litar` via `claude plugin`.
  - `install-antigravity` copies it into `~/.gemini/config/plugins/litar`
    (`ANTIGRAVITY_DIR` changes `~/.gemini/config`).
- `make clean` removes `bin` and `tmp/boot`.

Edit the composition `litar`, not `src`; `make sync` overwrites the files it lists.

# Filter cache

litar keeps the output of each filter run in `~/.cache/litar`,
under its script, its input, and the files of its view,
and a later run with all of them unchanged reuses that output instead of starting the filter.
A run is not kept when its view has a mapped file or directory, or when it writes to stderr.
`LITAR_CACHE` names another directory; `LITAR_CACHE=off` turns the cache off.
Filters see the directory in `LITAR_CACHE`; remove the whole directory to clear the cache.
A filter that reads anything else, such as the network or the clock, must not rely on running every time.

# Browse and edit

`litar-web` runs `litar -a` and serves a page over its MCP resources and tools,
so the page can do what an agent can:

- start from a node **Overview** dashboard showing the node lineage (`Standard → Litar → Litar Build`),
  any `overview` prose chunk, cards for the composition's own architecture modules with block and item
  counts, key concepts and entrypoints, and grouped output files (with raw `Own blocks` on a second tab);
- switch the sidebar across four lenses (**Modules**, **Files**, **Items** with concept/type/function
  filters, and **Units** for specialization label paths), separating the current composition from
  read-only ground modules, dimming entries outside the active scope, and clicking any module—including
  root `/`—to view its submodules, owned specialization units and chunks (including private `@.`
  sub-chunks), defined concepts and items with summaries, mappings, direct or subtree blocks, and visible scope;
- read a chunk or archive file under a label path: its effective and applied blocks, the blocks
  that use it, and its evaluated result or file content. A reference in a block is a server-resolved
  link (working for unexported chunks too), and unfolds its effective blocks inline (`▸`); a block
  header with callers unfolds dependent blocks inline (`◂ used by N`); a reference that no block
  defines is marked. A block lists the items it defines, underlined, and the items it uses (with hover
  summaries from each item's defining comment); an item lists the blocks defining it apart from the
  blocks referring to it;
- edit: add, change, move, and delete blocks (read-only ground blocks are disabled); edit module
  `.meta` descriptions and exported flags; map/unmap host files; rename and delete chunks, modules,
  items, and files; describe nodes and the composition; create and delete nodes;
- search the blocks of a node (globally or within a selected module scope), evaluate an expression
  in any module scope (supporting `.@/` and `..@/`), and call any tool of the server from a form
  built from its input schema (Tools).

```
bin/litar-web -litar bin/litar -file examples/go/project-hello.la
```

It listens on `127.0.0.1:8080` by default (`-addr`).
The page writes archives and runs filters, so the server answers only requests whose host is
`localhost` or an IP address and whose origin is the page itself.
It has its own `litar` process: what an agent or an editor writes to the archives is loaded
with Reload.

# Test

- `make test-litar` (included in `make test`) runs `go test ./...` in a filter view of `Project@/litar`.
  The Go test files live only in the composition; `make sync` does not write them into `src`.
  The view maps `examples` and `standard` into `litar/internal/litar/testdata` for the tests that read them.
- `make test-litar` then runs the acceptance cases on `bin/litar`, which it builds first.
  A case is a chunk of the node `Litar Build` under `Project@/litar@/Tests@/Cases`: its content is a script of checks,
  and the filter `UI@/Command Line@/Test@/run case` of the ground `standard` turns it into its result,
  so evaluating the chunk runs the case.
  `Project@/litar@/Tests@/acceptance report` lists every result and fails when a case failed.
  One case runs alone with
  `LITAR_LIBRARY=. bin/litar -f litar/build.la -s 'Project@/litar@/Tests' -p '.@/Cases@/print'`.
- `make test-web` (included in `make test`) runs TypeScript typechecking on `Project@/litar-web@/Client`
  and `go vet`/`go test` on `Project@/litar-web`.
- CLI commands accept `-s, --scope MODULE` (default `/`) to evaluate (`-p`), inspect (`-l`, `-e`,
  `-d`, `-r`), run commands (`-c`, `-m`), or list (`--list modules|chunks|blocks|files|items`)
  strictly within `Scope(MODULE)`.

# Grounds

`standard/` is the standard library of litar, the ground of the other compositions here.
It is a single node whose modules follow
[Category](design/litar.md#category): shared filters under `Tool`, the structures of C, Go, Python, and TypeScript under `Language`,
the command line generators under `UI@/Command Line`, and the frameworks Light, Preact, and Zephyr under `Framework`.
litar looks for a ground in the current directory, then in each directory of `$LITAR_LIBRARY`
(a `$PATH`-style list), then in `~/.litar`, `~/.local/share/litar`,
`/usr/local/share/litar`, and `/usr/share/litar`.

```
bin/litar -f examples/c/hello.la -p hello.c
```
