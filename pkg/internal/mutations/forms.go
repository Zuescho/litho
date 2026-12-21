package mutations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/internal/render/annot"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// FieldOptions tunes [SetFormField] and [SetFormFieldValues].
type FieldOptions struct {
	// Fonts offers the programs that draw a field's value when the standard
	// fonts cannot: a value outside WinAnsiEncoding. Nil offers none, and such
	// a value leaves its widgets with no appearance (see
	// [drawFieldAppearances]).
	Fonts TextFontSource
}

// SetFormField finds a form field by name and updates its /V value. The
// widgets of a text field or a combo box show the new value (see
// [drawFieldAppearances]).
//
// The field is looked for in the interactive form's /Fields array first
// (ISO 32000-1, 12.7.2) and then among the widget annotations the pages carry
// (12.5.6.19). A producer may write the widget without registering the field,
// leaving it reachable only from the page. Setting one of those registers it,
// creating the interactive form when the document states none, so a viewer
// that reads the form finds the value. A name found in neither returns
// [ErrFormFieldNotFound], and a value the field cannot hold
// [ErrFormFieldValue] (see [checkFieldValue]). A name found in neither where
// a search stopped at its depth bound below a field whose name begins it
// returns [fieldname.ErrFormTooLarge] instead: the field may lie past the
// bound, so "not found" is not known.
//
// The form, its fields and the widgets are read from alloc first, as earlier
// stages staged them: each is rewritten from what is read, so reading the
// source's copy of one a remediation had repaired wrote the repair away.
//
// # Corpus evidence
//
//   - pdfjs issue12963.pdf: has 27 fields reachable only from the page and no
//     /AcroForm at all.
//   - pdfjs issue18561.pdf and litho/pdf syntax_1b.pdf: a field set after a
//     PDF/A-2b remediation was rewritten from its source copy, and the output
//     failed ISO 19005-2, 6.4.1 again.
func SetFormField(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, name, value string, opts FieldOptions) error {
	return setField(ctx, alloc, doc, name, fieldValue{values: []string{value}}, opts)
}

// SetFormFieldValues finds a list box by name and sets its selections, which
// /V holds as an array of text strings and /I as their positions in /Opt (ISO
// 32000-1, Table 231), as [SetFormField] finds and sets a field. The field
// must allow several selections (Table 230), unless values holds one, which
// any field takes as [SetFormField] does. A value outside the field's options
// returns [ErrFormFieldValue].
func SetFormFieldValues(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, name string, values []string, opts FieldOptions) error {
	if len(values) == 0 {
		return fmt.Errorf("%w: no value for field %q", ErrFormFieldValue, name)
	}
	return setField(ctx, alloc, doc, name, fieldValue{values: values, list: true}, opts)
}

// setField is [SetFormField] and [SetFormFieldValues], writing val.
func setField(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, name string, val fieldValue, opts FieldOptions) error {
	catalogRef, ok := CatalogRef(ctx, doc)
	if !ok {
		return fmt.Errorf("trailer missing /Root")
	}
	catalogDict, err := LiveCatalogDict(ctx, alloc, doc, catalogRef)
	if err != nil {
		return err
	}

	var acroFormDict ast.PdfDict
	acroFormObj, hasAcroForm := catalogDict["AcroForm"]
	if hasAcroForm {
		acroFormDict, err = resolveDictAllocFirst(ctx, alloc, doc, acroFormObj)
		if err != nil {
			return fmt.Errorf("resolving AcroForm: %w", err)
		}
	}

	var fieldsArr ast.PdfArray
	if acroFormDict != nil {
		if fieldsObj, ok := acroFormDict["Fields"]; ok {
			fieldsArr, err = resolveArrayAllocFirst(ctx, alloc, doc, fieldsObj)
			if err != nil {
				return fmt.Errorf("resolving Fields: %w", err)
			}
		}
	}

	look := &fieldAppearances{
		catalog: catalogDict,
		da:      formDefaultAppearance(ctx, doc, alloc, catalogDict),
		fonts:   newTextFonts(opts.Fonts),
	}
	found, cut := false, false
	if len(fieldsArr) > 0 {
		found, cut, err = findAndSetField(ctx, doc, alloc, fieldsArr, name, val, look)
		if err != nil {
			return err
		}
	}

	// Not in the form: the field may exist only as a page widget.
	var registered ast.PdfIndirectRef
	if !found {
		ref, ok, widgetCut, err := setPageWidgetField(ctx, alloc, doc, name, val, look)
		if err != nil {
			return err
		}
		if !ok && (cut || widgetCut) {
			return fmt.Errorf("%w: the search for field %q stopped at its depth bound", fieldname.ErrFormTooLarge, warn.Shown(name))
		}
		if !ok {
			return fmt.Errorf("%w: %q", ErrFormFieldNotFound, name)
		}
		registered = ref
	}
	if err := look.fonts.finish(ctx, alloc, doc); err != nil {
		return err
	}

	newAcroForm := make(ast.PdfDict, len(acroFormDict)+2)
	maps.Copy(newAcroForm, acroFormDict)
	// Set /NeedAppearances on AcroForm so viewers regenerate appearance.
	newAcroForm["NeedAppearances"] = ast.PdfBool(true)

	// A field found through its page widget may already have its root in
	// /Fields, the search there stopped above it: /Fields lists each root
	// field once (ISO 32000-1, 12.7.2).
	if registered.ObjectNum > 0 && slices.ContainsFunc(fieldsArr, func(f ast.PdfObject) bool {
		ref, ok := f.(ast.PdfIndirectRef)
		return ok && ref.ObjectNum == registered.ObjectNum
	}) {
		registered = ast.PdfIndirectRef{}
	}
	if registered.ObjectNum > 0 {
		// Register the previously unlisted field so the form describes it.
		newFields := make(ast.PdfArray, 0, len(fieldsArr)+1)
		newFields = append(newFields, fieldsArr...)
		newFields = append(newFields, registered)
		newAcroForm["Fields"] = newFields
	} else if _, ok := newAcroForm["Fields"]; !ok {
		newAcroForm["Fields"] = fieldsArr
	}

	acroFormRef, isRef := acroFormObj.(ast.PdfIndirectRef)
	if hasAcroForm && isRef {
		alloc.AllocAt(acroFormRef.ObjectNum, newAcroForm)
		return nil
	}

	// The document states no interactive form, or states it inline. Allocate one
	// and point the catalog at it.
	newRef := alloc.Alloc(newAcroForm)
	newCatalog := make(ast.PdfDict, len(catalogDict)+1)
	maps.Copy(newCatalog, catalogDict)
	newCatalog["AcroForm"] = newRef
	alloc.AllocAt(catalogRef.ObjectNum, newCatalog)
	return nil
}

// setPageWidgetField finds the field a page widget presents by its fully
// qualified name and writes the value on it, returning the field's reference so
// the caller can register it. It reports too whether a widget named so was
// passed over because its /Parent chain runs past [fieldname.MaxTreeDepth].
//
// A widget either is the field, carrying /T and /FT itself, or presents one
// through /Parent (ISO 32000-1, 12.7.3.1). The name is built from the /T chain,
// and the value is written on the node that supplies the last component, which
// is where a field's /V belongs.
func setPageWidgetField(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	name string,
	val fieldValue,
	look *fieldAppearances,
) (ast.PdfIndirectRef, bool, bool, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return ast.PdfIndirectRef{}, false, false, nil //nolint:nilerr // No catalog holds no widget, and the caller reports the field as not found.
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return ast.PdfIndirectRef{}, false, false, nil //nolint:nilerr // No page tree holds no widget, and the caller reports the field as not found.
	}
	// Widgets of one field share its ancestors: each field's partial name is
	// decoded and compared with the target once, and no widget's name is
	// built.
	target, places := fieldname.NewTargets(name).Match(), newWidgetPlaces(ctx, alloc, doc)
	cut := false

	for _, page := range pages {
		if err := ctx.Err(); err != nil {
			return ast.PdfIndirectRef{}, false, false, fmt.Errorf("setting form field canceled: %w", err)
		}
		annotsObj, ok := latestPageDict(alloc, page)["Annots"]
		if !ok {
			continue
		}
		annotsArr, err := resolveArrayAllocFirst(ctx, alloc, doc, annotsObj)
		if err != nil {
			continue
		}
		for _, annotObj := range annotsArr {
			if !target.Equal(places.of(annotObj)) {
				continue
			}
			fieldObj, fieldDict, entries, qualified, ok := widgetFieldIdentity(ctx, doc, alloc, places.partials, annotObj)
			if !ok || !target.Equal(qualified) {
				// The whole chain names the target, and the identity read
				// only its first nodes.
				cut = cut || parentChainLonger(ctx, alloc, doc, annotObj, fieldname.MaxTreeDepth+1)
				continue
			}
			ref, isRef := fieldObj.(ast.PdfIndirectRef)
			if !isRef {
				// An inline field has no object number to address, so the value
				// would be dropped rather than written.
				continue
			}

			if err := checkFieldValue(ctx, doc, alloc, fieldDict, name, entries, val); err != nil {
				return ast.PdfIndirectRef{}, false, false, err
			}
			if err := writeFieldValue(ctx, doc, alloc, ref, fieldDict, name, entries, val, look); err != nil {
				return ast.PdfIndirectRef{}, false, false, err
			}

			// ISO 32000-1, 12.7.2: /Fields lists the document's ROOT fields.
			// Registering the named node instead would rename a nested field,
			// since a viewer qualifies names from the root down.
			rootRef, ok := rootFieldRef(ctx, alloc, doc, annotObj)
			if !ok {
				rootRef = ref
			}
			return rootRef, true, false, nil
		}
	}
	return ast.PdfIndirectRef{}, false, cut, nil
}

// parentChainLonger reports whether the /Parent chain from the widget
// annotObj up holds more than n nodes, the widget counted, objects read from
// alloc first. A chain that comes back to a node it passed ends there.
func parentChainLonger(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, annotObj ast.PdfObject, n int) bool {
	node, err := resolveDictAllocFirst(ctx, alloc, doc, annotObj)
	if err != nil || node == nil {
		return false
	}
	seen := make(map[int]bool)
	for range n {
		_, parent, ok := fieldParentAllocFirst(ctx, alloc, doc, node, seen)
		if !ok {
			return false
		}
		node = parent
	}
	return true
}

// rootFieldRef returns the root field a widget belongs to, the one an
// interactive form lists in /Fields: the outermost node of the field tree on
// its /Parent chain ([fieldname.Chain.FieldRoot]), never a font or a page
// node a producer pointed /Parent at.
func rootFieldRef(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, annotObj ast.PdfObject) (ast.PdfIndirectRef, bool) {
	node, err := resolveDictAllocFirst(ctx, alloc, doc, annotObj)
	if err != nil || node == nil {
		return ast.PdfIndirectRef{}, false
	}
	ref, ok := fieldChain(ctx, doc, alloc, annotObj, node).FieldRoot.(ast.PdfIndirectRef)
	return ref, ok
}

// widgetPlaces works out the place of the fully qualified name of the field
// each widget annotation presents ([fieldname.Path]): the partial names of it
// and its ancestors, reached through /Parent, objects read from alloc first.
// Each field's place is worked out once and kept, and widgets of one field
// share their ancestors' places, so a long name over many widgets is decoded
// once and repeated nowhere. A chain that comes back to a field it passed
// ends there, so the work is bounded by the objects the file holds.
type widgetPlaces struct {
	ctx      context.Context
	alloc    *writer.ObjAllocator
	doc      *document.Document
	partials *fieldname.Partials
	places   map[int]*fieldname.Path
}

func newWidgetPlaces(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) *widgetPlaces {
	return &widgetPlaces{ctx: ctx, alloc: alloc, doc: doc, partials: fieldname.NewPartials(ctx, doc), places: make(map[int]*fieldname.Path)}
}

