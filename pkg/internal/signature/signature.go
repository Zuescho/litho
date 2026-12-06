package signature

import (
	"context"
	"crypto"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// maxFieldTreeDepth bounds the walk over a form field's /Kids. It is an
// anti-DoS guard, not spec-mandated: ISO 32000-1, 12.7.3 describes a field
// hierarchy only a few levels deep, and a crafted file whose /Kids points back
// at an ancestor would otherwise recurse until the stack is exhausted. A field
// below it fails [ExtractSignatures] with [fieldname.ErrFormTooLarge]. It is
// [fieldname.MaxTreeDepth], the depth the listing of the form reads.
const maxFieldTreeDepth = fieldname.MaxTreeDepth

// ExtractSignatures locates signature fields, extracts the PKCS#7 payload,
// and computes the document hash based on the ByteRange.
//
// Fields are found in two places. The interactive form's /Fields array holds
// them for a conforming document (ISO 32000-1, 12.7.2), and the pages hold the
// widget annotations that present them (12.5.6.19). A producer that signs a
// document without registering the field in /AcroForm leaves the signature
// reachable only from the page, so both are walked.
//
// A form the walk cannot read whole, a field tree deeper than
// [maxFieldTreeDepth] or names past the bound on the text a listing of the
// form makes ([fieldname.Text]), returns [fieldname.ErrFormTooLarge] and no
// signature, rather than a list that would miss the signatures past it.
func ExtractSignatures(ctx context.Context, doc *document.Document) ([]models.Signature, error) {
	return extractSignatures(ctx, doc, sigWalkMode{hash: true, names: true})
}

// ExtractSignatureValues returns the signatures [ExtractSignatures] finds, in
// its order, without their field names and digests. It builds no name, so it
// reads a form of any size and never returns [fieldname.ErrFormTooLarge]; a
// field below [maxFieldTreeDepth] is not read.
func ExtractSignatureValues(ctx context.Context, doc *document.Document) ([]models.Signature, error) {
	return extractSignatures(ctx, doc, sigWalkMode{})
}

// HasSignatures reports whether the document carries a signature: a signature
// field with a value, found where [ExtractSignatures] looks, so it answers yes
// when ExtractSignatures returns a signature. An empty signature field does
// not count. It stops at the first signature, builds no field name and skips
// the digest of the signed bytes, which costs a read of the whole file per
// signature, so it answers yes for a form too large for ExtractSignatures
// too. A form whose field tree goes deeper than [maxFieldTreeDepth], in which
// it finds no signature above that depth, returns [fieldname.ErrFormTooLarge]:
// a signature may lie below, and "no" cannot be stated.
func HasSignatures(ctx context.Context, doc *document.Document) (bool, error) {
	signatures, err := extractSignatures(ctx, doc, sigWalkMode{first: true})
	return len(signatures) > 0, err
}

// sigWalkMode says what a walk of the signatures makes: the digest of each
// signature's byte range with hash, the field names with names, and with
// first the first signature alone.
type sigWalkMode struct {
	hash, names, first bool
}

// extractSignatures is [ExtractSignatures] under mode.
func extractSignatures(ctx context.Context, doc *document.Document, mode sigWalkMode) ([]models.Signature, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, err
	}

	var signatures []models.Signature
	seen := make(map[int]bool)
	walk := newSigWalk(ctx, doc, &signatures, mode)

	if acroFormObj, ok := catalog.Dict["AcroForm"]; ok {
		acroFormDict, err := document.ResolveDict(ctx, doc, acroFormObj)
		if err != nil {
			return nil, err
		}
		if acroFormDict != nil {
			if fieldsObj, ok := acroFormDict["Fields"]; ok {
				fieldsArr, err := document.ResolveArray(ctx, doc, fieldsObj)
				if err != nil {
					return nil, err
				}
				if fieldsArr != nil {
					markSignatureValues(ctx, doc, fieldsArr, seen, 0)
					walk.fields(fieldsArr)
				}
			}
		}
	}

	if !walk.stopped() {
		appendAnnotationSignatures(ctx, doc, catalog, seen, walk)
	}
	if walk.err != nil {
		return nil, walk.err
	}
	if mode.first && len(signatures) == 0 && walk.cut {
		return nil, fmt.Errorf("%w: its field tree goes deeper than %d levels", fieldname.ErrFormTooLarge, maxFieldTreeDepth+1)
	}
	return signatures, nil
}

