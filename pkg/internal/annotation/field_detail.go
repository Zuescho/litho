package annotation

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// Field flags, bit n of /Ff being 1<<(n-1) (ISO 32000-1, Tables 221, 226 and
// 230).
const (
	fieldFlagReadOnly    = 1 << 0
	fieldFlagRequired    = 1 << 1
	fieldFlagRadio       = 1 << 15
	fieldFlagPushbutton  = 1 << 16
	fieldFlagCombo       = 1 << 17
	fieldFlagEdit        = 1 << 18
	fieldFlagMultiSelect = 1 << 21
)

// widgetPlace is where a widget annotation shows its field: the 1-based page
// whose /Annots lists it, and its normalized rectangle.
type widgetPlace struct {
	page int
	rect [4]float64
}

// fieldCollector gathers what one reading of the interactive form records, the
// walk of the pages' /Annots and of the field tree alike.
type fieldCollector struct {
	// formData maps a field's fully qualified name to its value as text, and
	// calcScripts to the script of its calculate action.
	formData, calcScripts map[string]string
	// fields describes each terminal field, once, in document order, and
	// index maps its name to its place there. The listing is built from
	// fields in place, so a field is held once.
	fields []models.FormField
	index  map[string]int
	// buttonOpts holds, by place in fields, the export values the /Opt array
	// of a button field holds, which name its items only once its widgets
	// have given its states (see [buttonOptions]).
	buttonOpts map[int][]string
	// buttons holds, by name, what the nodes of a button field state and
	// show (see [fieldCollector.settleButtons]).
	buttons map[string]*buttonValue
	// stateSets holds, by place in fields, the states of a field that shows
	// many (see [fieldCollector.hasState]).
	stateSets map[int]map[string]struct{}
	// widgets maps the object number of a widget a page's /Annots lists to
	// where it shows, and pages the object number of a page to its 1-based
	// number, for a widget only its /P places.
	widgets map[int]widgetPlace
	pages   map[int]int
	// objNames maps the object number of a field to its fully qualified
	// name, the first the walk gave it, which the calculation order (/CO)
	// lists fields by.
	objNames map[int]string
	// scripts holds the text of each calculate script written as an object
	// of its own, by object number: the fields that share one hold one copy.
	scripts map[int]string
	// reached holds the object numbers of the nodes the walks read, which
	// tells the page widgets no walk from a root reached.
	reached map[int]bool
	// text counts the bytes of text the walk has made, and textLimit bounds
	// it (see [fieldCollector.take]).
	text, textLimit int64
}

// newFieldCollector returns an empty [fieldCollector] for doc.
func newFieldCollector(doc *document.Document) *fieldCollector {
	return &fieldCollector{
		formData:    make(map[string]string),
		calcScripts: make(map[string]string),
		index:       make(map[string]int),
		buttonOpts:  make(map[int][]string),
		buttons:     make(map[string]*buttonValue),
		stateSets:   make(map[int]map[string]struct{}),
		widgets:     make(map[int]widgetPlace),
		pages:       make(map[int]int),
		objNames:    make(map[int]string),
		scripts:     make(map[int]string),
		reached:     make(map[int]bool),
		textLimit:   limits.MaxFormTextBytes(doc.Limits()),
	}
}

// stringEntryBytes is what [fieldCollector.take] counts for the entry that
// holds a string beside its text: a string header.
const stringEntryBytes = 16

// optionEntryBytes is what [fieldCollector.take] counts for the entry that
// holds an option beside its text: two string headers.
const optionEntryBytes = 32

// take counts n more bytes of text against the walk's bound,
// [limits.MaxFormTextBytes], and reports whether the walk's text still fits
// it. The walk stops once it does not, with [fieldCollector.textError]: the
// text of a field tree is bounded by the input only up to the names, options
// and values its nodes repeat.
func (col *fieldCollector) take(n int) bool {
	col.text += int64(n)
	return col.text <= col.textLimit
}