// of returns the place of the name of widget's field, nil when no field on
// its chain carries a partial name.
func (w *widgetPlaces) of(widget ast.PdfObject) *fieldname.Path {
	// Climb from the widget to its root field, or to the first ancestor
	// already placed, then place each field on the way back down.
	var (
		chain []ast.PdfDict
		objs  []ast.PdfObject
		path  *fieldname.Path
	)
	seen := make(map[int]bool)
	for cur := widget; cur != nil; {
		ref, isRef := cur.(ast.PdfIndirectRef)
		if isRef {
			if known, done := w.places[ref.ObjectNum]; done {
				path = known
				break
			}
			if seen[ref.ObjectNum] {
				break
			}
			seen[ref.ObjectNum] = true
		}
		field, err := resolveDictAllocFirst(w.ctx, w.alloc, w.doc, cur)
		if err != nil || field == nil {
			break
		}
		chain = append(chain, field)
		objs = append(objs, cur)
		cur = field["Parent"]
	}
	for i, c := range slices.Backward(chain) {
		path = path.Child(w.partials.Of(objs[i], c))
		if ref, isRef := objs[i].(ast.PdfIndirectRef); isRef {
			w.places[ref.ObjectNum] = path
		}
	}
	return path
}

// widgetFieldIdentity returns the field object a widget presents, its
// dictionary, the entries it states or inherits, among them its field type,
// and the place of its fully qualified name, the partial names decoded by
// names. The widget is read from alloc first.
func widgetFieldIdentity(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, names *fieldname.Partials, annotObj ast.PdfObject) (ast.PdfObject, ast.PdfDict, fieldEntries, *fieldname.Path, bool) {
	annotDict, err := resolveDictAllocFirst(ctx, alloc, doc, annotObj)
	if err != nil || annotDict == nil {
		return nil, nil, fieldEntries{}, nil, false
	}
	if subtype, err := document.ResolveName(ctx, doc, annotDict["Subtype"]); err != nil || subtype != "Widget" {
		return nil, nil, fieldEntries{}, nil, false
	}

	var (
		partials   []string
		fieldObj   ast.PdfObject
		fieldDict  ast.PdfDict
		fieldFT    string
		node       = annotDict
		nodeObj    = annotObj
		haveField  bool
		haveFTNode bool
		// The chain is walked from the widget up, so the first node that
		// states an entry is the nearest, whose value the field takes.
		ff, haveFf = 0, false
		opt        ast.PdfObject
		haveOpt    bool
		optFrom    int
	)
	seen := make(map[int]bool)
	// The widget and its ancestors up to the depth a search reads.
	for range fieldname.MaxTreeDepth + 1 {
		if !haveFf {
			if ffObj, ok := node["Ff"]; ok {
				if v, err := document.ResolveInt(ctx, doc, ffObj); err == nil {
					ff, haveFf = int(v&math.MaxInt32), true // fits int: masked to 31 bits, which hold every flag ISO 32000-1 defines
				}
			}
		}
		if !haveOpt {
			if o, ok := node["Opt"]; ok {
				opt, haveOpt = o, true
				if ref, isRef := nodeObj.(ast.PdfIndirectRef); isRef {
					optFrom = ref.ObjectNum
				}
			}
		}
		partial := names.Of(nodeObj, node)
		if partial != "" {
			partials = append(partials, partial)
			if !haveField {
				fieldObj, fieldDict, haveField = nodeObj, node, true
			}
		}

		parentObj, parentDict, ok := fieldParentAllocFirst(ctx, alloc, doc, node, seen)
		if !ok {
			break
		}
		node, nodeObj = parentDict, parentObj
	}

	// The field's type is read as every walk of the form reads it.
	if chain := fieldChain(ctx, doc, alloc, annotObj, annotDict); chain.Field() {
		fieldFT, haveFTNode = string(chain.Type), true
	}
	if !haveField || !haveFTNode {
		return nil, nil, fieldEntries{}, nil, false
	}

	// The chain was walked from the widget upwards, so the names are innermost
	// first and the qualified name reads the other way.
	var path *fieldname.Path
	for _, partial := range slices.Backward(partials) {
		path = path.Child(partial)
	}
	entries := fieldEntries{ft: fieldFT, ff: ff, opt: opt, optFrom: optFrom}
	return fieldObj, fieldDict, entries, path, true
}

// findAndSetField recursively traverses the root fields in fields to find the
// field targetName and write val on it. The entries a kid does not state it
// takes from its ancestors (ISO 32000-1, 12.7.3.1), which carry them down. It
// reports whether it found the field, and whether the search stopped at its
// depth bound below a field whose name begins targetName.
//
// Every node the name reaches is written: ISO 32000-1, 12.7.3.2 makes a fully
// qualified name unique to one field, and a file that gives two nodes the
// same name holds one field the reader lists once, with the states and
// options of both (see the listing of the form). The value is checked against
// that field: it is taken when one of its nodes takes it ([checkFieldValue]).
//
// # Corpus evidence
//
//   - pdfjs issue15096.pdf: two sibling radio groups named Group1, one
//     showing Choice1 and the other Choice2; setting Choice1 was refused, and
//     setting Choice2 left the other group's /V stale.
func findAndSetField(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fields ast.PdfArray, targetName string, val fieldValue, look *fieldAppearances) (bool, bool, error) {
	fs := &fieldSearch{
		target:   fieldname.NewTargets(targetName),
		name:     targetName,
		names:    fieldname.NewPartials(ctx, doc),
		onPath:   make(map[int]bool),
		searched: make(map[fieldSearchKey]bool),
	}
	if err := findFieldAt(ctx, doc, alloc, fields, fs.target.Root(), fieldEntries{}, fs, 0); err != nil {
		return false, fs.cut, err
	}
	if len(fs.matches) == 0 {
		return false, fs.cut, nil
	}
	var refused error
	for _, m := range fs.matches {
		if refused = checkFieldValue(ctx, doc, alloc, m.dict, targetName, m.entries, val); refused == nil {
			break
		}
	}
	if refused != nil {
		return false, fs.cut, refused
	}
	for _, m := range fs.matches {
		if err := writeFieldValue(ctx, doc, alloc, m.ref, m.dict, targetName, m.entries, val, look); err != nil {
			return false, fs.cut, err
		}
	}
	return true, fs.cut, nil
}

// fieldMatch is a node a [findAndSetField] search found under the target's
// name: the field at ref, or a direct one when ref is zero, its dictionary and
// the entries it states or inherits.
type fieldMatch struct {
	ref     ast.PdfIndirectRef
	dict    ast.PdfDict
	entries fieldEntries
}

// fieldSearchKey keys one unit of a [findAndSetField] search: an indirect
// field, or a /Kids array written as an object of its own, reached under the
// parent whose fully qualified name stands at parent against the target, with
// the inherited field type ft, flags ff and the /Opt the node numbered optFrom
// stated. Whether the target lies below it, and what it may be set to,
// depends on nothing else.
type fieldSearchKey struct {
	obj         int
	parent      fieldname.Cursor
	ft          string
	ff, optFrom int
}

// fieldSearch carries the state of one [findAndSetField] search.
type fieldSearch struct {
	// target is the name searched for, spelled name, and names decodes the
	// partial names the search compares with it.
	target fieldname.Targets
	name   string
	names  *fieldname.Partials
	// onPath holds the fields, and the /Kids arrays written as objects of
	// their own, on the current path: one reached again there closes a cycle.
	onPath map[int]bool
	// searched holds the units already searched without a match.
	searched map[fieldSearchKey]bool
	// cut is set when the search passes over a field below its depth bound:
	// the target may lie there.
	cut bool
	// matches holds the nodes found under the target's name, and matched
	// their object numbers.
	matches []fieldMatch
	matched map[int]bool
}

// firstSearch reports whether obj, reached under parent with the inherited
// entries e, is a unit this search has not searched yet, and records it. A
// direct object lives in the one container that spells it out, so only its
// container can be reached twice.
func (fs *fieldSearch) firstSearch(obj ast.PdfObject, parent fieldname.Cursor, e fieldEntries) bool {
	ref, ok := obj.(ast.PdfIndirectRef)
	if !ok {
		return true
	}
	key := fieldSearchKey{obj: ref.ObjectNum, parent: parent, ft: e.ft, ff: e.ff, optFrom: e.optFrom}
	if fs.searched[key] {
		return false
	}
	fs.searched[key] = true
	return true
}

// enter marks obj on the current path, and reports false when it is on it
// already. A direct object carries no object number and cannot name itself, so
// it closes no cycle and needs no mark.
func (fs *fieldSearch) enter(obj ast.PdfObject) bool {
	ref, ok := obj.(ast.PdfIndirectRef)
	if !ok {
		return true
	}
	if fs.onPath[ref.ObjectNum] {
		return false
	}
	fs.onPath[ref.ObjectNum] = true
	return true
}

// leave clears the mark [fieldSearch.enter] put on obj.
func (fs *fieldSearch) leave(obj ast.PdfObject) {
	if ref, ok := obj.(ast.PdfIndirectRef); ok {
		delete(fs.onPath, ref.ObjectNum)
	}
}

// findFieldAt is [findAndSetField]'s search, carrying its state: it adds each
// node named as the target to fs.matches. A /Kids
// entry naming an ancestor is a cycle: unguarded, a field whose /Kids named
// itself recursed until the goroutine stack was exhausted, which is a fatal
// runtime error no recover() converts.
//
// The path marks are cleared on the way back out rather than kept, because
// this walk SEARCHES and matches on the fully qualified name. The same field
// reached under a different parent has a different name, so a mark that
// outlived its path would not merely save work: it would make a legitimate
// match unfindable. They cover the /Kids arrays written as objects of their
// own as well as the fields, since the direct fields such an array holds can
// each name it again.
//
// What bounds the work is fs.searched and the target's name, not the path. A
// unit reached again under the same name and inherited type holds no match
// this time either, so it is searched once ([fieldSearchKey]); a /Kids array
// that names one field twice, or that the direct fields it holds name again,
// would otherwise fan out 2^depth. And a field's descendants all carry its
// fully qualified name followed by a period (ISO 32000-1, 12.7.3.2), so a
// field whose name does not begin the target's is not descended: fields that
// give a shared child distinct names reach only the names the target begins
// with. The names are compared with the target as the search descends
// ([fieldname.Targets]), and none is built: a kid's name repeats its parent's, so
// building each made bytes of the parent's length at every kid. The descent
// reads [fieldname.MaxTreeDepth], the depth the listing of the form reads, so
// a field Reader.FormFields lists is one it finds. A field below it lies under
// a parent whose name begins the target's, so passing over it sets fs.cut.
func findFieldAt(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fields ast.PdfArray, parentName fieldname.Cursor, parent fieldEntries, fs *fieldSearch, depth int) error {
	for _, fieldObj := range fields {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("searching the form fields: %w", err)
		}
		if !fs.firstSearch(fieldObj, parentName, parent) {
			continue
		}
		if depth > fieldname.MaxTreeDepth {
			fs.cut = true
			return nil
		}
		var fieldRef ast.PdfIndirectRef
		if ref, ok := fieldObj.(ast.PdfIndirectRef); ok {
			fieldRef = ref
		}

		fieldDict, err := resolveDictAllocFirst(ctx, alloc, doc, fieldObj)
		if err != nil || fieldDict == nil {
			// A parent is searched only while its name begins the target's.
			doc.Logger.Debug("resolving form field dict failed",
				slog.String("parent", warn.Shown(fs.name[:parentName.Len()])),
				slog.Any("err", err),
			)
			continue
		}

		entries := parent.with(ctx, doc, fieldObj, fieldDict)
		fullName := fs.target.Child(parentName, fs.names.Of(fieldObj, fieldDict))

		if fs.target.Equal(fullName) {
			if fieldRef.ObjectNum == 0 || !fs.matched[fieldRef.ObjectNum] {
				if fieldRef.ObjectNum != 0 {
					if fs.matched == nil {
						fs.matched = make(map[int]bool)
					}
					fs.matched[fieldRef.ObjectNum] = true
				}
				fs.matches = append(fs.matches, fieldMatch{ref: fieldRef, dict: fieldDict, entries: entries})
			}
			continue
		}

		if !fs.target.Below(fullName) {
			continue
		}
		if kidsObj, ok := fieldDict["Kids"]; ok {
			if err := searchKids(ctx, doc, alloc, fieldObj, kidsObj, fullName, entries, fs, depth); err != nil {
				return err
			}
		}
	}
	return nil
}

