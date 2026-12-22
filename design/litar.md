---
title: Literate Programming for Agents
author: Ma Zhizhong
---

litar is rooted in Donald Knuth's
[Literate Programming](http://www.literateprogramming.com/knuthweb.pdf).
Knuth says to write a program as an essay; a program written
in this form will be better and more understandable.
Unfortunately, in the AI era,
most of the authoring work is done by LLMs rather than by humans.
LLMs robbed human beings of the pleasure of writing, sigh.

Anyway, we must adapt to the new paradigm.
Literate Programming shines once again, if it has ever shone,
when the cooperation between humans and LLMs becomes more and more important.

The problem is that LLMs produce output too quickly to examine all the details,
but we still want a way to grasp what LLMs have done.
To command an agent to explain itself is one of the methods;
litar tries to provide a more efficient way for this purpose:
let LLMs write programs in literate program form to make the output more accessible.

# Literate Programming

Programmers have a lot of text to deal with: they write code,
they write code to compile code, they write documents, they write
code to format documents, they write code to parse whatever text.
Basically, all work that programmers do is writing text.

The traditional unit of text is the file; text of different types
is saved in separate files. Creating a new file is sometimes cumbersome.
Like, you want to insert build-time information into your code whenever you build
your program. To do that, you might write a simple sed script and
put that in a Makefile. Here is a problem: sed operates on the whole
file, so you want the sed script to leave the rest alone.
To solve this, you might move the code being modified to a new file,
use a function to encapsulate it, or simply store the information
in a macro or a variable, then pass it back to the original file.
You can see all the extra efforts made here.

Literate programming operates on a smaller unit of text, which is called a chunk.
You gather text of whatever type into a single file
and describe the relations between chunks with ease;
some relations are hard or cumbersome to implement if between files.
What's more, in the spirit of literate programming,
this construction makes a program more readable.
A file that contains a lot of chunks is called a litar archive;
the name litar is a portmanteau of "literate" and "archive".

# Syntax

Because a litar archive is supposed to contain text of all types, its own syntax
should be as simple as possible. The syntax of a litar archive is built upon
control characters, which are @ followed by a non-alphabetic character.
`@@` is an escape for one ordinary `@`.

A litar archive consists of comments and block expressions.

```
Some comments.

@<block expression 1@

Some other comments.

@[block expression 2@
```

A block expression starts with `@<` or `@[`, and ends with `@` and whitespace or EOF.
We will see the definition of a block expression in the next sections.

## Block

Block expressions extend or set a chunk by a piece of text.
Each block expression consists of three basic parts:
the name of a chunk, the operator, and the content of the current block.

There are two operators, `@=` and `@+`:
`@=` sets the content of the chunk to the content of the block,
`@+` extends the content of the chunk with the content of the block.

Setting and extending are both ways of applying a block to a chunk.

```
@<chunk1@=
The contents of block1.
@

@<chunk2@=
The contents of block2.
@

@<chunk1@+
The contents of block3.
@

@<chunk2@=
The contents of block4.
@
```

The content of `chunk1` is evaluated to

```
The contents of block1.
The contents of block3.
```

but the content of `chunk2` is evaluated to

```
The contents of block4.
```

A later `@=` overrides the previous content of a chunk.
The final result of a series of block applications is a sequence of blocks;
we call the sequence of blocks the effective blocks of the chunk.

Here is another relation between chunk and block: containment.

```
Some comments.

@<chunk1@=
The contents of block1.
@

Some other comments

@<chunk2@=
The contents of block2.
@<chunk1@>
The contents of block2.
@

```

`block2` contains a reference to `chunk1`; we say: `block2` contains `chunk1`
at the position of the reference to `chunk1`.

The content of `chunk2` is evaluated to

```
The contents of block2.
The contents of block1.
The contents of block2.
```

Let's define formally what the content of a chunk is:
**the result of applying every matching block in order,
with each reference replaced by the content of that chunk**.

It's a recursive procedure to evaluate the content of a chunk,
so be careful to avoid circular dependency.
At least one block must be applied to a chunk before it can be evaluated;
litar will report an error if a user evaluates a chunk without blocks applied.
If a chunk is really empty, declare it as `@<chunk@=@`.

## Specialization

A chunk can be used as a template naturally. Consider that a chunk
defines a general structure for a C program, and we want to write two separate
C programs in a single litar archive based on that.
The final result might look like,

```
@<general structure for C program@=
@<includes@>
int main(int argc, char **argv)
{
    @<main body of C program@>
}
@

@<includes@=@
@<main body of C program@=@

@<program1.c@=
@<general structure for C program@>
@

@<program2.c@=
@<general structure for C program@>
@
```

It does not work because every block applied to the `general structure for C program`
affects both programs. litar introduces specialization of chunks.

```
@<general structure for C program@=
@<includes@>
int main(int argc, char **argv)
{
    @<main body of C program@>
}
@

@<includes@=@
@<main body of C program@=@

@<program1.c@=
@<program1@:general structure for C program@>
@

@<program2.c@=
@<program2@:general structure for C program@>
@

@<program1@:includes@+
#include <stdio.h>
@

@<program1@:main body of C program@=
printf("Hello from program1\n");
@
```

`program1` and `program2` here are called labels.

The chunk being specialized itself must be able to evaluate.
Even if the chunk is meant to act as a slot, initialize it with `@<chunk@=@`.

litar allows further specializing a chunk.  For example,
`@<spec2@:spec1@:chunk@=` specializes `spec1@:chunk` further with the label `spec2`,
but litar forbids reusing a label for other purposes;
in this example, `@<spec2@:chunk@>` evaluates to `@<spec2@:spec1@:chunk@>`,
and further specialization on `@<spec2@:spec1@:chunk@>` can be written as `@<spec3@:spec2@:chunk@=`.
After the first appearance of `spec2` in `@<spec2@:spec1@:chunk@=`,
`@<spec2@:chunk@=` is equivalent to `@<spec2@:spec1@:chunk@=`.

An existing label determines the whole chain of specialization,
and the labels of a specialized chunk being specialized must already exist.
So `@<spec5@:spec4@:spec3@:spec2@:spec1@:chunk@=` can simply be written as
`@<spec5@:spec4@:chunk@=` the first time, and `@<spec5@:chunk@=` afterwards.

When evaluating a specialized chunk, we apply all blocks matching the specialized chunk in order.
In the former example, blocks applied to `chunk`, `spec1@:chunk`, and `spec2@:spec1@:chunk` (or `spec2@:chunk`),
match `spec2@:spec1@:chunk` (or `spec2@:chunk`).

Here is a case that litar will report an error:
move a `@<spec2@:chunk@=` before the first `@<spec2@:spec1@:chunk@=`.
The reason is that `spec2` specializes `chunk` this time,
but later `spec2@:spec1@:chunk` tries to use it to specialize `spec1@:chunk`.

## Module

When a litar archive becomes bigger and bigger,
even though a chunk name is usually a long phrase, names might conflict.
So litar supports modularization.

```
@<module1@/submodule@/chunk@=
    The contents.
@

@<module1@/chunk@=
    @<.@/submodule@/chunk@>
@

@<module2@/chunk@=
    @<module1@/chunk@>
@
```

litar allows attaching a series of module names to a chunk name;
the series of module names, from left to right, form a path like a file path in a filesystem.
Each module name is a directory name, the chunk name is a file name;
a module is a directory, a chunk is a file.

The parent module of all modules is called the root module,
it can usually be omitted, but if you must specify it, use `@/chunk` for example.
In the content of a block,
you can refer to the module of the chunk that the block is applied to as `.`;
`..` is also supported, just as `..` in a file path.
They can be used in the middle of a path too,
`@/module1@/.@/module2` is the same as `@/module1@/module2`.
It's convenient to use them in a block's content, filters, and item references.

Here is a problem left: what's the module of a specialized chunk?
A specialized chunk usually is not used in the original chunk's module.
A typical case is that a module wants to specialize a template from another module for its own use.
litar declares the module by another module path preceding the labels,
like `module1@/spec@:module2@/chunk`.
When specializing a specialized chunk, the specialized chunk shall specify its module too,
like `module2@/spec2@:module1@/spec1@:module@/chunk`.
The restriction against reusing a label is hence limited to a module,
and the former example can be referred to as `module2@/spec2@:module@/chunk`.

The module path may be omitted.
Depending on the place of the omission,
the specialized chunk may choose its module from different sources:

- inside a block's content or filters, it inherits the module from the chunk the block is applied to;
- being applied to, its module is the root module;
- being specialized, it inherits the module of the specializing label to its left;
  the module of `spec1` in `module2@/spec2@:spec1@:module1@/chunk` is `module2`.

Do not rely on the omission rules too much,
if you must specialize a specialized chunk from another module,
write the module explicitly.

## Scope

A scope is all chunks a module can see.
Every chunk or module has a property named `exported`;
the property controls whether it can be seen from outside its parent module.
A chunk is in the scope of a module if,

- it's in the module,
- it's in the scope of the parent module,
- or it's exported from a direct submodule of the module:
  a chunk is exported if all components in the chunk path
  starting from the submodule (exclusively) are exported.

Whether a specialized chunk is exported or not is controlled by the label is exported or not.

Here is another viewpoint regarding the property `exported`:
even though the property is assigned to a chunk, a module, or a label,
the basic element of a litar archive is block,
so we can say a block is exported or not depending on the chunk to which it's applied.

Use `exported` carefully, let's assume there are two projects,
they are in a common module `Project` and both are in their own module.

```
Project/
  Project1
  Project2
```

`Project1` shall hide most of its chunks and files from `Project2`, and vice versa.
To achieve this, you cannot just set `exported` of `Project1` to `false`,
`exported` of `Project1` controls whether the root module can see `Project1`,
rather than whether to hide its details.
You must ensure that the `exported` property of all `Project1`'s hidden members is `false`.

We evaluate a chunk's content against its module's scope;
litar will report an error if the chunk refers to a chunk outside the scope.
Specializing also follows the rule of scope;
you cannot specialize a chunk under a module whose scope does not contain the chunk.

## Filter

The following simple program explains the usage of filters in litar.

```
@<hello.c@=
#include <stdio.h>
int main() {
    @<print hello world@|exaggeratedly@>
    return 0;
}
@

@<print hello world@=
printf("Hello, world!\n");
@

@<exaggeratedly@=#!/bin/sh
sed 's/world/WORLD/'
@
```

The final output of this program is "Hello, WORLD!".
The creation of a chunk is pretty easy compared to files,
and so is operating on the chunk.
Operations are applied through pipes; an operation is called a filter.
The filters themselves are nothing more than a chunk.
Filter and pipe are borrowed directly from the context of Unix shell.

Filters are scripts whose first line is a shebang,
so litar can support all script languages without extra effort.

Filters can also be attached to a block. The following program prints the same as the above.

```
@<hello.c@=
#include "stdio.h"
int main() {
    @<print hello world exaggeratedly@>
    return 0;
}
@

@<print hello world exaggeratedly@=
printf("Hello, world!\n");
@|exaggeratedly@
```

To arrange multiple filters in one pipeline is possible:
`@<print hello world@|exaggeratedly@|more exaggeratedly@>`.
Filtering an empty chunk is also possible: `@<@|filter@>`,
which means that `filter` has no input.

The two relations, between block and chunk, are hence extended:

- a block is applied to a chunk, the block might be transformed by filters;
- a block contains a chunk, the chunk might be transformed by filters.

This is the hardest part; filters are executed by litar,
so litar has to face the complication of building a correct process.
For example, which directory should be the working directory of filters,
how to decide what files a filter can access, etc.

The rule of evaluation is completed now that filters are introduced,
here is a little addition: evaluation also keeps indentation.
If only spaces and tabs precede a reference on its line,
the content replacing it is indented at the same level:
each of its lines after the first is preceded by the same spaces and tabs.
This little tuning makes the evaluation more intuitive,
and makes programming an indentation-based language, Python for instance, less painful.

## Cross Reference

litar allows browsing among related blocks. For example,

- all effective blocks of a chunk;
- all blocks that depend on a chunk.

These relations help with understanding a litar archive,
but litar does not have knowledge of text it manages.
It does not recognize variable names or function names in programming languages.

We can mark these concrete items explicitly to build underlying connections.
A block can define or reference an item; the item is bound to a module.

Let's assume that `module@/chunk` is exported now,
for we do not know how to set the `exported` property yet.

```
Variable 'times' saves the number of occurrences of an event.
@<module@/chunk@=
int times;
@|filter
@? variable-times @

@<count once@=
++times;
@~ module@/variable-times @
```

`@?` means that this block defines the item,
`@~` means that this block refers to the item.
When using `@?` to define an item, you cannot specify the module of that item,
it belongs to the module of the chunk that this block is applied to.
A block may carry several items, each introduced by `@?` or `@~`.

The visibility of item is bound to the module it belongs to,
a block must be able to see the module to refer to the items under that module.

## File System

It's ideal if a filter uses only three files, stdin, stdout, and stderr,
and does nothing more than transform stdin into stdout,
and occasionally reports an error through stderr. In reality,
it's too restrictive. Like Bourne Shell, it cannot do anything meaningful
without accessing tools provided by the underlying operating system.
Even if we limit external programs to a fixed set,
we still have to account for tools like sed that require access to outside script files.

To simply regard filters as executables and run them under the current directory is insufficient too.
What if the invoked sed command wants to make use of a script file written in the litar archive?
Should we extract the file from the litar archive manually then run the sed command?
It's too cumbersome, far from convenient!

The author of litar does not want to limit the powerful flexibility of Unix tools.
So unlike traditional literate programming tools,
litar has syntax to introduce the concept of files explicitly into its core.
This is done by using `@[`.

```
@[hello.c@=
#include "stdio.h"
int main() {
    @<print hello world@>
    return 0;
}
@

@<print hello world@=
printf("Hello, world!\n");
@
```

There is a file in this example, "hello.c".
A file is also a chunk; it can be modularized and specialized too.
But there's a difference from ordinary chunks when handling name conflicts.
The file names share a single namespace in any scope without being prefixed by a module path.
If there are two files `module1@/file` and `module2@/file`, and both files are exported,
then a conflict happens: they are different chunks, but both point to the same file path.

## Invocation

The discussion in the last section implies that a litar archive has a file system inside.
To be compatible with the Unix programming environment, litar uses a technology called
Filesystem in Userspace (FUSE), which allows litar to create a custom file system
and mount it. So a filter can access a file in an archive directly.

Now it's time to face this hardest problem.
Introducing a file system causes a lot of consequences.
One major problem is that the circular dependencies are not as easy to detect as before.

The evaluated content of a chunk depends on not only the other chunks it refers to,
but also the filters it invokes. Filters depend heavily on the file system.
For example, a simple 'ls' command will make the filter's output
depend on all files of the working directory, hence, all chunks these files
relate to. The circular dependency does not only happen more frequently but also is harder to detect.
litar solves this problem by explicit file system declaration.

litar requires all invocations of filters to specify which files they can see explicitly.

```
@[src/hello.c@=
#include <stdio.h>

int main()
{
    printf("Hello\n");
}
@
```

Invocations specify which files they can see using file expressions.
litar searches for files inside the scope of the chunk being applied to.

```
@<list files@=#!/bin/sh
ls src
@

@<print source files@=
printf("@<@|list files@+src@>");
@
```

The expressions support basic set operations. By default, an invocation cannot see any file in the composition.
`@+` adds a directory or a file to the files the invocation can see, `@-` subtracts. 
For example, "@+dir@-dir/subdir@+file1@+file2@-file3" is every file under
`dir` except the files under `dir/subdir`, plus `file1` and `file2`, except `file3`.
`@+` and `@-` are evaluated left to right. `@+/` adds all files.

litar calculates final files using lazy evaluation; the calculation happens just before the invocation.
After the calculation, litar mounts a FUSE filesystem and runs the filter under the mountpoint.
The FUSE filesystem has several characteristics:

- it contains the files specified as above;
- it behaves as an overlay filesystem, a filter might create files,
  litar creates a temporary directory in the host filesystem
  and maps all writing to the temporary directory (we will see there's an exception).

In the end, litar shall notice and provide helpful information if a circular dependency occurs.
Users can use the information to limit the files that an invocation depends on.

## Reserved Module

litar reserves a module for saving meta information of chunks or modules: `.@/<path>`.
`.` is interpreted differently inside a block,
so it's impossible for a normal block to refer to this meta information.
And this is the only place `.` can be used in a block header; `..` cannot be used in a block header.

`path` can point to both chunks and modules, so a chunk cannot share the same name with a module.

Each of them evaluates to a JSON object.

If the `path` points to a chunk, then the JSON object is

```
{
    "description": <string>,
    "exported": <boolean>,
    "executable": <boolean>
}
```

If the `path` points to a module, then the JSON object is

```
{
    "description": <string>,
    "exported": <boolean>,
    "exported-labels": [<string> ...]
}
```

- `description`: a brief description complementing the name of the chunk or module, empty by default;
- `exported`: explained above, false by default;
- `executable`: when the chunk is a file and `executable` is true,
  the chunk appears in the FUSE filesystem as an executable file, false by default;
- `exported-labels`: an array of labels exported from this module, empty by default.

`path` cannot be empty, so a user cannot set properties for the root module;
the properties for the root module are equivalent to,

```
{
    "description": "",
    "exported": false
}
```

Users can assign a JSON object to these chunks to set up meta information;
this meta information is used by litar to improve the user interface or influence the behaviour of litar.
Any property may be omitted.

# Authoring

The language used to constrain the authoring of a litar archive
is based on the discussion of the shapes of structures.

The knowledge for something is always structured, and programs are the same.
For example, a C source file, at the outermost level,
consists of includes, macros, variables, and functions, etc.
A C source file hence shows itself in a litar archive typically as follows:

```
@[program.c@=
@<includes@>
@<variables@>
@<functions@>
@

@<functions@+
int main(int argc, char **argv)
{
    int ret = 0;
    @<main body@>
    return ret;
}
@

@<main body@=
@<initialize global variables@>
if (ret) {
    return ret;
}
@<read and handle input@>
if (ret) {
    return ret;
}
@<output result@>
@
```

It's clear that a chunk encapsulates a structure,
and there are two shapes of structure found here: sequence and tree.

A structure of sequence shape is formed by a series of substructures of the same type,
for example, a series of include files, a series of functions.
A structure of tree shape is formed by a fixed composition of substructures.

Among the chunks above, `includes`, `variables`, and `functions` are sequences,
`program.c` and `main body` are trees, other chunks are undefined,
but as we see in the following guidelines, we can assume that they are trees from the names.

## Name a chunk with a phrase, whose grammatical role fits that structure

First of all, because the name of a chunk is a phrase,
**do not capitalize the first character if the first word is not an acronym and do not append a period at the end**.
And one principle is mandatory:
**name a chunk with a short description of the encapsulated structure**.
It might be unnecessary to stress this principle, but anyway, this principle is the most important.

Naming a sequence is simple; a sequence is always a list of items,
so **name a sequence with a plural noun phrase**.

Naming a tree is much more difficult; it depends heavily on the context.
When programming in imperative style, the expressions usually operate on something,
so a verb phrase is appropriate for encapsulating these expressions.
When programming in functional style, the expressions are simply values,
so a noun phrase is more suitable here.
Even these apparent rules are not always applicable; like the `main body` in the example above,
it's named from a declarative viewpoint.

Nevertheless, there is some advice for more concrete situations.
For imperative expressions, the rules are well established:

- **quote the objects being operated on in the phrase**;
- **all quoted objects shall be declared first before quoting**;
- **omit the quotation if there are many chunks that refer to the same objects**;
- **do not refer to an object declared inside a chunk outside the chunk**;
- **use concrete verbs, do not use verbs like 'perform', 'do'**.

The quoting here means that if a block of code is meant to add two numbers,
`number1` and `number2`, the result is saved as `number3`,
then the chunk name shall be `save the sum of 'number1' and 'number2' to 'number3'`.

Other structures, such as a complicated data structure or a structured document, etc,
shall be named with a noun phrase, **name a tree with a noun phrase if it's not an action**.

## If a tree is big enough, divide it

So how do we determine whether a tree is big enough?

Imagine that you are facing a C source file of thousands of lines without a header file,
and you are trying to figure out what this file does.
A skilled engineer will never read this file line by line.
The steps he follows might be,

1. go straight to functions, find a global function and start reading it;
2. find the data types that the outermost logic deals with;
3. list all global functions touching the same data types;
4. figure out what this group of functions does.

The C source file can be regarded as a structure of tree shape,
its substructures are functions, data types; a global function is also a tree,
it has an outermost logic, the details are encapsulated in substructures.

The actions the skilled engineer takes are searching for functions,
skimming the outermost logic of a function, searching for data types,
and searching for functions that refer to a particular data type.

A main goal of litar is to make the actions based on the structures easier,
and the first step is to make the structures explicit.
So an acceptable answer to the question at the opening is that the tree is long
enough that those actions take a skilled engineer several minutes.
Token count is a good measure of length;
150 tokens is a comfortable length for human beings, at least for the author.
The size of a block is the content of the block. Comments and items are not counted.

In practice, the length of a tree usually equals the length of a block.
Here's a more practical guideline: **control the length of a block at or below about 150 tokens**.

## Explain a decision in the comment

In the process of implementing an idea, we always make some compromises, trade-offs,
or simply some details the idea has not specified. For example, the size of a buffer,
handling of a failure, choosing of algorithm, etc.

These details live outside the specification, scattered over implementation,
but closely affect the finished program.
litar requires these details to be documented where they are introduced.

## Make blocks extending a sequence order-irrelevant

A data type definition consists of other data types;
so a data type should be put after the data types it's based on.
In this case, if the data type and the base data types are in different blocks,
the dependency imposes an order on blocks.

The blocks shall be loosely related to reduce the context needed for understanding or editing a block.
The `includes` in the above example is an ideal order-irrelevant sequence;
if a block is created to introduce more header files,
the only context information is the name of the chunk it ought to extend, `includes` here.
Also, readers do not have to list all the blocks of `includes` to figure out what the current block
is supposed to do.

Sometimes, the ordering is unavoidable. For example, in an if-else chain, once one arm matches,
every later arm is skipped even if its condition would be true.

The rule: **gather substructures of a sequence into a single block if the order matters**.
This rule might conflict with the rule of block length limitation,
if they conflict, prioritize this rule.

## Reduce repetition by filters

A single piece of information can appear at so many places of a project in different forms.
The specification of command line interface is a good example.
It appears in help information, parsing algorithm, and manpage.
It's cumbersome to maintain all three copies,
and these copies can be programmatically generated from the original specification;
filters are a good fit for that generation.

Write the specification of command line interface declaratively in a chunk;
it can be in any format like json, yaml, toml,
data structure in script languages (python, perl, for example), etc.
Then for each form, write a filter to transform the specification,
finally use chunks to insert the transformed specification into proper places.

The rule: **use filters to generate different forms of a single piece of information**.

## Build up cross-reference when possible

A chunk of code always refers to other concepts, like, calling functions, modifying variables.
Figure out whether the item is local; that is, whether the context of the item is limited to
the current block. If not, build a reference to that item:
**mark the block that defines the item with `@?`, and every block that uses it with `@~`**.

Here are some rules:

- **explain an item fully in the comment of the block that defines it**,
  every other block only refers to the item;
- **define an item in blocks, if it has a definition**,
  a function, a variable, or a concept is defined once,
  but a topic, and usually a term, has no defining block and is only referred to;
- **create an item only when it connects blocks**,
  at least two blocks are expected to carry it, or soon will.

There are some cases we want to avoid cross-reference:

- the items are from common sense, like standard library, well-known third-party libraries;
- the items are quoted in the chunk name, if a chunk's name is `add 'a' to 'b'`,
  then even though 'a' and 'b' are not limited to the current block, the name implies the reference,
  so do not use cross-reference.

## Do not assign a chunk to every tree, use cross-referencing when appropriate

Some trees are well-defined units under the context, for example, a function in programming.
That means, do not write:

```
@<functions@+
@<print hello@>
@

@<print hello@=
void hello()
{
    printf("Hello\n");
}
@
```

write:

```
@<functions@+
void hello()
{
    printf("Hello\n");
}
@? function-hello @
```

# Category

The Authoring section gives general advice about
how to create chunks and when to put a chunk under a module,
but that's not the whole story.
The chunks and items are categorized under modules,
and the files are under directories.
When the scale expands, a firm strategy to classify them becomes important.

The examples above are simplified, so they should not be used as models.

## Chunks

A chunk tree might look like the following:

- Tool: useful filters shared by all modules
- Language: common structures found in languages
  - C
    - Module: C source file and C header file
    - Project: the whole codebase, including build system
  - Go
    - File: Go source file
    - Package: Go package
    - Module: go.mod unit
  - (other languages)
- UI: the shared schema and generators
  - Command Line: the invocation syntax and the documents generated from it
    - C: generators of command line parsing in C
    - Go: generators of command line parsing in Go
  - Terminal
  - Graphical
- Framework: something an application chooses to adopt
  - (frameworks for building applications)
- Project
  - (concrete projects)
    - Build: the build system
    - Tests
    - Documents

## Items

An item name answers two questions in order:
what kind of thing it is, and what it is called.

```
<kind>-<name>
```

Here are some examples:

```
Project@/litar@/Command Line@/function-run
Project@/litar@/concept-effective-block
Project@/litar@/term-view
Project@/litar@/Filter@/topic-cache
Project@/litar@/Command Line@/option-agent
```

The items are meant to build cross-referencing between blocks.
It is okay as long as you can name them uniquely,
so it is relatively easy to name them.

Some abstract items, like concept, topic, etc, can not be located in code.
User can explain them in the comment of a block,
then extend a dummy chunk with the defining block,

```
Topic `cache` is about how litar cache reusable results.

@<Project@/litar@/Filter@/Topic@=
@? topic-cache @
```

## Files

A composition may contain many independent projects, which means a lot of files.
But it is rare that you have to deal with multiple projects at once.
It totally depends on the scopes: if two projects coexist in the same scope,
then you should put files specific to a particular project under the project folder;
if that's not the case, just treat the root directory as the project home directory.

# Composing

Just like programming languages,
litar supports composing a bigger archive from smaller ones;
but as we can see, a litar archive is simply a list of blocks,
so the composing of an archive is just concatenating the smaller ones one by one.
Composing archives follows the same pattern as building up of an archive:
blocks are added in order.

The composed archives are called a composition.
litar uses a composer file to express the structure;
the files in a composition are like,

```
composition/ (a directory)
    composer.json (the composer file)
    archive1
    archive2
    sub-directory/
        archive3
        archive4
```

Here is an example:

```
examples/
    composer.json
    c-structure.la
    programs/
        hello.la
        AplusB.la
```

'c-structure.la', a library of common C structures:

```
@<C structure@/C program@=
@<C structure@/includes@>
int main(int argc, char **argv) {
    @<.@/main body@>
    return 0;
}
@

@<.@/C structure@/C program@=
{
    "exported": true
}
@

@<.@/C structure@/includes@=
{
    "exported": true
}
@

@<.@/C structure@/main body@=
{
    "exported": true
}
@
```

'programs/hello.la', an archive of a C program:

```
@<hello.c@=
@<hello@:C structure@/C program@>
@

@<hello@:C structure@/includes@+
#include <stdio.h>
@

@<hello@:C structure@/main body@=
printf("Hello\n");
@
```

'programs/AplusB.la', another C program:

```
@<AplusB.c@=
@<AplusB@:C structure@/C program@>
@

@<AplusB@:C structure@/includes@+
#include <stdio.h>
@

@<AplusB@:C structure@/main body@=
{
    int a, b;
    scanf("%d%d", &a, &b);
    printf("%d\n", a+b);
}
@
```

A composer file is in json format:

```
{
    "description": "An example of composition",
    "ground": null,
    "nodes": [
        {
            "name": "Basic C Structure",
            "archive": "c-structure.la",
            "description": "Build common patterns that appear in C programs.",
            "mappings": [],
            "base": []
        },
        {
            "name": "Program Hello",
            "archive": "programs/hello.la",
            "description": "Write the classic example in the first lesson of programming.",
            "mappings": [],
            "base": ["Basic C Structure"]
        },
        {
            "name": "Program A+B",
            "archive": "programs/AplusB.la",
            "description": "Develop a program that reads two numbers then shows the result of adding them.",
            "mappings": [],
            "base": ["Basic C Structure"]
        }
    ]
}
```

The `ground` means a composition which this composition is based on;
all nodes in `ground` precede the nodes in `examples`. The `ground` is nullable.
`ground` can be a relative path starting with `.` or `..`,
or a name searched for in a series of directories.

Each record in the array is called a node.
A node has a base node, the base node is expressed as a path from root node down to direct parent node;
the root node's base is an empty list.
A node's blocks consist of its base node's blocks
followed by the blocks in the archive of the node, the ordering matters.

litar reads this composer file first to build trees of nodes.
Users can move to a specific node, then evaluate expressions according to that node's blocks.

Some limitations:

- the final expanded node list must contain only one root node;
- node names under a common parent must be unique;
- the archive name is relative to the composer file;
- two nodes cannot share one archive.

The example above is a bad one. Nodes are derived from a common base
because they contain contradictory blocks, for example, a modification
to the C structures that other C programs must not share. The two C programs here
can coexist in one node. litar permits the temporary use of a node while the placement
of its blocks is undecided.

The `mappings` field maps the files outside the archives
to the FUSE filesystem created when an invocation happens.

```
{
    "description": "An example for mappings",
    "ground": null,
    "nodes": [
        {
            "name": "Analysis",
            "archive": "./analysis.la",
            "description": "Analyze the samples.",
            "mappings": [
                {
                    "path": "module@/data/samples.txt",
                    "origin": "./samples.txt",
                    "exported": true
                }
            ],
            "base": []
        }
    ]
}
```

The example above adds a file `data/samples.txt` to the node under the module `module`,
and sets the `exported` property to true;
the content of the file is the same as `./samples.txt` relative to the composer file.
A child keeps its base's mappings and can add more.

The organization of compositions can mimic branching like nodes,
but the purpose of using several compositions rather than one big composition
is to control who may modify which nodes.
Applying a block to a node in the ground composition is forbidden,
so is writing to mappings in the ground composition.

# Context

As we can see from the categorization above,
litar tries to build interconnections among different domains,
but it also means that a composition may contain too much unnecessary information for a single task.
The context is too big, for both humans and LLMs.

A well-defined context is the key to good understandability,
it shall be as small as possible, but complete.
Scope already gives a firm starting point; we will explore this topic further.

The flat structure of litar archives makes the management of contexts really easy:
a context for litar is simply a set of blocks,
then the question is reduced to how to select blocks for a task.

All blocks, as Donald Knuth said, are organized as a web.
A block may contain a chunk, hence contain all the effective blocks of that chunk.
A block may refer to an item defined in other blocks.
All these relations make a graph;
this graph is the theoretical basis for our context management.

The graph is a directed graph; it has two types of edges: contain and refer.
We call them *C* edge, and *R* edge.

- a *C* edge points from A to B if A contains a chunk to which B is applied,
  or A contains a chunk filtered by a chunk to which B is applied,
  the former is also called a *Ca* edge, the latter is called a *Cf* edge;
- an *R* edge points from A to B if A refers to an item which B defines.

Here are some simple strategies based on the graph:

- to figure out what a block is meant to do, visit back the *C* edges;
- to figure out what a block does, visit through the *C* edges and *R* edges;
- to figure out how to deal with an item, visit back the *R* edges.

A task can be anything like,

- exploring a codebase to answer a question,
- modifying a codebase to pass some criteria,
- browsing a codebase to raise a question.

Some people may not think of the third as a task,
but that's what the author does in most of the spare time,
and somehow doing this actually prompted the author to further improve the code.

Whether a task can be smoothly done highly depends on the context.
An experienced programmer can quickly find the proper context to explore.
The efficiency of most work in the world is influenced more by the quality of context
than by the worker's IQ.

litar provides a mechanism to shrink the context to fit a task's needs.
The selection of blocks is based on a concept which is called functional unit.
Let's define the related terms first:

- a functional unit is a file, a chunk, or an item;
- a construction block of a functional unit is a block that can be visited by
  traveling through the *C* edges from the applied blocks or defining blocks of a functional unit.

Traditional programming only treats an item or a file as a functional unit,
and the examination or test is usually performed upon the behaviour.
Introducing a chunk reference as a functional unit and focusing on text rather than execution
makes another way of examination more convenient.
That is formal verification, which might be adopted extensively in future.

When creating a new node, the node can select a bunch of functional units.
Then all blocks that the new node can visit are selected in three steps:

1. all construction blocks of the functional units;
2. the blocks one step through *R* edges from the blocks of step 1;
3. the blocks one step back through *Ca* edges from the blocks of steps 1 and 2,
   and the blocks one step back through *R* edges from the blocks of step 1.

*R* edges are traced only once.
To know an item exactly, one needs all construction blocks of the block that defines it,
then those of the items they refer to, and so on, which soon covers most of the composition.
To use an item, the block that defines it is enough:
its comment explains the item fully, and the chunks it contains are named after what they do.
A task that needs to know an item exactly selects the item itself.

Stepping back through *Ca* edges brings the blocks that declare the objects quoted in a chunk name.
*Cf* edges are not stepped back, because a shared filter is invoked all over the composition.
Stepping back through *R* edges brings the blocks that use what the task may change.

The selection narrows what a worker reads, not what litar evaluates:
an expression is always evaluated with all blocks of the node,
so building and testing give exact results while the worker reads only the selected blocks.

The node hence has a new value `select`:

```
{
    "description": "a task",
    "ground": "base",
    "nodes": [
        {
            "name": "task",
            "archive": "./task.la",
            "description": "do the task",
            "mappings": [],
            "base": ["Base Node"],
            "select": [
                "Index@/item",
                "File@/file",
                "label@:module@/chunk",
                ...
            ]
        }
    ]
}
```

An entry that does not start with `Index@/` or `File@/` is considered a chunk reference,
an entry that starts with `Index@/` or `File@/` always indicates an item or a file.

# Workflow

By introducing context management,
we can now build a clean workflow for litar-backed development.

An entity to perform a task is called a worker, it can be a human or an agent.

When a worker is given a task, the worker judges the size of the task;
if the task is small, it solves the task by applying blocks, examines the result and ends,
if the task is big, it divides the task into several sub-tasks.
A sub-task can depend on other sub-tasks and starts only after they finish.

The structure of a task is saved in a special chunk `todo list`.
`todo list` does not differ from other chunks for litar,
it only acts as a hint for a worker.

```
@<todo list@=
{
    "name": "<name of the task>",
    "description": "<a short description>",
    "sub-tasks": [
        {
            "name": "<name of sub-task 1>",
            "description": "<a short description>",
            "dependency": []
        },
        {
            "name": "<name of sub-task 2>",
            "description": "<a short description>",
            "dependency": ["<name of sub-task 1>"]
        },
        ...
    ]
}
@
```

After dividing, the worker runs the sub-tasks in order:

1. create a new composition, shrink the context, specify the acceptance,
   for each sub-task that can run in parallel with its siblings;
2. attach candidate workers to the new composition;
3. wait until all the siblings have finished, merge the result:
   merging is not moving blocks, the worker
   treats the results of the sub-tasks as material for developing its own composition;
4. update `todo list`, remove the finished entry and corresponding composition, go to step 1.

Each sub-task can be divided too.
The new compositions are usually placed under the directory of the original composition.
The acceptance is in a chunk that initializes the nodes of a sub-task's composition.
After the task is finished, `todo list` shall be removed from the composition.