// markSignatureValues records the object number of every /V signature
// dictionary reachable from fields, so the page walk can tell an unregistered
// signature from one it has already reported.
func markSignatureValues(ctx context.Context, doc *document.Document, fields ast.PdfArray, seen map[int]bool, depth int) {
	markSignatureValuesAt(ctx, doc, fields, seen, make(map[int]bool), depth)
}

// markSignatureValuesAt is [markSignatureValues] carrying the fields already
// walked.
//
// visited is not seen. seen records the object number of each /V signature
// dictionary so the later page walk can tell an unreported signature from one
// already described; visited records the FIELDS this descent has entered, and
// the /Kids arrays written as objects of their own, so a /Kids array naming the
// same field twice, or reached again from the direct fields it holds, is walked
// once ([document.VisitedBefore]). Without it the bound caps nothing, because
// the walk fans out: a field whose /Kids names the same kid twice costs
// 2^depth.
func markSignatureValuesAt(ctx context.Context, doc *document.Document, fields ast.PdfArray, seen, visited map[int]bool, depth int) {
	if depth > maxFieldTreeDepth {
		return
	}
	for _, fieldObj := range fields {
		if ctx.Err() != nil {
			return
		}
		if ref, ok := fieldObj.(ast.PdfIndirectRef); ok {
			if visited[ref.ObjectNum] {
				continue
			}
			visited[ref.ObjectNum] = true
		}
		fieldDict, err := document.ResolveDict(ctx, doc, fieldObj)
		if err != nil || fieldDict == nil {
			continue
		}
		if ref, ok := fieldDict["V"].(ast.PdfIndirectRef); ok {
			seen[ref.ObjectNum] = true
		}
		if kidsObj, ok := fieldDict["Kids"]; ok && !document.VisitedBefore(kidsObj, visited) {
			kidsArr, err := document.ResolveArray(ctx, doc, kidsObj)
			if err == nil && kidsArr != nil {
				markSignatureValuesAt(ctx, doc, kidsArr, seen, visited, depth+1)
			}
		}
	}
}

// appendAnnotationSignatures reports the signature fields a page carries that
// the interactive form does not list. The annotations are handed to the same
// field walker, so a signature found this way is described exactly as a
// registered one would be.
func appendAnnotationSignatures(
	ctx context.Context,
	doc *document.Document,
	catalog *document.Catalog,
	seen map[int]bool,
	walk *sigWalk,
) {
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		doc.Logger.Debug("resolving pages for signature annotations", slog.Any("err", err))
		return
	}

	var unregistered ast.PdfArray
	for _, page := range pages {
		if ctx.Err() != nil {
			return
		}
		annotsObj, ok := page.Dict["Annots"]
		if !ok {
			continue
		}
		annotsArr, err := document.ResolveArray(ctx, doc, annotsObj)
		if err != nil {
			doc.Logger.Debug("resolving /Annots for signatures", slog.Any("err", err))
			continue
		}
		for _, annotObj := range annotsArr {
			annotDict, err := document.ResolveDict(ctx, doc, annotObj)
			if err != nil || annotDict == nil {
				continue
			}
			ftName, err := document.ResolveName(ctx, doc, annotDict["FT"])
			if err != nil || ftName != "Sig" {
				continue
			}
			ref, ok := annotDict["V"].(ast.PdfIndirectRef)
			if !ok || seen[ref.ObjectNum] {
				continue
			}
			seen[ref.ObjectNum] = true
			unregistered = append(unregistered, annotObj)
		}
	}

	if len(unregistered) > 0 {
		walk.fields(unregistered)
	}
}

