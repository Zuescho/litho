// Command gen-hyphenation packs the hyphenation patterns that
// pkg/internal/hyphenation hyphenates words with.
//
// It reads the pattern lists and exception lists of hyph-utf8 (repository
// hyphenation/tex-hyphen, hyph-utf8/tex/generic/hyph-utf8/patterns/txt)
// kept unmodified under the package's patterns directory, refuses a file
// whose SHA-256 differs from the digest it pins, and writes each
// language's patterns as the trie the package reads in place, one file a
// language under packed, and sources_gen.go, which records the upstream
// commit and the digests.
//
// The languages and their minimums, the letters a line keeps before and
// after a hyphen, come from the headers of the hyph-utf8 TeX sources
// (hyph-<code>.tex, "hyphenmins: typesetting"). Each file's licence and
// copyright notice is in LICENSE-hyph-utf8 beside the package.
//
// Usage:
//
//	go run ./cmd/gen-hyphenation -dir pkg/internal/hyphenation
//	go generate ./pkg/internal/hyphenation/...
package main