// textError returns the error of a walk whose text passed its bound.
func (col *fieldCollector) textError() error {
	return fmt.Errorf("%w: its names, values and options pass %d bytes", fieldname.ErrFormTooLarge, col.textLimit)
}

// names returns the names of the terminal fields, in document order.
func (col *fieldCollector) names() []string {
	out := make([]string, len(col.fields))
	for i := range col.fields {
		out[i] = col.fields[i].Name
	}
	return out
}

// fieldInheritance holds the entries a field node takes from the nearest
// ancestor that states them, its own first (ISO 32000-1, 12.7.3.1, Table 220:
// /FT, /Ff and /V; Table 229: /MaxLen). /Opt (Tables 227 and 231) is read
// the same way, since the widgets of a choice or button field are its kids and
// the field states it.
type fieldInheritance struct {
	ft     string
	ff     int
	maxLen int
	opt    ast.PdfObject
	v      ast.PdfObject
	// optFrom and vFrom are the object numbers of the nodes that stated opt
	// and v, 0 for none or a node written directly, which key a unit of the
	// walk (see [fieldVisit]).
	optFrom, vFrom int
}

// inheritedKey is the part of a [fieldInheritance] that keys a unit of the
// walk: the objects it inherits are named by the node that stated them.
type inheritedKey struct {
	ft                         string
	ff, maxLen, optFrom, vFrom int
}

// key returns the [inheritedKey] of inh.
func (inh fieldInheritance) key() inheritedKey {
	return inheritedKey{ft: inh.ft, ff: inh.ff, maxLen: inh.maxLen, optFrom: inh.optFrom, vFrom: inh.vFrom}
}

// with returns the entries obj, the field node dict, holds: its own where it
// states them, inh's otherwise.
func (inh fieldInheritance) with(ctx context.Context, doc *document.Document, obj ast.PdfObject, dict ast.PdfDict) fieldInheritance {
	cur := inh
	from := 0
	if ref, ok := obj.(ast.PdfIndirectRef); ok {
		from = ref.ObjectNum
	}
	if ft, err := document.ResolveName(ctx, doc, dict["FT"]); err == nil && ft != "" {
		cur.ft = string(ft)
	}
	if ffObj, ok := dict["Ff"]; ok {
		if ff, err := document.ResolveInt(ctx, doc, ffObj); err == nil {
			cur.ff = int(ff & math.MaxInt32) // fits int: masked to 31 bits, which hold every flag ISO 32000-1 defines
		}
	}
	if mlObj, ok := dict["MaxLen"]; ok {
		if ml, err := document.ResolveInt(ctx, doc, mlObj); err == nil && ml >= 0 && int64(ml) <= int64(maxFieldMaxLen) {
			cur.maxLen = int(ml) // fits int: at most maxFieldMaxLen, checked above
		}
	}
	if opt, ok := dict["Opt"]; ok {
		cur.opt, cur.optFrom = opt, from
	}
	if v, ok := dict["V"]; ok {
		cur.v, cur.vFrom = v, from
	}
	return cur
}

// maxFieldMaxLen bounds the /MaxLen a field reports. It is an anti-DoS guard,
// not spec-mandated: Table 229 sets no bound, and a caller sizing an input from
// the value must not be handed one past what 32-bit platforms hold. No real
// form limits a text field to anywhere near a billion characters.
const maxFieldMaxLen = 1 << 30

