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

// its margins around it in its line (see [builder.inlineFrame]).
func TestAsCharFrameMargins(t *testing.T) {
	content := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties fo:margin-left="1cm" fo:margin-right="0cm" fo:margin-top="1cm" fo:margin-bottom="1cm" fo:padding="0cm" fo:border="none" style:vertical-pos="top" style:vertical-rel="baseline"/></style:style>`
	body := `<text:p><draw:frame draw:style-name="fr" text:anchor-type="as-char" svg:width="3cm"><draw:text-box fo:min-height="1cm"><text:p>inner</text:p></draw:text-box></draw:frame></text:p><text:p>after</text:p>`
	out := convertDoc(t, doc{contentAuto: content, body: body}.pack(t), office.Options{})
	ls := lines(out.Pages[0])
	in, _ := lineWith(ls, "inner")
	after, _ := lineWith(ls, "after")
	if margin := 2 * 72 / 2.54; in.x < margin+28 {
		t.Errorf("frame text at x %.2f, want past the 1 cm margin, %.2f", in.x, margin+28)
	}
	if after.y-in.y < 2*72/2.54-1 {
		t.Errorf("next line %.2f pt under the frame's text, want past its 1 cm height and its 1 cm bottom margin", after.y-in.y)
	}
}

// its bottom under draw:textarea-vertical-align bottom (see
// [builder.textAreaAlign]).
func TestTextAreaVerticalAlign(t *testing.T) {
	for _, tc := range []struct {
		align string
		low   bool
	}{{"top", false}, {"bottom", true}} {
		t.Run(tc.align, func(t *testing.T) {
			content := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties draw:textarea-vertical-align="` + tc.align + `" fo:padding="0cm" style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left" style:horizontal-rel="page"/></style:style>`
			body := `<draw:frame draw:style-name="fr" text:anchor-type="page" text:anchor-page-number="1" svg:x="3cm" svg:y="3cm" svg:width="5cm" svg:height="5cm"><draw:text-box><text:p>box</text:p></draw:text-box></draw:frame><text:p>x</text:p>`
			out := convertDoc(t, doc{contentAuto: content, body: body}.pack(t), office.Options{})
			l, _ := lineWith(lines(out.Pages[0]), "box")
			mid := 5.5 * 72 / 2.54
			if (l.y > mid) != tc.low {
				t.Errorf("text at %.2f, low %v, want low %v", l.y, l.y > mid, tc.low)
			}
		})
	}
}
