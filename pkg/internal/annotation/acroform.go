package annotation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/models"
)

// ExtractFormData extracts interactive form data (AcroForms) from the document.
// It also executes PDF JavaScript calculation scripts to resolve dynamic fields.
// It returns a list of FormFields.
func ExtractFormData(ctx context.Context, doc *document.Document) ([]models.FormField, error) {
	return extractForm(ctx, doc, false)
}

// ExtractFormFields lists every named field of the interactive form, including
// the ones nobody has filled in, in the order the field tree gives them.
//
// [ExtractFormData] reports only fields that carry a /V, which is what a caller
// asking "what did the user type" wants. Listing a form needs the other answer:
// reporting only valued fields hid the unfilled ones from Reader.FormFields,
// and left no way to discover the names to hand to Writer.SetFormField.
//
// # Corpus evidence
//
//   - pdfjs issue14301.pdf: has 660 named fields, and Reader.FormFields
//     returned none for it, because only its 320 checkboxes carry a value.
func ExtractFormFields(ctx context.Context, doc *document.Document) ([]models.FormField, error) {
	return extractForm(ctx, doc, true)
}

// HasPageWidgetField reports whether any page carries a widget annotation that
// presents a form field.
//
// The interactive form lists its fields in /AcroForm (ISO 32000-1, 12.7.2) and
// the pages carry the widgets that present them (12.5.6.19). A producer may
// write only the widget, so asking the catalog alone answers "no" for a document
// whose fields Reader.FormFields lists.
//
// The walk stops at the first field found, so a document with a large form costs
// no more than one.
//
// # Corpus evidence
//
//   - pdfjs issue12963.pdf: has 27 fields that Reader.FormFields lists and no
//     /AcroForm at all.
func HasPageWidgetField(ctx context.Context, doc *document.Document) bool {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return false
	}

	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return false
	}
	for _, page := range pages {
		if ctx.Err() != nil {
			return false
		}
		annotsObj, ok := page.Dict["Annots"]
		if !ok {
			continue
		}
		annots, err := document.ResolveArray(ctx, doc, annotsObj)
		if err != nil {
			continue
		}
		for _, annotObj := range annots {
			if _, ok, _ := widgetFieldRoot(ctx, doc, annotObj); ok {
				return true
			}
		}
	}
	return false
}

// maxFieldParentDepth bounds the walk up a widget's /Parent chain. It is an
// anti-DoS guard, not spec-mandated: ISO 32000-1, 12.7.3 describes a shallow
// field hierarchy, and a crafted file whose /Parent points back at a descendant
// would otherwise loop.
//
// The climb that reads a widget's field, [fieldname.Climb], shared by every
// walk of the form, reads it; [document.ResolveFieldParent] holds the visited
// set that does the actual work of ending a cyclic chain. It is
// [fieldname.MaxTreeDepth], the depth the descent reads, so that a widget the
// descent lists is one the climb places.
const maxFieldParentDepth = fieldname.MaxTreeDepth