// describe records what dict, the terminal node obj of the field name whose
// own and inherited entries are inh, tells of the field: its type, flags and
// options when it is the field's first terminal node, and in every case the
// widget it is and the states it shows. It reports false when the walk's text
// passed its bound ([fieldCollector.take]).
func (col *fieldCollector) describe(ctx context.Context, doc *document.Document, obj ast.PdfObject, dict ast.PdfDict, name string, inh fieldInheritance) bool {
	i, recorded := col.index[name]
	if !recorded {
		f := models.FormField{Name: name}
		buttonOpt, ok := col.describeField(ctx, doc, &f, inh)
		if !ok {
			return false
		}
		i = len(col.fields)
		col.fields = append(col.fields, f)
		col.index[name] = i
		if len(buttonOpt) > 0 {
			col.buttonOpts[i] = buttonOpt
		}
	}
	f := &col.fields[i]
	if f.Type == models.FormFieldCheckbox || f.Type == models.FormFieldRadio {
		states := onStates(ctx, doc, dict)
		col.button(name).show(ctx, doc, dict, states, inh.v)
		for _, state := range states {
			if col.hasState(i, f.States, state) {
				continue
			}
			if !col.take(stringEntryBytes + len(state)) {
				return false
			}
			f.States = append(f.States, state)
			if set := col.stateSets[i]; set != nil {
				set[state] = struct{}{}
			}
		}
	}
	if place, ok := col.widgetPlace(ctx, doc, obj, dict); ok {
		f.Widgets = append(f.Widgets, models.FormWidget{PageNumber: place.page, Rect: place.rect})
	}
	return true
}

// widgetPlace returns where obj, a terminal field node with dictionary dict,
// shows as a widget: on the page whose /Annots lists it, else on the page its
// /P names. A node that is no widget, or that no page shows, has none.
func (col *fieldCollector) widgetPlace(ctx context.Context, doc *document.Document, obj ast.PdfObject, dict ast.PdfDict) (widgetPlace, bool) {
	if ref, ok := obj.(ast.PdfIndirectRef); ok {
		if place, listed := col.widgets[ref.ObjectNum]; listed {
			return place, true
		}
	}
	// A widget carries /Subtype /Widget (ISO 32000-1, 12.5.6.19). A node with
	// neither that nor a /Rect is a field that no annotation presents.
	subtype, err := document.ResolveName(ctx, doc, dict["Subtype"])
	if err != nil {
		// A /Subtype that is not a name names no widget.
		return widgetPlace{}, false
	}
	if _, hasRect := dict["Rect"]; subtype != "Widget" && (subtype != "" || !hasRect) {
		return widgetPlace{}, false
	}
	// /P is optional (Table 164), and a viewer shows only the annotations a
	// page's /Annots lists. A widget no page lists, whose /P names a page, is
	// placed there all the same: that is the page it was made for.
	p, ok := dict["P"].(ast.PdfIndirectRef)
	if !ok {
		return widgetPlace{}, false
	}
	page, ok := col.pages[p.ObjectNum]
	if !ok {
		return widgetPlace{}, false
	}
	return widgetPlace{page: page, rect: normalizedRect(ctx, doc, dict["Rect"])}, true
}

// maxScannedStates is the most appearance states of one field
// [fieldCollector.hasState] compares one by one; past it, a set holds them.
// It is a cost guard, not spec-mandated: a check box or radio button group
// shows a handful of states, and a crafted one whose widgets show thousands
// each made the walk quadratic in them.
const maxScannedStates = 16

// hasState reports whether states, the appearance states the field at place
// i of the walk has recorded, holds state. A field of more than
// [maxScannedStates] states keeps them in a set too.
func (col *fieldCollector) hasState(i int, states []string, state string) bool {
	if len(states) <= maxScannedStates {
		return slices.Contains(states, state)
	}
	set := col.stateSets[i]
	if set == nil {
		set = make(map[string]struct{}, len(states))
		for _, s := range states {
			set[s] = struct{}{}
		}
		col.stateSets[i] = set
	}
	_, ok := set[state]
	return ok
}

// buttonValue is what the nodes of one check box or radio button group, the
// field dictionaries and widgets of one fully qualified name, say of its
// value.
type buttonValue struct {
	// value is the /V the nodes with a /T of their own state, and stated
	// whether one does; contradicted reports that two of them state
	// different ones.
	value                string
	stated, contradicted bool
	// kid reports a /V on a node with no /T, a widget of its field.
	kid bool
	// shown is the state a widget shows other than Off, "" for none, and
	// agreed whether the widget's own or inherited /V names it. drawn
	// reports a widget that states what it shows.
	shown         string
	agreed, drawn bool
}

