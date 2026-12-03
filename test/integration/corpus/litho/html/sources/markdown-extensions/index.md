# Extensions {#top}

Gotenberg's Markdown route reads the parser's common extensions. This page
holds one example of each, and of two GitHub extensions it does not read.

## Inline

A bare link: https://example.com/notes. Struck text: ~~old~~ new.
A snake_case_word keeps its underscores, and a backslash ends this line\
before the next. "Quotes" become curly, -- an en dash, --- an em dash,
and 1/2 a fraction. Math stays as its source: $E = mc^2$.

## Definition list

Weir
: A low dam across a river.

Ferry
: A boat that carries people across.
: The landing where it stops.

## Table with code

| Command        | Meaning               |
| -------------- | --------------------- |
| `a \| b`       | pipe a into b         |
| `ls -l`        | list in long form     |

## Not read

- [ ] a task left open
- [x] a task done

A note reference[^1] stays as written.

[^1]: The note text.
