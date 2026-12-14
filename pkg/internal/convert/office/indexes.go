package office

// MaxIndexEntries caps the entries the updated tables of contents and
// indexes of a text document hold, all of them together, and the
// paragraphs recorded as their sources. Anti-DoS guard, not
// spec-mandated: a long book's table of contents of three levels holds a
// few thousand entries, and every entry is a paragraph the layout sets
// once more.
const MaxIndexEntries = 10_000