// newSigWalk returns the walk that appends to sigs the signatures of a
// document's fields under mode. Its walks share one bound on the names they
// list.
func newSigWalk(ctx context.Context, doc *document.Document, sigs *[]models.Signature, mode sigWalkMode) *sigWalk {
	w := &sigWalk{
		ctx: ctx, doc: doc, sigs: sigs, hash: mode.hash, first: mode.first,
		values: make(map[int]models.Signature), digests: make(map[digestKey]string),
	}
	if mode.names {
		w.names, w.text = fieldname.NewPartials(ctx, doc), fieldname.NewText(doc)
	}
	return w
}

// stopped reports whether the walk lists no more signatures: it failed, or it
// wanted the first and has it.
func (w *sigWalk) stopped() bool {
	return w.err != nil || (w.first && len(*w.sigs) > 0)
}

// fields walks the root fields fields, each field once.
func (w *sigWalk) fields(fields ast.PdfArray) {
	w.visited = make(map[int]bool)
	w.walk(fields, nil, 0)
}

// sigWalk carries the state of the walks [ExtractSignatures] makes of a
// document's fields.
type sigWalk struct {
	ctx  context.Context
	doc  *document.Document
	sigs *[]models.Signature
	// hash and first are those of the walk's [sigWalkMode].
	hash, first bool
	// names decodes the partial names, and text bounds the fully qualified
	// names the signatures list (see [sigWalk.walk]); both are nil for a
	// walk that lists no name.
	names *fieldname.Partials
	text  *fieldname.Text
	// visited holds the fields and /Kids arrays walked (see
	// [sigWalk.walk]), values the signature read from each signature
	// dictionary written as an object of its own, and digests the
	// DocumentHash of each byte range and digest algorithm.
	visited map[int]bool
	values  map[int]models.Signature
	digests map[digestKey]string
	// piece is the buffer [sigWalk.digest] reads the file through.
	piece []byte
	// err is set once a walk that lists names meets a field past its bounds:
	// it lists no more signatures, and the call returns err alone.
	err error
	// cut is set once a walk passes over a field below [maxFieldTreeDepth].
	cut bool
}

// digestKey is a byte range a DocumentHash covers and the digest algorithm
// that hashes it.
type digestKey struct {
	byteRange [4]int64
	digest    crypto.Hash
}

