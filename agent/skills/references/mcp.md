# litar MCP server

Started as `litar -a` (optionally `-f ARCHIVE` to import that archive's composition),
with `LITAR_LIBRARY` listing the ground libraries.
Never read or edit `.la` archives directly when working via MCP; go through this server.

## Refs

Every object is addressed by its `ref`, ten hex digits hashed from its kind and its names
(a block: from its text). Resource URIs and tool arguments take refs.

- A ref stays the same across reads, mutations, and restarts; it changes only when
  the object is renamed (a block: when its text changes). Keep refs; do not fetch a tree again
  just to use one.
- A branch and a leaf of the same path (a module and a chunk) have different refs.
- A specialization ref names a resolved label path of the node; the root of the tree is "no label".
- `apply_block` returns the refs of the blocks it applied.

## Resources

| URI | Returns |
| --- | --- |
| `list://composition` | imported compositions |
| `tree://node/{c}` | node tree (`readOnly: true` on ground nodes) |
| `tree://chunk/{c}/{n}` | module and exported chunk/file tree (`kind`, `exported`, `fromGround`, `readOnly`, module descriptions from `.meta`; omits unexported chunks and `.meta`) |
| `tree://item/{c}/{n}` | items carried by blocks organized under their module branches (with `@?` defining comment summaries) |
| `tree://file/{c}/{n}` | files and mapped directories by directory (mapped directories are whole entries) |
| `tree://specialization/{c}/{n}` | resolved label paths used in the node; `a` → `b` is `b@:a` |
| `blocks://node/{c}/{n}` | the node's own blocks |
| `blocks://module/{c}/{n}/{module}` | direct non-overridden non-`.meta` blocks belonging to that module |
| `blocks://subtree/{c}/{n}/{module}` | non-overridden non-`.meta` blocks belonging to that module and its submodules |
| `blocks://apply/{c}/{n}/{chunk}/{spec}` | all blocks matching that reference (`-l`) |
| `blocks://effective/{c}/{n}/{chunk}/{spec}` | effective blocks still contributing (`-e`) |
| `blocks://depend/{c}/{n}/{chunk}/{spec}` | non-overridden blocks that include or filter by it (`-d`) |
| `blocks://refer/{c}/{n}/{item}` | non-overridden blocks carrying (`@?` or `@~`) that item (`-r`) |
| `blocks://define/{c}/{n}/{item}` | non-overridden blocks defining that item (`@?`) |
| `blocks://specialization/{c}/{n}/{spec}` | non-overridden blocks whose resolved header chain equals that label path |
| `scope://{c}/{n}/{module}` | module `.meta`, block counts, direct submodules (with counts and ground provenance), owned mappings, own chunks (including private `@.` chunks), own specialization units, defined items (with summaries), and visible files/chunks/items |
| `specializations://{c}/{n}/{chunk}` | chunk metadata and resolved specialization chains (including unexported chunks) |
| `file://{c}/{n}/{file}` | evaluated file bytes (accepts legacy file refs, modularized archive file chunk refs, and mapping refs) |

Read narrowly. `blocks://node` of a large node is thousands of lines:
prefer `blocks://effective`, `blocks://refer`, or `blocks://specialization`
(one label path is often one source file).

## Tools

| Tool | Arguments | Effect |
| --- | --- | --- |
| `import_composition` | `path` | load a composition, or reload it from disk; returns its ref |
| `create_composition` | `path`, `ground`, `description` | create `composer.json` and import it |
| `create_node` | `composition`, `name`, `archive`, `description`, `base`, `mappings` | new node with a new empty archive; `base` null = root; `mappings` take `{path, origin, exported}` |
| `map_file` | `composition`, `node`, `path`, `origin`, `exported` | map a file or directory (`path` ending in `/`, optional `Mod@/` prefix and `exported` bool) into the node |
| `delete_node` | `composition`, `node` | delete it, its descendants, and their archives |
| `delete_chunk` | `composition`, `node`, `chunk` | delete own blocks of that module+chunk, all labels |
| `delete_file` | `composition`, `node`, `file` | delete own blocks of that file |
| `rename` | `composition`, `node`, `object`, `to` | rename a chunk, module, or item (`object` is its ref, `to` the new path); headers, modularized labels, references, filters, `.meta`, file modules, mappings, and items follow |
| `operate_files` | `composition`, `node`, `command` | `rm [-r] [-f] PATH...` or `mv [-f] SOURCE... TARGET` on the node's files; references and `@+`/`@-` view operands follow; `rm` of a mapped path removes the mapping |
| `evaluate_expression` | `composition`, `node`, `expression`, `scope` (optional, default `"/"`) | evaluate a qualified name with an optional pipeline in `Scope(scope)` (supporting `.@/` and `..@/`) |
| `apply_block` | `composition`, `node`, `text`, `overrides` | append the block text (comment first); with `overrides` (a block ref) the new text takes that block's place |
| `delete_block` | `composition`, `node`, `block` | delete one block |
| `move_block` | `composition`, `node`, `block`, `to` | move one block, with its comment, to another node of the composition |
| `describe` | `composition`, `node`, `description` | replace the description of the node, or of the composition when `node` is left out |
| `search_blocks` | `composition`, `node`, `text`, `scope` (optional) | non-overridden blocks of the node and its bases (or restricted to `Scope(scope)`) whose comment or text contains `text`, as a `blocks://` array (max 100 matches) |

## Editing & compaction

- **Change a block:** `apply_block` with `overrides` (must keep the same header reference).
- **Set a chunk:** `apply_block` a `@=` block; compaction drops earlier own blocks on that chunk
  (including more-specialized own blocks overridden by a less-specialized `@=`).
- **Extend a chunk:** `apply_block` a `@+` block.
- **Describe or export a module:** apply `@<Module@/.meta@=\n{"description": "…", "exported": true}\n@.`.
- **Rename or move** with `rename` and `operate_files`, never by re-applying under a new name.
- Ground nodes are read-only in a composition grounded on them; import the ground itself to edit it.
- After an edit, evaluate the changed chunk or file, then build or run the result.