// unregisteredWidgetFields returns the form fields a page carries that the
// interactive form's /Fields array does not list, and records in col where
// each widget a page lists shows (see [fieldCollector]).
//
// A widget annotation either is the field (its dictionary carries /FT and /T)
// or presents one through /Parent (ISO 32000-1, 12.5.6.19). The root of the
// field the widget belongs to is reported, so a shared parent is returned
// once. A widget whose /Parent chain climbs past [maxFieldParentDepth] returns
// [fieldname.ErrFormTooLarge]: the root it reaches there is not its field's,
// and the names listed under it would miss their first parts.
//
// The second result holds every widget a page lists that presents a field,
// registered or not, written as an object of its own: a widget the walks
// from the roots do not reach, because the /Kids of its ancestors do not
// list it, is read alone after them (see [readUnreachedWidgets]).
func unregisteredWidgetFields(
	ctx context.Context,
	doc *document.Document,
	catalog *document.Catalog,
	registered ast.PdfArray,
	col *fieldCollector,
) (ast.PdfArray, []pageWidget, error) {
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		doc.Logger.Debug("resolving pages for form widgets", "err", err)
		return nil, nil, nil
	}

	known := make(map[int]bool, len(registered))
	for _, f := range registered {
		if ref, ok := f.(ast.PdfIndirectRef); ok {
			known[ref.ObjectNum] = true
		}
	}

	var out ast.PdfArray
	var widgets []pageWidget
	for i, page := range pages {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("reading the pages' form widgets: %w", err)
		}
		if _, ok := col.pages[page.Ref.ObjectNum]; !ok {
			col.pages[page.Ref.ObjectNum] = i + 1
		}
		annotsObj, ok := page.Dict["Annots"]
		if !ok {
			continue
		}
		annotsArr, err := document.ResolveArray(ctx, doc, annotsObj)
		if err != nil {
			doc.Logger.Debug("resolving /Annots for form widgets", "err", err)
			continue
		}
		for _, annotObj := range annotsArr {
			annotDict, err := document.ResolveDict(ctx, doc, annotObj)
			if err != nil || annotDict == nil {
				continue
			}
			if subtype, err := document.ResolveName(ctx, doc, annotDict["Subtype"]); err != nil || subtype != "Widget" {
				continue
			}
			if ref, ok := annotObj.(ast.PdfIndirectRef); ok {
				// A widget two pages list shows on the first, as a viewer
				// walking the pages in order meets it.
				if _, placed := col.widgets[ref.ObjectNum]; !placed {
					col.widgets[ref.ObjectNum] = widgetPlace{page: i + 1, rect: normalizedRect(ctx, doc, annotDict["Rect"])}
				}
			}
			fieldObj, ok, tooDeep := widgetDictFieldRoot(ctx, doc, annotObj, annotDict)
			if tooDeep {
				return nil, nil, fmt.Errorf("%w: a widget's field tree climbs past %d levels", fieldname.ErrFormTooLarge, maxFieldParentDepth)
			}
			if !ok {
				continue
			}
			if widgetRef, isRef := annotObj.(ast.PdfIndirectRef); isRef {
				widgets = append(widgets, pageWidget{ref: widgetRef, dict: annotDict})
			}
			ref, ok := fieldObj.(ast.PdfIndirectRef)
			if !ok || known[ref.ObjectNum] {
				continue
			}
			known[ref.ObjectNum] = true
			out = append(out, fieldObj)
		}
	}
	return out, widgets, nil
}

// pageWidget is a widget annotation a page lists that presents a field: its
// object and its dictionary.
type pageWidget struct {
	ref  ast.PdfIndirectRef
	dict ast.PdfDict
}

// readUnreachedWidgets records into col the fields of the widgets that the
// walks from the roots of the form did not reach: the /Kids of their
// ancestors do not list them, though their /Parent names those ancestors. A
// viewer reads such a widget from its own dictionary up (pdf.js names it from
// the /T entries of its /Parent chain and types it by the nearest /FT), so
// the walk reads it alone, under the fully qualified name and with the
// entries its ancestors give it (ISO 32000-1, 12.7.3.1 and 12.7.3.2), within
// the bounds of every walk: a walk of its own counts their visits, and their
// names count against the text bound.
func readUnreachedWidgets(ctx context.Context, doc *document.Document, widgets []pageWidget, col *fieldCollector) error {
	tr := &fieldTraversal{onPath: make(map[int]bool), walked: make(map[fieldVisit]bool), places: make(map[visitPlace]int)}
	resolve := func(obj ast.PdfObject) (ast.PdfDict, error) { return document.ResolveDict(ctx, doc, obj) }
	for _, w := range widgets {
		if col.reached[w.ref.ObjectNum] {
			continue
		}
		objs, dicts := fieldname.Ancestors(w.ref, w.dict, resolve)
		parentName, inh := "", fieldInheritance{}
		for i, dict := range dicts {
			partial := ""
			if t, err := document.ResolveString(ctx, doc, dict["T"]); err == nil && t != "" {
				partial = document.DecodePdfString(t)
			}
			if partial != "" {
				if parentName != "" {
					parentName += "."
				}
				parentName += partial
				if !col.take(len(parentName)) {
					return col.textError()
				}
			}
			inh = inh.with(ctx, doc, objs[i], dict)
		}
		if err := traverseFieldsAt(ctx, doc, ast.PdfArray{w.ref}, parentName, inh, col, tr, len(dicts)); err != nil {
			return err
		}
	}
	return nil
}