// searchKids searches the /Kids array kidsObj of the field fieldObj named
// fullName, for [findFieldAt]: once per unit ([fieldSearchKey]), and not at
// all when the field or the array is already on the path.
func searchKids(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fieldObj, kidsObj ast.PdfObject, fullName fieldname.Cursor, entries fieldEntries, fs *fieldSearch, depth int) error {
	if !fs.enter(fieldObj) {
		return nil
	}
	defer fs.leave(fieldObj)
	if !fs.enter(kidsObj) {
		return nil
	}
	defer fs.leave(kidsObj)
	if !fs.firstSearch(kidsObj, fullName, entries) {
		return nil
	}
	// A /Kids that does not resolve holds no field to find.
	if kidsArr, err := resolveArrayAllocFirst(ctx, alloc, doc, kidsObj); err == nil && kidsArr != nil {
		return findFieldAt(ctx, doc, alloc, kidsArr, fullName, entries, fs, depth+1)
	}
	return nil
}

// FlattenForm bakes form field appearances into page content and removes
// the AcroForm dictionary from the catalog.
//
// A widget the viewer never displays, one whose Hidden or NoView flag is set
// (ISO 32000-1, Table 165), leaves with the form without being drawn, even when
// it would print: content that shows only in print needs optional content that
// PDF/A and PDF/UA forbid (see [annotationHiddenOrNoView]).
//
// A widget the viewer displays is baked as it shows on screen, whether or not
// its Print flag is set, so the flattened page prints it. Content that shows on
// screen and not in print is the mirror case and needs the same construct: an
// optional content group whose print usage the configuration's /AS array
// applies (ISO 32000-1, 8.11.4.3 and 8.11.4.4). ISO 19005-1, 6.1.13 forbids
// optional content, and ISO 19005-2 and ISO 19005-3, 6.9, ISO 14289-1, 7.10
// and ISO 14289-2, 8.7 forbid /AS. The flattened page matches what the viewer
// displayed.
//
// The form, the page annotations and their appearances are read from alloc
// first, as earlier stages staged them. A remediation that keeps one round
// queues its repairs there, and reading the source's copies undid them: the
// form still asked for appearance regeneration, so a widget was kept rather
// than flattened, and written back with the action the remediation removed.
//
// # Corpus evidence
//
//   - pdfjs 160F-2019.pdf: flattened after a PDF/A-2b remediation, it
//     validated to 42 violations, against 3 when the remediated file is
//     flattened on its own.
//
// FlattenOptions tunes [FlattenFormWith].
type FlattenOptions struct {
	// Fonts offers the programs that draw a field's value when the standard
	// fonts cannot: a value outside WinAnsiEncoding. Nil offers none, and such
	// a value fails the flatten with [ErrFlattenIncomplete].
	Fonts TextFontSource
}

// FlattenForm is [FlattenFormWith] with no options.
func FlattenForm(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
	return FlattenFormWith(ctx, alloc, doc, FlattenOptions{})
}

// FlattenFormWith bakes every widget of the document into its page and
// removes the form. A widget that stores no appearance, or a placeholder the
// form asks the viewer to regenerate, is drawn from the value the field holds
// (ISO 32000-1, 12.7.3.3) and the colours its /MK states (12.5.6.19). A value
// litho cannot draw keeps a stored appearance that already draws it
// ([appearanceShowsValue]); any other fails the flatten with
// [ErrFlattenIncomplete], naming the field: a kept widget would outlive the
// form it belonged to.
//
// Once ctx is done it returns ctx's error, whatever the flatten made of the
// lookups the ended context failed.
func FlattenFormWith(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, opts FlattenOptions) (err error) {
	// A lookup the context failed reads as what the document holds: an
	// unreadable appearance as a widget litho cannot draw, which is the
	// document's fault, an unreadable structure root as an untagged document,
	// an unreadable parent tree as appearances to mark as artifacts.
	defer func() {
		if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
			err = fmt.Errorf("flattening the form: %w", ctxErr)
		}
	}()
	catalogRef, ok := CatalogRef(ctx, doc)
	if !ok {
		return fmt.Errorf("trailer missing /Root")
	}
	catalogDict, err := LiveCatalogDict(ctx, alloc, doc, catalogRef)
	if err != nil {
		return err
	}

	// Read the flag before the form goes: it decides whether the stored
	// appearances are authoritative (see [flattenPageAnnotations]).
	regenerated := formNeedsAppearances(ctx, doc, alloc, catalogDict)
	// The default appearance string a widget inherits from the form, which
	// the form's removal would otherwise take with it.
	inheritedDA := formDefaultAppearance(ctx, doc, alloc, catalogDict)
	// A tagged document's structure tree has to follow the widgets out.
	tags := newFlattenTags(ctx, alloc, doc, catalogRef, catalogDict)
	if tags == nil {
		tags = untaggedTags(ctx, doc, catalogDict)
	}
	fonts := newTextFonts(opts.Fonts)

	// Remove /AcroForm from the catalog.
	newCatalog := make(ast.PdfDict, len(catalogDict))
	for k, v := range catalogDict {
		if k == "AcroForm" {
			continue
		}
		newCatalog[k] = v
	}
	alloc.AllocAt(catalogRef.ObjectNum, newCatalog)

	// For each page, find widget annotations with /AP and stamp them into
	// the content stream, then remove them from /Annots.
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return fmt.Errorf("getting catalog: %w", err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return fmt.Errorf("getting pages: %w", err)
	}

	for _, page := range pages {
		if err := flattenPageAnnotations(ctx, doc, alloc, page, regenerated, inheritedDA, catalogDict, tags, fonts); err != nil {
			return err
		}
	}
	if err := fonts.finish(ctx, alloc, doc); err != nil {
		return err
	}

	return tags.commit(ctx, alloc, doc)
}

// flattenPageAnnotations bakes the page's widgets into its content as
// [FlattenForm] decides, one widget at a time, through [flattenPageWidgets].
//
// # Corpus evidence
//
//   - pdfjs annotation_hidden_noview.pdf: flattening drew both its hidden and
//     its no-view text field, and poppler renders neither in the original.
//   - pdfjs annotation-tx.pdf: holds a text field with a value and no /AP at
//     all, and flattening removed the widget and with it every character on
//     the page.
//   - pdfjs issue12233.pdf: keeps 12-to-45 byte appearances that paint nothing
//     behind the values "Man", "150" and "Red". Flattening wrote those empty
//     streams into the page and then deleted the widgets, so the values left
//     the document entirely.
func flattenPageAnnotations(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, page *document.Page, regenerated bool, inheritedDA ast.PdfObject, catalogDict ast.PdfDict, tags *flattenTags, fonts *textFonts) error {
	// The last widget of the page that fails names the field in the error,
	// which is built once.
	var (
		failedWidget ast.PdfObject
		failed       error
	)
	flattenPageWidgets(ctx, doc, alloc, page, tags, func(annotObj ast.PdfObject, annotDict ast.PdfDict) (widgetOutcome, ast.PdfStream) {
		// Only flatten Widget annotations (form fields). Non-widget
		// annotations (Link, Text, Highlight, ...) are preserved.
		subtypeObj, _ := document.ResolveName(ctx, doc, annotDict["Subtype"])
		if subtypeObj != "Widget" {
			return widgetKept, ast.PdfStream{}
		}

		// A widget the viewer does not display is neither painted into the
		// page nor kept: it leaves with the form, drawing nothing (see
		// [annotationHiddenOrNoView] for the clauses).
		if annotationHiddenOrNoView(ctx, doc, annotDict) {
			return widgetDropped, ast.PdfStream{}
		}

		// A stored appearance is drawn as the viewer shows it. In a form
		// that asks the viewer to build its appearances, a text or choice
		// field's stored appearance that does not show the field's value is
		// stale: the viewer draws the value anew (ISO 32000-1, 12.7.3.3, as
		// poppler 26.09.0 does), so the value is drawn instead. A widget
		// with no appearance at all is drawn from its value too; `set-form`
		// produces exactly that shape, writing /V and asking for
		// regeneration without an /AP. A button's stored appearances are
		// its states, which /AS selects, and stay.
		apStream, ok := resolveWidgetAppearance(ctx, doc, alloc, annotDict)
		if !ok || (regenerated && appearanceIsStale(ctx, doc, alloc, annotDict, apStream)) {
			generated, built, err := generatedWidgetAppearance(ctx, doc, alloc, catalogDict, annotDict, inheritedDA, fonts)
			if err != nil {
				// The value cannot be drawn anew, a character no font
				// covers for one; the stored appearance may already draw
				// it, or draw text the viewer shows in its place.
				if ok && (appearanceShowsValue(ctx, doc, alloc, annotDict, apStream) || !valueOutlivesAppearance(ctx, doc, alloc, annotDict, apStream)) {
					return widgetBaked, apStream
				}
				failedWidget, failed = annotObj, err
				return widgetKept, ast.PdfStream{}
			}
			if !built {
				if widgetDrawsNothing(ctx, doc, alloc, annotDict) {
					// Nothing to draw and nothing lost: the widget goes with
					// the form rather than outliving it as a field.
					return widgetDropped, ast.PdfStream{}
				}
				if ok && appearanceShowsValue(ctx, doc, alloc, annotDict, apStream) {
					return widgetBaked, apStream
				}
				failedWidget, failed = annotObj, undrawnError(ctx, doc, alloc, annotDict)
				return widgetKept, ast.PdfStream{}
			}
			apStream = generated
		}
		return widgetBaked, apStream
	})
	if failed == nil {
		return nil
	}
	return flattenFieldError(ctx, doc, alloc, failedWidget, failed)
}

// undrawnError says what a widget shows that the flatten cannot draw, for
// a widget that stores no appearance for its state, that litho could not
// draw one for, and that [widgetDrawsNothing] does not know to be blank.
func undrawnError(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict) error {
	fieldType, value := inheritedFieldTypeAndValue(ctx, doc, alloc, annotDict)
	rect, err := document.ResolveArray(ctx, doc, annotDict["Rect"])
	if err != nil || len(rect) < 4 {
		return errors.New("the widget's /Rect does not resolve to a rectangle to draw in")
	}
	rect = document.ResolveRectangle(ctx, doc, rect)
	if document.Float(rect[2]) == document.Float(rect[0]) || document.Float(rect[3]) == document.Float(rect[1]) {
		return errors.New("the widget's /Rect has no area to draw in")
	}
	if appearanceCharacteristicsPaint(ctx, doc, annotDict, true) {
		// A widget whose /MK states a colour is drawn from it: what is left
		// is a caption or an icon.
		return errors.New("the caption or icon the widget's /MK states cannot be drawn")
	}
	if fieldType == "" {
		return errors.New("the widget names no field type to draw its value by")
	}
	// The value itself stays out of the message: a form holds what its
	// users typed.
	return fmt.Errorf("the %s value of a /%s field cannot be drawn", valueKind(value), fieldType)
}

// valueKind names the PDF type of a field value for an error message.
func valueKind(v ast.PdfObject) string {
	switch v.(type) {
	case nil, ast.PdfNull:
		return "missing"
	case ast.PdfString:
		return "string"
	case ast.PdfName:
		return "name"
	case ast.PdfArray:
		return "array"
	}
	return "unreadable"
}

