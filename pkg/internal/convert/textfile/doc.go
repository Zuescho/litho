// Package textfile reads the character encoding of a text file that names
// none, a CSV or a plain text file, and gives its text as UTF-8.
//
// The encoding is the first of these that applies:
//
//  1. The one a byte order mark names: UTF-8, UTF-16 little-endian or
//     UTF-16 big-endian. The mark is dropped.
//  2. UTF-8, when the whole text is valid UTF-8.
//  3. The Windows code page of the locale's language ([pageOf]), when it is
//     another than 1252 and, for a code page of several bytes a character,
//     when the whole text is valid in it.
//  4. Windows-1252, reported in a warning: nothing in the file says so.
//
// A byte the encoding does not define reads as U+FFFD. The whole text decides,
// not its first bytes: a file whose only accent lies on its last line reads
// right.
package textfile