// walk walks fields under the field whose fully qualified name stands at
// parent, appending each signed signature field's signature.
//
// visited keeps a field tree that names the same field twice from reporting its
// signature twice. It holds the /Kids arrays written as objects of their own as
// well ([document.VisitedBefore]): the direct fields such an array holds can
// each name it again, and walked anew wherever it is reached it would report
// their signatures again and fan out 2^depth. Nothing downstream removes the duplicate: this appends
// straight into sigs, and [ExtractSignatures] hands that slice to the caller as
// it stands, so the doubled entry reaches Reader.ExtractSignatures. The depth
// bound cannot stand in for it either, since the walk fans out over /Kids and a
// repeated kid costs 2^depth (ISO 32000-1, 12.7.3 puts no depth on a field
// tree, so the bound is an anti-DoS guard, not a spec limit).
//
// The walk builds the fully qualified name of a signed field alone, and counts
// the names it lists against the bound the listing of the form keeps
// ([limits.MaxFormTextBytes]): a kid's name repeats its parent's, so a long
// name over many kids made bytes of its length at every kid. A walk that
// lists names fails with [fieldname.ErrFormTooLarge] past that bound or below
// [maxFieldTreeDepth], since its list would miss the signatures there; one
// that lists none skips the fields below the depth. A signature dictionary
// several fields name is read, and its byte range hashed, once.
func (w *sigWalk) walk(fields ast.PdfArray, parent *fieldname.Path, depth int) {
	ctx, doc := w.ctx, w.doc
	for _, fieldObj := range fields {
		if ctx.Err() != nil || w.stopped() {
			return
		}
		if ref, ok := fieldObj.(ast.PdfIndirectRef); ok {
			if w.visited[ref.ObjectNum] {
				continue
			}
			w.visited[ref.ObjectNum] = true
		}
		if depth > maxFieldTreeDepth {
			if w.names != nil {
				w.err = fmt.Errorf("%w: its field tree goes deeper than %d levels", fieldname.ErrFormTooLarge, maxFieldTreeDepth+1)
			}
			w.cut = true
			return
		}
		fieldDict, err := document.ResolveDict(ctx, doc, fieldObj)
		if err != nil {
			continue
		}

		if fieldDict == nil {
			continue
		}

		if tObj, ok := fieldDict["T"]; ok {
			if _, err := document.ResolveString(ctx, doc, tObj); err != nil {
				doc.Logger.Debug("resolving signature field name", slog.Any("err", err))
			}
		}
		var fullName *fieldname.Path
		if w.names != nil {
			fullName = parent.Child(w.names.Of(fieldObj, fieldDict))
		}

		// Field Type (/FT)
		if ftObj, ok := fieldDict["FT"]; ok {
			ftName, err := document.ResolveName(ctx, doc, ftObj)
			if err != nil {
				doc.Logger.Debug("resolving field type", slog.Any("err", err))
			}
			if ftName == "Sig" {
				if vObj, ok := fieldDict["V"]; ok {
					if sig, ok := w.value(vObj); ok {
						if w.names != nil {
							name, fits := w.text.Name(fullName)
							if !fits {
								w.err = fmt.Errorf("%w: the names of its signature fields pass %d bytes", fieldname.ErrFormTooLarge, limits.MaxFormTextBytes(doc.Limits()))
								return
							}
							sig.FieldName = name
						}
						*w.sigs = append(*w.sigs, sig)
					}
				}
			}
		}

		// Traverse Kids
		if kidsObj, ok := fieldDict["Kids"]; ok && !document.VisitedBefore(kidsObj, w.visited) {
			kidsArr, err := document.ResolveArray(ctx, doc, kidsObj)
			if err != nil {
				doc.Logger.Debug("resolving signature field kids", slog.Any("err", err))
			}
			if kidsArr != nil {
				w.walk(kidsArr, fullName, depth+1)
			}
		}
	}
}

// value returns the signature the signature dictionary vObj holds, without
// its field name, and false when vObj is no dictionary. One written as an
// object of its own is read once.
func (w *sigWalk) value(vObj ast.PdfObject) (models.Signature, bool) {
	ref, isRef := vObj.(ast.PdfIndirectRef)
	if isRef {
		if sig, done := w.values[ref.ObjectNum]; done {
			return sig, true
		}
	}
	ctx, doc := w.ctx, w.doc
	vDict, err := document.ResolveDict(ctx, doc, vObj)
	if err != nil {
		doc.Logger.Debug("resolving signature value dict", slog.Any("err", err))
	}
	if vDict == nil {
		return models.Signature{}, false
	}
	var sig models.Signature

	// ByteRange
	if brObj, ok := vDict["ByteRange"]; ok {
		brArr, err := document.ResolveArray(ctx, doc, brObj)
		if err != nil {
			doc.Logger.Debug("resolving signature byte range", slog.Any("err", err))
		}
		if len(brArr) == 4 {
			for i := range 4 {
				if num, ok := brArr[i].(ast.PdfInt); ok {
					sig.ByteRange[i] = int64(num)
				}
			}
		}
	}

	// Contents (Hex string PKCS#7)
	if cObj, ok := vDict["Contents"]; ok {
		cStr, err := document.ResolveString(ctx, doc, cObj)
		if err != nil {
			doc.Logger.Debug("resolving signature contents", slog.Any("err", err))
		}
		if cStr != "" {
			sig.Contents = string(cStr)
		}
	}

	// /M signing time
	if mObj, ok := vDict["M"]; ok {
		mStr, err := document.ResolveString(ctx, doc, mObj)
		if err != nil {
			doc.Logger.Debug("resolving signature signing time", slog.Any("err", err))
		}
		if mStr != "" {
			sig.SigningTime = document.DecodePdfString(mStr)
		}
	}

	if sf, err := document.ResolveName(ctx, doc, vDict["SubFilter"]); err == nil {
		sig.SubFilter = string(sf)
	}

	// Extract MDP policy from /Reference array.
	sig.MDPPolicy = extractMDPPolicy(ctx, doc, vDict)

	// Calculate hash of the physical bytes defined by ByteRange
	if w.hash && sig.ByteRange[1] > 0 && sig.ByteRange[3] > 0 &&
		byteRangeReadable(sig.ByteRange, doc.FileSize()) {
		// Use the digest algorithm the signature actually declares rather
		// than assuming SHA-256, so DocumentHash is meaningful for
		// SHA-384/512 (and legacy) signatures.
		sig.DocumentHash = w.digest(digestKey{byteRange: sig.ByteRange, digest: cmsDigestHash([]byte(sig.Contents))})
	}

	if isRef {
		w.values[ref.ObjectNum] = sig
	}
	return sig, true
}

