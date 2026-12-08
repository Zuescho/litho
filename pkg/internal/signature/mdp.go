package signature

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// extractMDPPolicy reads the /Reference array from a signature dictionary and
// returns the DocMDP or FieldMDP /P (permissions) value. Returns 0 if no MDP
// transform is specified.
func extractMDPPolicy(ctx context.Context, doc *document.Document, sigDict ast.PdfDict) int {
	refObj, ok := sigDict["Reference"]
	if !ok {
		return 0
	}

	refArr, err := document.ResolveArray(ctx, doc, refObj)
	if err != nil {
		return 0
	}

	if refArr == nil {
		return 0
	}

	for _, item := range refArr {
		itemDict, err := document.ResolveDict(ctx, doc, item)
		if err != nil {
			continue
		}
		if itemDict == nil {
			continue
		}

		tmObj, ok := itemDict["TransformMethod"]
		if !ok {
			continue
		}
		tmName, err := document.ResolveName(ctx, doc, tmObj)
		if err != nil {
			continue
		}
		if tmName == "" {
			continue
		}

		if tmName != "DocMDP" && tmName != "FieldMDP" {
			continue
		}

		// Extract /TransformParams -> /P.
		tpObj, ok := itemDict["TransformParams"]
		if !ok {
			continue
		}
		tpDict, err := document.ResolveDict(ctx, doc, tpObj)
		if err != nil {
			continue
		}
		if tpDict == nil {
			continue
		}

		// ISO 32000-1, 12.8.2.2, Table 254 gives P the values 1 to 3 and a
		// default of 2. Table 256 gives the FieldMDP transform parameters no
		// P entry, so only DocMDP falls back to the default. A FieldMDP /P is
		// still read when a producer writes one.
		if pObj, ok := tpDict["P"]; ok {
			if p, ok := mdpPermission(ctx, doc, pObj); ok {
				return p
			}
		}

		if tmName == "DocMDP" {
			return 2
		}
	}

	return 0
}

// mdpPermission reads a transform's /P entry as one of the three DocMDP access
// permissions, and reports false when it names none of them.
//
// ISO 32000-1, 12.8.2.2, Table 254 types P as a number, so a real whose value
// is exactly 1, 2 or 3 names that permission as the integer does: /P 1.0 is
// P=1. The table defines no other value and says nothing of one, so a value
// outside {1, 2, 3}, a fraction such as 2.5, or a non-number reports false and
// the caller reads it as an absent P, which for DocMDP is the table's default
// of 2.
func mdpPermission(ctx context.Context, doc *document.Document, obj ast.PdfObject) (int, bool) {
	resolved, err := document.ResolveObject(ctx, doc, obj)
	if err != nil {
		// An unresolvable /P names no permission, and Table 254 gives an
		// absent P its default, so the caller applies it.
		doc.Logger.Debug("resolving MDP transform /P", slog.Any("err", err))
		return 0, false
	}
	v, ok := document.Number(resolved)
	if !ok {
		return 0, false
	}
	switch v {
	case 1:
		return 1, true
	case 2:
		return 2, true
	case 3:
		return 3, true
	}
	return 0, false
}