// button returns the [buttonValue] of the button field name.
func (col *fieldCollector) button(name string) *buttonValue {
	b := col.buttons[name]
	if b == nil {
		b = &buttonValue{}
		col.buttons[name] = b
	}
	return b
}

// state records value, the /V of a node, which has a /T of its own when named
// is true.
func (b *buttonValue) state(value string, named bool) {
	switch {
	case !named:
		b.kid = true
	case b.stated && b.value != value:
		b.contradicted = true
	default:
		b.value, b.stated = value, true
	}
}

// show records what widget shows: its appearance state /AS (ISO 32000-1,
// 12.5.5), one of states, the on states it has an appearance for, or off. The
// widget whose /V, v, names the state it shows speaks for the field before
// one that shows a state its /V does not name, the last such widget as the
// last /V read stands for the field.
func (b *buttonValue) show(ctx context.Context, doc *document.Document, widget ast.PdfDict, states []string, v ast.PdfObject) {
	as, err := document.ResolveName(ctx, doc, widget["AS"])
	if err != nil || as == "" {
		return
	}
	b.drawn = true
	state := nameValue(as)
	if as == "Off" || !slices.Contains(states, state) {
		return
	}
	if stated, err := document.ResolveName(ctx, doc, v); err == nil && nameValue(stated) == state {
		b.shown, b.agreed = state, true
	} else if b.shown == "" {
		b.shown = state
	}
}

// settleButtons gives the check boxes and radio button groups whose nodes do
// not agree on a value the one their widgets show, as a viewer draws them. A
// field has one value (ISO 32000-1, 12.7.3.1, Table 220) and the widgets show
// it by their appearance states (12.7.4.2.4): where two nodes of one name
// state different values, or where only a widget with no name of its own
// states one, the entries alone do not say which holds. Widgets that say
// nothing of what they show leave the value as it is.
//
// # Corpus evidence
//
//   - pdfjs issue15096.pdf: the two kids of the radio group Group1 are named
//     Group1 too, one showing Choice2 with the /V Choice2 and the other
//     Choice1 with the /V Off, and the group read as Off.
func (col *fieldCollector) settleButtons() {
	for name, b := range col.buttons {
		if !b.drawn || (b.stated || !b.kid) && !b.contradicted {
			continue
		}
		if col.formData[name] = b.shown; b.shown == "" {
			col.formData[name] = "Off"
		}
	}
}

// complete finishes f, the field at place i of the walk, whose value is value
// when stated is true: its value, and the items of a button field.
func (col *fieldCollector) complete(f *models.FormField, i int, value string, stated bool) {
	f.Value = value
	// A button that states no value reads as what its widgets show, its off
	// appearance when none of them shows another (ISO 32000-1, 12.7.4.2.3).
	if !stated && (f.Type == models.FormFieldCheckbox || f.Type == models.FormFieldRadio) {
		f.Value = "Off"
		if b := col.buttons[f.Name]; b != nil && b.shown != "" {
			f.Value = b.shown
		}
	}
	f.Options = append(f.Options, buttonOptions(col.buttonOpts[i], f.States)...)
}