// widgetFieldRoot returns the outermost field object a widget belongs to, and
// whether the widget names a form field at all. The third result reports a
// /Parent chain that goes on past [maxFieldParentDepth]: the object returned
// is then the ancestor the climb stopped at.
func widgetFieldRoot(ctx context.Context, doc *document.Document, annotObj ast.PdfObject) (ast.PdfObject, bool, bool) {
	annotDict, err := document.ResolveDict(ctx, doc, annotObj)
	if err != nil || annotDict == nil {
		return nil, false, false
	}
	if subtype, err := document.ResolveName(ctx, doc, annotDict["Subtype"]); err != nil || subtype != "Widget" {
		return nil, false, false
	}
	return widgetDictFieldRoot(ctx, doc, annotObj, annotDict)
}

// widgetDictFieldRoot is [widgetFieldRoot] for annotObj, a widget annotation
// whose dictionary annotDict the caller has resolved. The widget presents a
// field when it or an ancestor states /FT ([fieldname.Climb]): the nodes above
// the nearest statement, which may state neither /FT nor /T, do not unmake it.
// The outermost node of the field tree on the chain is the root the listing
// walks the field from ([fieldname.Chain.FieldRoot]).
func widgetDictFieldRoot(ctx context.Context, doc *document.Document, annotObj ast.PdfObject, annotDict ast.PdfDict) (ast.PdfObject, bool, bool) {
	chain := fieldname.Climb(annotObj, annotDict,
		func(obj ast.PdfObject) (ast.PdfDict, error) { return document.ResolveDict(ctx, doc, obj) },
		func(obj ast.PdfObject) (ast.PdfName, error) { return document.ResolveName(ctx, doc, obj) })
	if !chain.Field() {
		return nil, false, chain.Deep
	}
	return chain.FieldRoot, true, chain.Deep
}