// digest returns the hex digest of the bytes key's byte range names, read
// from the file in pieces of [digestPiece] bytes, and "" when the file cannot
// be read. A byte range and algorithm several signatures share is hashed once.
func (w *sigWalk) digest(key digestKey) string {
	if sum, done := w.digests[key]; done {
		return sum
	}
	h := key.digest.New()
	if need := min(digestPiece, max(key.byteRange[1], key.byteRange[3])); int64(len(w.piece)) < need {
		w.piece = make([]byte, need)
	}
	sum := ""
	if w.hashRange(h, w.piece, key.byteRange[0], key.byteRange[1]) && w.hashRange(h, w.piece, key.byteRange[2], key.byteRange[3]) {
		sum = hex.EncodeToString(h.Sum(nil))
	}
	w.digests[key] = sum
	return sum
}

// digestPiece is the most bytes [sigWalk.digest] reads at once. Memory guard,
// not spec-mandated: a byte range covers the whole file but the signature, so
// read whole it held the file once more per signature.
const digestPiece = 1 << 20

// hashRange writes into h the length bytes of the file at offset, read through
// buf, and reports whether they read. A piece the file holds fewer bytes of
// than asked is hashed with zeros after them, as the file reader hands it.
func (w *sigWalk) hashRange(h hash.Hash, buf []byte, offset, length int64) bool {
	for length > 0 {
		if w.ctx.Err() != nil {
			return false
		}
		piece := buf[:min(int64(len(buf)), length)]
		clear(piece)
		if _, err := w.doc.RawReader().ReadAt(piece, offset); err != nil && err != io.EOF {
			return false
		}
		h.Write(piece)
		offset += int64(len(piece))
		length -= int64(len(piece))
	}
	return true
}

// byteRangeReadable reports whether a signature's /ByteRange names bytes this
// file actually contains.
//
// ISO 32000-1, 12.8.1 defines /ByteRange as pairs of offsets and lengths into
// the file itself, so a pair naming more bytes than the file holds describes
// nothing readable. The four values are taken verbatim from the signature
// dictionary, and each length then sizes a make([]byte, n) inside
// [document.Document.ReadFileBytes]. Measured before this bound existed: a
// 609-byte file declaring /ByteRange [0 200000000 0 1] allocated 190 MB and
// returned no error, and both halves allocate, so naming the pair twice doubles
// it. The file size is the natural bound, not an arbitrary cap. Requiring each
// pair to fit also keeps offset+length from overflowing int64 in callers that
// add the two.
func byteRangeReadable(br [4]int64, size int64) bool {
	return byteRangePairReadable(br[0], br[1], size) &&
		byteRangePairReadable(br[2], br[3], size)
}

// byteRangePairReadable reports whether one offset and length pair lies inside
// a file of the given size. Testing the offset against the size before
// subtracting keeps size-offset from going negative, and refusing a negative
// length means no pair a caller adds can overflow int64.
func byteRangePairReadable(offset, length, size int64) bool {
	return offset >= 0 && length >= 0 && offset <= size && length <= size-offset
}
