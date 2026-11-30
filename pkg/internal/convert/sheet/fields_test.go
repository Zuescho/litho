package sheet

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// fieldDrawing returns a drawing of a form control at (x, y) on the
// sheet, w by h, whose widget is its whole box and draws a square.
func fieldDrawing(x, y, w, h float64) Drawing {
	return Drawing{Absolute: true, X: x, Y: y, Width: w, Height: h, Shape: true, Field: &DrawingField{
		Field: typeset.Field{Kind: typeset.FieldText, Name: "T", Value: "v"},
		Widget: func(_ context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment, bool) {
			return box, []typeset.Fragment{&typeset.Path{Ops: rectOps(box.X, box.Y, box.Width, box.Height), Fill: &typeset.Fill{Color: typeset.Black}}}, nil, true
		},
	}}
}

// TestFields_OnThePageThatHoldsThem makes a drawing that is a form
// control the field of the page that holds it whole, scaled with the
// cells, its widget in a Form element; without the option the drawing
// makes none, and a control a page cuts prints without its field, with a
// warning.
func TestFields_OnThePageThatHoldsThem(t *testing.T) {
	sh := &Sheet{Name: "S", DefaultColumnWidth: 50, DefaultRowHeight: 20, Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "a", nil)}}}}
	sh.Page = a4()
	sh.Page.Scale = 50
	sh.Drawings = []Drawing{fieldDrawing(10, 20, 100, 30)}
	out := convert(t, newDoc(sh), office.Options{FormFields: true})
	fs := out.Pages[0].Fields
	if len(fs) != 1 {
		t.Fatalf("%d fields", len(fs))
	}
	r := fs[0].Rect
	if math.Abs(r.Width-50) > 0.01 || math.Abs(r.Height-15) > 0.01 || math.Abs(r.X-(36+5)) > 0.1 || math.Abs(r.Y-(36+10)) > 0.1 {
		t.Errorf("widget %+v, want the box at half scale from the margin", r)
	}
	if fs[0].Parent == nil || fs[0].Parent.Role != "Form" || !inTree(out.Structure, fs[0].Parent) || len(fs[0].Appearance) == 0 {
		t.Errorf("field %+v", fs[0])
	}
	if plain := convert(t, newDoc(sh), office.Options{}); len(plain.Pages[0].Fields) != 0 {
		t.Error("a field without the option")
	}
	// A control across the bottom of an A4 page at 100%.
	sh.Page.Scale = 100
	sh.Rows = []Row{{Index: 100, Cells: []Cell{textCell(0, "end", nil)}}}
	sh.Drawings = []Drawing{fieldDrawing(10, 750, 100, 30)}
	cut := convert(t, newDoc(sh), office.Options{FormFields: true})
	n, warned := 0, false
	for _, pg := range cut.Pages {
		n += len(pg.Fields)
	}
	for _, w := range cut.Warnings {
		warned = warned || w.Code == warn.FormFieldOmitted
	}
	if n != 0 || !warned {
		t.Errorf("a cut control: %d fields, warned %t", n, warned)
	}
}

// TestFields_CappedPerPage reaches typeset.MaxFieldsPerPage: a page of
// more controls writes that many fields, and warns of the rest.
func TestFields_CappedPerPage(t *testing.T) {
	sh := &Sheet{Name: "S", DefaultColumnWidth: 50, DefaultRowHeight: 20, Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "a", nil)}}}}
	sh.Page = a4()
	for i := range typeset.MaxFieldsPerPage + 1 {
		sh.Drawings = append(sh.Drawings, fieldDrawing(float64(i%64)*4, float64(i/64)*4, 3, 3))
	}
	out := convert(t, newDoc(sh), office.Options{FormFields: true})
	if n := len(out.Pages[0].Fields); n != typeset.MaxFieldsPerPage {
		t.Errorf("%d fields, want the cap", n)
	}
	warned := false
	for _, w := range out.Warnings {
		warned = warned || w.Code == warn.LimitReached
	}
	if !warned {
		t.Error("no warning past the cap")
	}
}

// TestFields_CaptionOutsideTheForm holds that what a control leaves on
// the page belongs to a P element apart from the Form element of its
// widget, which holds the widget alone (ISO 14289-1, 7.18.4).
func TestFields_CaptionOutsideTheForm(t *testing.T) {
	sh := &Sheet{Name: "S", DefaultColumnWidth: 50, DefaultRowHeight: 20, Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "a", nil)}}}}
	sh.Page = a4()
	d := fieldDrawing(10, 20, 100, 30)
	d.Field.Page = func(_ context.Context, box typeset.Rect) []typeset.Fragment {
		return []typeset.Fragment{&typeset.Path{Ops: rectOps(box.X, box.Y, 5, 5), Fill: &typeset.Fill{Color: typeset.Black}}}
	}
	sh.Drawings = []Drawing{d}
	out := convert(t, newDoc(sh), office.Options{FormFields: true})
	form := out.Pages[0].Fields[0].Parent
	var caption *typeset.StructElem
	var find func(e *typeset.StructElem)
	find = func(e *typeset.StructElem) {
		for _, k := range e.Kids {
			if k.Role == "P" && caption == nil {
				caption = k
			}
			find(k)
		}
	}
	find(out.Structure)
	used := false
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Group:
				walk(v.Content)
			case *typeset.Path:
				used = used || v.Parent == form
			}
		}
	}
	walk(out.Pages[0].Content)
	if used || caption == nil || len(form.Kids) != 0 {
		t.Errorf("page content under the Form element %t, caption element %v, form kids %d", used, caption, len(form.Kids))
	}
}
