package odt

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/odf"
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

// none by their widths and indents (see [builder.columns]).
func TestAutomaticColumnsGap(t *testing.T) {
	cols := func(gap string) string {
		return `<style:style style:name="S" style:family="section"><style:section-properties><style:columns fo:column-count="2"` + gap + `>` +
			`<style:column style:rel-width="1000*" fo:start-indent="0cm" fo:end-indent="0.5cm"/><style:column style:rel-width="2000*" fo:start-indent="0.5cm" fo:end-indent="0cm"/>` +
			`</style:columns></style:section-properties></style:style>`
	}
	text := strings.Repeat("words that fill the columns ", 30)
	area := 17 * 72 / 2.54
	margin := 2 * 72 / 2.54
	for _, tc := range []struct {
		name, gap string
		second    float64
	}{
		{"automatic", ` fo:column-gap="1cm"`, margin + (area-72/2.54)/2 + 72/2.54},
		{"by widths", ``, margin + area/3 + 0.5*72/2.54},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `<text:section text:style-name="S" text:name="S"><text:p>` + text + `</text:p></text:section>`
			out := convertDoc(t, doc{contentAuto: cols(tc.gap), body: body}.pack(t), office.Options{})
			x := 1e9
			for _, r := range runs(out.Pages[0]) {
				if r.x > margin+20 && r.x < x {
					x = r.x
				}
			}
			if !near(x, tc.second, 1) {
				t.Errorf("second column at %.2f, want %.2f", x, tc.second)
			}
		})
	}
}

// pngAt returns a 4 by 4 PNG that states dpi pixels an inch in a pHYs
// chunk.
func pngAt(t testing.TB, dpi float64) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	chunk := make([]byte, 0, 21)
	chunk = binary.BigEndian.AppendUint32(chunk, 9)
	chunk = append(chunk, "pHYs"...)
	ppm := uint32(dpi/0.0254 + 0.5)
	chunk = binary.BigEndian.AppendUint32(chunk, ppm)
	chunk = binary.BigEndian.AppendUint32(chunk, ppm)
	chunk = append(chunk, 1)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	// The chunk follows IHDR: the signature and IHDR's 25 bytes.
	out := append([]byte{}, data[:33]...)
	out = append(out, chunk...)
	return append(out, data[33:]...)
}

// it states says, 96 pixels an inch when it states none (see
// [builder.decodePicture]).
func TestPictureDensity(t *testing.T) {
	b := newTestBuilder(t, doc{pictures: map[string][]byte{"Pictures/a.png": pngAt(t, 72), "Pictures/b.png": pngAt(t, 0)}})
	if p := b.decodePicture("Pictures/a.png", nil); p == nil || !near(p.Width, 4, 0.01) {
		t.Errorf("72 dpi picture = %+v, want 4 pt wide", p)
	}
	if p := b.decodePicture("Pictures/b.png", nil); p == nil || !near(p.Width, 3, 0.01) {
		t.Errorf("picture of no resolution = %+v, want 3 pt wide", p)
	}
}

// anchored shape is spaced from the next as any paragraph (see
// [inFlowBlock]).
func TestSpacingAroundAnchoredShape(t *testing.T) {
	content := `<style:style style:name="P" style:family="paragraph"><style:paragraph-properties fo:margin-top="0cm" fo:margin-bottom="0.5cm"/></style:style>` +
		`<style:style style:name="H" style:family="paragraph"><style:paragraph-properties fo:margin-top="1cm" fo:margin-bottom="0cm"/></style:style>` +
		`<style:style style:name="gr" style:family="graphic"><style:graphic-properties style:wrap="run-through" style:run-through="foreground" style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph"/></style:style>`
	shape := `<draw:rect draw:style-name="gr" text:anchor-type="paragraph" svg:x="5cm" svg:y="0cm" svg:width="2cm" svg:height="2cm"/>`
	gap := func(inner string) float64 {
		out := convertDoc(t, doc{contentAuto: content, body: `<text:p text:style-name="P">` + inner + `first</text:p><text:p text:style-name="H">next</text:p>`}.pack(t), office.Options{})
		ls := lines(out.Pages[0])
		a, _ := lineWith(ls, "first")
		b, _ := lineWith(ls, "next")
		return b.y - a.y
	}
	if plain, with := gap(""), gap(shape); !near(plain, with, 0.01) {
		t.Errorf("lines %.2f pt apart with the shape, %.2f without", with, plain)
	}
}

