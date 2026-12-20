package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestConvert_VerticalPage checks that a page layout of style:writing-mode
// tb-rl lays the document out in vertical lines (ODF 1.3, Part 3,
// 20.404): each paragraph a column read top to bottom, the columns from
// the page's right, the characters Unicode stands upright (§, ©, ±, ×)
// upright and the Latin ones sideways, every glyph of a line centred on
// one axis.
//
// # Corpus evidence
//
//   - litho/odt: ja-vertical prints, through gotenberg/gotenberg:9.10.3,
//     its heading in the column at the page area's right edge, each
//     paragraph in the columns to its left, the Japanese characters
//     upright and "1948" and "UDHR" sideways.
func TestConvert_VerticalPage(t *testing.T) {
	pl := `<style:page-layout style:name="pv"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" ` +
		`fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm" style:writing-mode="tb-rl"/></style:page-layout>`
	d := doc{autoStyles: pl, masters: `<style:master-page style:name="Standard" style:page-layout-name="pv"/>`,
		body: `<text:p>§©Ab±×</text:p><text:p>§×</text:p>`}
	out := convertDoc(t, d.pack(t), office.Options{})
	for _, w := range out.Warnings {
		if strings.Contains(w.Message, "writing mode") {
			t.Errorf("warning %q, want none", w.Message)
		}
	}
	if len(out.Pages) != 1 {
		t.Fatalf("%d pages, want 1", len(out.Pages))
	}
	pg := out.Pages[0]
	if pg.Width > pg.Height {
		t.Errorf("page %.1f by %.1f, want the portrait paper", pg.Width, pg.Height)
	}
	gs := pageGlyphs(pg)
	if len(gs) != 8 {
		t.Fatalf("%d glyphs, want 8: %+v", len(gs), gs)
	}
	right := 21/2.54*72 - 2/2.54*72
	first := gs[:6]
	for i, g := range first {
		upright := strings.Contains("§©±×", g.text)
		if g.upright != upright {
			t.Errorf("%q upright %v, want %v", g.text, g.upright, upright)
		}
		if g.x > right || g.x < right-14 {
			t.Errorf("%q at x %.2f, want in the first column, left of %.2f", g.text, g.x, right)
		}
		if i > 0 && g.y <= first[i-1].y {
			t.Errorf("%q at y %.2f, above %q at %.2f: want top to bottom", g.text, g.y, first[i-1].text, first[i-1].y)
		}
	}
	if gs[6].x >= first[0].x-10 {
		t.Errorf("second paragraph at x %.2f, want a column left of the first at %.2f", gs[6].x, first[0].x)
	}
}

// TestConvert_VerticalLineCentresRuns checks that Writer centres every
// run of a vertical line on one axis: the baselines of DejaVu Sans at 12
// and 24 points, set sideways in one line, lie (a - d) / 2 of each run
// off the line's middle, a and d its ascent and descent, where a
// horizontal line shares one baseline.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, DejaVu Sans 20
//     beside Noto Sans CJK JP 20 on a tb-rl page sets its baseline 21.35
//     points from the line's top in a line 29 points tall, the middle of
//     the line and 6.92 points, half of its ascent less its descent.
func TestConvert_VerticalLineCentresRuns(t *testing.T) {
	pl := `<style:page-layout style:name="pv"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" ` +
		`fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm" style:writing-mode="tb-rl"/></style:page-layout>`
	fonts := `<style:style style:name="D12" style:family="text"><style:text-properties style:font-name="DejaVu Sans" fo:font-size="12pt"/></style:style>` +
		`<style:style style:name="D24" style:family="text"><style:text-properties style:font-name="DejaVu Sans" fo:font-size="24pt"/></style:style>`
	d := doc{autoStyles: pl, masters: `<style:master-page style:name="Standard" style:page-layout-name="pv"/>`, contentAuto: fonts,
		body: `<text:p><text:span text:style-name="D12">ab</text:span><text:span text:style-name="D24">cd</text:span></text:p>`}
	out := convertDoc(t, d.pack(t), office.Options{})
	gs := pageGlyphs(out.Pages[0])
	if len(gs) != 4 {
		t.Fatalf("%d glyphs, want 4: %+v", len(gs), gs)
	}
	// DejaVu Sans: ascender 1901, descender 483 and no line gap, in 2048
	// units an em. A sideways glyph's ascent points right, to larger x.
	half := float64(1901-483) / 2048 / 2
	small, big := gs[0].x+12*half, gs[2].x+24*half
	if !near(small, big, 0.05) {
		t.Errorf("centres at x %.2f and %.2f (baselines %.2f and %.2f), want one axis", small, big, gs[0].x, gs[2].x)
	}
}

// pageGlyph is a glyph of a page: its text, the page point its origin
// lands on, and whether it stands upright in a vertical line.
type pageGlyph struct {
	text    string
	x, y    float64
	upright bool
}

// pageGlyphs returns the glyphs of pg in drawing order, each origin
// carried through the transforms of the groups around it.
func pageGlyphs(pg *typeset.Page) []pageGlyph {
	var out []pageGlyph
	var walk func(frags []typeset.Fragment, m typeset.Matrix)
	walk = func(frags []typeset.Fragment, m typeset.Matrix) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				for gi, g := range v.Glyphs {
					x, y := v.Origin.X+g.X, v.Origin.Y+v.GlyphY(gi)
					out = append(out, pageGlyph{text: v.GlyphText(gi), x: m.A*x + m.C*y + m.E, y: m.B*x + m.D*y + m.F, upright: v.Upright})
				}
			case *typeset.Group:
				t := v.Transform
				walk(v.Content, typeset.Matrix{
					A: m.A*t.A + m.C*t.B, B: m.B*t.A + m.D*t.B,
					C: m.A*t.C + m.C*t.D, D: m.B*t.C + m.D*t.D,
					E: m.A*t.E + m.C*t.F + m.E, F: m.B*t.E + m.D*t.F + m.F,
				})
			}
		}
	}
	walk(pg.Content, typeset.Identity)
	return out
}