// flattenFieldError wraps cause as the [ErrFlattenIncomplete] of the field
// the widget annotObj presents, its name cut as a message quotes it.
func flattenFieldError(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotObj ast.PdfObject, cause error) error {
	name := "?"
	if _, _, _, path, ok := widgetFieldIdentity(ctx, doc, alloc, fieldname.NewPartials(ctx, doc), annotObj); ok && path != nil {
		name = path.Shown()
	}
	return fmt.Errorf("%w: field %q: %w", ErrFlattenIncomplete, name, cause)
}

// widgetOutcome is what flattening a page does with one of its annotations.
type widgetOutcome int

const (
	// widgetKept stays in /Annots.
	widgetKept widgetOutcome = iota
	// widgetDropped leaves /Annots and the structure tree, drawing nothing.
	widgetDropped
	// widgetBaked leaves /Annots, its appearance drawn into the page content.
	widgetBaked
)

// flattenPageWidgets draws into the page's content the appearance of each
// annotation decide bakes, and removes from /Annots every annotation it bakes
// or drops. decide sees each annotation that resolves to a dictionary, and
// returns the appearance to draw with [widgetBaked]. An annotation whose /Rect
// cannot place a drawing is kept instead of baked.
//
// Each appearance is drawn as a form XObject placed on the widget's /Rect as a
// viewer places it, by ISO 32000-1, 12.5.5, Algorithm 8.1: its /BBox,
// transformed by its /Matrix, is scaled and translated onto /Rect (see
// [annot.Placement], which litho's renderer and [BakeAnnotations] place by
// too). A plain translation to the /Rect corner drew any appearance whose box
// is offset, sized apart from /Rect, or rotated by /Matrix somewhere else
// than the viewer showed it. The drawing goes inside the marked content tags
// gives it (see [flattenTags] and [untaggedTags]); with nil tags it goes in
// unmarked. All page-dict mutations (XObject resource additions, /Contents
// append, /Annots trim) are
// accumulated into a single draft and written with exactly one
// [writer.ObjAllocator.AllocAt] call per page, the same invariant
// [applyStampToPages] follows, so concurrent mutations cannot clobber each
// other.
//
// # Corpus evidence
//
//   - pdfjs issue18058.pdf, issue9367.pdf, bug1723568.pdf, issue17069.pdf,
//     bug1899804.pdf, issue16384.pdf: the translation drew a flattened page
//     13773, 9098, 6584, 5058, 3827 and 2096 pixels apart from its source in
//     litho's rendering at 72 dpi. Placed by Algorithm 8.1, each of the 15
//     pages across all corpora that drew apart draws like its source.
//   - verapdf PDF_UA-1 7.18.1-t03-pass-d.pdf, pdfjs bug1723568.pdf: carry a
//     widget whose /Rect has no area, which the translation drew at the full
//     size of its /BBox.
func flattenPageWidgets(
	ctx context.Context,
	doc *document.Document,
	alloc *writer.ObjAllocator,
	page *document.Page,
	tags *flattenTags,
	decide func(annotObj ast.PdfObject, annotDict ast.PdfDict) (widgetOutcome, ast.PdfStream),
) {
	// Start from the latest pending version of the page dict so the edit
	// composes correctly with any prior mutation that has already
	// rewritten this page, its /Annots included.
	baseDict := latestPageDict(alloc, page)

	annotsObj, ok := baseDict["Annots"]
	if !ok {
		return
	}
	annots, err := resolveArrayAllocFirst(ctx, alloc, doc, annotsObj)
	if err != nil || annots == nil {
		return
	}

	var (
		entries          []flatEntry
		xobjectAdditions []stampResource
		baked            int
	)

	for _, annotObj := range annots {
		annotDict, err := resolveDictAllocFirst(ctx, alloc, doc, annotObj)
		if err != nil || annotDict == nil {
			doc.Logger.Debug("resolving annotation dict failed during flatten",
				slog.Any("err", err),
			)
			entries = append(entries, flatEntry{obj: annotObj, kept: true})
			continue
		}

		outcome, apStream := decide(annotObj, annotDict)
		switch outcome {
		case widgetKept:
			entries = append(entries, flatEntry{obj: annotObj, dict: annotDict, kept: true})
			continue
		case widgetDropped:
			tags.drop(ctx, alloc, doc, annotObj, annotDict)
			continue
		case widgetBaked:
			// Drawn below.
		}

		rect, ok := widgetRect(ctx, doc, annotDict)
		if !ok {
			entries = append(entries, flatEntry{obj: annotObj, dict: annotDict, kept: true})
			continue
		}
		form := asFormXObject(apStream)
		placement, ok := annot.Placement(ctx, doc, annotDict["Rect"], form.Dict)
		if !ok {
			entries = append(entries, flatEntry{obj: annotObj, dict: annotDict, kept: true})
			continue
		}
		// A /Rect with no width or no height scales the appearance to
		// nothing (Algorithm 8.1), so the viewer shows nothing of it and the
		// widget leaves drawing nothing.
		if placement.Det() == 0 {
			tags.drop(ctx, alloc, doc, annotObj, annotDict)
			continue
		}

		apRef := alloc.Alloc(form)
		xobjName := ast.PdfName(fmt.Sprintf("FlatAP%d", apRef.ObjectNum))

		// On a tagged page the appearance is tagged under the widget's
		// structure element, or marked as an artifact when it had none (see
		// flattenTags).
		open, closing := tags.bake(ctx, alloc, doc, page, annotObj, annotDict)

		// string(): PdfName.String already adds the slash, and "//Name Do"
		// names no XObject, so the flattened appearance never drew.
		entries = append(entries, flatEntry{
			obj: annotObj,
			op:  fmt.Sprintf("\n%sq %s cm /%s Do Q%s", open, matrixOperands(placement), string(xobjName), closing),
			box: geom.Rect{
				Min: geom.Point{X: min(rect[0], rect[2]), Y: min(rect[1], rect[3])},
				Max: geom.Point{X: max(rect[0], rect[2]), Y: max(rect[1], rect[3])},
			},
		})
		xobjectAdditions = append(xobjectAdditions, stampResource{
			category: "XObject", name: xobjName, ref: apRef,
		})
		baked++
	}
	if baked > 0 {
		xobjectAdditions = append(xobjectAdditions, bakeCoveringAnnotations(ctx, doc, alloc, page, baseDict, entries)...)
	}

	var (
		remainingAnnots ast.PdfArray
		stampOps        []string
	)
	for _, e := range entries {
		if e.op != "" {
			stampOps = append(stampOps, e.op)
		}
		if e.kept {
			remainingAnnots = append(remainingAnnots, e.obj)
		}
	}

	// No widgets were flattenable, nothing to write.
	if len(stampOps) == 0 && len(remainingAnnots) == len(annots) {
		return
	}

	newDict := make(ast.PdfDict, len(baseDict)+1)
	maps.Copy(newDict, baseDict)

	// Merge XObject additions into /Resources.
	if len(xobjectAdditions) > 0 {
		newResources := mergeStampResources(ctx, doc, alloc, baseDict, page, xobjectAdditions)
		newDict["Resources"] = newResources
	}

	// Append the stamp operations to /Contents as a single new stream.
	if len(stampOps) > 0 {
		var content strings.Builder
		for _, op := range stampOps {
			content.WriteString(op)
		}
		stampStream := ast.NewStream(ast.PdfDict{}, []byte(content.String()))
		stampRef := alloc.Alloc(stampStream)
		// A flattened appearance is placed with the widget's absolute /Rect
		// coordinates, so it must start from the default graphics state rather
		// than whatever the page left in force (ISO 32000-1, 8.4.4).
		newDict["Contents"] = appendPageContents(ctx, doc, alloc, baseDict, newContentBrackets(alloc), stampRef)
	}
	// Marked content on a page that had none needs the key its /ParentTree
	// entry is filed under (ISO 32000-1, 14.7.4.4).
	if key, assigned := tags.structParents(page); assigned {
		newDict["StructParents"] = key
	}

	// Update /Annots: keep non-widget annotations, drop the rest.
	if len(remainingAnnots) > 0 {
		newDict["Annots"] = remainingAnnots
	} else {
		delete(newDict, "Annots")
	}

	alloc.AllocAt(page.Ref.ObjectNum, newDict)
}

// flatEntry is one /Annots element as [flattenPageWidgets] leaves it: kept
// in /Annots, and op, the content that draws its appearance into the page,
// with box, where a baked widget draws, in default user space.
type flatEntry struct {
	obj  ast.PdfObject
	dict ast.PdfDict
	kept bool
	op   string
	box  geom.Rect
}

// bakeCoveringAnnotations draws into the page, beneath the flattened widgets,
// each kept annotation of entries that a viewer drew beneath one of them,
// and returns the resources the drawings use.
//
// A viewer draws annotations over the page content in /Annots order (ISO
// 32000-1, 12.5.5), so a flattened widget, drawn into the content, goes
// beneath every annotation the page keeps. One that /Annots lists before a
// widget it overlaps was drawn beneath that widget, and would now cover it.
// Such an annotation keeps its place, its pop-up, its text and its action,
// and its appearance is drawn into the content in /Annots order with the
// widgets, as [BakeAnnotations] draws one: the annotation is left with an
// appearance that paints nothing. An annotation baked so is itself covered
// by none it overlaps that comes before it, which are baked too. Each is
// reported in a warning: it was not a form field, and the flatten drew it
// into the page. A widget the flatten keeps, such as a signature's, is only
// reported.
//
// # Corpus evidence
//
//   - pdfjs issue13003.pdf: a Square annotation listed second spans the text
//     field, the radio button and the combo box listed after it; flattened,
//     the square covered all three.
func bakeCoveringAnnotations(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, page *document.Page, baseDict ast.PdfDict, entries []flatEntry) []stampResource {
	view := *page
	view.Dict = baseDict
	apps, _, err := annot.Collect(ctx, doc, &view, annot.Options{Synthesize: true})
	if err != nil {
		doc.Logger.Debug("collecting the kept annotations during flatten", slog.Any("err", err))
		return nil
	}
	byRef := make(map[int]annot.Appearance, len(apps))
	for _, a := range apps {
		if a.Ref.ObjectNum != 0 {
			byRef[a.Ref.ObjectNum] = a
		}
	}

	var covered []geom.Rect
	bake := make([]*annot.Appearance, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.op != "" {
			covered = append(covered, e.box)
			continue
		}
		ref, isRef := e.obj.(ast.PdfIndirectRef)
		if !e.kept || !isRef || e.dict == nil {
			continue
		}
		a, ok := byRef[ref.ObjectNum]
		if !ok || !slices.ContainsFunc(covered, func(r geom.Rect) bool { return overlaps(r, a.Rect) }) {
			continue
		}
		if a.Subtype == "Widget" {
			// A field the flatten keeps, a signature's among them, stays as
			// it is: it is reported, not drawn into the page.
			doc.Logger.Warn("a form field the flatten keeps covers a flattened field",
				slog.Int("page_object", page.Ref.ObjectNum), slog.Int("annotation", a.Index))
			continue
		}
		bake[i] = &a
		covered = append(covered, a.Rect)
	}

	open, closing := "", ""
	if bakesArtifacts(ctx, alloc, doc) {
		open, closing = "/Artifact BMC\n", "EMC\n"
	}
	var (
		additions []stampResource
		empty     ast.PdfIndirectRef
	)
	for i, a := range bake {
		if a == nil {
			continue
		}
		ref := bakedForm(alloc, a.Stream, a.StreamRef)
		name := ast.PdfName(fmt.Sprintf("FlatAnnot%d", ref.ObjectNum))
		additions = append(additions, stampResource{category: "XObject", name: name, ref: ref})
		entries[i].op = "\n" + open + "q " + matrixOperands(a.A) + " cm /" + string(name) + " Do Q\n" + closing
		alloc.AllocAt(entries[i].obj.(ast.PdfIndirectRef).ObjectNum, hollowAnnotation(alloc, entries[i].dict, &empty))
		doc.Logger.Warn("an annotation the form flatten keeps covered a flattened field; its appearance is drawn into the page beneath the field",
			slog.Int("page_object", page.Ref.ObjectNum), slog.Int("annotation", a.Index), slog.String("subtype", string(a.Subtype)))
	}
	return additions
}