// evaluateMDP checks whether the document was modified after the signature was
// applied and whether those modifications comply with the MDP policy. updates
// reads what was appended after the signed bytes, shared by the signatures of
// one verification.
func evaluateMDP(ctx context.Context, doc *document.Document, sig models.Signature, updates *appendedUpdates, result *models.SignatureValidation) {
	if sig.MDPPolicy == 0 {
		return
	}

	result.MDPPolicy = sig.MDPPolicy

	fileSize := doc.FileSize()

	// A /ByteRange naming bytes the file does not contain describes no signed
	// revision. Adding such a pair can also overflow int64 into a negative
	// signedEnd, which passes the comparison below and then reads the whole
	// file as appended data.
	if !byteRangeReadable(sig.ByteRange, fileSize) {
		result.MDPInfo = "signature /ByteRange does not describe bytes this file contains"
		result.MDPUnchecked = result.MDPInfo
		return
	}

	// The signature's ByteRange defines which bytes were signed.
	// ByteRange = [off1, len1, off2, len2]
	// The signed range ends at off2 + len2. Any bytes after that are
	// incremental updates appended after signing.
	signedEnd := sig.ByteRange[2] + sig.ByteRange[3]

	if signedEnd >= fileSize {
		// No modifications after signing.
		result.MDPValid = true
		result.MDPInfo = fmt.Sprintf("no modifications after signing (P=%d)", sig.MDPPolicy)
		return
	}

	// There are bytes after the signed range. Parse the appended objects
	// to determine if they violate the MDP policy.
	appendedObjects, updateEnds, err := updates.after(ctx, signedEnd)
	if err != nil {
		result.MDPInfo = fmt.Sprintf("unable to parse appended data: %v", err)
		result.MDPUnchecked = result.MDPInfo
		return
	}

	// The comparisons below go through the current document: they spend
	// what it holds, once a signature.
	if err := workOf(ctx).spend(doc.XRefEntryCount()); err != nil {
		result.MDPUnchecked = fmt.Sprintf("changes after signing not checked: %v", err)
		result.MDPInfo = fmt.Sprintf("P=%d violation: %s", sig.MDPPolicy, result.MDPUnchecked)
		return
	}

	// The signed revision is read once, and only when a check needs it.
	signed := newSignedRevision(doc, signedEnd)

	// The metadata a permitted update rewrites is set aside at every P, before
	// the classifier sees it. Validation data and form data are told apart
	// only when the classifier objects to something, which is when they can
	// change the verdict.
	classified, note := withoutMetadata(ctx, doc, signed, appendedObjects)
	violation, unchecked := classifyModifications(classified, sig.MDPPolicy)
	var validationData int
	if violation != "" {
		var ltvNote string
		classified, validationData, ltvNote = withoutValidationData(ctx, doc, signed, classified, sig.MDPPolicy)
		note += ltvNote
		violation, unchecked = classifyModifications(classified, sig.MDPPolicy)
		if violation != "" && sig.MDPPolicy >= 2 {
			var formNote string
			classified, formNote = withoutFormData(ctx, doc, signed, classified, updateEnds, sig.MDPPolicy)
			note += formNote
			violation, unchecked = classifyModifications(classified, sig.MDPPolicy)
		}
		if violation != "" && sig.MDPPolicy >= 2 {
			var pageNote string
			classified, pageNote = withoutInstantiatedPages(ctx, doc, signed, classified, sig.MDPPolicy)
			note += pageNote
			violation, unchecked = classifyModifications(classified, sig.MDPPolicy)
		}
	}

	// The structure tree additions that tag a permitted annotation are
	// judged whatever the classifier concluded: an element without /Type
	// passes it, and [changedUntyped] would then report it.
	if sig.MDPPolicy >= 2 {
		untagged, tagNote := withoutAnnotationTags(ctx, doc, signed, classified, sig.MDPPolicy)
		note += tagNote
		if len(untagged) < len(classified) {
			classified = untagged
			violation, unchecked = classifyModifications(classified, sig.MDPPolicy)
		}
	}

	// Table 254 permits page deletion at no P and annotation deletion only at
	// P=3, no P permits reordering the signed pages or changing what a signed
	// page draws, and only a template instantiation adds a page, from P=2. A
	// deletion may append nothing the classifier forbids, and the classifier
	// permits a rewritten page tree and catalog, a new page and an untyped
	// object, so the signed revision's pages and, from P=2, its catalog are
	// compared with the current ones. At P=1 the page and catalog rewrites
	// those changes need are already refused. That runs even when nothing was
	// appended: a cross-reference section alone can free a page or an
	// annotation, or point /Root or the page tree elsewhere.
	if violation == "" {
		rev, err := signed.revision(ctx)
		// A comparison that cannot be made leaves unknown what it would
		// have found, so the signature cannot be said to be within policy.
		if err != nil {
			violation, unchecked = fmt.Sprintf("%s not checked: %v", revisionChecks(sig.MDPPolicy), err), true
		} else {
			held := func(num int) bool { return signed.held(ctx, rev, num) }
			violation, unchecked, note = compareRevisions(ctx, doc, rev, held, appendedObjects, classified, sig.MDPPolicy, note)
		}
	}
	note += signed.note()

	switch {
	case violation != "":
		result.MDPValid = false
		result.MDPInfo = fmt.Sprintf("P=%d violation: %s%s", sig.MDPPolicy, violation, note)
		if unchecked {
			result.MDPUnchecked = violation
		}
	case len(appendedObjects) == 0:
		result.MDPValid = true
		result.MDPInfo = fmt.Sprintf("no new objects after signing (P=%d)%s", sig.MDPPolicy, note)
	case validationData > 0:
		result.MDPValid = true
		result.MDPInfo = fmt.Sprintf("P=%d: %d appended objects are within policy, %d of them adding validation data or document timestamps%s",
			sig.MDPPolicy, len(appendedObjects), validationData, note)
	default:
		result.MDPValid = true
		result.MDPInfo = fmt.Sprintf("P=%d: %d appended objects are within policy%s", sig.MDPPolicy, len(appendedObjects), note)
	}
}

