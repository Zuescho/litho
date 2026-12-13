// Package hyphenation finds where a word may break at the end of a line,
// by Frank Liang's pattern algorithm (Liang, "Word Hy-phen-a-tion by
// Com-put-er", 1983), the one TeX, LibreOffice and Chromium hyphenate
// with.
//
// It carries the hyph-utf8 patterns of eight languages and no other: US
// and British English, German in the reformed spelling, French, Spanish,
// Italian, Portuguese and Dutch. [For] resolves a BCP 47 language tag to
// one of them. The lists are kept unmodified under patterns, packed by
// cmd/gen-hyphenation into a trie under packed that the package reads in
// place from the binary, and each language's licence and copyright
// notice is in LICENSE-hyph-utf8.
//
// A [Language] is loaded on its first use and read-only after: it is safe
// for concurrent use. [Language.Hyphenate] allocates nothing once the
// language is loaded; its scratch belongs to the caller.
package hyphenation
