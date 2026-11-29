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

// TestConvert_CellLeavesOutItsLastLineSlack sizes a table cell of one
// paragraph at 150 % spacing as one at 100 % in a document that states
// its settings, as Writer does: the text after the table lies as far
// below the cell's line. A document without settings counts the room.
func TestConvert_CellLeavesOutItsLastLineSlack(t *testing.T) {
	after := func(lh string, settings *string) float64 {
		t.Helper()
		styles := `<style:style style:name="LH" style:family="paragraph"><style:paragraph-properties fo:line-height="` + lh + `"/></style:style>`
		body := `<table:table><table:table-column/><table:table-row><table:table-cell><text:p text:style-name="LH">Cell</text:p></table:table-cell></table:table-row></table:table><text:p>After</text:p>`
		res := convertDoc(t, withSettings(doc{styles: styles, body: body}.flat(), settings), office.Options{})
		ls := lines(res.Pages[0])
		if len(ls) != 2 {
			t.Fatalf("lines %+v", ls)
		}
		return ls[1].y - ls[0].y
	}
	set := configItem("AddExternalLeading", true)
	if single, wide := after("100%", &set), after("150%", &set); !near(wide, single, 0.3) {
		t.Errorf("text after the cell %.2f below it at 150 %%, %.2f at 100 %%", wide, single)
	}
	// A document that states no settings counts the room.
	if single, wide := after("100%", nil), after("150%", nil); wide < single+3 {
		t.Errorf("without settings, text after the cell %.2f below it at 150 %%, %.2f at 100 %%", wide, single)
	}
}

// TestConvert_HeaderBorderAndPadding draws a header's bottom border at
// the foot of its box, the minimum height less the spacing, and lays its
// text inside its padding, as Writer prints a header ruled off from the
// body.
func TestConvert_HeaderBorderAndPadding(t *testing.T) {
	const cm = 72 / 2.54
	pl := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm"/>` +
		`<style:header-style><style:header-footer-properties fo:min-height="2cm" fo:margin-bottom="0.5cm" fo:padding-left="1cm" fo:border-bottom="1pt solid #000000"/></style:header-style></style:page-layout>`
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p>Head</text:p></style:header></style:master-page>`
	res := convertDoc(t, doc{autoStyles: pl, masters: masters, body: `<text:p>Body</text:p>`}.pack(t), office.Options{})
	pg := res.Pages[0]
	rule := -1.0
	for _, p := range paths(pg) {
		if p.Stroke != nil && len(p.Ops) == 2 && p.Ops[0].P[0].Y == p.Ops[1].P[0].Y {
			rule = p.Ops[0].P[0].Y
		}
	}
	// The border is stroked along its middle, half a point above the
	// box's foot at 2 + 1.5 cm.
	if want := 3.5*cm - 0.5; !near(rule, want, 0.1) {
		t.Errorf("header rule at %.2f, want %.2f", rule, want)
	}
	for _, r := range runs(pg) {
		if r.text == "Head" && !near(r.x, 3*cm, 0.1) {
			t.Errorf("header text at x %.2f, want %.2f inside the padding", r.x, 3*cm)
		}
	}
}

// headerBody returns the baseline of the body's first line under a
// header of the properties props holding the paragraphs hdr.
func headerBody(t *testing.T, props, hdr string) float64 {
	t.Helper()
	pl := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm"/>` +
		`<style:header-style><style:header-footer-properties ` + props + `/></style:header-style></style:page-layout>`
	styles := `<style:style style:name="S" style:family="paragraph"><style:text-properties fo:font-size="6pt"/></style:style>`
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header>` + hdr + `</style:header></style:master-page>`
	res := convertDoc(t, doc{styles: styles, autoStyles: pl, masters: masters, body: `<text:p>Body</text:p>`}.pack(t), office.Options{})
	for _, l := range lines(res.Pages[0]) {
		if l.text == "Body" {
			return l.y
		}
	}
	t.Fatal("no body line")
	return 0
}

// TestConvert_HeaderMinimumHeight gives a header that states no height
// 0.5 cm with its spacing (see [hfMinHeight]): LibreOffice prints the
// body's first line under a 6-point header line spaced 0.2 cm 82.05
// points from the page's top, 0.5 cm under the top margin (probe through
// the pinned image).
func TestConvert_HeaderMinimumHeight(t *testing.T) {
	if got := headerBody(t, `fo:margin-bottom="0.2cm"`, `<text:p text:style-name="S">small</text:p>`); !near(got, 82.05, 0.1) {
		t.Errorf("body baseline %.2f, want 82.05", got)
	}
}

// TestConvert_HeaderDynamicSpacing lets a header's content grow into its
// spacing under style:dynamic-spacing: LibreOffice prints the body under
// four 12-point lines of a header spaced 0.5 cm 123.10 points from the
// page's top, and 137.25 without the attribute; under a 6-point line
// spaced 1 cm, 82.05 points from the top, 103.15 without it (probe
// through the pinned image).
func TestConvert_HeaderDynamicSpacing(t *testing.T) {
	four := `<text:p>1</text:p><text:p>2</text:p><text:p>3</text:p><text:p>4</text:p>`
	small := `<text:p text:style-name="S">small</text:p>`
	for _, tt := range []struct {
		props, hdr string
		want       float64
	}{
		{`fo:margin-bottom="0.5cm" style:dynamic-spacing="true"`, four, 123.10},
		{`fo:margin-bottom="0.5cm"`, four, 137.25},
		{`fo:margin-bottom="1cm" style:dynamic-spacing="true"`, small, 82.05},
		{`fo:margin-bottom="1cm"`, small, 103.15},
	} {
		if got := headerBody(t, tt.props, tt.hdr); !near(got, tt.want, 0.1) {
			t.Errorf("%s: body baseline %.2f, want %.2f", tt.props, got, tt.want)
		}
	}
}
