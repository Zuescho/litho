package html

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// roomSource fills three pages of 300 points with lines of 20 points, its
// margins of 60 points.
var roomSource = `<style>body { margin: 0; font: 10pt/20pt "Test Serif" }</style>` + strings.Repeat(`<div>line</div>`, 27)

// fillBand is a band of [Band.Fill] whose margin grows.
func fillBand(footer bool, html string) Band {
	return Band{Footer: footer, HTML: `<style>litho-band { font: 10pt/20pt "Test Serif" }</style>` + html, Isolated: true, Fill: true, Room: RoomContent}
}

// convertCounted converts src and returns the layouts it took.
func convertCounted(t *testing.T, src string, o Options) (*typeset.Document, int) {
	t.Helper()
	calls := 0
	doc, err := convert(context.Background(), strings.NewReader(src), testFonts(t), o, func(ctx context.Context, root *layout.Node, fonts *text.Fonts, opts layout.Options) (*layout.Result, error) {
		calls++
		return layout.Layout(ctx, root, fonts, opts)
	})
	if err != nil {
		t.Fatal(err)
	}
	return doc, calls
}

// TestBands_FillMeasuresItsFlow checks what makes the margin of a band of
// [Band.Fill] grow, and where the band and the text are then: its lines, its
// floats and its boxes with their margins do, whichever edge of its block they
// pass; what reads the height of the margin, is out of the flow or clipped
// does not, and costs no second layout.
func TestBands_FillMeasuresItsFlow(t *testing.T) {
	t.Parallel()
	const lines = `<div>H1</div><div>H2</div><div>H3</div><div>H4</div>`
	tall := strings.Repeat("x<br>", 9)
	for name, tc := range map[string]struct {
		html string
		// margin is the top margin the page gets.
		margin float64
	}{
		"a line":                    {`H1`, 60},
		"the height of the margin":  {`<div style="height: 100%">H1</div>`, 60},
		"a share of the margin":     {`<div style="height: 100%"><div>H1</div><img style="display: block; height: 60%" src="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' width='900' height='900'/>"></div>`, 60},
		"lines":                     {lines, 80},
		"lines in a full block":     {`<div style="height: 100%">` + lines + `</div>`, 80},
		"lines at the bottom":       {`<div style="height: 100%; display: flex; align-items: flex-end"><div>` + lines + `</div></div>`, 80},
		"a margin under the lines":  {lines + `<p style="margin: 0 0 7pt">H5</p>`, 107},
		"a float":                   {`H1<div style="float: left; width: 20pt; height: 90pt"></div>`, 90},
		"a watermark":               {`H1<div style="position: absolute; top: 0">` + tall + `</div>`, 60},
		"a fixed box":               {`H1<div style="position: fixed; top: 0">` + tall + `</div>`, 60},
		"clipped lines":             {`H1<div style="height: 10pt; overflow: hidden">` + tall + `</div>`, 60},
		"lines in columns":          {`<div style="columns: 2">` + lines + lines + `</div>`, 80},
		"a vertical block":          {`<div>H1</div><div style="writing-mode: vertical-rl; height: 70pt">x</div>`, 90},
		"lines over a fixed height": {`<div style="height: 5pt">` + lines + `</div>`, 80},
	} {
		doc, layouts := convertCounted(t, roomSource, bandOptions(fillBand(false, tc.html)))
		body, want := find(t, doc.Pages[0], "line"), 1
		if tc.margin > 60 {
			want = 2
		}
		first := find(t, convertDoc(t, roomSource, bandOptions()).Pages[0], "line").y
		if got := body.y - first + 60; !approx(got, tc.margin, 0.02) {
			t.Errorf("%s: top margin %v, want %v", name, got, tc.margin)
		}
		if layouts != want {
			t.Errorf("%s: %d layouts, want %d", name, layouts, want)
		}
		if h := find(t, doc.Pages[0], "H1"); h.y > 20 {
			t.Errorf("%s: the first line of the header at %v, want on the page's first 20 points", name, h.y)
		}
		if hasWarning(doc.Warnings, warn.PageSetupUnsupported, "overflows the margin") {
			t.Errorf("%s: warned of an overflow: %+v", name, doc.Warnings)
		}
	}
}

