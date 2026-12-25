# litar authoring style

A digest of the Authoring and Category sections of `design/litar.md`.

## Structure

A chunk encapsulates a structure of one of two shapes:
a **sequence** (a series of same-kind parts: includes, functions) or a
**tree** (a fixed composition: a file, a function body).

## Naming chunks

- A chunk name is a short phrase describing the structure; no leading capital, no final period.
- A sequence: plural noun phrase (`includes`, `global variables`).
- An action: verb phrase with concrete verbs (not "perform", "do"), quoting the objects
  operated on: `save the sum of 'number1' and 'number2' to 'number3'`.
  Declare every quoted object before the reference that quotes it.
- Anything else: noun phrase (`main body`, `invocation syntax`).

## Modules and scope

| Module | Holds |
| --- | --- |
| `Tool` | filters shared by all modules |
| `Language@/<language>@/<level>` | structures of a language: `C@/Module`, `Go@/File`, `Go@/Module`, `Python@/File`, `TypeScript@/File`, … |
| `UI@/Command Line`, `UI@/Terminal`, `UI@/Graphical` | shared schemas and generators of an interface |
| `Framework@/<framework>` | something an application chooses to adopt |
| `Project@/<project>` | a concrete project; its `Build`, `Tests`, `Documents` below it |

- Describe every module and declare whether nested submodules export their `@` blocks upward
  with `.meta`:
  ```
  @<Project@/myapp@/.meta@=
  {
      "description": "My application.",
      "exported": true
  }
  @.
  ```
- Put exported production file blocks (`@[myapp/cmd/main.go@= ... @`) in the root module `/`
  (or an exported module), and test-only files or fixtures in `Project@/<project>@/Tests` closed
  with `@.` (`@[Project@/myapp@/Tests@/myapp/foo_test.go@= ... @.`) so production and sync views
  do not see test files.
- Put specialization labels for a project inside its module (`Project@/<project>@/<label>@:...`)
  so specialized blocks belong to `Project@/<project>`; remember to prefix root-module labels like
  `command` with `@/` when they follow a modularized label (`Project@/myapp@/cli@:@/command@:...`).
- In template chunks, mark sub-slots with `@!` (`@!@<.@/constants@>`) so their existence is
  exported with the template block; put optional empty defaults (`@<Language@/Go@/File@/constants@=@`)
  at the top of the archive **before** any specialized blocks (since a later unspecialized `@=`
  overrides earlier specializations).
- Use `` @`@<Target@> `` whenever a reference inside a template or specialized block must **not**
  receive propagated outer specialization labels.

## Blocks

- Keep the content of a block at or below about 150 tokens (comments and items do not count);
  divide a bigger tree into sub-chunks (closed with `@.` when internal to the module).
- Put a prose comment before every defining block (`@?`) and before any block that introduces a
  design decision. Remember to escape literal `@` controls in prose comments as `@@`.
- Make blocks extending a sequence order-irrelevant; gather order-dependent chains into one block.
- Indent block bodies according to the target language (tabs in Go, spaces in C/Python/JS);
  keep sub-chunks unindented at their own root level and indent their `@<…@>` reference.

## Items

Items are single names bound to a module (`<ModulePath>@/<kind>-<name>`):

- **Defining (`@?`):** `@? <kind>-<name>` defines `<blockMod>@/<kind>-<name>` in the block's own module
  (no `@/` prefix is written after `@?`).
- **Referring (`@~`):** `@~ .@/<kind>-<name>` (same module) or `@~ <ModulePath>@/<kind>-<name>`
  (another module). Every `@~` item must have a visible `@?` defining block in the referring block's scope.
- **Kind prefix:** singular noun before `-`:
  - Code items: `function-`, `method-`, `type-`, `class-`, `variable-`, `constant-`, `macro-`
    (qualified as the language qualifies them, e.g. `function-litar.Main`, `method-litar.World.Chain`,
    `macro-LIGHT_TEST`).
  - Knowledge items: `concept-`, `term-`, `topic-`, `option-` (e.g. `concept-effective block`,
    `option---agent`).
- Create an item when it connects at least two blocks (or is an exported public entrypoint), and
  explain it in the prose comment of its `@?` defining block.

```
@<Project@/hello@/main@:Language@/C@/Module@/functions@+
void hello(void)
{
    printf("Hello\n");
}
@? function-hello @
```

## Files

- Give each project its own home directory (e.g. `litar/...`, `mtlab/...`) for its archive files
  and mappings, and select files in filter views by path prefix (`@+litar/cmd@+litar/internal` or `@+/`).
