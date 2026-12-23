
# Context

As we can see from the categorization above,
litar tries to build interconnections among different domains,
but it also means that a composition may contain too much unnecessary information for a single task.
The context is too big, for both humans and LLMs.

A well-defined context is the key to good understandability;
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
We call them *C* edges and *R* edges.

- a *C* edge points from A to B if A contains a chunk to which B is applied,
  or A contains a chunk filtered by a chunk to which B is applied;
  the former is also called a *Ca* edge, and the latter is called a *Cf* edge;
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

- a functional unit is a chunk or an item;
- a construction block of a functional unit is a block that can be visited by
  traveling through the *C* edges from the applied blocks or defining blocks of a functional unit.

Traditional programming only treats an item or a file as a functional unit,
and the examination or test is usually performed upon the behaviour.
Introducing a chunk as a functional unit and focusing on text rather than execution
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
                "@/label@:module@/chunk",
                "@~ module@/item",
                ...
            ]
        }
    ]
}
```

# Workflow

By introducing context management,
we can now build a clean workflow for litar-backed development.

An entity to perform a task is called a worker; it can be a human or an agent.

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
