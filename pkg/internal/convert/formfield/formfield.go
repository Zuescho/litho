package formfield

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Control is one form control of a source document.
type Control struct {
	// ID is the ID of the control's layout node, from [NodeID]. The node
	// has the Role Form, so what it shows hangs from a Form structure
	// element of its own.
	ID string
	// Field is the field the control becomes, its Rect, Appearance,
	// OffAppearance and Parent left to [Attach].
	Field typeset.Field
	// Box takes the widget's rectangle from the node's box, for a control
	// of a size of its own laid out as an inline block; false takes it
	// from what the control shows, for a control whose content flows with
	// the text.
	Box bool
	// Other, when not nil, returns the appearance of the state a check box
	// or a radio button does not show, from the fragments of the state it
	// shows, in page coordinates, and the widget's rectangle. nil draws
	// nothing for that state.
	Other func(shown []typeset.Fragment, r typeset.Rect, m *typeset.Measurer) []typeset.Fragment
}

// Printed returns the PrintField attributes of the Form element of a
// control that becomes the field f, or prints as it would show: the
// attributes a reader of the structure tree finds where no widget is
// (ISO 32000-1, 14.8.5.6, Table 348). A text field, a drop-down list and
// a combo box show their value as text, the tv role; a list box takes
// [typeset.PrintList]; a check box and a radio button take cb and rb with
// their state, on or off. The description is the one the field's
// alternate name would carry: f's Description, else its Name, cut at
// [typeset.MaxFieldText] bytes.
func Printed(f *typeset.Field) typeset.PrintField {
	pf := typeset.PrintField{Role: typeset.PrintText, Desc: f.Description}
	if pf.Desc == "" {
		pf.Desc = f.Name
	}
	pf.Desc = Clip(pf.Desc)
	switch f.Kind {
	case typeset.FieldCheckBox, typeset.FieldRadio:
		pf.Role, pf.Checked = typeset.PrintCheckBox, typeset.CheckOff
		if f.Kind == typeset.FieldRadio {
			pf.Role = typeset.PrintRadio
		}
		if f.Checked {
			pf.Checked = typeset.CheckOn
		}
	case typeset.FieldList:
		pf.Role = typeset.PrintList
	case typeset.FieldText, typeset.FieldCombo:
	}
	return pf
}

// Clip returns s cut at [typeset.MaxFieldText] bytes, on a character's
// boundary, its invalid UTF-8 replaced: a text a PrintField description
// holds.
func Clip(s string) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= typeset.MaxFieldText {
		return s
	}
	cut := typeset.MaxFieldText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// Bound cuts the field f to what a PDF form field holds, and reports
// whether it cut anything: at most [typeset.MaxFieldOptions] options, the
// selections among those kept, and its name, description, value, on state
// and each option as [Clip] cuts them. A list a reader scrolls past
// thousands of items, or a name of a page's text, is cut rather than
// failing the conversion, and the converter warns of it.
func Bound(f *typeset.Field) bool {
	cut := false
	if len(f.Options) > typeset.MaxFieldOptions {
		f.Options, cut = f.Options[:typeset.MaxFieldOptions], true
		f.Selected = slices.DeleteFunc(f.Selected, func(i int) bool { return i >= typeset.MaxFieldOptions })
	}
	for _, s := range append([]*string{&f.Name, &f.Description, &f.Value, &f.OnState}, optionRefs(f.Options)...) {
		if c := Clip(*s); c != *s {
			*s, cut = c, true
		}
	}
	return cut
}

// CutMessage is the warning a converter gives when [Bound] cuts a field.
var CutMessage = fmt.Sprintf("a form field holds more than %d options or a text of more than %d bytes; the rest is left out", typeset.MaxFieldOptions, typeset.MaxFieldText)

// optionRefs returns the addresses of the options.
func optionRefs(options []string) []*string {
	out := make([]*string, len(options))
	for i := range options {
		out[i] = &options[i]
	}
	return out
}