// compareRevisions compares the signed revision rev with the current document
// doc and describes the first change policy does not permit, or returns ""
// when there is none. objects are the objects appended after signing, and
// classified those the exemptions for validation data, form data and
// annotation tags left, and held reports whether the signed revision held a
// number ([signedRevision.held]). A comparison that cannot be made is
// reported as the change, naming what was not checked and why, and unchecked
// is then set: what it would have found is unknown, so the signature cannot
// pass.
func compareRevisions(ctx context.Context, doc, rev *document.Document, held func(num int) bool, objects, classified []appendedObject, policy int, note string) (violation string, unchecked bool, _ string) {
	type check struct {
		what string
		run  func() (string, error)
	}
	checks := []check{
		{"page removals", func() (string, error) { return removedPage(ctx, doc, rev) }},
		{"page order", func() (string, error) { return reorderedPage(ctx, doc, rev) }},
		{"page changes", func() (string, error) { return changedPage(ctx, doc, rev, objects, policy) }},
	}
	if policy == 2 {
		checks = append(checks, check{"annotation removals", func() (string, error) { return removedAnnotation(ctx, doc, rev) }})
	}
	if policy >= 2 {
		checks = append(checks, check{"catalog changes", func() (string, error) { return changedCatalog(ctx, doc, rev, held, policy) }})
	}
	if policy >= 2 {
		checks = append(checks, check{"form fields", func() (string, error) { return changedField(ctx, doc, rev, held, objects, policy) }})
	}
	if policy >= 2 {
		checks = append(checks, check{"untyped objects", func() (string, error) { return changedUntyped(ctx, doc, rev, classified, policy) }})
	}
	checks = append(checks, check{"added pages", func() (string, error) { return addedPage(ctx, doc, rev, policy) }})
	for _, c := range checks {
		violation, err := c.run()
		if err != nil {
			return fmt.Sprintf("%s not checked: %v", c.what, err), true, note
		}
		if violation != "" {
			return violation, false, note
		}
	}
	return "", false, note
}

// revisionChecks names what [compareRevisions] checks at policy, for a note
// that says the signed revision could not be read to check it.
func revisionChecks(policy int) string {
	switch policy {
	case 2:
		return "added pages, page changes, page order, page removals, catalog changes, form fields, untyped objects and annotation removals"
	case 3:
		return "added pages, page changes, page order, page removals, catalog changes, form fields and untyped objects"
	}
	return "added pages, page changes, page order and page removals"
}

// withoutValidationData returns objects without those that add validation
// data or document timestamps ([ltvExemptions]) or that an earlier update
// added as such and a later one dropped ([exemptDroppedValidationData]), how
// many it left out, and a note for MDPInfo when they could not be told apart.
//
// ISO 32000-2, 12.8.2.2, Table 257 does not count such an update as a change
// whatever /P says, so the classifier never sees them. Telling them apart
// needs the signed revision, which is read only when the current document
// holds validation data an appended object could belong to.
func withoutValidationData(
	ctx context.Context,
	doc *document.Document,
	signed *signedRevision,
	objects []appendedObject,
	policy int,
) (_ []appendedObject, removed int, note string) {
	current, err := collectLTV(ctx, doc)
	if err != nil {
		return objects, 0, fmt.Sprintf("; validation data not recognized: %v", err)
	}
	if len(current.all) == 0 {
		return objects, 0, ""
	}
	relevant := policy == 1
	for _, obj := range objects {
		relevant = relevant || current.all[obj.ObjNum]
	}
	if !relevant {
		return objects, 0, ""
	}

	rev, err := signed.revision(ctx)
	if err != nil {
		return objects, 0, fmt.Sprintf("; validation data not recognized: %v", err)
	}
	held := func(num int) bool { return signed.held(ctx, rev, num) }
	exempt, err := ltvExemptions(ctx, doc, rev, held, current, objects, policy)
	if err != nil {
		return objects, 0, fmt.Sprintf("; validation data not recognized: %v", err)
	}
	if err := exemptDroppedValidationData(ctx, doc, rev, held, objects, exempt); err != nil {
		note = fmt.Sprintf("; validation data a later update dropped not recognized: %v", err)
	}
	kept := make([]appendedObject, 0, len(objects))
	for _, obj := range objects {
		if exempt[obj.ObjNum] {
			removed++
			continue
		}
		kept = append(kept, obj)
	}
	return kept, removed, note
}