// extractForm walks the interactive form once. includeEmpty selects between the
// answers of [ExtractFormData] and [ExtractFormFields].
//
// # Corpus evidence
//
//   - pdfjs issue12963.pdf: has 241 fields the interactive form does not
//     list, and Reader.FormFields reported none of them.
func extractForm(ctx context.Context, doc *document.Document, includeEmpty bool) ([]models.FormField, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, fmt.Errorf("getting catalog for AcroForm: %w", err)
	}

	// A document may carry fields the interactive form does not list. ISO
	// 32000-1, 12.7.2 says /AcroForm holds them, and 12.5.6.19 says the page
	// holds the widget that presents one; producers write the widget and forget
	// the registration, so the page is walked even when the catalog states no
	// form at all.
	acroFormObj, hasAcroForm := catalog.Dict["AcroForm"]
	var acroFormDict ast.PdfDict
	if hasAcroForm {
		acroFormDict, err = document.ResolveDict(ctx, doc, acroFormObj)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve AcroForm: %w", err)
		}
		if acroFormDict == nil {
			return nil, fmt.Errorf("AcroForm is not a dictionary")
		}
	}

	// Check for XFA forms first. If present, extract XFA data as the base
	// layer, then overlay any AcroForm fields on top (AcroForm values take
	// precedence when both exist, per the PDF spec's fallback semantics).
	// One collector counts the text of the XFA data and of the field tree
	// against one bound.
	col := newFieldCollector(doc)
	var xfaData map[string]string
	if acroFormDict != nil {
		var xfaErr error
		xfaData, xfaErr = extractXFAData(ctx, doc, acroFormDict, col)
		switch {
		case errors.Is(xfaErr, fieldname.ErrFormTooLarge):
			// The fields the XFA data alone names would be missing from
			// the listing.
			return nil, xfaErr
		case xfaErr != nil:
			// An XFA packet that is malformed or unresolvable must not
			// cost the caller the AcroForm fields. The two are separate
			// layers and the AcroForm half is still readable, so report
			// it alone rather than failing the form.
			doc.Logger.Debug("extracting XFA data; returning AcroForm fields only",
				slog.Any("err", xfaErr))
		}
	}

	xfaOnly := func() ([]models.FormField, error) {
		if len(xfaData) == 0 {
			return nil, nil
		}
		names := make([]string, 0, len(xfaData))
		for k := range xfaData {
			names = append(names, k)
		}
		sort.Strings(names)
		results := make([]models.FormField, 0, len(names))
		for _, k := range names {
			results = append(results, models.FormField{Name: k, Value: xfaData[k], Type: models.FormFieldXFA})
		}
		return results, nil
	}

	var fieldsArr ast.PdfArray
	if acroFormDict != nil {
		if fieldsObj, ok := acroFormDict["Fields"]; ok {
			fieldsArr, err = document.ResolveArray(ctx, doc, fieldsObj)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve Fields: %w", err)
			}
		}
	}
	pageFields, pageWidgets, err := unregisteredWidgetFields(ctx, doc, catalog, fieldsArr, col)
	if err != nil {
		return nil, err
	}
	if len(fieldsArr) == 0 && len(pageFields) == 0 && len(pageWidgets) == 0 {
		// Per ISO 32000-1, Table 218, /Fields may legitimately be empty: an
		// interactive form carrying only /DA, /DR or /NeedAppearances declares
		// no root fields. An empty array resolves to a nil slice, and
		// document.ResolveArray already reports a genuine type mismatch as an
		// error, so this is "no root fields" rather than a malformed entry.
		// Rejecting it made Reader.FormFields fail outright on a conformant
		// file.
		return xfaOnly()
	}

	// Start with XFA data as the base, then overlay AcroForm fields.
	maps.Copy(col.formData, xfaData)

	if len(fieldsArr) > 0 {
		if err := traverseFields(ctx, doc, fieldsArr, col); err != nil {
			return nil, fmt.Errorf("traversing form fields: %w", err)
		}
	}
	// A page's widget whose own /Parent chain ends at itself, though the
	// /Kids of a listed field hold it, is a node of that field: the walk from
	// /Fields has read it under the field's name. Read again as a field of its
	// own, it listed the field a second time under its partial name alone.
	//
	// # Corpus evidence
	//
	//   - pdfjs issue15096.pdf: the radio group Group1 lists two kids, each
	//     /T (Group1) with no /Parent, and the group was listed as
	//     "Group1.Group1" and as "Group1".
	pageFields = slices.DeleteFunc(pageFields, func(obj ast.PdfObject) bool {
		ref, ok := obj.(ast.PdfIndirectRef)
		return ok && col.reached[ref.ObjectNum]
	})
	if len(pageFields) > 0 {
		if err := traverseFields(ctx, doc, pageFields, col); err != nil {
			return nil, fmt.Errorf("traversing page form fields: %w", err)
		}
	}
	if err := readUnreachedWidgets(ctx, doc, pageWidgets, col); err != nil {
		return nil, fmt.Errorf("reading page widgets no field lists: %w", err)
	}

	col.settleButtons()

	// A field's calculate action (ISO 32000-1, 12.6.3, Table 196) computes the
	// value it displays from the values read above.
	run, err := calculationRun(ctx, doc, acroFormDict, col)
	if err != nil {
		return nil, err
	}
	var terminals []string
	if len(col.calcScripts) > 0 {
		terminals = col.names()
	}
	reasons, err := runCalculations(ctx, doc, col.calcScripts, run, terminals, col.formData)
	if err != nil {
		return nil, err
	}

	// XFA supplies names the AcroForm tree never lists; they follow the tree's
	// fields, sorted so the result stays stable. A value the tree gives a node
	// with child fields is no field of its own (ISO 32000-1, 12.7.3.1): it is
	// not listed as one.
	var extra []string
	for name := range col.formData {
		_, recorded := col.index[name]
		if _, fromXFA := xfaData[name]; !recorded && fromXFA {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)

	// Filled-in values only, unless includeEmpty, in document order. Ranging
	// the map emitted a different order on every run, which the writer's
	// determinism rule forbids and which made the Reader.FormFields order
	// unstable. The fields are completed and kept in place, so the listing
	// holds each one once.
	kept := 0
	for i := range col.fields {
		f := &col.fields[i]
		value, ok := col.formData[f.Name]
		if !ok && !includeEmpty {
			continue
		}
		col.complete(f, i, value, ok)
		f.CalculationError = reasons[f.Name]
		col.fields[kept] = *f
		kept++
	}
	// A listing of every field takes the walk's slice as it is; one that
	// leaves fields out is copied, so it does not hold the whole walk's.
	var results []models.FormField
	switch {
	case kept == len(col.fields):
		results = slices.Grow(col.fields, len(extra))
	case kept > 0 || len(extra) > 0:
		results = make([]models.FormField, kept, kept+len(extra))
		copy(results, col.fields[:kept])
	}
	for _, name := range extra {
		results = append(results, models.FormField{Name: name, Value: col.formData[name], Type: models.FormFieldXFA, CalculationError: reasons[name]})
	}
	return results, nil
}