// idPrefix starts the IDs [NodeID] makes: a control character no XML
// document holds (XML 1.0, 2.2), so no ID the source names collides.
const idPrefix = "\x1fform-"

// NodeID returns the ID of the layout node of the n-th control.
func NodeID(n int) string {
	return idPrefix + strconv.Itoa(n)
}

// formElem is a Form structure element of the layout and where its
// content first lands.
type formElem struct {
	elem *typeset.StructElem
	// page is the 0-based page of its first fragment, -1 for none.
	page int
	// at is the origin of its first fragment, in page coordinates.
	at typeset.Point
	// pages counts the pages its content lands on.
	pages int
	taken bool
}

// maxWalk bounds the fragments and elements one walk visits. Anti-DoS
// guard, not spec-mandated: the layout holds at most a million fragments
// a page, and a walk past this many gives up on the controls it has not
// placed rather than spend unbounded time.
const maxWalk = 50_000_000

// walkCheck is how many fragments or elements a walk visits between two
// checks of the context.
const walkCheck = 4096

// The room [attach] searches for the first fragment of a control that
// flows with the text, in points from its node's anchor: the first glyph
// starts where the inline box does, within flowSlack, its baseline below
// the box's top by at most maxBaselineDrop, a line of the largest text.
const (
	flowSlack       = 2
	maxBaselineDrop = 48
)

// Attach makes the controls into the form fields of the pages of res: for
// each control whose content landed on one page, it takes that content off
// the page (typeset.TakeContent) into the field's appearance, with the
// field's rectangle, and appends the field to the page's Fields, in the
// order of controls. A control whose Form element it does not find, whose
// content spans pages, or that shows nothing it can measure, stays printed
// as it is, with no field; missed counts those. A control past
// [typeset.MaxFieldsPerPage] fields on its page or [typeset.MaxFields] in
// the document stays printed as it is too, as a sheet's and a slide's do,
// rather than failing the conversion; capped counts those, for the
// converter to warn with [CapMessage]. It fails with an error wrapping
// typeset.ErrInvalidFont when a face the controls show does not load,
// which the PDF backend refuses too, and with ctx's error once ctx ends,
// the fields attached so far left in place.
func Attach(ctx context.Context, res *layout.Result, controls []*Control) (missed, capped int, err error) {
	if len(controls) == 0 || res == nil || res.Structure == nil {
		return len(controls), 0, nil
	}
	forms, owner, err := formElems(ctx, res.Structure)
	if err != nil {
		return 0, 0, err
	}
	if err := locate(ctx, res.Pages, forms, owner); err != nil {
		return 0, 0, err
	}
	byPage := map[int][]*formElem{}
	for _, f := range forms {
		if f.page >= 0 {
			byPage[f.page] = append(byPage[f.page], f)
		}
	}
	m := typeset.NewMeasurer(ctx)
	t := &takes{pages: res.Pages, owner: owner}
	attached := 0
	for _, c := range controls {
		if err := ctx.Err(); err != nil {
			t.finish()
			return 0, 0, err
		}
		switch attach(res, c, byPage, m, t, attached) {
		case attachDone:
			attached++
		case attachMissed:
			missed++
		case attachCapped:
			capped++
		}
	}
	t.finish()
	if err := m.Err(); err != nil {
		return missed, capped, fmt.Errorf("measuring form controls: %w", err)
	}
	return missed, capped, nil
}

// CapMessage is the warning a converter gives when [Attach] leaves
// controls past the caps without their field.
var CapMessage = fmt.Sprintf("a page holds more than %d form fields or the document more than %d; the rest print without their field", typeset.MaxFieldsPerPage, typeset.MaxFields)

// attachResult is what [attach] did with a control.
type attachResult uint8

const (
	attachDone attachResult = iota
	attachMissed
	attachCapped
)

