package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// lineWith returns the first line of the page holding s, and whether one
// does.
func lineWith(lines []textLine, s string) (textLine, bool) {
	for _, l := range lines {
		if strings.Contains(l.text, s) {
			return l, true
		}
	}
	return textLine{}, false
}

// first line ends page 1 though the default style asks two.
func TestCellLinesNoOrphans(t *testing.T) {
	styles := `<style:style style:name="C" style:family="paragraph"><style:paragraph-properties fo:margin-top="0cm" fo:margin-bottom="0cm" fo:orphans="2" fo:widows="2"/></style:style>`
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm"/>`
	auto := `<style:page-layout style:name="pm"><style:page-layout-properties fo:page-width="8cm" fo:page-height="5cm" fo:margin-top="0cm" fo:margin-bottom="0cm" fo:margin-left="0cm" fo:margin-right="0cm"/></style:page-layout>`
	content := `<style:style style:name="T" style:family="table"><style:table-properties style:width="8cm" table:align="left"/></style:style>` +
		`<style:style style:name="R1" style:family="table-row"><style:table-row-properties style:min-row-height="4.5cm"/></style:style>`
	long := "Cello " + strings.Repeat("word ", 30)
	body := `<table:table table:style-name="T"><table:table-column/>` +
		`<table:table-row table:style-name="R1"><table:table-cell><text:p>top</text:p></table:table-cell></table:table-row>` +
		`<table:table-row><table:table-cell><text:p text:style-name="C">` + long + `</text:p></table:table-cell></table:table-row></table:table>`
	out := convertDoc(t, doc{styles: styles, masters: masters, autoStyles: auto, contentAuto: content, body: body}.pack(t), office.Options{})
	if len(out.Pages) < 2 {
		t.Fatalf("pages = %d, want 2", len(out.Pages))
	}
	if _, ok := lineWith(lines(out.Pages[0]), "Cello"); !ok {
		t.Errorf("page 1 = %q, want the cell's first line at its foot", pageText(out.Pages[0]))
	}
}

// at its text box's least height (see [builder.pagePosition]).
func TestFrameAtBottomByLeastHeight(t *testing.T) {
	content := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties style:vertical-pos="bottom" style:vertical-rel="page-content" style:horizontal-pos="left" style:horizontal-rel="page-content" fo:padding="0cm" fo:border="none"/></style:style>`
	body := `<draw:frame draw:style-name="fr" text:anchor-type="page" text:anchor-page-number="1" svg:width="5cm"><draw:text-box fo:min-height="4cm"><text:p>low</text:p></draw:text-box></draw:frame><text:p>x</text:p>`
	out := convertDoc(t, doc{contentAuto: content, body: body}.pack(t), office.Options{})
	l, ok := lineWith(lines(out.Pages[0]), "low")
	// The content area ends 2 cm above the page's 29.7 cm.
	top := (29.7 - 2 - 4) * 72 / 2.54
	if !ok || l.y < top || l.y > top+20 {
		t.Errorf("frame text at %.2f (found %v), want just under %.2f", l.y, ok, top)
	}
}