// appendedObject holds a parsed object from the post-signature region.
type appendedObject struct {
	ObjNum   int
	Type     string // /Type value if present, empty otherwise
	Subtype  string // /Subtype value of an annotation, empty otherwise
	FT       string // /FT value for form fields, empty otherwise
	IsXRef   bool   // true if this is an xref table/stream (not a content object)
	IsAnnot  bool   // true if this is an annotation dictionary
	IsStream bool   // true if this is a stream

	// Unread is set on an object stream whose objects could not be read, and
	// says why. The objects it holds are then unknown.
	Unread string

	// UpdateEnd is the file offset just past the end-of-file marker of the
	// incremental update that holds the object, where the revision that
	// update made ends. It is 0 when no marker follows the object.
	UpdateEnd int64

	// Offset is the file offset of the object's header, or of the header of
	// the object stream that holds it.
	Offset int64
}

// describeAppended records the entries classifyModifications reads from an
// appended object. It keeps no part of obj: a name it records is copied, and
// cut to [warn.MaxShown] bytes, past which it names no type the checks know.
func describeAppended(objNum int, obj ast.PdfObject) appendedObject {
	ao := appendedObject{ObjNum: objNum}
	switch v := obj.(type) {
	case ast.PdfDict:
		ao.Type = keptName(v, "Type")
		ao.FT = keptName(v, "FT")
		if isAnnotationDict(v) {
			ao.IsAnnot = true
			ao.Subtype = keptName(v, "Subtype")
		}
	case ast.PdfStream:
		ao.IsStream = true
		ao.Type = keptName(v.Dict, "Type")
		if ao.Type == "XRef" {
			ao.IsXRef = true
		}
	}
	return ao
}

// keptName returns [dictName] of key as a description of an appended object
// keeps it: a copy that holds nothing of dict, at most [warn.MaxShown] bytes.
// An appended object outlives its parse while every signature of the
// verification is checked, and a name can be as long as the object bound.
func keptName(dict ast.PdfDict, key ast.PdfName) string {
	return strings.Clone(warn.Shown(dictName(dict, key)))
}

// classifyModifications checks whether the appended objects violate the MDP policy.
// Returns an empty string if compliant, or a violation description. unchecked
// is set when the description names an object that could not be read to
// check it, not a change the policy forbids.
//
// The policies are those of ISO 32000-1, 12.8.2.2, Table 254. P=1 permits no
// change, P=2 permits filling in forms, instantiating page templates and
// signing, and P=3 adds annotation creation, deletion and modification.
// 12.8.2.2.2 lets a reader "compare the signed and current versions of the
// document". This classifier sees only the /Type, the /FT and, on an
// annotation, the /Subtype of each appended object, so it approximates that
// comparison: it cannot tell a filled-in field from another change to an
// object of the same type.
func classifyModifications(objects []appendedObject, policy int) (violation string, unchecked bool) {
	for _, obj := range objects {
		if obj.IsXRef {
			// Every incremental update appends a cross-reference section
			// (ISO 32000-1, 7.5.6), which changes no object by itself. A free
			// entry in that section deletes an object, and this classifier
			// does not read the entries.
			continue
		}
		if obj.Unread != "" {
			return fmt.Sprintf("object %d is an object stream whose objects could not be read to check them: %s", obj.ObjNum, obj.Unread), true
		}

		switch policy {
		case 1:
			// Table 254, P=1: any change invalidates the signature.
			return fmt.Sprintf("object %d (%s) added after signing", obj.ObjNum, objDescription(obj)), false

		case 2:
			// Table 254, P=2: form filling, page templates and signing.
			if !isAllowedP2(obj) {
				if obj.IsAnnot {
					return fmt.Sprintf("object %d (%s) is an annotation, which P=2 permits only as a form field widget", obj.ObjNum, objDescription(obj)), false
				}
				return fmt.Sprintf("object %d (%s) is not a form field or signature", obj.ObjNum, objDescription(obj)), false
			}

		case 3:
			// Table 254, P=3: P=2 plus annotation changes.
			if !isAllowedP3(obj) {
				return fmt.Sprintf("object %d (%s) is not a form field, signature, or annotation", obj.ObjNum, objDescription(obj)), false
			}
		}
	}

	return "", false
}