// describeField sets the type, flags, options and selections of f from inh,
// the entries its first terminal node holds and inherits, and returns the
// export values of a button field's /Opt. It reports false when the text it
// decoded passed the walk's bound.
func (col *fieldCollector) describeField(ctx context.Context, doc *document.Document, f *models.FormField, inh fieldInheritance) ([]string, bool) {
	f.Type = fieldType(inh.ft, inh.ff)
	f.ReadOnly = inh.ff&fieldFlagReadOnly != 0
	f.Required = inh.ff&fieldFlagRequired != 0
	switch f.Type {
	case models.FormFieldText:
		f.MaxLen = inh.maxLen
	case models.FormFieldCombo, models.FormFieldList:
		f.Editable = f.Type == models.FormFieldCombo && inh.ff&fieldFlagEdit != 0
		f.MultiSelect = inh.ff&fieldFlagMultiSelect != 0
		var ok bool
		if f.Options, ok = col.choiceOptions(ctx, doc, inh.opt); !ok {
			return nil, false
		}
		if f.MultiSelect {
			if f.Values, ok = col.choiceSelections(ctx, doc, inh.v); !ok {
				return nil, false
			}
		}
	case models.FormFieldCheckbox, models.FormFieldRadio:
		// Each entry is a text string (ISO 32000-1, 12.7.4.2.4). One of
		// another shape keeps its position, so the entries after it still
		// line up with their widgets' states.
		opt, err := document.ResolveArray(ctx, doc, inh.opt)
		if err != nil {
			return nil, true
		}
		var buttonOpt []string
		for _, entry := range opt {
			export := ""
			if s, err := document.ResolveString(ctx, doc, entry); err == nil {
				export = document.DecodePdfString(s)
			}
			// The entry is counted as the option it may become.
			if !col.take(optionEntryBytes + len(export)) {
				return nil, false
			}
			buttonOpt = append(buttonOpt, export)
		}
		return buttonOpt, true
	case models.FormFieldButton, models.FormFieldSignature, models.FormFieldXFA:
		// No option, selection or length applies to these.
	}
	return nil, true
}

// fieldType returns the kind of a field whose /FT is ft and whose field flags
// are ff (ISO 32000-1, 12.7.4), "" for a field that states no type litho
// knows.
func fieldType(ft string, ff int) models.FormFieldType {
	switch ft {
	case "Tx":
		return models.FormFieldText
	case "Btn":
		switch {
		case ff&fieldFlagPushbutton != 0:
			return models.FormFieldButton
		case ff&fieldFlagRadio != 0:
			return models.FormFieldRadio
		default:
			return models.FormFieldCheckbox
		}
	case "Ch":
		if ff&fieldFlagCombo != 0 {
			return models.FormFieldCombo
		}
		return models.FormFieldList
	case "Sig":
		return models.FormFieldSignature
	}
	return ""
}

// choiceOptions returns the items of a choice field's /Opt array opt: a text
// string is an export value the field also shows, and an array of two holds
// the export value and the text shown (ISO 32000-1, Table 231). An entry of
// another shape is skipped. It reports false when the text it decoded passed
// the walk's bound.
func (col *fieldCollector) choiceOptions(ctx context.Context, doc *document.Document, opt ast.PdfObject) ([]models.FormFieldOption, bool) {
	arr, err := document.ResolveArray(ctx, doc, opt)
	if err != nil {
		return nil, true
	}
	var out []models.FormFieldOption
	for _, entry := range arr {
		res, err := document.ResolveObject(ctx, doc, entry)
		if err != nil {
			continue
		}
		var o models.FormFieldOption
		switch v := res.(type) {
		case ast.PdfString:
			o.Value = document.DecodePdfString(v)
		case ast.PdfArray:
			if len(v) != 2 {
				continue
			}
			export, errExport := document.ResolveString(ctx, doc, v[0])
			shown, errShown := document.ResolveString(ctx, doc, v[1])
			if errExport != nil || errShown != nil {
				continue
			}
			o = models.FormFieldOption{Value: document.DecodePdfString(export), Label: document.DecodePdfString(shown)}
			if o.Label == o.Value {
				o.Label = ""
			}
		default:
			continue
		}
		if !col.take(optionEntryBytes + len(o.Value) + len(o.Label)) {
			return nil, false
		}
		out = append(out, o)
	}
	return out, true
}