// writing mode a cell or frame states in no style:writing-mode (see
// [writingMode]).
func TestWritingModeExtension(t *testing.T) {
	props := func(attrs ...[2]string) odf.Props {
		el := &odf.Element{}
		for _, a := range attrs {
			space, local := odf.NSStyle, strings.TrimPrefix(a[0], "style:")
			if strings.HasPrefix(a[0], "loext:") {
				space, local = odf.NSLOExt, strings.TrimPrefix(a[0], "loext:")
			}
			el.Attr = append(el.Attr, xmlAttr(space, local, a[1]))
		}
		return odf.PropsOf(el)
	}
	if got := writingMode(props([2]string{"loext:writing-mode", "bt-lr"})); got != "bt-lr" {
		t.Errorf("loext alone = %q, want bt-lr", got)
	}
	if got := writingMode(props([2]string{"style:writing-mode", "tb-rl"}, [2]string{"loext:writing-mode", "bt-lr"})); got != "tb-rl" {
		t.Errorf("both = %q, want style's tb-rl", got)
	}
}

// upwards is its least height tall (see [builder.textBox]).
func TestTurnedFrameLeastHeight(t *testing.T) {
	content := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties loext:writing-mode="bt-lr" style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left" style:horizontal-rel="page"/></style:style>`
	b := newTestBuilder(t, doc{contentAuto: content, body: `<text:p><draw:frame draw:style-name="fr" text:anchor-type="page" svg:x="3cm" svg:y="3cm" svg:width="5cm"><draw:text-box fo:min-height="4cm"><text:p>up</text:p></draw:text-box></draw:frame></text:p>`})
	fr := odfBody(b).Child(odf.NSText, "p").Child(odf.NSDraw, "frame")
	n := b.textBox(fr.Child(odf.NSDraw, "text-box"), b.geometry(fr), 0)
	if n.Style.WritingMode != css.SidewaysLR || n.Style.Height.Kind != css.Points || !near(n.Style.Height.Value, 4*72/2.54, 1e-6) {
		t.Errorf("box writing mode %v, height %+v, want sideways-lr, 4 cm", n.Style.WritingMode, n.Style.Height)
	}
}

// the background stacks under the text, any other above it (see
// [stackLevel]).
func TestStackLevelBackground(t *testing.T) {
	props := func(bg bool) odf.Props {
		e := &odf.Element{}
		if bg {
			e.Attr = append(e.Attr, xmlAttr(odf.NSStyle, "run-through", "background"))
		}
		return odf.PropsOf(e)
	}
	if lv := stackLevel(frameGeom{wrap: "run-through", props: props(true)}); lv >= 0 {
		t.Errorf("background level %d, want under 0", lv)
	}
	if lv := stackLevel(frameGeom{wrap: "run-through", props: props(false)}); lv < 0 {
		t.Errorf("foreground level %d, want 0 or more", lv)
	}
	if lv := stackLevel(frameGeom{wrap: "parallel", props: props(true)}); lv < 0 {
		t.Errorf("a wrapped frame of background run-through stacks at %d, want the foreground", lv)
	}
}

// TestStackLevelZIndex checks that positioned drawings stack by their
// draw:z-index, those in the background under every foreground one (see
// [stackLevel]).
func TestStackLevelZIndex(t *testing.T) {
	props := func(bg bool) odf.Props {
		e := &odf.Element{}
		if bg {
			e.Attr = append(e.Attr, xmlAttr(odf.NSStyle, "run-through", "background"))
		}
		return odf.PropsOf(e)
	}
	front0 := stackLevel(frameGeom{wrap: "run-through", props: props(false), z: 0})
	front1 := stackLevel(frameGeom{wrap: "run-through", props: props(false), z: 1})
	back9 := stackLevel(frameGeom{wrap: "run-through", props: props(true), z: 9})
	if !(back9 < front0 && front0 < front1) {
		t.Errorf("levels back 9 %d, front 0 %d, front 1 %d", back9, front0, front1)
	}
}