// choiceValueSeparator joins the selections of a multi-select list box into the
// single string [models.FormField] carries. Not a spec value: ISO 32000-1,
// 12.7.4.4 stores them as an array and says nothing about presenting them.
const choiceValueSeparator = ", "

// nameValue renders a field value written as a name.
//
// A name is a byte sequence (ISO 32000-1, 7.3.5), so an appearance state like
// /Off or /Yes passes through unchanged. Producers do write text there, though,
// such as a UTF-16BE checkbox name: returning the raw bytes put a string that is
// not valid UTF-8 into [models.FormField], which the JSON encoder then rendered
// as replacement characters. Decoding is limited to the bytes that are already
// unusable as they stand, so every ASCII appearance state keeps comparing equal
// to the /AP key that names it.
//
// # Corpus evidence
//
//   - pdfjs issue19753.pdf: gives a checkbox a UTF-16BE name.
func nameValue(v ast.PdfName) string {
	if utf8.ValidString(string(v)) {
		return string(v)
	}
	return document.DecodePdfString(ast.PdfString(v))
}

// joinChoiceValue renders an array /V as text.
//
// Per ISO 32000-1, 12.7.4.4, Table 230, a choice field's value is a text string,
// or an array of them when the field allows multiple selection. Only the scalar
// forms were read, so every multi-select list box reported an empty value.
//
// # Corpus evidence
//
//   - pdfjs annotation-choice-widget.pdf: holds
//     ["Ipsum" "Amet" "Consectetur" "Elit"] in one multi-select list box, and
//     Reader.FormFields returned no value for it.
func joinChoiceValue(ctx context.Context, doc *document.Document, arr ast.PdfArray) string {
	parts := make([]string, 0, len(arr))
	for _, item := range arr {
		res, err := document.ResolveObject(ctx, doc, item)
		if err != nil {
			doc.Logger.Debug("resolving choice field selection", slog.Any("err", err))
			continue
		}
		switch v := res.(type) {
		case ast.PdfString:
			parts = append(parts, document.DecodePdfString(v))
		case ast.PdfName:
			parts = append(parts, string(v))
		}
	}
	return strings.Join(parts, choiceValueSeparator)
}

// traverseFields records into col the root fields of the list fields and
// their descendants. See [traverseFieldsAt].
func traverseFields(ctx context.Context, doc *document.Document, fields ast.PdfArray, col *fieldCollector) error {
	tr := &fieldTraversal{onPath: make(map[int]bool), walked: make(map[fieldVisit]bool), places: make(map[visitPlace]int)}
	return traverseFieldsAt(ctx, doc, fields, "", fieldInheritance{}, col, tr, 0)
}

// maxFieldTreeDepth bounds the descent DOWN a field's /Kids in
// [traverseFieldsAt]. It is an anti-DoS guard, not spec-mandated: ISO 32000-1,
// 12.7.3 describes a field hierarchy only a few levels deep, and a chain of
// direct fields nested thousands deep would otherwise grow the goroutine stack
// with it. A field or widget below it ends the listing with
// [fieldname.ErrFormTooLarge]. The signature package bounds its /Kids descent
// at the same value, and compliance at 100; [maxFieldParentDepth] bounds the
// /Parent ascent, the opposite direction. It is [fieldname.MaxTreeDepth], the
// depth SetFormField searches.
const maxFieldTreeDepth = fieldname.MaxTreeDepth

