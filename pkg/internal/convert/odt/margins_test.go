package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestMargins_Caller checks where the body and the border of a page of a
// border, a padding and a header go under the margins a caller gives: the
// body at the margin, the border inside it, and the header between them.
func TestMargins_Caller(t *testing.T) {
	const (
		cm = 72 / 2.54
		// 1 point of border and 10 of padding.
		edge = 11.0
	)
	d := doc{
		autoStyles: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm" fo:border="1pt solid #000000" fo:padding="10pt"/>` +
			`<style:header-style><style:header-footer-properties svg:height="26pt" fo:margin-bottom="6pt"/></style:header-style></style:page-layout>`,
		masters: `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p>HEAD</text:p></style:header></style:master-page>`,
		body:    `<text:p>body</text:p>`,
	}
	for _, tc := range []struct {
		name string
		m    office.PageMargins
		// body are the distances of the body from the page's top and
		// left, frame those of the border.
		body, frame [2]float64
	}{
		{"own", office.PageMargins{}, [2]float64{2*cm + edge + 26, 2*cm + edge}, [2]float64{2 * cm, 2 * cm}},
		{"wide", office.PageMargins{Points: [4]float64{150, 0, 0, 100}, Set: [4]bool{css.Top: true, css.Left: true}}, [2]float64{150, 100}, [2]float64{2 * cm, 100 - edge}},
		{"none", office.PageMargins{Set: [4]bool{css.Top: true, css.Left: true}}, [2]float64{edge + 20, edge}, [2]float64{0, 0}},
	} {
		b := newTestBuilder(t, d)
		b.pages = newPageFlow(b, office.Options{Margins: tc.m})
		b.document(odfBody(b))
		if b.err != nil {
			t.Fatalf("%s: %v", tc.name, b.err)
		}
		box := b.pages.buildGeom(b.styles.Master("Standard"), false, true, true).box
		inset := box.Frame.Inset
		if !near(box.Margin[css.Top], tc.body[0], 0.1) || !near(box.Margin[css.Left], tc.body[1], 0.1) ||
			!near(inset[css.Top], tc.frame[0], 0.1) || !near(inset[css.Left], tc.frame[1], 0.1) {
			t.Errorf("%s: body at %v, border at %v, want %v and %v down and in", tc.name, box.Margin, inset, tc.body, tc.frame)
		}
	}
}
