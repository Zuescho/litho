package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestConvert_HeaderLeavesOutItsLastLineSlack sizes a header of three
// lines at 150 % spacing as Writer does: the room the spacing adds under
// the last line is not counted, so the body lies as far below the
// header's last line as under a header at 100 % (see [pageFlow.measure]).
func TestConvert_HeaderLeavesOutItsLastLineSlack(t *testing.T) {
	first := func(lh string) float64 {
		t.Helper()
		pl := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm"/>` +
			`<style:header-style><style:header-footer-properties fo:min-height="0.1cm" fo:margin-bottom="0.5cm"/></style:header-style></style:page-layout>`
		styles := `<style:style style:name="LH" style:family="paragraph"><style:paragraph-properties fo:line-height="` + lh + `"/></style:style>`
		masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header>` +
			`<text:p text:style-name="LH">A</text:p><text:p text:style-name="LH">B</text:p><text:p text:style-name="LH">C</text:p></style:header></style:master-page>`
		res := convertDoc(t, doc{styles: styles, autoStyles: pl, masters: masters, body: `<text:p>Body</text:p>`}.pack(t), office.Options{})
		ls := lines(res.Pages[0])
		if len(ls) != 4 {
			t.Fatalf("lines %+v", ls)
		}
		return ls[3].y - ls[2].y
	}
	single, wide := first("100%"), first("150%")
	if got, want := wide, single; !near(got, want, 0.3) {
		t.Errorf("body baseline %.2f below the header's last at 150 %%, want %.2f (%.2f at 100 %%)", got, want, single)
	}
}