// isAllowedP2 returns true if the object is allowed under DocMDP P=2
// (form filling and signing only).
//
// ISO 32000-1, 12.8.2.2, Table 254 permits, at P=2, "filling in forms,
// instantiating page templates, and signing". A signature adds a /Sig value
// and its /SigRef, a filled field rewrites its widget and field dictionaries
// (12.7.3.1, Table 220 names the field types Btn, Tx, Ch and Sig), and adding
// either touches the catalog's form and the page's /Annots, while a template
// adds a page. A typed object this refuses may still serve a form fill, which
// [withoutFormData] tells apart: the XFA datasets packet, and what a rewritten
// widget's appearance draws with. It may also serve a template instantiation,
// which [withoutInstantiatedPages] tells apart: what an added copy of a
// template page draws with.
func isAllowedP2(obj appendedObject) bool {
	if obj.IsAnnot {
		// Table 254 permits annotation creation, deletion and modification
		// only at P=3. Filling in forms and signing touch only widget
		// annotations, which carry a field's appearance (12.5.6.19), a
		// signature field's included (12.7.4.5). Any other annotation added or
		// rewritten after signing is a change P=2 forbids.
		return obj.Subtype == "Widget"
	}
	switch obj.Type {
	case "Sig", "SigRef":
		return true
	case "Catalog", "Pages", "Page":
		// Adding a field or a signature rewrites the catalog and the page that
		// lists its widget, and instantiating a template adds a page.
		// Deleting an annotation rewrites the page too, which Table 254
		// forbids at P=2: removedAnnotation finds it by comparing the page's
		// /Annots with the signed revision's. changedPage compares the rest
		// of a rewritten page, so a page rewrite that changes its /Contents
		// or /Resources is reported there, addedPage compares a new page with
		// the signed revision's templates, so one that draws anything else is
		// reported there, and changedCatalog compares a rewritten catalog, so
		// one that adds an /OpenAction is.
		return true
	case "":
		// Objects without /Type include form field values, appearance streams,
		// and other signature-related metadata.
		if fieldTypes[obj.FT] {
			return true
		}
		// Deliberate leniency: Table 254 invalidates every change outside the
		// permitted ones, but a typeless object may be an appearance stream or
		// a font a filled field needs, or a rewritten page content stream,
		// and the /Type alone cannot tell them apart. The classifier reports
		// such a file as within policy rather than flag every form fill.
		// changedPage reports a typeless object a signed page reaches, and
		// changedUntyped one the catalog reaches through an entry that form
		// filling and signing do not change.
		return true
	}
	return false
}

// isAllowedP3 returns true if the object is allowed under DocMDP P=3
// (form filling, signing, and annotations).
func isAllowedP3(obj appendedObject) bool {
	if isAllowedP2(obj) {
		return true
	}
	// ISO 32000-1, Table 254, P=3 adds "annotation creation, deletion, and
	// modification" to P=2.
	return obj.IsAnnot
}

// isAnnotationDict reports whether a dictionary is an annotation.
//
// ISO 32000-1, 12.5.2, Table 164 makes /Type optional on an annotation and
// /Subtype and /Rect required, so an annotation whose producer omits /Type
// still carries both. /Subtype is not matched against the annotation types of
// Table 169: a producer may write a type the table does not list, and that
// annotation changes the document all the same.
//
// # Corpus evidence
//
//   - All corpora: 4176 dictionaries in 35 files carry /Subtype and /Rect
//     without /Type, and all but one name a Table 169 annotation type.
//   - pdfjs issue18444.pdf: the exception has /Subtype /Arrow and the /AP, /P
//     and /NM entries of an annotation.
func isAnnotationDict(dict ast.PdfDict) bool {
	switch dictName(dict, "Type") {
	case "Annot":
		return true
	case "":
		_, hasRect := dict["Rect"]
		return hasRect && dictName(dict, "Subtype") != ""
	}
	return false
}

// dictName extracts a named key from a dictionary, or returns "".
func dictName(dict ast.PdfDict, key ast.PdfName) string {
	if obj, ok := dict[key]; ok {
		if name, ok := obj.(ast.PdfName); ok {
			return string(name)
		}
	}
	return ""
}

// objDescription returns a human-readable description of an appended object.
func objDescription(obj appendedObject) string {
	if obj.IsAnnot {
		if obj.Subtype != "" {
			return "Annot:" + obj.Subtype
		}
		return "Annot"
	}
	if obj.Type != "" {
		return obj.Type
	}
	if obj.FT != "" {
		return "field:" + obj.FT
	}
	return "untyped"
}