// overlaps reports whether a and b share an area.
func overlaps(a, b geom.Rect) bool {
	return min(a.Max.X, b.Max.X) > max(a.Min.X, b.Min.X) && min(a.Max.Y, b.Max.Y) > max(a.Min.Y, b.Min.Y)
}

// widgetRect returns the annotation's /Rect as x1, y1, x2, y2, and false when
// it is not an array of four numbers a drawing can be placed with.
func widgetRect(ctx context.Context, doc *document.Document, annotDict ast.PdfDict) ([4]float64, bool) {
	rectArr, err := document.ResolveArray(ctx, doc, annotDict["Rect"])
	if err != nil || len(rectArr) < 4 {
		doc.Logger.Debug("widget /Rect invalid, drawing nothing for it",
			slog.Int("len", len(rectArr)),
			slog.Any("err", err),
		)
		return [4]float64{}, false
	}
	return [4]float64{
		document.Float(rectArr[0]), document.Float(rectArr[1]),
		document.Float(rectArr[2]), document.Float(rectArr[3]),
	}, true
}

// Annotation flags that keep a viewer from showing the annotation on screen
// (ISO 32000-1, Table 165): bit 2 is Hidden and bit 6 is NoView.
const (
	annotFlagHidden = 1 << 1
	annotFlagNoView = 1 << 5
)

// annotationHiddenOrNoView reports whether the annotation's /F flags keep it
// off the displayed page, in which case [FlattenForm] drops the widget with its
// field rather than bake its appearance.
//
// ISO 32000-1, 12.5.3, Table 165 gives the flags their meaning. A Hidden
// annotation is neither displayed nor printed. A NoView one is not displayed,
// and is printed only when its Print flag is set too. Baking either appearance
// into the page content makes it visible on screen for good, and keeping the
// widget leaves a form field in a document whose interactive form (12.7) the
// flatten removes. A Hidden widget, or a NoView one that does not print, shows
// nothing on screen or on paper, so dropping it loses nothing.
//
// A NoView widget that prints is dropped too, and its printed appearance goes
// with it. Page content that shows only in print is optional content whose
// group states a print usage, and a usage dictionary sets a group's state only
// when the configuration's /AS array applies it (ISO 32000-1, 8.11.4.3 and
// 8.11.4.4). Without /AS the group keeps its /D state on screen and on paper
// alike, so no conformant construct shows the content in print alone: ISO
// 19005-1, 6.1.13 forbids optional content, and ISO 19005-2 and ISO 19005-3,
// 6.9, ISO 14289-1, 7.10 and ISO 14289-2, 8.7 forbid /AS. veraPDF reports each
// of those clauses on a flattened page holding the appearance in such a group,
// and none of them once the widget is dropped. A conforming PDF/A document
// loses nothing either way: ISO 19005-1, 6.5.3 and ISO 19005-2 to ISO 19005-4,
// 6.3.2 forbid the Hidden and NoView flags on any annotation.
//
// ToggleNoView (bit 9) inverts NoView on events a flattened page no longer
// receives, so it does not change the answer, and Invisible (bit 1) concerns
// only an annotation type with no handler, which a widget is not. A displayed
// widget whose Print flag (bit 3) is clear is not dropped: [FlattenForm] bakes
// it as the viewer shows it.
//
// # Corpus evidence
//
//   - All corpora, 618 files that mention a form: 7 carry 15 Hidden and 7
//     NoView widgets, 6 of those printed. Flattening kept every one of them
//     and a form field for 5 of the files. It now keeps none of them, and a
//     field only in pdfjs bug1847733.pdf, for 4 displayed widgets it keeps
//     for other reasons.
//   - All corpora, same files: none of the 7 outputs fails a PDF/A-2b, PDF/UA-1
//     or PDF/UA-2 rule the flatten that kept the widgets passed, and every
//     page keeps its text.
func annotationHiddenOrNoView(ctx context.Context, doc *document.Document, annotDict ast.PdfDict) bool {
	fObj, ok := annotDict["F"]
	if !ok {
		return false
	}
	resolved, err := document.ResolveObject(ctx, doc, fObj)
	if err != nil {
		doc.Logger.Debug("resolving annotation flags during flatten", slog.Any("err", err))
		return false
	}
	flags, isNum := document.Number(resolved)
	if !isNum {
		return false
	}
	return int(flags)&(annotFlagHidden|annotFlagNoView) != 0
}

// resolveWidgetAppearance extracts the /N appearance stream from a
// widget annotation dict. Handles both the direct-stream form and the
// state-dict form where /N is a dict keyed by /AS name. Returns the
// resolved stream and ok=true on success; ok=false if any step of the
// resolution failed (with a debug log explaining why). Each step reads alloc
// first, where an appearance an earlier stage built lives.
func resolveWidgetAppearance(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict) (ast.PdfStream, bool) {
	apObj, ok := annotDict["AP"]
	if !ok {
		doc.Logger.Debug("widget has no /AP, skipping flatten")
		return ast.PdfStream{}, false
	}
	apDict, err := resolveDictAllocFirst(ctx, alloc, doc, apObj)
	if err != nil || apDict == nil {
		doc.Logger.Debug("resolving widget /AP failed", slog.Any("err", err))
		return ast.PdfStream{}, false
	}
	nObj, ok := apDict["N"]
	if !ok {
		doc.Logger.Debug("widget /AP has no /N, skipping flatten")
		return ast.PdfStream{}, false
	}

	var apStream ast.PdfStream
	switch v := nObj.(type) {
	case ast.PdfStream:
		apStream = v
	default:
		// /N is a dict of states, or an indirect reference to one.
		resolved, err := resolveAllocFirst(ctx, alloc, doc, nObj)
		if err != nil {
			doc.Logger.Debug("resolving widget /N failed", slog.Any("err", err))
			return ast.PdfStream{}, false
		}
		if s, ok := resolved.(ast.PdfStream); ok {
			apStream = s
		} else if stateDict, ok := resolved.(ast.PdfDict); ok {
			asName := ast.PdfName("Off")
			if as, ok := annotDict["AS"].(ast.PdfName); ok {
				asName = as
			}
			if stateObj, ok := stateDict[asName]; ok {
				resolved2, err := resolveAllocFirst(ctx, alloc, doc, stateObj)
				if err == nil {
					if s, ok := resolved2.(ast.PdfStream); ok {
						apStream = s
					}
				}
			}
		}
	}

	if apStream.Dict == nil {
		doc.Logger.Debug("widget appearance stream unresolved, skipping")
		return ast.PdfStream{}, false
	}
	if !annot.PlacesAppearance(ctx, doc, apStream) {
		// Read as no appearance, as the renderer reads it: the stream is
		// neither drawn nor given a box from /Rect.
		doc.Logger.Debug("widget appearance stream has no usable /BBox, read as absent")
		return ast.PdfStream{}, false
	}
	return apStream, true
}

// asFormXObject returns the appearance stream with the entries a form XObject
// needs once it is invoked from page content.
//
// An appearance stream is a form XObject by virtue of where it sits (ISO
// 32000-1, 12.5.5), so a producer can omit /Subtype and readers still draw it
// through the annotation. Flattening moves it into the page's /XObject
// resources, where Do resolves it by dictionary instead, and Table 95 makes
// /Subtype /Form required there. Copying the stream unchanged left a Do that
// every reader skipped, so the tick of a checked box vanished from a
// flattened page that still reported success. A stream with no usable /BBox
// never reaches here: it is read as no appearance
// ([annot.PlacesAppearance]).
func asFormXObject(stream ast.PdfStream) ast.PdfStream {
	if _, hasSubtype := stream.Dict["Subtype"]; hasSubtype {
		return stream
	}
	dict := make(ast.PdfDict, len(stream.Dict)+2)
	maps.Copy(dict, stream.Dict)
	dict["Type"] = ast.PdfName("XObject")
	dict["Subtype"] = ast.PdfName("Form")
	// Through the original loader, so the bytes stay raw and lazy: the copied
	// dictionary still names the /Filter they are encoded with.
	return ast.NewLazyStream(dict, stream.Bytes)
}

// formNeedsAppearances reports whether the interactive form asks viewers to
// build field appearances from the field values (ISO 32000-1, 12.7.3.3). The
// form is read from alloc first.
func formNeedsAppearances(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, catalogDict ast.PdfDict) bool {
	acroForm, err := resolveDictAllocFirst(ctx, alloc, doc, catalogDict["AcroForm"])
	if err != nil || acroForm == nil {
		return false
	}
	resolved, err := document.ResolveObject(ctx, doc, acroForm["NeedAppearances"])
	if err != nil {
		return false
	}
	flag, ok := resolved.(ast.PdfBool)
	return ok && bool(flag)
}

// appearanceIsStale reports whether apStream, the stored appearance of the
// widget annotDict in a form that asks viewers to build appearances, is one a
// viewer replaces: the widget is a text or choice field's, whose appearance
// the field's value makes (ISO 32000-1, 12.7.3.3), and apStream does not show
// that value ([appearanceShowsValue]), an empty value included.
//
// # Corpus evidence
//
//   - litho/pdf filestruct_1b.pdf: the empty field hasap stores a black box,
//     which poppler 26.09.0 replaces with nothing and the flatten baked.
func appearanceIsStale(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, apStream ast.PdfStream) bool {
	switch fieldChain(ctx, doc, alloc, nil, annotDict).Type {
	case "Tx", "Ch":
		return !appearanceShowsValue(ctx, doc, alloc, annotDict, apStream)
	}
	return false
}

// valueOutlivesAppearance reports whether baking this widget's stored appearance
// would drop text the field still carries.
//
// True only when the field holds a value and the appearance paints no glyphs, so
// a widget whose appearance already draws its value flattens as before.
func valueOutlivesAppearance(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, apStream ast.PdfStream) bool {
	if !fieldHoldsText(ctx, doc, alloc, annotDict) {
		return false
	}
	data, err := doc.DecodeStream(ctx, apStream)
	if err != nil {
		// Unreadable: assume it draws nothing rather than bake an unknown.
		return true
	}
	return !bytes.Contains(data, []byte("Tj")) && !bytes.Contains(data, []byte("TJ"))
}

// appearanceShowsValue reports whether the stored appearance apStream of a
// text or choice field's widget is current for the field's value: the text it
// draws, read glyph by glyph through the forms it paints, is the value, once
// white space is left out of both. A viewer that regenerates the appearance
// (ISO 32000-1, 12.7.3.3) draws that same value, so baking the stored one
// loses nothing of what the field holds. [valueOutlivesAppearance] looks for
// a text-showing operator in the stream's bytes alone, and so misses text
// drawn by ' or " (ISO 32000-1, 9.4.3, Table 109) or by a form the appearance
// paints. An appearance that draws another text, a stale value, the asterisks
// of a password, or the options of a list, is not current.
func appearanceShowsValue(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, apStream ast.PdfStream) bool {
	fieldType, value := inheritedFieldTypeAndValue(ctx, doc, alloc, annotDict)
	if fieldType != "Tx" && fieldType != "Ch" {
		return false
	}
	text, ok := value.(ast.PdfString)
	if !ok {
		return false
	}
	want := withoutSpace(document.DecodePdfString(text))
	if want == "" {
		return false
	}
	drawn, err := typography.ExtractFormText(ctx, doc, apStream, nil)
	if err != nil {
		return false
	}
	return withoutSpace(drawn) == want
}

// withoutSpace returns s with every white space character left out.
func withoutSpace(s string) string {
	return strings.Join(strings.Fields(s), "")
}

