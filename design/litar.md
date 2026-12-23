---
title: Literate Programming for Agents
author: Ma Zhizhong
---

litar is rooted in Donald Knuth's
[Literate Programming](http://www.literateprogramming.com/knuthweb.pdf).
Knuth says to write a program as an essay;
a program written in this form will be better and more understandable.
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

A block expression starts with `@<`, `@[`, or `@(`, and ends with `@` and whitespace, period, or EOF.
We will see the definition of a block expression in the next sections.

## Block

Block expressions extend or set a chunk by a piece of text.
Each block expression consists of three basic parts:
the name of a chunk (the header), the operator, and the content of the current block.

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

`block2` contains a reference to `chunk1`;
we say: `block2` contains `chunk1` at the position of the reference to `chunk1`.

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

A chunk can be used as a template naturally.
Consider that a chunk defines a general structure for a C program,
and we want to write two separate C programs in a single litar archive based on that.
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

@<program2@:includes@+
#include <stdio.h>
@

@<program2@:main body of C program@=
printf("Hello from program2\n");
@
```

`program1` and `program2` here are called labels.

Because litar forbids evaluating a chunk without blocks applied,
there are two cases to handle a template slot to be specialized:

- it does not require further specialization to work;
  like `includes` in the example above; it's better to initialize `includes` with `@<includes@=@`;
- it requires further specialization to work;
  like `main body of C program` in the example above;
  it's the duty of the specialized instance to decide what this chunk is supposed to do after specialization;
  so it's better to leave `main body of C program` unset;
  litar will report an error if the specialized instance does not apply a block to this slot.

litar allows further specializing a chunk. For example,
`@<spec2@:spec1@:chunk@=` specializes `spec1@:chunk` further with the label `spec2`,
but litar forbids reusing a label for other purposes;
in this example, `@<spec2@:chunk@>` evaluates to `@<spec2@:spec1@:chunk@>`,
and further specialization `@<spec3@:spec2@:spec1@:chunk@=` can be written as `@<spec3@:spec2@:chunk@=`.
litar will report an error if `@<spec2@:chunk@=` and `@<spec2@:spec1@:chunk@=` coexist.
This limitation is chunk-wise; so even if `spec2@:chunk` already means `spec2@:spec1@:chunk`,
it's still possible to have `spec2@:another chunk` evaluate to itself.

A list of labels like `spec3@:spec2@:spec1` is called a specialization chain.
Any existing label has an unique chain corresponding to it.

When evaluating a specialized chunk,
we apply all matching blocks in order of blocks,
and for each block propagate the remaining labels to its inner chunk references according to the header.

```
@<chunk@=
@<ref chunk 1@>
@

@<spec1@:chunk@+
@<ref chunk 2@>
@

@<chunk@+
@<spec ref@:ref chunk 3@>
@

@<spec2@:spec1@:chunk@+
@<ref chunk 4@>
@
```

Before recursive evaluation, `spec2@:spec1@:chunk` evaluates to:

```
@<spec2@:spec1@:ref chunk 1@>
@<spec2@:ref chunk 2@>
@<spec2@:spec1@:spec ref@:ref chunk 3@>
@<ref chunk 4@>
```

According to the evaluation rule,
the chunk-wise usage restriction against reusing a label also applies to all referred chunks.
In the example above,
the chain `spec2@:spec1` is fixed for `ref chunk 1`,
the chain `spec2` is fixed for `ref chunk 2`,
and chain `spec2@:spec1@:spec ref` is fixed for `ref chunk 3`.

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

The parent module of all modules is called the root module;
it can usually be omitted, but if you must specify it, use `@/chunk` for example.
In a block's content, filters, and item references
(we will see the latter two in following sections)
you can refer to the module of the chunk that the block is applied to as `.`;
`..` is also supported, just as `..` in a file path.
They can be used in the middle of a path too:
`@/module1@/.@/module2` is the same as `@/module1@/module2`.

Here is a problem left: what's the module of a specialized chunk?
A specialized chunk usually is not used in the original chunk's module.
A typical case is that a module wants to specialize a template from another module for its own use.
litar declares the module by another module path preceding the labels,
like `module1@/spec@:module2@/chunk`.
When further specializing a specialized chunk, the inner label may specify its module too,
like `module2@/spec2@:module1@/spec1@:module@/chunk`.
The restriction against reusing a label is hence limited to a module,
and the former example can be referred to as `module2@/spec2@:module@/chunk`.

The module path may be omitted.
Depending on the place of the omission,
the specialized chunk may choose its module from different sources:

- inside a block's content or filters, it inherits the module from the chunk the block is applied to;
- when it is being further specialized, it inherits the module of the specializing label to its left;
  the module of `spec1` in `module2@/spec2@:spec1@:module1@/chunk` is `module2`.

Do not rely on the omission rules too much.
If you must specialize a specialized chunk from another module,
write the module explicitly.

In fact, these rules determine which module a block belongs to:

- if a block is applied to a normal chunk, the block belongs to the chunk's module;
- if a block is applied to a specialized chunk,
  the block belongs to the leftmost label's module.

## Scope

Every block can be exported or not:

```
@<module@/exported chunk@=
    contents
@

@<module@/un-exported chunk@=
    contents
@.
```

The property controls whether it can be seen from outside the module.
The overriden blocks are excluded from exporting.
A scope is all blocks a module can see. A block is in the scope of a module if,

- it's in the module,
- it's in the scope of the parent module,
- or it's exported from a direct submodule of the module.

Whether a chunk can be referred to in a scope is derived from the blocks in the scope,
because every block declares the existence of its header.
If the header is a specialized chunk,
what the block declares to outside is a pair of the leftest label and the chunk.
The chunk does not have to be in the outside scope for the outside scope to make use of the pair.

Let's export a block from `module2` in the following example:

```
@<module2@/spec2@:module1@/spec1@:module@/chunk@=
    contents
@
```

A block's content may also declare such existence. For example:

```
@<C structure@/C program@=
@<.@/includes@>
int main() {
    @<.@/main body@>
}
@
```

It's a template, and we want to export all three chunks, `C program`, `includes`, and `main body`.
To explicitly declare the existence of `includes` and `main body`,
we shall introduce new syntax, `@!`; the example above can be rewritten as:

```
@<C structure@/C program@=
@!@<.@/includes@>
int main() {
    @!@<.@/main body@>
}
@
```

`@!` may appear only immediately before `@<chunk@>`; `chunk` can also be used as a block header.
It binds the existence of the following chunk to the block.
So in the example above, the exported block carries all three chunks outside the module `C structure`.

The chunk after `@!` must be in the same module as the block.
It can be a specialized chunk; in this case, we are declaring the leftmost label's existence;
hence the leftmost label must be in the same module as the block.

For a large template, we may want to divide it further.
In this case, if we hide the intermediate helpers,
the `@!` marked chunks will be hidden too.
So export the intermediate helpers too,
because we need these blocks to build a complete context to study about the template.

We evaluate a chunk's content by evaluating its effective blocks,
and each block evaluates lexically;
litar will report an error if a block refers to a chunk outside its scope.
Specializing also follows the rule of scope;
you cannot specialize a chunk under a module whose scope does not contain the chunk.

A chunk may have some blocks hidden and some exported;
scope only controls whether one chunk can see another,
and does not influence evaluation.

There's an implication that a chunk cannot refer to chunks inside a nested submodule.
For example, `@<chunk@=@<module@/submodule@/chunk@>@` is forbidden,
because `module@/submodule@/chunk` can only be exported to `module`.
It's solved by introducing a new mechanism:
for each module, there's a reserved chunk `.meta` to save the meta information.

The meta information is a JSON object:

```
@<module@/submodule@/.meta@=
{
    "description": "submodule of module",
    "exported": true
}
@.
```

Thus `submodule` is exported outside `module`,
so the scope of `chunk` can see `module@/submodule`;
because `module@/submodule@/chunk` is exported outside `submodule` too,
`chunk` is able to refer to `module@/submodule@/chunk`.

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

- a block is applied to a chunk and the block might be transformed by filters;
- a block contains a chunk and the chunk might be transformed by filters.

This is the hardest part; filters are executed by litar,
so litar has to face the complication of building a correct process.
For example, which directory should be the working directory of filters,
how to decide what files a filter can access, etc.

The rule of evaluation is completed now that filters are introduced.
Here is a little addition: evaluation also keeps indentation.
If only spaces and tabs precede a reference (including `@!@<...@>`) on its line,
the content replacing it is indented at the same level:
each of its lines after the first is preceded by the same spaces and tabs.
This little tuning makes the evaluation more intuitive,
and makes programming an indentation-based language, Python for instance, less painful.

When evaluating a specialized chunk, the labels do not propagate to filters.

## Cross Reference

litar allows browsing among related blocks. For example,

- all effective blocks of a chunk;
- all blocks that depend on a chunk.

These relations help with understanding a litar archive,
but litar does not have knowledge of text it manages.
It does not recognize variable names or function names in programming languages.

We can mark these concrete items explicitly to build underlying connections.
A block can define or reference an item; the item is bound to a module.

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
When using `@?` to define an item, you cannot specify the module of that item;
it belongs to the module of the chunk that this block is applied to.
A block may carry several items, each introduced by `@?` or `@~`.

The visibility of an item is bound to the block where it is defined;
a block must be able to see that defining block to refer to the item.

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
This is done by using `@[` and `@(`.
`@[` declares a regular file, `@(` declares an executable.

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
A file is also a chunk; it can be modularized,
but it cannot be specialized, extended with `@+`, or contained by other chunks.
It's also different from ordinary chunks in handling name conflicts:
there is a conflict when any two distinct file chunks are in the same scope and have the same file path.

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
litar searches for files inside the scope of the module of the chunk being applied to.

```
@<list files@=#!/bin/sh
ls src
@

@<print source files@=
printf("@<@|list files@+src@>");
@
```

The expressions support basic set operations. By default, an invocation cannot see any file in the composition.
`@+` adds a directory or a file to the files the invocation can see; `@-` subtracts.
For example, "@+dir@-dir/subdir@+file1@+file2@-file3" is every file under
`dir` except the files under `dir/subdir`, plus `file1` and `file2`, except `file3`.
`@+` and `@-` are evaluated left to right. `@+/` adds all files; `@-/` resets the view to empty.
litar will report an error if it does not find the specified file.

litar calculates final files using lazy evaluation; the calculation happens just before the invocation.
After the calculation, litar mounts a FUSE filesystem and runs the filter under the mountpoint.
The FUSE filesystem behaves as an overlay filesystem that consists of three layers:

- the highest layer is read-only archive files;
- the middle layer is mapped files that we will see later;
- the lowest layer is a temporary directory created by litar to handle unplaced writings.

In the end, litar shall notice and provide helpful information if a circular dependency occurs.
Users can use the information to limit the files that an invocation depends on.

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

The Authoring section gives general advice about how to create chunks,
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

Some abstract items, such as concepts and topics, cannot be located in code.
Users can explain them in the comment of a block,
then extend a dummy chunk with the defining block:

```
Topic `cache` is about how litar caches reusable results.

@<Project@/litar@/Filter@/topics@+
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

A composition contains archives composed following different routes.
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
@!@<.@/includes@>
int main(int argc, char **argv) {
    @!@<.@/main body@>
    return 0;
}
@

@<C structure@/includes@=@
```

'programs/hello.la', an archive of a C program:

```
@[hello.c@=
@<hello@:C structure@/C program@>
@

@<@/hello@:C structure@/includes@+
#include <stdio.h>
@

@<@/hello@:C structure@/main body@=
printf("Hello\n");
@
```

'programs/AplusB.la', another C program:

```
@[AplusB.c@=
@<AplusB@:C structure@/C program@>
@

@<@/AplusB@:C structure@/includes@+
#include <stdio.h>
@

@<@/AplusB@:C structure@/main body@=
{
    int a, b;
    scanf("%d%d", &a, &b);
    printf("%d\n", a+b);
}
@
```

A composer file is in JSON format:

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
all nodes in `ground` precede the nodes in the current composition.
The `ground` is nullable.
`ground` can be a relative path starting with `.` or `..`,
or a name searched for in a series of directories.

Each record in the array is called a node.
A node has a base node;
the base node is expressed as a path from the root node down to the direct parent node;
the root node's base is an empty list.
A node's blocks consist of its base node's blocks
followed by the blocks in the archive of the node; the ordering matters.

litar reads this composer file first to build a tree of nodes.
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
                    "origin": "./samples.txt"
                }
            ],
            "base": []
        }
    ]
}
```

The example above adds a file `data/samples.txt` under `module` to the node;
the permissions and content of the file are the same as `./samples.txt` relative to the composer file.
A child keeps its base's mappings and can add more.

The organization of compositions can mimic branching like nodes,
but the purpose of using several compositions rather than one big composition
is to control who may modify which nodes.
Applying a block to a node in the ground composition is forbidden.

