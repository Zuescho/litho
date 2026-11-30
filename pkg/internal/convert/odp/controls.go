package odp

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/convert/formfield"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// formControl makes the draw:control el of a page (ODF 1.3, Part 3,
// 10.3.13) a form field of the page when the form element it names (13.5)
// is of a kind a field takes ([formfield.ODFField]): its widget, at the
// control's frame, draws what LibreOffice prints of the control
// ([formfield.ODFFace]); the page under it draws nothing, as it draws
// nothing of a control without fields. A control that does not print
// (form:printable false) is none; one turned by a draw:transform, one
// naming no element of the page's office:forms and one of another kind
// print nothing, with a warning.
func (r *reader) formControl(el *odf.Element) {
	fe := r.pageForms[el.A(odf.NSDraw, "control")]
	if fe == nil {
		r.warn("form-controls", warn.FormWidgetOmitted, warn.Omitted, "form controls whose element the forms do not hold are not drawn")
		return
	}
	if fe.A(odf.NSForm, "printable") == "false" {
		return
	}
	f, ok := formfield.ODFField(fe, r.fields)
	x, _ := odf.Length(el.A(odf.NSSVG, "x"))
	y, _ := odf.Length(el.A(odf.NSSVG, "y"))
	w, okW := odf.Length(el.A(odf.NSSVG, "width"))
	h, okH := odf.Length(el.A(odf.NSSVG, "height"))
	if !ok || !okW || !okH || w <= 0 || h <= 0 || el.A(odf.NSDraw, "transform") != "" {
		r.warn("form-controls", warn.FormWidgetOmitted, warn.Omitted, "form controls that are turned, of no size or of a kind no form field takes are not drawn")
		return
	}
	r.fields++
	fonts := r.fonts
	off := f
	off.Checked = !f.Checked
	r.pageFields = append(r.pageFields, slides.FormField{
		Box:    typeset.Rect{X: x, Y: y, Width: w, Height: h},
		Outset: formfield.ODFFrameWidth / 2,
		Field:  f,
		Face: func(ctx context.Context, box typeset.Rect) ([]typeset.Fragment, []typeset.Fragment) {
			shown := formfield.ODFFace(ctx, fonts, fe, &f, box)
			other := formfield.ODFFace(ctx, fonts, fe, &off, box)
			if f.Checked {
				return shown, other
			}
			return other, shown
		},
	})
}