// fieldHoldsText reports whether the widget's field is a variable-text field
// carrying a non-empty value. /FT and /V are inheritable (ISO 32000-1, 12.7.3.1),
// so both may live on an ancestor.
func fieldHoldsText(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict) bool {
	fieldType := fieldChain(ctx, doc, alloc, nil, annotDict).Type
	dict := annotDict
	var value ast.PdfObject
	seen := make(map[int]bool)
	for depth := 0; depth < maxFieldAncestorDepth && dict != nil; depth++ {
		if v, ok := dict["V"]; ok {
			value = v
			break
		}
		_, parent, ok := fieldParentAllocFirst(ctx, alloc, doc, dict, seen)
		if !ok {
			break
		}
		dict = parent
	}
	if fieldType != "Tx" && fieldType != "Ch" {
		return false
	}
	text, ok := value.(ast.PdfString)
	return ok && len(document.DecodePdfString(text)) > 0
}

// fallbackFontName and fallbackZapfName are the resource names of the
// standard Helvetica and ZapfDingbats a generated appearance falls back on.
const (
	fallbackFontName = "LithoHelv"
	fallbackZapfName = "LithoZaDb"
)

// maxFieldAncestorDepth bounds the walk up a field's /Parent chain. This is an
// anti-DoS guard, not a spec limit: ISO 32000-1, 12.7.3.1 puts no depth on the
// field tree, while a crafted file can chain parents indefinitely.
//
// A second name in this package for one walk, beside maxFieldParentDepth (32)
// in acroform_split_merge.go, which carries the measurement; the climb that
// reads a widget's field, [fieldname.Climb], reads [fieldname.MaxTreeDepth].
// Cross-referenced rather than merged: real chains stay far shallower than
// either value, so no document tells them apart.
//
// # Corpus evidence
//
//   - All corpora: the deepest real /Parent chain is 7.
const maxFieldAncestorDepth = 32

// widgetDrawsNothing reports whether a widget that stores no appearance, and
// that litho could not draw one for, would show nothing on the page anyway.
//
// A viewer builds a missing appearance from the field's value (ISO 32000-1,
// 12.7.3.3), over the colours and captions the widget's /MK states (12.5.6.19,
// Table 189). A text or choice field with no value and a button that is off
// therefore draw nothing once /MK states nothing to paint either, a check box
// or radio button that is off nothing but its /MK colours
// ([toggleOffPaints]), and a signature field nothing, its appearance coming
// from its stream alone. Such a widget can leave with the form it belonged
// to: keeping it left a form field in a document the flatten promised had
// none. A widget of any other kind, or one holding a value litho could not
// draw, is not known to be blank and stays.
//
// # Corpus evidence
//
//   - litho/pdf filestruct_1b, sigcms_2b, typedreads_1b: each kept an empty text
//     field or an unsigned signature field after flattening, and litho still
//     read it as a form field.
//   - All corpora, 617 files that mention a form: 32 flattened outputs that
//     kept a form field keep none.
func widgetDrawsNothing(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict) bool {
	fieldType, value := inheritedFieldTypeAndValue(ctx, doc, alloc, annotDict)
	if fieldType == "Btn" {
		value = buttonShownState(ctx, doc, alloc, annotDict, value)
	}
	if fieldType == "Btn" && buttonOff(value) && inheritedFieldFlags(ctx, doc, alloc, annotDict)&buttonFlagPushbutton == 0 {
		return !toggleOffPaints(ctx, doc, annotDict)
	}
	if appearanceCharacteristicsPaint(ctx, doc, annotDict, true) {
		return false
	}
	if fieldType == "Ch" && inheritedFieldFlags(ctx, doc, alloc, annotDict)&fieldFlagCombo == 0 && len(choiceOptions(ctx, doc, alloc, annotDict)) > 0 {
		// A list box shows its items whether or not one is selected.
		return false
	}
	switch fieldType {
	case "Tx", "Ch":
		switch v := value.(type) {
		case nil, ast.PdfNull:
			return true
		case ast.PdfString:
			return strings.TrimSpace(document.DecodePdfString(v)) == ""
		case ast.PdfArray:
			// A multiple-selection choice field lists its values (Table 231).
			return len(v) == 0
		}
		return false
	case "Btn":
		return buttonOff(value)
	case "Sig":
		return true
	}
	return false
}

// buttonShownState returns the state the button widget annotDict shows: the
// /AS it states, which selects its appearance (ISO 32000-1, 12.5.5 and
// 12.7.4.2.3), or else value, its field's /V. A check box group or a radio
// button group holds one /V for every widget, and each widget whose own state
// it does not name shows Off: read from /V alone, every widget of the group
// was drawn on. A push button shows no state, and value is returned for it.
//
// # Corpus evidence
//
//   - pdfjs issue12716.pdf: its seven insurance_type check boxes share the
//     /V /Other, which one of them shows; the other six state /AS /Off and
//     have no Off appearance, and flattened, all six were drawn ticked where
//     litho and poppler drew them empty.
func buttonShownState(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, value ast.PdfObject) ast.PdfObject {
	if inheritedFieldFlags(ctx, doc, alloc, annotDict)&buttonFlagPushbutton != 0 {
		// A push button holds no state to show (12.7.4.2.2).
		return value
	}
	if state, err := document.ResolveName(ctx, doc, annotDict["AS"]); err == nil && state != "" {
		return state
	}
	return value
}

// buttonOff reports whether a button field's value v leaves it off: no
// value, or the name Off (ISO 32000-1, 12.7.4.2.3).
func buttonOff(v ast.PdfObject) bool {
	switch v := v.(type) {
	case nil, ast.PdfNull:
		return true
	case ast.PdfName:
		return v == "" || v == "Off"
	}
	return false
}

// toggleOffPaints reports whether a check box or radio button that is off
// and stores no appearance for its state paints anything: its /MK
// background or border colour alone (ISO 32000-1, Table 189). Its caption
// /CA is the mark its on state shows, the character a check box draws in
// ZapfDingbats, so it is not drawn while the box is off.
//
// # Corpus evidence
//
//   - pdfjs f1040, prefilled_f1040, 160F-2019, bug1860602: each holds a
//     check box or radio button, off, with /AS /Off, no /Off appearance in
//     /AP /N and a /CA of "4" or "8", and no /BG or /BC; pdftoppm 26.11.0
//     draws the same pixels where the widget lies with annotations shown and
//     hidden, and draws the on-state mark of a checked widget of
//     bug1860602. Flattening refused the four documents.
func toggleOffPaints(ctx context.Context, doc *document.Document, annotDict ast.PdfDict) bool {
	return appearanceCharacteristicsPaint(ctx, doc, annotDict, false)
}

// appearanceCharacteristicsPaint reports whether the widget's /MK states
// something a viewer paints when it builds the widget's appearance: a background
// or border colour, and with captions set a caption or an icon (ISO 32000-1,
// Table 189).
func appearanceCharacteristicsPaint(ctx context.Context, doc *document.Document, annotDict ast.PdfDict, captions bool) bool {
	mk, err := document.ResolveDict(ctx, doc, annotDict["MK"])
	if err != nil || mk == nil {
		return false
	}
	for _, key := range []ast.PdfName{"BG", "BC"} {
		if colour, err := document.ResolveArray(ctx, doc, mk[key]); err == nil && len(colour) > 0 {
			return true
		}
	}
	if !captions {
		return false
	}
	for _, key := range []ast.PdfName{"CA", "RC", "AC"} {
		if caption, err := document.ResolveString(ctx, doc, mk[key]); err == nil && len(caption) > 0 {
			return true
		}
	}
	for _, key := range []ast.PdfName{"I", "RI", "IX"} {
		if _, has := mk[key]; has {
			return true
		}
	}
	return false
}

// formDefaultAppearance returns the interactive form's /DA string, the default
// appearance a field inherits when it declares none (ISO 32000-1, 12.7.3.3).
// The form is read from alloc first.
func formDefaultAppearance(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, catalogDict ast.PdfDict) ast.PdfObject {
	acroForm, err := resolveDictAllocFirst(ctx, alloc, doc, catalogDict["AcroForm"])
	if err != nil || acroForm == nil {
		return nil
	}
	resolved, err := document.ResolveObject(ctx, doc, acroForm["DA"])
	if err != nil {
		return nil
	}
	if _, ok := resolved.(ast.PdfString); !ok {
		return nil
	}
	return resolved
}

// generatedAppearance builds an appearance stream for a widget that stores
// none, from the value the field holds and the default-appearance string that
// says how to draw it.
//
// ISO 32000-1, 12.7.3.3 has a viewer generate the appearance of a variable-text
// field from /V and /DA when the widget carries no /AP. Flattening drops the
// widget, so a document whose fields rely on that would lose every value it
// shows, and litho used to keep such widgets rather than lose them. Drawing the
// value instead lets the flatten finish the job.
//
// The value is drawn on a single line. A text or choice field draws its string;
// a button draws a check when its value names an on-state. A field of any other
// type, or one holding nothing to show, reports false so the caller keeps the
// widget as before.
//
// # Corpus evidence
//
//   - pdfjs annotation-tx.pdf: its fields rely on a generated appearance.
func generatedAppearance(
	ctx context.Context,
	doc *document.Document,
	alloc *writer.ObjAllocator,
	catalogDict ast.PdfDict,
	annotDict ast.PdfDict,
	inheritedDA ast.PdfObject,
	fonts *textFonts,
	width, height float64,
) (ast.PdfStream, bool, error) {
	if width <= 0 || height <= 0 {
		return ast.PdfStream{}, false, nil
	}

	// The background and border /MK states are painted under the value, as
	// a viewer paints them when it builds the appearance (ISO 32000-1,
	// 12.5.6.19, Table 189).
	boxOps, borderWidth := appearanceCharacteristicsOps(ctx, doc, annotDict, width, height)

	fieldType, value := inheritedFieldTypeAndValue(ctx, doc, alloc, annotDict)
	if fieldType == "Ch" && inheritedFieldFlags(ctx, doc, alloc, annotDict)&fieldFlagCombo == 0 {
		return listBoxAppearance(ctx, doc, alloc, catalogDict, annotDict, inheritedDA, fonts, widgetBox{ops: boxOps, border: borderWidth}, value, width, height)
	}
	switch fieldType {
	case "Tx", "Ch":
		text := ""
		switch v := value.(type) {
		case ast.PdfString:
			text = choiceDisplayText(ctx, doc, alloc, annotDict, fieldType, document.DecodePdfString(v))
		case ast.PdfArray:
			// A multiple-selection choice field lists its values (ISO 32000-1,
			// Table 231), drawn as one line in the order it lists them.
			var shown []string
			for _, item := range v {
				if s, ok := item.(ast.PdfString); ok {
					shown = append(shown, choiceDisplayText(ctx, doc, alloc, annotDict, fieldType, document.DecodePdfString(s)))
				}
			}
			text = strings.Join(shown, ", ")
		}
		if strings.TrimSpace(text) == "" {
			if boxOps == "" {
				return ast.PdfStream{}, false, nil
			}
			return formXObject(boxOps, nil, width, height), true, nil
		}
		if fieldType == "Tx" && inheritedFieldFlags(ctx, doc, alloc, annotDict)&fieldFlagPassword != 0 {
			// A password field echoes its value in an unreadable form, such as
			// asterisks (ISO 32000-1, Table 228): one a character, as poppler
			// 26.11.0 draws it.
			text = strings.Repeat("*", utf8.RuneCountInString(text))
		}
		return textFieldAppearance(ctx, doc, alloc, catalogDict, annotDict, inheritedDA, fonts, widgetBox{ops: boxOps, border: borderWidth}, text, width, height)
	case "Btn":
		state := ""
		if n, ok := buttonShownState(ctx, doc, alloc, annotDict, value).(ast.PdfName); ok {
			state = string(n)
		}
		if state == "" || state == "Off" {
			if boxOps == "" {
				return ast.PdfStream{}, false, nil
			}
			return formXObject(boxOps, nil, width, height), true, nil
		}
		ap, err := checkMarkAppearance(ctx, doc, alloc, catalogDict, annotDict, inheritedDA, fonts, widgetBox{ops: boxOps, border: borderWidth}, width, height)
		if err != nil {
			return ast.PdfStream{}, false, err
		}
		return ap, true, nil
	}
	if boxOps != "" {
		return formXObject(boxOps, nil, width, height), true, nil
	}
	return ast.PdfStream{}, false, nil
}