// choiceSelections returns the selections of a choice field whose value is v:
// each text string of an array, in its order, or the one string v is (ISO
// 32000-1, Table 230). It reports false when the text it decoded passed the
// walk's bound.
func (col *fieldCollector) choiceSelections(ctx context.Context, doc *document.Document, v ast.PdfObject) ([]string, bool) {
	res, err := document.ResolveObject(ctx, doc, v)
	if err != nil {
		return nil, true
	}
	var items ast.PdfArray
	switch val := res.(type) {
	case ast.PdfString:
		items = ast.PdfArray{val}
	case ast.PdfArray:
		items = val
	default:
		return nil, true
	}
	var out []string
	for _, item := range items {
		s, err := document.ResolveString(ctx, doc, item)
		if err != nil {
			continue
		}
		text := document.DecodePdfString(s)
		if !col.take(stringEntryBytes + len(text)) {
			return nil, false
		}
		out = append(out, text)
	}
	return out, true
}

// buttonOptions returns the items of a check box or radio button group whose
// /Opt is opt and whose on states are states. Each widget's state names the
// export value opt holds at its position, by that position or by the value
// itself (ISO 32000-1, 12.7.4.2.4): an item's Value is the state a widget
// shows, the one the field's value holds, and its Label the export value when
// the two differ. Past [maxScannedStates] states or entries, sets hold the
// states and the items made, so a long /Opt over many states costs their sum
// rather than their product.
func buttonOptions(opt, states []string) []models.FormFieldOption {
	if len(opt) == 0 {
		return nil
	}
	shown := func(s string) bool { return slices.Contains(states, s) }
	if len(states) > maxScannedStates {
		set := make(map[string]struct{}, len(states))
		for _, s := range states {
			set[s] = struct{}{}
		}
		shown = func(s string) bool { _, ok := set[s]; return ok }
	}
	var made map[string]struct{}
	if len(opt) > maxScannedStates {
		made = make(map[string]struct{})
	}
	var out []models.FormFieldOption
	for i, export := range opt {
		state := strconv.Itoa(i)
		switch {
		case shown(state):
		case export != "" && shown(export):
			state = export
		default:
			continue
		}
		if made != nil {
			if _, dup := made[state]; dup {
				continue
			}
			made[state] = struct{}{}
		} else if slices.ContainsFunc(out, func(o models.FormFieldOption) bool { return o.Value == state }) {
			continue
		}
		o := models.FormFieldOption{Value: state, Label: export}
		if o.Label == o.Value {
			o.Label = ""
		}
		out = append(out, o)
	}
	return out
}

// onStates returns the names of the appearance states of widget other than
// Off: the keys of its normal appearance dictionary (ISO 32000-1, 12.7.4.2.3),
// sorted.
func onStates(ctx context.Context, doc *document.Document, widget ast.PdfDict) []string {
	ap, err := document.ResolveDict(ctx, doc, widget["AP"])
	if err != nil || ap == nil {
		return nil
	}
	normal, err := document.ResolveDict(ctx, doc, ap["N"])
	if err != nil || normal == nil {
		return nil
	}
	var out []string
	for key := range normal {
		if key != "Off" {
			out = append(out, nameValue(key))
		}
	}
	slices.Sort(out)
	return out
}

// normalizedRect returns the rectangle obj holds, its lower-left corner first
// (ISO 32000-1, 7.9.5), or the zero rectangle when obj is not one.
func normalizedRect(ctx context.Context, doc *document.Document, obj ast.PdfObject) [4]float64 {
	arr, err := document.ResolveArray(ctx, doc, obj)
	if err != nil || len(arr) != 4 {
		return [4]float64{}
	}
	arr = document.ResolveRectangle(ctx, doc, arr)
	var r [4]float64
	for i := range r {
		r[i] = document.Float(arr[i])
	}
	return [4]float64{min(r[0], r[2]), min(r[1], r[3]), max(r[0], r[2]), max(r[1], r[3])}
}