// maxFieldTreeVisits bounds the fields one [traverseFields] walk reads. It is
// an anti-DoS guard, not spec-mandated. The walk reads a field once per fully
// qualified name, and names are paths: fields that share a child under two
// differently named parents give it two names, and a chain of such pairs gives
// 2^depth names from a file that grows linearly with the depth. A real form
// reads each of its fields once, and 1<<18 sits far above the largest. A
// field past it ends the listing with [fieldname.ErrFormTooLarge].
//
// # Corpus evidence
//
//   - All corpora: the largest form tree holds 35200 fields and widgets, and
//     no field names its /Kids by reference or is reached twice.
const maxFieldTreeVisits = 1 << 18

// fieldVisit keys one unit of a [traverseFields] walk: an indirect field, or a
// /Kids array written as an object of its own, by its object number, reached
// at a place of the tree, numbered by [fieldTraversal.place]. The entries the
// walk records below it depend on nothing else, so a unit reached again adds
// nothing.
type fieldVisit struct {
	obj, place int
}

// visitPlace is where a unit of a [traverseFields] walk is reached: under the
// fully qualified name parent, with the inherited entries inh. The kids of one
// field share it, so a walk keys each unit by its number rather than by its
// name.
type visitPlace struct {
	parent string
	inh    inheritedKey
}

// fieldTraversal carries the state of one [traverseFields] walk.
type fieldTraversal struct {
	// onPath holds the fields, and the /Kids arrays written as objects of
	// their own, on the current path: one reached again there closes a cycle.
	onPath map[int]bool
	// walked holds the units already walked (see [fieldVisit]), and places
	// numbers the places they were reached at.
	walked map[fieldVisit]bool
	places map[visitPlace]int
	// visits counts the fields read, up to [maxFieldTreeVisits].
	visits int
}

// firstVisit reports whether obj, reached under parent with the inherited
// entries inh, is a unit this walk has not walked yet, and records it. A
// direct object lives in the one container that spells it out, so only its
// container can be reached twice.
func (tr *fieldTraversal) firstVisit(obj ast.PdfObject, parent string, inh fieldInheritance) bool {
	ref, ok := obj.(ast.PdfIndirectRef)
	if !ok {
		return true
	}
	key := fieldVisit{obj: ref.ObjectNum, place: tr.place(parent, inh)}
	if tr.walked[key] {
		return false
	}
	tr.walked[key] = true
	return true
}

// place returns the number of the place of the tree under the fully qualified
// name parent with the inherited entries inh, numbering it when it is new.
func (tr *fieldTraversal) place(parent string, inh fieldInheritance) int {
	key := visitPlace{parent: parent, inh: inh.key()}
	n, ok := tr.places[key]
	if !ok {
		n = len(tr.places)
		tr.places[key] = n
	}
	return n
}

// enter marks obj on the current path, and reports false when it is on it
// already. A direct object carries no object number and cannot name itself, so
// it closes no cycle and needs no mark.
func (tr *fieldTraversal) enter(obj ast.PdfObject) bool {
	ref, ok := obj.(ast.PdfIndirectRef)
	if !ok {
		return true
	}
	if tr.onPath[ref.ObjectNum] {
		return false
	}
	tr.onPath[ref.ObjectNum] = true
	return true
}

// leave clears the mark [fieldTraversal.enter] put on obj.
func (tr *fieldTraversal) leave(obj ast.PdfObject) {
	if ref, ok := obj.(ast.PdfIndirectRef); ok {
		delete(tr.onPath, ref.ObjectNum)
	}
}