// appearanceCharacteristicsOps draws the background and the border the
// widget's /MK states, as a viewer does when it builds the appearance (ISO
// 32000-1, 12.5.6.19, Table 189), by the one rule the renderer draws a
// field with no appearance by ([annot.WidgetBoxContent]). It returns "" when
// /MK paints neither, and how far the border reaches inside the box, 0 for
// none.
func appearanceCharacteristicsOps(ctx context.Context, doc *document.Document, annotDict ast.PdfDict, width, height float64) (string, float64) {
	content, inset := annot.WidgetBoxContent(ctx, doc, annotDict, width, height)
	return string(content), inset
}

// formXObject wraps body, drawn under the fonts resources, as a form XObject
// of the widget's size.
func formXObject(body string, fonts ast.PdfDict, width, height float64) ast.PdfStream {
	dict := ast.PdfDict{
		"Type":     ast.PdfName("XObject"),
		"Subtype":  ast.PdfName("Form"),
		"FormType": ast.PdfInt(1),
		"BBox": ast.PdfArray{
			ast.PdfInt(0), ast.PdfInt(0),
			ast.PdfReal(width), ast.PdfReal(height),
		},
	}
	if len(fonts) > 0 {
		dict["Resources"] = ast.PdfDict{"Font": fonts}
	}
	return ast.NewStream(dict, []byte(body))
}

// choiceDisplayText returns the text a choice field shows for its value
// value: the display text of the /Opt entry that pairs it as its export value
// (ISO 32000-1, 12.7.4.4, Table 231), or value itself. A field of another
// type shows its value.
func choiceDisplayText(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, fieldType ast.PdfName, value string) string {
	if fieldType != "Ch" {
		return value
	}
	dict := annotDict
	seen := make(map[int]bool)
	for depth := 0; depth < maxFieldAncestorDepth && dict != nil; depth++ {
		if optObj, ok := dict["Opt"]; ok {
			opts, err := document.ResolveArray(ctx, doc, optObj)
			if err != nil {
				return value
			}
			for _, o := range opts {
				pair, err := document.ResolveArray(ctx, doc, o)
				if err != nil || len(pair) < 2 {
					continue
				}
				export, ok1 := pair[0].(ast.PdfString)
				display, ok2 := pair[1].(ast.PdfString)
				if ok1 && ok2 && document.DecodePdfString(export) == value {
					return document.DecodePdfString(display)
				}
			}
			return value
		}
		_, parent, ok := fieldParentAllocFirst(ctx, alloc, doc, dict, seen)
		if !ok {
			break
		}
		dict = parent
	}
	return value
}

// inheritedFieldTypeAndValue reads /FT and /V from the widget or the nearest
// ancestor that states them (ISO 32000-1, 12.7.3.1).
func inheritedFieldTypeAndValue(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict) (ast.PdfName, ast.PdfObject) {
	fieldType := fieldChain(ctx, doc, alloc, nil, annotDict).Type
	var value ast.PdfObject
	dict := annotDict
	seen := make(map[int]bool)
	for depth := 0; depth < maxFieldAncestorDepth && dict != nil; depth++ {
		if v, ok := dict["V"]; ok {
			if resolved, err := document.ResolveObject(ctx, doc, v); err == nil {
				value = resolved
			}
			break
		}
		_, parent, ok := fieldParentAllocFirst(ctx, alloc, doc, dict, seen)
		if !ok {
			break
		}
		dict = parent
	}
	return fieldType, value
}

// widgetBox is what a widget's /MK paints under its value: the content
// that paints it and the width of the border it strokes, 0 for none.
type widgetBox struct {
	ops    string
	border float64
}

// textFieldAppearance draws text, the value of a text or choice field, inside
// the widget's box as [layoutFieldText] lays it out, over the box /MK paints.
//
// # Corpus evidence
//
//   - pdfjs issue12963.pdf: carries a Cyrillic value WinAnsi cannot express.
func textFieldAppearance(
	ctx context.Context,
	doc *document.Document,
	alloc *writer.ObjAllocator,
	catalogDict ast.PdfDict,
	annotDict ast.PdfDict,
	inheritedDA ast.PdfObject,
	fonts *textFonts,
	box widgetBox,
	text string,
	width, height float64,
) (ast.PdfStream, bool, error) {
	fontName, size, colourOps := parseDefaultAppearance(widgetDefaultAppearance(ctx, doc, alloc, annotDict, inheritedDA))
	if colourOps == "" {
		colourOps = "0 g"
	}
	font, err := valueFont(ctx, doc, alloc, catalogDict, fonts, fontName, text)
	if err != nil {
		return ast.PdfStream{}, false, err
	}
	fieldType, _ := inheritedFieldTypeAndValue(ctx, doc, alloc, annotDict)
	layout := layoutBox(ctx, doc, alloc, catalogDict, annotDict, fieldType, width, height, box.border, size)
	drawnSize, runs := layoutFieldText(text, font, layout)
	body, err := fieldTextBody(box.ops, "", colourOps, font, layout, drawnSize, runs)
	if err != nil {
		return ast.PdfStream{}, false, err
	}
	return formXObject(body, font.res, width, height), true, nil
}

// valueFont returns the font that draws text under the /DA font fontName.
// The /DA font draws through WinAnsiEncoding, so the text has to be
// expressible in it. Text that is not, such as a Cyrillic value, would
// otherwise reach a viewer as raw UTF-8 bytes decoded one by one through
// CP1252, i.e. mojibake: it is drawn with a program fonts offers that covers
// it, embedded as a Type0 font, matched to the /DA font's family.
func valueFont(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, catalogDict ast.PdfDict, fonts *textFonts, fontName, text string) (*fieldFont, error) {
	if _, ok := winAnsiEncode(text); !ok {
		return embeddedFieldFont(ctx, doc, alloc, fonts, standardFontOf(ctx, doc, alloc, catalogDict, fontName), text)
	}
	res, resourceName, err := appearanceFont(ctx, doc, alloc, catalogDict, fontName, fonts)
	if err != nil {
		return nil, err
	}
	standard := ""
	if resourceName == fallbackFontName {
		standard = fieldTextHelvetica
	}
	// The font name comes from the document's /DA, so it is spelled by the
	// writer: written raw, a name holding white space, a delimiter or a "#"
	// reads back as another name (ISO 32000-1, 7.3.5), and the Tf selects no
	// font. One holding a NUL has no spelling at all, and the widget stays.
	return winAnsiFieldFont(ctx, doc, alloc, fonts, res, resourceName, standard)
}

// widgetDefaultAppearance returns the /DA string the widget draws its value
// with: its own, or the nearest ancestor field's, since /DA is inheritable
// (ISO 32000-1, 12.7.3.3), or else the form's, inheritedDA. A field shown by
// several widgets states it once, on the field.
func widgetDefaultAppearance(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotDict ast.PdfDict, inheritedDA ast.PdfObject) string {
	dict := annotDict
	seen := make(map[int]bool)
	for depth := 0; depth < maxFieldAncestorDepth && dict != nil; depth++ {
		if s, err := document.ResolveString(ctx, doc, dict["DA"]); err == nil && s != "" {
			return document.DecodePdfString(s)
		}
		_, parent, ok := fieldParentAllocFirst(ctx, alloc, doc, dict, seen)
		if !ok {
			break
		}
		dict = parent
	}
	if s, ok := inheritedDA.(ast.PdfString); ok {
		return document.DecodePdfString(s)
	}
	return ""
}

// standardFontOf returns the standard 14 font the /DA font fontName stands
// for, to match a program to: the /BaseFont of the form's /DR font of that
// name, or Helvetica.
func standardFontOf(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, catalogDict ast.PdfDict, fontName string) string {
	res, ok := formFont(ctx, doc, alloc, catalogDict, fontName)
	if !ok {
		return "Helvetica"
	}
	dict, err := resolveDictAllocFirst(ctx, alloc, doc, res)
	if err != nil || dict == nil {
		return "Helvetica"
	}
	base, err := document.ResolveName(ctx, doc, dict["BaseFont"])
	if err != nil || base == "" {
		return "Helvetica"
	}
	return string(base)
}

// checkMarkSizeFactor scales the side of a check box inside its padding
// into the size of an auto-sized mark. Not a spec value: ISO 32000-1,
// 12.7.4.2.3 leaves the mark's look to the /MK caption and the viewer, so it
// is Acrobat's (see [checkMarkAppearance]).
const checkMarkSizeFactor = 1.036

// checkMarkAppearance draws the mark of a check box or radio button that is
// on, as Acrobat draws it: the character /MK /CA names (ISO 32000-1, Table
// 189) in ZapfDingbats, a check (4) when it names none and a bullet (l) for
// a radio button, in the colour and at the size /DA sets (12.7.3.3), over the
// box /MK paints. An auto size (0 Tf) is checkMarkSizeFactor times the
// shorter side less 1 point and the border's width on each edge. The mark is
// centred across the box by its advance width and set on the line of the
// font's bounding box as a text value is ([layoutFieldText]). The circle is
// drawn as a disc instead, as Acrobat draws it ([annot.CircleMarkPath]).
//
// # Corpus evidence
//
//   - pdfjs resetform.pdf, evaljs.pdf, bug1724918.pdf, issue14705.pdf,
//     issue14023.pdf: 18 × 18 check boxes with a 1-point border draw "4" at
//     14.532 points from 2.853 4.081.
//   - pdfjs issue13003.pdf: a 22.757 × 21.567 box with a border draws it at
//     18.225 points; js-colors.pdf: an 18 × 21.964 box with none at 16.515.
func checkMarkAppearance(
	ctx context.Context,
	doc *document.Document,
	alloc *writer.ObjAllocator,
	catalogDict ast.PdfDict,
	annotDict ast.PdfDict,
	inheritedDA ast.PdfObject,
	fonts *textFonts,
	box widgetBox,
	width, height float64,
) (ast.PdfStream, error) {
	fontName, size, colourOps := parseDefaultAppearance(widgetDefaultAppearance(ctx, doc, alloc, annotDict, inheritedDA))
	if colourOps == "" {
		colourOps = "0 g"
	}
	if dot, ok := annot.CircleMarkPath(ctx, doc, annotDict, width, height); ok {
		body := fmt.Sprintf("%sq\n%s\n%sf\nQ\n", box.ops, colourOps, dot)
		return formXObject(body, nil, width, height), nil
	}
	mark := byte('4')
	if inheritedFieldFlags(ctx, doc, alloc, annotDict)&buttonFlagRadio != 0 {
		mark = 'l'
	}
	if mk, err := document.ResolveDict(ctx, doc, annotDict["MK"]); err == nil && mk != nil {
		if ca, err := document.ResolveString(ctx, doc, mk["CA"]); err == nil && len(ca) > 0 {
			mark = ca[0]
		}
	}

	var (
		fontObj  ast.PdfObject
		resource = fallbackZapfName
	)
	if obj, ok := formFont(ctx, doc, alloc, catalogDict, fontName); ok && standardFontOf(ctx, doc, alloc, catalogDict, fontName) == "ZapfDingbats" {
		fontObj, resource = obj, fontName
	} else {
		ref, err := fonts.zapfDingbats(alloc)
		if err != nil {
			return ast.PdfStream{}, err
		}
		fontObj = ref
	}
	var operand bytes.Buffer
	if _, err := writer.SerializeName(&operand, ast.PdfName(resource)); err != nil {
		return ast.PdfStream{}, fmt.Errorf("the /DA names a font with no PDF spelling: %w", err)
	}

	if size <= 0 {
		size = max(checkMarkSizeFactor*(min(width, height)-2*(1+box.border)), 1)
	}
	advance, ok := typography.Standard14Width("ZapfDingbats", typography.Standard14CodeGlyph("ZapfDingbats", mark))
	if !ok {
		advance = 0
	}
	lineHeight, descent, _ := typography.Standard14LineMetrics("ZapfDingbats")
	x := (width - float64(advance*size)/1000) / 2
	y := float64((height-float64(lineHeight*size)/1000)/2) + float64(descent*size)/1000
	inset := max(box.border, 1)
	body := fmt.Sprintf("%sq\n%s %s %s %s re\nW\nn\nBT\n%s\n%s %s Tf\n%s %s Td\n%s Tj\nET\nQ\n",
		box.ops,
		formatFloat(inset), formatFloat(inset), formatFloat(max(width-2*inset, 0)), formatFloat(max(height-2*inset, 0)),
		colourOps, operand.String(), formatFloat(size), formatFloat(x), formatFloat(y), escapePdfString([]byte{mark}))
	return formXObject(body, ast.PdfDict{ast.PdfName(resource): fontObj}, width, height), nil
}