// attach makes c a field of its page, the document holding attached
// fields so far, its content taken through t, and says what it did.
func attach(res *layout.Result, c *Control, byPage map[int][]*formElem, m *typeset.Measurer, t *takes, attached int) attachResult {
	anchor, ok := res.Anchors[c.ID]
	if !ok || anchor.Page < 1 || anchor.Page > len(res.Pages) {
		return attachMissed
	}
	page := anchor.Page - 1
	// The caps are checked before the search, so a page of more controls
	// than it may hold fields costs no search past them.
	if pg := res.Pages[page]; pg != nil && (attached >= typeset.MaxFields || len(pg.Fields) >= typeset.MaxFieldsPerPage) {
		return attachCapped
	}
	box, hasBox := res.Extents[c.ID]
	var best *formElem
	bestD := math.Inf(1)
	for _, f := range byPage[page] {
		if f.taken {
			continue
		}
		dx, dy := f.at.X-anchor.X, f.at.Y-anchor.Y
		if c.Box && hasBox {
			const slack = 1
			if f.at.X < box.X-slack || f.at.X > box.X+box.Width+slack || f.at.Y < box.Y-slack || f.at.Y > box.Y+box.Height+slack {
				continue
			}
		} else if dx < -flowSlack || dx > flowSlack || dy < -flowSlack || dy > maxBaselineDrop {
			continue
		}
		if d := detmath.Hypot(dx, dy); d < bestD {
			best, bestD = f, d
		}
	}
	if best == nil || best.pages != 1 {
		return attachMissed
	}
	pg := res.Pages[page]
	taken := t.take(page, best)
	var rect typeset.Rect
	if c.Box && hasBox {
		rect = box
	} else if rect, ok = m.Bounds(taken); !ok || !numeric.Positive(rect.Width) || !numeric.Positive(rect.Height) {
		t.putBack(taken)
		return attachMissed
	}
	f := c.Field
	f.Rect, f.Parent = rect, best.elem
	switch f.Kind {
	case typeset.FieldCheckBox, typeset.FieldRadio:
		var other []typeset.Fragment
		if c.Other != nil {
			other = c.Other(taken, rect, m)
		}
		if f.Checked {
			f.Appearance, f.OffAppearance = taken, other
		} else {
			f.Appearance, f.OffAppearance = other, taken
		}
	case typeset.FieldText, typeset.FieldList, typeset.FieldCombo:
		f.Appearance = taken
	}
	pg.Fields = append(pg.Fields, f)
	return attachDone
}

// takes moves the content of Form elements off their pages, a page at a
// time: the first element taken from a page splits the page's content by
// Form element in one walk, and the page loses what its taken elements
// show in one more walk when the controls move to another page or end.
// The page ends as taking each element in turn ([typeset.TakeContent])
// leaves it, at two walks a page instead of one an element.
type takes struct {
	pages []*typeset.Page
	owner map[*typeset.StructElem]*formElem
	// page is the 0-based page being taken from, -1 for none.
	page int
	// split holds the content of each Form element of page.
	split map[*typeset.StructElem][]typeset.Fragment
	// back is the content of the elements put back, in the order they
	// were, to append to page once its taken elements are removed.
	back  []typeset.Fragment
	taken bool
}

// take marks f taken and returns copies of its content on page, without
// a parent, in paint order, as [typeset.TakeContent] returns them.
func (t *takes) take(page int, f *formElem) []typeset.Fragment {
	if t.split == nil || t.page != page {
		t.finish()
		t.page = page
		t.split = typeset.SplitContent(t.pages[page].Content, func(e *typeset.StructElem) *typeset.StructElem {
			if o := t.owner[e]; o != nil {
				return o.elem
			}
			return nil
		})
	}
	f.taken = true
	t.taken = true
	return t.split[f.elem]
}

// putBack puts content taken from the page being taken from back on it,
// after everything else it shows.
func (t *takes) putBack(content []typeset.Fragment) {
	t.back = append(t.back, content...)
}