// TestBands_FillFollowsTheLastPage checks a band shown by the page count has
// its room on every page that shows it, though the room it takes moves the
// last page, and that the layouts stay few.
func TestBands_FillFollowsTheLastPage(t *testing.T) {
	t.Parallel()
	const footer = `<div style="height: 130pt">FOOT</div>`
	last := func(n, pages int) bool { return n == pages }
	notLast := func(n, pages int) bool { return n != pages }
	for name, selects := range map[string]func(n, pages int) bool{"last": last, "all but the last": notLast} {
		b := fillBand(true, footer)
		b.Selects = selects
		doc, layouts := convertCounted(t, roomSource, bandOptions(b))
		if layouts < 2 || layouts > 1+maxRoomLayouts {
			t.Errorf("%s: %d layouts, want 2 to %d", name, layouts, 1+maxRoomLayouts)
		}
		for i, pg := range doc.Pages {
			shown := hasLine(pg, "FOOT")
			if shown != selects(i+1, len(doc.Pages)) {
				t.Errorf("%s: page %d of %d: footer shown %t", name, i+1, len(doc.Pages), shown)
			}
			if !shown {
				continue
			}
			for _, l := range pageTexts(pg) {
				if l.text == "line" && l.y > 300-130 {
					t.Errorf("%s: page %d: a line at %v, under the footer", name, i+1, l.y)
				}
			}
		}
		if hasWarning(doc.Warnings, warn.PageSetupUnsupported, "overflows the margin") {
			t.Errorf("%s: warned of an overflow: %+v", name, doc.Warnings)
		}
	}
}

// TestBands_FillKeepsItsPages checks a page that does not show the band keeps
// its margin.
func TestBands_FillKeepsItsPages(t *testing.T) {
	t.Parallel()
	b := fillBand(false, `<div style="height: 100pt">HEAD</div>`)
	b.Pages = models.PagesFrom(2)
	doc := convertDoc(t, roomSource, bandOptions(b))
	first, second := find(t, doc.Pages[0], "line").y, find(t, doc.Pages[1], "line").y
	if !approx(second-first, 40, 0.01) {
		t.Errorf("first lines at %v and %v, want 40 points apart", first, second)
	}
}

// TestBands_NoRoomFails checks a header and a footer that leave no page area
// fail the conversion, on a single page past its bound too.
func TestBands_NoRoomFails(t *testing.T) {
	t.Parallel()
	for name, o := range map[string]Options{
		"a header taller than the page": bandOptions(fillBand(false, `<div style="height: 400pt">H</div>`)),
		"both":                          bandOptions(fillBand(false, `<div style="height: 160pt">H</div>`), fillBand(true, `<div style="height: 150pt">F</div>`)),
		"a single page": func() Options {
			o := bandOptions(fillBand(false, `<div style="height: 2000pt">H</div>`))
			o.SinglePage, o.FittedLimit = true, 1000
			return o
		}(),
	} {
		_, err := Convert(context.Background(), strings.NewReader(roomSource), testFonts(t), o)
		if !errors.Is(err, typeset.ErrInvalidOptions) {
			t.Errorf("%s: %v, want ErrInvalidOptions", name, err)
		}
	}
}

// TestBands_KeepTheirSize checks a band has the same size and place whatever
// the scale of the content and the shrink of a wide document, as Chromium's
// templates do.
func TestBands_KeepTheirSize(t *testing.T) {
	t.Parallel()
	place := func(src string, scale float64) (header, footer placedRun) {
		o := bandOptions(fillBand(false, `<div>HEAD</div>`), fillBand(true, `<div style="padding-top: 30pt">FOOT</div>`))
		o.Scale = scale
		pg := convertDoc(t, src, o).Pages[0]
		texts, at := pageTexts(pg), runs(pg)
		for i := range texts {
			switch texts[i].text {
			case "HEAD":
				header = at[i]
			case "FOOT":
				footer = at[i]
			}
		}
		return header, footer
	}
	h, f := place(roomSource, 1)
	for name, tc := range map[string]struct {
		src   string
		scale float64
	}{
		"half":     {roomSource, 0.5},
		"double":   {roomSource, 2},
		"shrunken": {roomSource + `<div style="width: 450pt; border: 1pt solid">wide</div>`, 1},
	} {
		// A layout unit, a pixel, rounds a line's place.
		gh, gf := place(tc.src, tc.scale)
		if !approx(gh.y, h.y, 1.5) || !approx(gf.y, f.y, 1.5) || !approx(gh.x, h.x, 0.01) || !approx(gh.size, h.size, 0.01) {
			t.Errorf("%s: header %+v, footer %+v, want %+v and %+v", name, gh, gf, h, f)
		}
	}
}

// TestBands_FillGrowsASinglePage checks a header taller than the page its
// @page size names makes a single page taller by what its margin grows.
func TestBands_FillGrowsASinglePage(t *testing.T) {
	t.Parallel()
	src := `<style>@page { size: 283pt 141pt; margin: 14pt }</style>` + roomSource
	o := bandOptions()
	o.SinglePage, o.PreferCSSPageSize = true, true
	own := convertDoc(t, src, o).Pages[0].Height
	o.Bands = []Band{fillBand(false, `<div style="height: 165pt">HEAD</div>`)}
	doc, layouts := convertCounted(t, src, o)
	if got := doc.Pages[0].Height - own; !approx(got, 151, 0.02) || layouts != 2 || len(doc.Pages) != 1 {
		t.Errorf("the page grew by %v points in %d layouts, on %d pages, want 151 in 2, on 1", got, layouts, len(doc.Pages))
	}
}
