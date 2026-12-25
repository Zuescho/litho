package writer

import (
	"context"
	"maps"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// ObjAllocator assigns object numbers for new and modified objects and
// maintains a registry of pending objects to be written.
type ObjAllocator struct {
	nextObjNum int
	// skip holds the numbers [ObjAllocator.Alloc] passes over, set by
	// [ObjAllocator.SkipUndefinedReferences] at the first Alloc. Restore
	// leaves it.
	skip *document.UndefinedReferences
	// skipFrom computes skip; nil once it ran or when none was given.
	skipFrom func() *document.UndefinedReferences
	pending  map[int]ast.PdfObject
	// writes counts the objects queued, see [ObjAllocator.Writes].
	writes int
	// keptCopyBytes counts the data of the streams [Copier] copied into the
	// allocator whose loaders keep what they read (see [Copier.copyLoader]).
	keptCopyBytes int64
	// deflate compresses the object streams of the pending objects and the
	// cross-reference stream of the file written from them: the passes run one
	// after the other, and each would otherwise build a compressor.
	deflate Deflater
}

// NewObjAllocator creates an allocator whose next object number starts after
// the highest existing object number in the document. An allocator that adds
// objects to a document's own numbering takes maxExisting from the document's
// HighestObjectNumber, which counts the objects the file's bytes define and its
// cross-reference table leaves out. A new document starts from 0.
func NewObjAllocator(maxExisting int) *ObjAllocator {
	return &ObjAllocator{
		nextObjNum: maxExisting + 1,
		pending:    make(map[int]ast.PdfObject),
	}
}

// Alloc reserves a new object number and registers the object.
func (a *ObjAllocator) Alloc(obj ast.PdfObject) ast.PdfIndirectRef {
	num := a.freeNumber()
	a.nextObjNum = num + 1
	a.pending[num] = obj
	a.writes++
	return ast.PdfIndirectRef{ObjectNum: num, GenNum: 0}
}

// freeNumber returns the number the next [ObjAllocator.Alloc] hands out
// without taking it: the next number, moved past those the skip set names.
// The first call computes the set.
func (a *ObjAllocator) freeNumber() int {
	if a.skipFrom != nil {
		a.skip = a.skipFrom()
		a.skipFrom = nil
	}
	return a.skip.Next(a.nextObjNum)
}

// NewDocumentAllocator creates an allocator that adds objects to doc's own
// numbering: it starts after [document.Document.HighestObjectNumber] and
// skips the numbers a reference to an undefined object names (see
// [ObjAllocator.SkipUndefinedReferences]). Replacing objects at their own
// numbers walks nothing. The caller checks ctx.Err() after allocating, as
// after HighestObjectNumber.
func NewDocumentAllocator(ctx context.Context, doc *document.Document) *ObjAllocator {
	a := NewObjAllocator(doc.HighestObjectNumber(ctx))
	a.SkipUndefinedReferences(ctx, doc)
	return a
}

// AllocAt registers an object at a specific number. Use this to replace
// an existing object in an incremental update. Reports whether the number was
// usable: object 0 and negative numbers are refused.
//
// Per ISO 32000-1, 7.5.4, entry zero of a cross-reference table is always the
// head of the free list and carries generation 65535, so no object may live
// there. A page inlined in a /Kids array has no indirect reference and resolves
// with object number 0, and writing it back at that number emitted a "0 0 obj"
// body plus an in-use entry for object 0. Every reader ignores it, so the
// mutation vanished silently and the file's xref became invalid; the caller
// learns here instead.
//
// # Corpus evidence
//
//   - pdfjs issue9540.pdf: inlines a page in a /Kids array, so the page
//     resolves with object number 0.
func (a *ObjAllocator) AllocAt(objNum int, obj ast.PdfObject) bool {
	if objNum <= 0 {
		return false
	}
	a.pending[objNum] = obj
	a.writes++
	if objNum >= a.nextObjNum {
		a.nextObjNum = objNum + 1
	}
	return true
}

// Reserve raises the next object number past maxExisting, so [ObjAllocator.Alloc]
// never hands out a number up to it. It never lowers the next number, so the
// objects already queued keep theirs. A caller whose view of the highest
// object number the file uses grew after it created the allocator, as when the
// raw-byte augmentation of the cross-reference index found objects the table
// leaves out, calls it before allocating.
func (a *ObjAllocator) Reserve(maxExisting int) {
	if maxExisting >= a.nextObjNum {
		a.nextObjNum = maxExisting + 1
	}
}

// SkipUndefinedReferences makes [ObjAllocator.Alloc] pass over the numbers
// above doc's highest object that a reference names
// ([document.Document.UndefinedReferences]): such a reference reads as null
// (ISO 32000-1, 7.3.10), and an object written at its number would become what
// it names. New objects stay dense otherwise, so a file naming one stray high
// number does not push them past it. The walk runs at the first number handed
// out, once; an allocator that only replaces objects at their own numbers
// never runs it. The skip holds after a [ObjAllocator.Restore] too. The
// allocator keeps ctx for the walk, so it must not outlive the call ctx came
// with.
func (a *ObjAllocator) SkipUndefinedReferences(ctx context.Context, doc *document.Document) {
	a.skipFrom = func() *document.UndefinedReferences { return doc.UndefinedReferences(ctx) }
}

// Pending returns all registered objects as a map from object number to object.
func (a *ObjAllocator) Pending() map[int]ast.PdfObject {
	return a.pending
}

// NextObjNum returns one above the highest number handed out or registered,
// the /Size value for the xref table. The next [ObjAllocator.Alloc] may hand
// out a higher number, past those [ObjAllocator.SkipUndefinedReferences]
// names.
func (a *ObjAllocator) NextObjNum() int {
	return a.nextObjNum
}

// Writes counts the objects [ObjAllocator.Alloc] and [ObjAllocator.AllocAt]
// have queued, a replacement of a pending object included, so a caller that
// seeded the allocator with an earlier stage's objects can tell whether its own
// pass queued anything: the pending map holds both alike. [ObjAllocator.Restore]
// puts the count back with the rest of the state.
func (a *ObjAllocator) Writes() int {
	return a.writes
}

// Snapshot is an opaque point-in-time state of an [ObjAllocator]. Pass it to
// [ObjAllocator.Restore] to undo allocations queued after the snapshot.
// Snapshot values are immutable and safe for concurrent reads.
type Snapshot struct {
	pending    map[int]ast.PdfObject
	nextObjNum int
	writes     int
}

// Snapshot captures the allocator's current state so a caller can roll back
// later edits. The returned value is independent of subsequent Alloc/AllocAt
// calls. Values are captured by reference: for Restore to be lossless,
// callers must replace pending entries via [ObjAllocator.AllocAt] rather
// than mutating AST objects in place. The in-tree fixers all construct
// fresh replacements, so a shallow map copy is sufficient today.
func (a *ObjAllocator) Snapshot() Snapshot {
	pending := make(map[int]ast.PdfObject, len(a.pending))
	maps.Copy(pending, a.pending)
	return Snapshot{pending: pending, nextObjNum: a.nextObjNum, writes: a.writes}
}

// Restore reverts the allocator to the state captured by snap. Any objects
// allocated since the snapshot are discarded. Restore mutates the pending
// map in place so callers that captured the map reference prior to the
// snapshot continue to see a coherent view.
func (a *ObjAllocator) Restore(snap Snapshot) {
	for k := range a.pending {
		delete(a.pending, k)
	}
	maps.Copy(a.pending, snap.pending)
	a.nextObjNum = snap.nextObjNum
	a.writes = snap.writes
}