// finish removes from the page being taken from what its taken elements
// show, appends what was put back and forgets the page.
func (t *takes) finish() {
	if t.split != nil && t.taken {
		pg := t.pages[t.page]
		pg.Content = append(typeset.DropContent(pg.Content, func(e *typeset.StructElem) bool {
			o := t.owner[e]
			return o != nil && o.taken
		}), t.back...)
	}
	t.split, t.back, t.taken = nil, nil, false
}

// formElems returns the Form elements of the tree under root in preorder,
// and the Form element each element under one belongs to. ctx's error
// stops it.
func formElems(ctx context.Context, root *typeset.StructElem) ([]*formElem, map[*typeset.StructElem]*formElem, error) {
	var forms []*formElem
	owner := map[*typeset.StructElem]*formElem{}
	type item struct {
		e    *typeset.StructElem
		form *formElem
	}
	stack := []item{{e: root}}
	for steps := 0; len(stack) > 0 && steps < maxWalk; steps++ {
		if steps%walkCheck == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.e == nil {
			continue
		}
		form := it.form
		if form == nil && it.e.Role == "Form" {
			form = &formElem{elem: it.e, page: -1}
			forms = append(forms, form)
		}
		if form != nil {
			owner[it.e] = form
		}
		for i := len(it.e.Kids) - 1; i >= 0; i-- {
			stack = append(stack, item{e: it.e.Kids[i], form: form})
		}
	}
	return forms, owner, nil
}

// locate records, for each Form element, the page and origin of its first
// fragment and the pages its content lands on. ctx's error stops it.
func locate(ctx context.Context, pages []*typeset.Page, forms []*formElem, owner map[*typeset.StructElem]*formElem) error {
	if len(forms) == 0 {
		return nil
	}
	steps := 0
	for i, pg := range pages {
		if pg == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		seen := map[*formElem]bool{}
		var walk func(frags []typeset.Fragment, t typeset.Matrix, depth int)
		walk = func(frags []typeset.Fragment, t typeset.Matrix, depth int) {
			for _, fr := range frags {
				steps++
				if steps > maxWalk || steps%walkCheck == 0 && ctx.Err() != nil {
					return
				}
				var parent *typeset.StructElem
				var at typeset.Point
				switch v := fr.(type) {
				case *typeset.Text:
					parent, at = v.Parent, v.Origin
					if len(v.Glyphs) > 0 {
						at.X += v.Glyphs[0].X
						at.Y += v.Glyphs[0].Y
					}
				case *typeset.Image:
					parent, at = v.Parent, typeset.Point{X: v.Rect.X, Y: v.Rect.Y}
				case *typeset.Path:
					parent = v.Parent
					if len(v.Ops) > 0 {
						at = v.Ops[0].P[0]
					}
				case *typeset.Group:
					if v != nil && depth < limits.MaxGroupDepth {
						g := v.Transform
						if g == (typeset.Matrix{}) {
							g = typeset.Identity
						}
						walk(v.Content, then(g, t), depth+1)
					}
					continue
				}
				// owner holds no nil key: a fragment without a parent has no
				// Form element.
				f := owner[parent]
				if f == nil {
					continue
				}
				if !seen[f] {
					seen[f] = true
					f.pages++
				}
				if f.page < 0 {
					f.page = i
					f.at = typeset.Point{X: float64(t.A*at.X) + float64(t.C*at.Y) + t.E, Y: float64(t.B*at.X) + float64(t.D*at.Y) + t.F}
				}
			}
		}
		walk(pg.Content, typeset.Identity, 0)
	}
	return ctx.Err()
}

// then returns the transform that applies a, then b.
func then(a, b typeset.Matrix) typeset.Matrix {
	return typeset.Matrix{
		A: float64(a.A*b.A) + float64(a.B*b.C),
		B: float64(a.A*b.B) + float64(a.B*b.D),
		C: float64(a.C*b.A) + float64(a.D*b.C),
		D: float64(a.C*b.B) + float64(a.D*b.D),
		E: float64(a.E*b.A) + float64(a.F*b.C) + b.E,
		F: float64(a.E*b.B) + float64(a.F*b.D) + b.F,
	}
}