// traverseFieldsAt is [traverseFields] carrying the walk's state. A /Kids
// entry naming an ancestor is a cycle: unguarded, a field whose /Kids named
// itself recursed until the goroutine stack was exhausted, a fatal runtime
// error no recover() converts, reached from Reader.FormData and
// Reader.FormFields.
//
// seen is NOT that guard, despite its name and type: it de-duplicates the
// reported ORDER, is keyed on the qualified name rather than on identity, and
// is shared across both calls in ExtractFormData so a field listed in /Fields
// and reached again from a page widget is reported once. A cyclic /Kids grows
// fullName at every level, so seen can never match and never bounded anything.
//
// The path marks are cleared on the way back out rather than kept. This walk
// collects per fully qualified name, which depends on the path taken, so the
// same field under a second parent is a different entry that must still be
// recorded: a mark that outlived its path would silently drop form data. They
// cover the /Kids arrays written as objects of their own as well as the
// fields, since the direct fields such an array holds can each name it again.
//
// What bounds the work is tr.walked, not the path: a unit reached again under
// the same name and inherited type records the same entries, so it is walked
// once ([fieldVisit]). A /Kids array that names one field twice, or that the
// direct fields it holds name again, would otherwise fan out 2^depth up to
// [maxFieldTreeDepth]. Fields that give a shared child distinct names are
// bounded by [maxFieldTreeVisits].
//
// The cycle marks and tr.walked skip only what adds nothing to the listing.
// The three bounds skip fields the listing would hold: a field past the
// depth, the count or the text the walk makes returns
// [fieldname.ErrFormTooLarge], so the listing is never cut short.
func traverseFieldsAt(ctx context.Context, doc *document.Document, fields ast.PdfArray, parentName string, inh fieldInheritance, col *fieldCollector, tr *fieldTraversal, depth int) error {
	formData, calcScripts := col.formData, col.calcScripts
	for _, fieldObj := range fields {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("traversing form fields: %w", err)
		}
		if !tr.firstVisit(fieldObj, parentName, inh) {
			continue
		}
		if depth > maxFieldTreeDepth {
			return fmt.Errorf("%w: its field tree goes deeper than %d levels", fieldname.ErrFormTooLarge, maxFieldTreeDepth+1)
		}
		if tr.visits >= maxFieldTreeVisits {
			return fmt.Errorf("%w: it holds more than %d fields", fieldname.ErrFormTooLarge, maxFieldTreeVisits)
		}
		tr.visits++
		if ref, ok := fieldObj.(ast.PdfIndirectRef); ok {
			col.reached[ref.ObjectNum] = true
		}
		fieldDict, err := document.ResolveDict(ctx, doc, fieldObj)
		if err != nil || fieldDict == nil {
			continue
		}

		// Extract partial name (/T)
		partialName := ""
		if tObj, ok := fieldDict["T"]; ok {
			tStr, err := document.ResolveString(ctx, doc, tObj)
			if err == nil && tStr != "" {
				partialName = document.DecodePdfString(tStr)
			}
		}

		// Construct fully qualified name (ISO 32000-1, 12.7.3.2). It repeats
		// its parent's at every kid, so a long name over many kids makes
		// text the file holds once: each is counted.
		fullName := parentName
		if partialName != "" {
			if fullName != "" {
				fullName = fullName + "." + partialName
			} else {
				fullName = partialName
			}
		}
		if !col.take(len(partialName) + len(fullName)) {
			return col.textError()
		}

		if ref, ok := fieldObj.(ast.PdfIndirectRef); ok && fullName != "" {
			if _, named := col.objNames[ref.ObjectNum]; !named {
				col.objNames[ref.ObjectNum] = fullName
			}
		}

		// /FT, /Ff, /V and the entries of Tables 229 and 231 are inherited
		// (ISO 32000-1, 12.7.3.1, Table 220).
		cur := inh.with(ctx, doc, fieldObj, fieldDict)
		currentFT := cur.ft

		// Extract Value (/V)
		if vObj, ok := fieldDict["V"]; ok {
			vRes, err := document.ResolveObject(ctx, doc, vObj)

			if err == nil && fullName != "" {
				value, stated := "", false
				switch currentFT {
				case "Tx":
					// Text field
					if val, ok := vRes.(ast.PdfString); ok {
						value, stated = document.DecodePdfString(val), true
					}
				case "Btn":
					// Button or Checkbox. The empty name is no state a
					// widget shows (12.7.4.2.3): the box is off.
					if val, ok := vRes.(ast.PdfName); ok {
						value, stated = nameValue(val), true
						if val == "" {
							value = "Off"
						}
					}
				default:
					// Fallback for other types or missing FT
					switch val := vRes.(type) {
					case ast.PdfString:
						value, stated = document.DecodePdfString(val), true
					case ast.PdfName:
						value, stated = nameValue(val), true
					case ast.PdfArray:
						value, stated = joinChoiceValue(ctx, doc, val), true
					}
				}
				// A node with no /T is a widget of its field, or merges into
				// it (ISO 32000-1, 12.7.3.1): its /V states no value of its
				// own, and one a producer left there stands only where the
				// field states none.
				if stated && currentFT == "Btn" {
					col.button(fullName).state(value, partialName != "")
				}
				if _, valued := formData[fullName]; stated && (partialName != "" || !valued) {
					if !col.take(len(value)) {
						return col.textError()
					}
					formData[fullName] = value
				}
			}
		}

		// Look for Calculation Scripts in Additional Actions (/AA)
		if fullName != "" {
			script, found, ok := col.calculateScript(ctx, doc, fieldDict)
			if !ok {
				return col.textError()
			}
			if found {
				calcScripts[fullName] = script
			}
		}

		// Traverse children (/Kids), unless this field already sits on the path.
		hasKids := false
		if kidsObj, ok := fieldDict["Kids"]; ok {
			kidsArr, err := document.ResolveArray(ctx, doc, kidsObj)
			if err == nil && kidsArr != nil {
				// hasKids is set even when the descent is skipped: it records
				// that this field HAS children, which is what stops it being
				// reported as a terminal field below. Skipping a cycle must
				// bound the walk without changing what gets reported.
				hasKids = true
				if err := traverseKids(ctx, doc, fieldObj, kidsObj, kidsArr, fullName, cur, col, tr, depth); err != nil {
					return err
				}
			}
		}

		// Record the terminal field itself, whether or not it carries a value,
		// and describe it, or add this widget to the field another terminal
		// node of the same name described. A field is named by /FT or /T (ISO
		// 32000-1, Table 220); producers also drop plain annotations into
		// /Fields, and those name no field at all.
		if !hasKids && fullName != "" {
			if _, isField := fieldDict["FT"]; isField || currentFT != "" || partialName != "" {
				if !col.describe(ctx, doc, fieldObj, fieldDict, fullName, cur) {
					return col.textError()
				}
			}
		}
	}
	return nil
}