// appearanceFont returns the font the generated appearance draws with and the
// name it is reached by inside the stream's own resources.
//
// The form's /DR holds the fonts a /DA names (ISO 32000-1, 12.7.2). When the
// document does not supply one, a standard Helvetica is written, once an edit
// ([textFonts.standardFont]): the alternative is drawing nothing, and
// Helvetica is one of the standard 14 a viewer knows without embedding. It is
// written with its widths and font descriptor, which ISO 32000-2, 9.6.2.2
// requires of a standard font ([typography.WriteStandard14Font]). That leaves
// the output short of a PDF/A font-embedding requirement, which remediation
// fixes separately.
//
// The value is shown as WinAnsiEncoding bytes, one a character, which a
// composite /DR font reads through its CMap as codes of its own (ISO 32000-1,
// 9.7.6): under UniJIS-UTF16-H two bytes make one code, and the widget showed
// glyphs that have nothing to do with the value. Such a font is passed over
// as if /DR held none.
//
// # Corpus evidence
//
//   - pdfjs issue12294.pdf: its text fields name MSGothic, a Type0 font under
//     UniJIS-UTF16-H, and a value set on any of them drew an appearance from
//     which litho's text extraction read none of the value back.
func appearanceFont(
	ctx context.Context,
	doc *document.Document,
	alloc *writer.ObjAllocator,
	catalogDict ast.PdfDict,
	fontName string,
	fonts *textFonts,
) (ast.PdfObject, string, error) {
	if fontObj, ok := formFont(ctx, doc, alloc, catalogDict, fontName); ok && !compositeFont(ctx, doc, alloc, fontObj) {
		return fontObj, fontName, nil
	}
	ref, err := fonts.standardFont(alloc)
	if err != nil {
		return nil, "", err
	}
	return ref, fallbackFontName, nil
}

// compositeFont reports whether fontObj is a Type0 font (ISO 32000-1, 9.7),
// whose codes its CMap reads.
func compositeFont(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fontObj ast.PdfObject) bool {
	dict, err := resolveDictAllocFirst(ctx, alloc, doc, fontObj)
	if err != nil || dict == nil {
		return false
	}
	subtype, err := document.ResolveName(ctx, doc, dict["Subtype"])
	return err == nil && subtype == "Type0"
}

// formFont returns the font the form's /DR names fontName (ISO 32000-1,
// 12.7.2), and whether it names one.
func formFont(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, catalogDict ast.PdfDict, fontName string) (ast.PdfObject, bool) {
	if fontName == "" {
		return nil, false
	}
	acroForm, err := resolveDictAllocFirst(ctx, alloc, doc, catalogDict["AcroForm"])
	if err != nil || acroForm == nil {
		return nil, false
	}
	dr, err := resolveDictAllocFirst(ctx, alloc, doc, acroForm["DR"])
	if err != nil || dr == nil {
		return nil, false
	}
	fonts, err := resolveDictAllocFirst(ctx, alloc, doc, dr["Font"])
	if err != nil || fonts == nil {
		return nil, false
	}
	fontObj, ok := fonts[ast.PdfName(fontName)]
	return fontObj, ok
}

// parseDefaultAppearance reads the font name, size and colour operators out of
// a /DA string such as "/Helv 9 Tf 0 g" (ISO 32000-1, 12.7.3.3).
//
// The colour is whatever precedes the g, rg or k operator, so a /DA stating a
// grey, RGB or CMYK fill is carried across unchanged.
//
// The font name is returned decoded ([daFontName]), as the /DR key it names is.
func parseDefaultAppearance(da string) (fontName string, size float64, colourOps string) {
	tokens := strings.Fields(da)
	for i, tok := range tokens {
		switch tok {
		case "Tf":
			if i >= 2 {
				fontName = daFontName(tokens[i-2])
				if v, err := strconv.ParseFloat(tokens[i-1], 64); err == nil {
					size = v
				}
			}
		case "g", "rg", "k":
			operands := colourOperandCount(tok)
			if i >= operands {
				colourOps = strings.Join(tokens[i-operands:i+1], " ")
			}
		}
	}
	return fontName, size, colourOps
}

// daFontName decodes the name a /DA writes before its Tf. A /DA holds
// content-stream operators (ISO 32000-1, 12.7.3.3), so its font name is a name
// object whose "#" escapes the lexer decodes (ISO 32000-1, 7.3.5), and the /DR
// font dictionary it selects from is keyed by the decoded name: "/Helv#20Bold"
// names the key "Helv Bold".
//
// The token is split at white space only, so it can hold more than one name:
// "//Helvetica" is the empty name and the name Helvetica, and Tf takes the one
// next to its size. The last name in the token is therefore the font. A token
// holding no name keeps its spelling, less a leading solidus.
//
// # Corpus evidence
//
//   - All corpora: 13 files write a /DA font token this changes, each a
//     "//Helvetica" style run on an annotation flattening does not draw, so
//     flattening them writes the same content.
func daFontName(tok string) string {
	lex := lexer.NewLexer(ioat.NewReader(strings.NewReader(tok), int64(len(tok)), 0))
	name, found := "", false
	for range len(tok) {
		t, err := lex.NextToken()
		if err != nil || t.Type == lexer.TokenEOF {
			break
		}
		if t.Type == lexer.TokenName {
			name, found = strings.TrimPrefix(t.Value, "/"), true
		}
	}
	if !found {
		return strings.TrimPrefix(tok, "/")
	}
	return name
}

// colourOperandCount returns how many numbers a fill-colour operator takes.
func colourOperandCount(op string) int {
	switch op {
	case "g":
		return 1
	case "rg":
		return 3
	case "k":
		return 4
	}
	return 0
}

// winAnsiEncode renders s in the encoding the generated appearance's font
// declares, and reports whether every character could be expressed.
//
// ISO 32000-1, Annex D.2 defines WinAnsiEncoding, which covers Latin text and
// nothing else. A caller that cannot express its value must not draw it: the
// bytes would be decoded one per character and shown as mojibake.
func winAnsiEncode(s string) ([]byte, bool) {
	out, err := charmap.Windows1252.NewEncoder().Bytes([]byte(s))
	if err != nil {
		return nil, false
	}
	return out, true
}

// escapePdfString renders s as a PDF literal string, escaping the three
// characters that would otherwise end it or start an escape (ISO 32000-1,
// 7.3.4.2).
func escapePdfString(s []byte) string {
	var b strings.Builder
	b.WriteByte('(')
	for i := range s {
		switch s[i] {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteByte(s[i])
		case '\n', '\r':
			// A generated appearance draws one line; a newline inside the value
			// would otherwise break the string across the content stream.
			b.WriteByte(' ')
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte(')')
	return b.String()
}

// formatFloat writes a number the way a content stream expects: no exponent,
// no trailing zeros, and no floating-point noise. Rounding to four decimals is
// far finer than a PDF unit (1/72 inch) can show and keeps the output
// byte-identical between runs.
func formatFloat(v float64) string {
	s := strconv.FormatFloat(v, 'f', 4, 64)
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

// generatedWidgetAppearance measures the widget and draws its value into a form
// XObject sized to match.
//
// A widget whose /MK /R turns it (ISO 32000-1, 12.5.6.19, Table 189) is laid
// out upright in a box of /Rect's sides swapped for a quarter turn, and the
// form's /Matrix turns that box counterclockwise by /R, so Algorithm 8.1
// (12.5.5) maps it back onto /Rect with the value reading along the turned
// widget, as a viewer builds it. Laid out in /Rect as it stands, the value of
// a widget turned a quarter ran across it and was cut by its box.
func generatedWidgetAppearance(
	ctx context.Context,
	doc *document.Document,
	alloc *writer.ObjAllocator,
	catalogDict ast.PdfDict,
	annotDict ast.PdfDict,
	inheritedDA ast.PdfObject,
	fonts *textFonts,
) (ast.PdfStream, bool, error) {
	rect, err := document.ResolveArray(ctx, doc, annotDict["Rect"])
	if err != nil || len(rect) < 4 {
		// A widget whose /Rect does not resolve has nowhere to be drawn: it
		// is not built, and the caller decides whether it showed anything.
		return ast.PdfStream{}, false, nil //nolint:nilerr // an unreadable /Rect is a widget with no place, not a failure of the flatten
	}
	rect = document.ResolveRectangle(ctx, doc, rect)
	width := math.Abs(document.Float(rect[2]) - document.Float(rect[0]))
	height := math.Abs(document.Float(rect[3]) - document.Float(rect[1]))
	turn := widgetRotation(ctx, doc, annotDict)
	if turn == 90 || turn == 270 {
		width, height = height, width
	}
	ap, built, err := generatedAppearance(ctx, doc, alloc, catalogDict, annotDict, inheritedDA, fonts, width, height)
	if built && turn != 0 {
		ap.Dict["Matrix"] = rotationMatrix(turn, width, height)
	}
	return ap, built, err
}

// widgetRotation returns the widget's /MK /R, the degrees it is turned
// counterclockwise on the page, as 0, 90, 180 or 270 (ISO 32000-1, Table 189).
// A value that is not a multiple of 90, which the table rules out, reads as 0.
func widgetRotation(ctx context.Context, doc *document.Document, annotDict ast.PdfDict) int {
	mk, err := document.ResolveDict(ctx, doc, annotDict["MK"])
	if err != nil || mk == nil {
		return 0
	}
	r, err := document.ResolveInt(ctx, doc, mk["R"])
	if err != nil || r%90 != 0 {
		return 0
	}
	return int((r%360 + 360) % 360) // fits int: in [0, 360)
}

// rotationMatrix returns the /Matrix that turns a form whose box is [0 0 width
// height] counterclockwise by turn degrees, a multiple of 90, keeping the
// turned box at the origin's corner.
func rotationMatrix(turn int, width, height float64) ast.PdfArray {
	m := [6]float64{1, 0, 0, 1, 0, 0}
	switch turn {
	case 90:
		m = [6]float64{0, 1, -1, 0, height, 0}
	case 180:
		m = [6]float64{-1, 0, 0, -1, width, height}
	case 270:
		m = [6]float64{0, -1, 1, 0, 0, width}
	}
	out := make(ast.PdfArray, len(m))
	for i, v := range m {
		out[i] = ast.PdfReal(v)
	}
	return out
}

// fieldChain reads the /Parent chain of the widget or field node annotObj,
// whose dictionary is annotDict, as every walk of the form reads it
// ([fieldname.Climb]), objects read from alloc first.
func fieldChain(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, annotObj ast.PdfObject, annotDict ast.PdfDict) fieldname.Chain {
	return fieldname.Climb(annotObj, annotDict,
		func(obj ast.PdfObject) (ast.PdfDict, error) { return resolveDictAllocFirst(ctx, alloc, doc, obj) },
		func(obj ast.PdfObject) (ast.PdfName, error) { return document.ResolveName(ctx, doc, obj) })
}
