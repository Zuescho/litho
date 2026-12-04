package odp

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// formControl adds the draw:control el of a page (ODF 1.3, Part 3,
// 10.3.13) as LibreOffice prints it: its frame, mark and label on the
// page ([formfield.LayerPage]), in the style its draw:style-name and
// draw:text-style-name state ([formfield.ODFLayerStyle]), and its value
// or checked mark ([formfield.LayerWidget]). When the conversion writes
// form fields and the form element it names (13.5) is of a kind a field
// takes ([formfield.ODFField]), the value or mark is the widget of a
// field; otherwise it prints on the page with the rest. A push button
// prints and becomes no field. A control that does not print
// (form:printable false) is none; one turned by a draw:transform, one
// naming no element of the page's office:forms and one of another kind
// print nothing, with a warning.
//
// # Corpus evidence
//
//   - probe, odp: gotenberg/gotenberg:9.10.3 prints a slide's text, list,
//     drop-down list, combo box, check box and push button controls with
//     exportFormFields false and true alike: each control's value or
//     label shows on the page, in its frame where its style draws one.
func (r *reader) formControl(el *odf.Element, pc *pageCtx) {
	fe := r.pageForms[el.A(odf.NSDraw, "control")]
	if fe == nil {
		r.warn("form-controls", warn.FormWidgetOmitted, warn.Omitted, "form controls whose element the forms do not hold are not drawn")
		return
	}
	if fe.A(odf.NSForm, "printable") == "false" {
		return
	}
	f, ok := formfield.ODFField(fe, r.fields)
	if ok && formfield.Bound(&f) {
		r.warn("form-field-limit", warn.LimitReached, warn.Omitted, formfield.CutMessage)
	}
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	w, okW := odf.Length(el.A(odf.NSSVG, "width"))
	h, okH := odf.Length(el.A(odf.NSSVG, "height"))
	if !ok && fe.Name.Local != "button" || !okW || !okH || w <= 0 || h <= 0 || el.A(odf.NSDraw, "transform") != "" {
		r.warn("form-controls", warn.FormWidgetOmitted, warn.Omitted, "form controls that are turned, of no size or of a kind no form field takes are not drawn")
		return
	}
	fonts, st := r.fonts, formfield.ODFLayerStyle(r.styles, pc.scope, el)
	page := func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
		return formfield.LayerPage(ctx, fonts, fe, st, box)
	}
	ff := slides.FormField{Box: typeset.Rect{X: x, Y: y, Width: w, Height: h}, Field: f, Page: page}
	switch {
	case ok && r.formFields:
		r.fields++
		ff.Face = func(ctx context.Context, box typeset.Rect) (typeset.Rect, []typeset.Fragment, []typeset.Fragment) {
			return formfield.LayerWidget(ctx, fonts, fe, &f, st, box)
		}
	case ok:
		ff.Page = func(ctx context.Context, box typeset.Rect) []typeset.Fragment {
			return formfield.LayerFlat(ctx, fonts, fe, &f, st, box)
		}
	}
	r.pageFields = append(r.pageFields, ff)
}
