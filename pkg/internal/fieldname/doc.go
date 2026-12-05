// Package fieldname follows the fully qualified names of an interactive
// form's fields (ISO 32000-1, 12.7.3.2) through the walks of its field tree
// without building them.
//
// A field's fully qualified name repeats its parent's at every kid, so a
// parent of a long name over many kids holds, in names, many times the bytes
// the file holds, and a walk that built each name spent that memory or that
// allocation. A walk that compares names with targets follows them as it
// descends ([Targets], [Cursor]); a walk whose result names fields keeps each
// field's place ([Path]) and builds only the names its result holds, within
// the bound the listing of the form keeps on its text ([Text],
// limits.MaxFormTextBytes). [Partials] decodes each partial name a walk
// reads once, however many fields name the same string object.
package fieldname
