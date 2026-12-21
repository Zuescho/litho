package document

import (
	"context"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// maxKeptUndefinedReferences caps how many of the numbers
// [Document.UndefinedReferences] gathers it keeps. This is an anti-DoS guard,
// not a spec limit: a hostile file can name millions of distinct undefined
// numbers, and the set keeps the lowest ones only, 8 bytes each, so 8 KB at
// most. An edit numbers its new objects from the bottom of the set, and a
// file past the cap still gets valid numbers (see [UndefinedReferences.Next]),
// so 1024 leaves room for a thousand stray references where real files name a
// handful.
//
// # Corpus evidence
//
//   - All of litho/pdf, pdfjs, pdfcpu, pdf20 and facturx: 5 of 1,838 files
//     name undefined objects above their highest, at most 8 distinct numbers
//     (pdfjs pypdf2332.pdf).
const maxKeptUndefinedReferences = 1024

// UndefinedReferences is the set of object numbers above a document's
// [Document.HighestObjectNumber] that a reference names: numbers the file
// does not define, which a reader resolves as the null object (ISO 32000-1,
// 7.3.10). An object a writer adds at such a number becomes what the
// reference names, so new objects skip them. A nil set is empty.
//
// It keeps the lowest [maxKeptUndefinedReferences] numbers, and the highest
// number named, for a set that had more.
//
// Values are never modified once built and are safe for concurrent reads.
type UndefinedReferences struct {
	// low holds the lowest numbers named, ascending, without repeats.
	low []int
	// cut records that some number named above the last of low was left out.
	cut bool
	// highest is the highest number named, kept or not.
	highest int
}

// Next returns the smallest number at or above n that no reference names, or,
// when the set left numbers out and that number passes the last one it kept,
// one above the highest number any reference names. The invariant: for any n
// above the document's highest object number, Next(n) is a number the file
// neither defines nor names, and no number between n and Next(n) is skipped
// but one the file names, unless the set left numbers out. An allocator that
// hands out Next(next) and continues from one above it so numbers its objects
// densely, around the named ones.
func (u *UndefinedReferences) Next(n int) int {
	if u == nil || len(u.low) == 0 {
		return n
	}
	i, _ := slices.BinarySearch(u.low, n)
	for i < len(u.low) && u.low[i] == n {
		n++
		i++
	}
	if u.cut && n > u.low[len(u.low)-1] && n <= u.highest {
		n = u.highest + 1
	}
	return n
}

// add records that a reference names n, keeping the lowest
// [maxKeptUndefinedReferences] distinct numbers.
func (u *UndefinedReferences) add(n int) {
	u.highest = max(u.highest, n)
	i, found := slices.BinarySearch(u.low, n)
	if found {
		return
	}
	if len(u.low) == maxKeptUndefinedReferences {
		u.cut = true
		if i == len(u.low) {
			return
		}
		u.low = u.low[:len(u.low)-1]
	}
	u.low = slices.Insert(u.low, i, n)
}

// UndefinedReferences returns the numbers above
// [Document.HighestObjectNumber] that a reference in the document names. A
// writer that adds objects to the document's own numbering takes each new
// number through [UndefinedReferences.Next], so the stray reference keeps
// reading as null and the new objects stay dense: a file naming 9999 over 36
// objects gets its new objects at 37 and up, not past 9999, which a reader
// that bounds object numbers by the file's length (qpdf) ignores.
//
// The walk parses every object the cross-reference index lists, the trailer
// and the promoted page-tree nodes, and decodes no stream data but that of the
// object streams it reads objects from. A reference past the bound the index
// keeps object numbers to is left out: nothing allocates there. The answer is
// cached once a walk runs to the end; a walk ctx stops short answers what it
// read, and the caller checks ctx.Err() before it numbers an object from it,
// as for HighestObjectNumber.
//
// # Corpus evidence
//
//   - pdfjs pr4606.pdf: /Info names objects 52 to 58 over a highest object
//     of 51; an attachment took 52 to 55.
//   - litho/pdf resinherit_2b.pdf: page 3 names /Resources 9999 0 R over 36
//     objects. A stamp numbered above every reference wrote objects 10000 and
//     up, which qpdf ignores in a 5 KB file and then reads the stamped pages'
//     /Contents as null.
func (d *Document) UndefinedReferences(ctx context.Context) *UndefinedReferences {
	if cached := d.undefinedRefs.Load(); cached != nil {
		return cached
	}
	highest := d.HighestObjectNumber(ctx)
	set := &UndefinedReferences{}
	var stack []ast.PdfObject
	note := func(obj ast.PdfObject) {
		stack = append(stack[:0], obj)
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch v := cur.(type) {
			case ast.PdfIndirectRef:
				if v.ObjectNum > highest && d.objectNumberFits(v.ObjectNum) {
					set.add(v.ObjectNum)
				}
			case ast.PdfArray:
				stack = append(stack, v...)
			case ast.PdfDict:
				for _, value := range v {
					stack = append(stack, value)
				}
			case ast.PdfStream:
				for _, value := range v.Dict {
					stack = append(stack, value)
				}
			}
		}
	}
	note(d.Index.Trailer)
	for _, obj := range d.PromotedObjects() {
		note(obj)
	}
	for objNum, entry := range d.XRefEntries() {
		if ctx.Err() != nil {
			return set
		}
		if entry.Free {
			continue
		}
		obj, err := d.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: objNum})
		if err != nil {
			continue
		}
		note(obj)
	}
	if ctx.Err() == nil {
		d.undefinedRefs.Store(set)
	}
	return set
}