// traverseKids walks kids, the /Kids array kidsObj of the field fieldObj named
// fullName, whose own and inherited entries are inh, for [traverseFieldsAt]:
// once per unit ([fieldVisit]), and not at all when the field or the array is
// already on the path.
func traverseKids(ctx context.Context, doc *document.Document, fieldObj, kidsObj ast.PdfObject, kids ast.PdfArray, fullName string, inh fieldInheritance, col *fieldCollector, tr *fieldTraversal, depth int) error {
	if !tr.enter(fieldObj) {
		return nil
	}
	defer tr.leave(fieldObj)
	if !tr.enter(kidsObj) {
		return nil
	}
	defer tr.leave(kidsObj)
	if !tr.firstVisit(kidsObj, fullName, inh) {
		return nil
	}
	return traverseFieldsAt(ctx, doc, kids, fullName, inh, col, tr, depth+1)
}

// calculateScript returns the script of the JavaScript calculate action the
// field dictionary dict holds (ISO 32000-1, 12.6.3, Table 196, entry C), and
// whether it holds one. A script written as an object of its own is decoded
// once a walk, however many fields share it. It reports false when the text
// it decoded passed the walk's bound.
func (col *fieldCollector) calculateScript(ctx context.Context, doc *document.Document, dict ast.PdfDict) (string, bool, bool) {
	aaDict, err := document.ResolveDict(ctx, doc, dict["AA"])
	if err != nil || aaDict == nil {
		return "", false, true
	}
	action, err := document.ResolveDict(ctx, doc, aaDict["C"])
	if err != nil || action == nil {
		return "", false, true
	}
	jsObj, ok := javaScriptEntry(ctx, doc, action)
	if !ok {
		return "", false, true
	}
	ref, shared := jsObj.(ast.PdfIndirectRef)
	if shared {
		if text, ok := col.scripts[ref.ObjectNum]; ok {
			return text, true, true
		}
	}
	text, ok := actionScript(ctx, doc, jsObj)
	if !ok {
		return "", false, true
	}
	if !col.take(len(text)) {
		return "", false, false
	}
	if shared {
		col.scripts[ref.ObjectNum] = text
	}
	return text, true, true
}
