package fieldname

// MaxTreeDepth is the deepest level of a field tree the walks that list the
// form, list its signatures or search it for a field read: the root fields
// of /Fields sit at depth 0, so a tree holds MaxTreeDepth+1 levels, and a
// widget's /Parent chain is climbed MaxTreeDepth hops, MaxTreeDepth+1 nodes.
// One value for all of them, so a field the listing shows is a field a search
// finds. A field past it fails a listing or a search with [ErrFormTooLarge].
// It is an anti-DoS guard, not spec-mandated: ISO 32000-1, 12.7.3 sets no
// depth on a field tree, and the descents recurse once a level. The stack
// that recursion takes at this depth is small; what the bound stops is a
// chain nested without end, whose recursion no recover() would catch.
//
// # Corpus evidence
//
//   - probe, pdf: SetFormField searching a chain of 64 nested fields, and the
//     same chain over 9,000 kids at depth 64, and FormFields listing both,
//     grow the goroutine stacks by at most 64 KiB (sampled each millisecond),
//     in 2 to 180 ms.
const MaxTreeDepth = 64
