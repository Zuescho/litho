package odt

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestDuplicateFrames checks that a frame repeating the name and place of
// the frame read just before it is dropped, as Writer drops it on import
// (see [builder.duplicateFrame], which holds the measurements), and that
// a frame without a fill of its own is filled with the page's colour
// ([builder.pageFill]).
func TestDuplicateFrames(t *testing.T) {
	auto := `<style:style style:name="fr" style:family="graphic" style:parent-style-name="Frame"><style:graphic-properties style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left" style:horizontal-rel="page"/></style:style>`
	frame := func(name, x, text string) string {
		return `<draw:frame draw:style-name="fr" draw:name="` + name + `" text:anchor-type="page" text:anchor-page-number="1" svg:x="` + x +
			`" svg:y="5cm" svg:width="5cm" svg:height="2cm"><draw:text-box><text:p>` + text + `</text:p></draw:text-box></draw:frame>`
	}
	for _, tc := range []struct {
		name, body string
		want       string
	}{
		{"same name and place", frame("F", "3cm", "AAA") + frame("F", "3cm", "BBB") + frame("F", "3cm", "CCC"), "AAA"},
		{"three places", frame("F", "1cm", "AAA") + frame("F", "7cm", "BBB") + frame("F", "13cm", "CCC"), "AAABBBCCC"},
		{"three names", frame("F1", "3cm", "AAA") + frame("F2", "3cm", "BBB") + frame("F3", "3cm", "CCC"), "AAABBBCCC"},
		{"another frame between", frame("F", "3cm", "AAA") + frame("G", "3cm", "BBB") + frame("F", "3cm", "CCC"), "AAABBBCCC"},
		{"a paragraph between", frame("F", "3cm", "AAA") + `<text:p>x</text:p>` + frame("F", "3cm", "CCC"), "xAAACCC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := convertDoc(t, doc{contentAuto: auto, body: tc.body}.pack(t), office.Options{})
			var got strings.Builder
			for _, r := range runs(out.Pages[0]) {
				got.WriteString(r.text)
			}
			if got.String() != tc.want {
				t.Errorf("text %q, want %q", got.String(), tc.want)
			}
		})
	}
	out := convertDoc(t, doc{contentAuto: auto, body: frame("F", "3cm", "AAA")}.pack(t), office.Options{})
	white := false
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Fill != nil && v.Fill.Color == (typeset.Color{R: 1, G: 1, B: 1, A: 1}) {
					white = true
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(out.Pages[0].Content)
	if !white {
		t.Error("the frame is not filled with the page's white")
	}
}

// TestFrameAtParagraphTop locks where Writer sets a frame anchored to a
// paragraph that no text wraps, at the top of the paragraph's area (see
// [builder.frameFirst], which holds the measurements): the frame's top
// margin below the paragraph's top, the paragraph's own top margin lost,
// and the paragraph's text, before the frame or after it, below the
// frame's bottom margin.
func TestFrameAtParagraphTop(t *testing.T) {
	auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties style:wrap="none" style:vertical-pos="top" style:vertical-rel="paragraph" style:horizontal-pos="center" style:horizontal-rel="paragraph" fo:margin-top="0.2cm" fo:margin-bottom="0.5cm"/></style:style>` +
		`<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:margin-top="1cm"/></style:style>`
	frame := `<draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="paragraph" svg:width="6cm" svg:height="3cm"><draw:text-box><text:p>Inside</text:p></draw:text-box></draw:frame>`
	for _, body := range []string{
		`<text:p>Before</text:p><text:p text:style-name="P1">` + frame + `Anchor</text:p><text:p>After</text:p>`,
		`<text:p>Before</text:p><text:p text:style-name="P1">Anchor` + frame + `</text:p><text:p>After</text:p>`,
	} {
		pg := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
		y := map[string]float64{}
		for _, r := range runs(pg) {
			y[strings.TrimSpace(r.text)] = r.y
		}
		line := y["After"] - y["Anchor"]
		// 0.2 cm, 3 cm and 0.5 cm.
		want := line + 5.67 + 85.04 + 14.17
		if got := y["Anchor"] - y["Before"]; !near(got, want, 0.05) {
			t.Errorf("%s: Anchor %.2f below Before, want %.2f", body, got, want)
		}
		if got := y["Inside"] - y["Before"]; !near(got, line+5.67, 0.05) {
			t.Errorf("%s: the frame's text %.2f below Before, want %.2f", body, got, line+5.67)
		}
	}
}

// TestHeaderFrameWrapsNothing locks that a frame anchored in a header
// leaves the header's lines full width, whatever its wrap, unless
// settings.xml sets UseFormerTextWrapping (see [builder.place], which
// holds the measurements).
func TestHeaderFrameWrapsNothing(t *testing.T) {
	words := strings.Repeat("word ", 30)
	for _, wrap := range []string{"dynamic", "parallel", "former"} {
		former := wrap == "former"
		if former {
			wrap = "dynamic"
		}
		auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties style:wrap="` + wrap + `" style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph"/></style:style>` +
			`<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm"/><style:header-style><style:header-footer-properties fo:min-height="0cm"/></style:header-style></style:page-layout>`
		masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p><draw:frame draw:style-name="fr" text:anchor-type="char" svg:x="5cm" svg:y="0.3cm" svg:width="3cm" svg:height="2cm"><draw:text-box><text:p>FRAME</text:p></draw:text-box></draw:frame>` + words + `</text:p></style:header></style:master-page>`
		data := doc{autoStyles: auto, masters: masters, body: `<text:p>Body</text:p>`}.flat()
		if former {
			data = []byte(strings.Replace(string(data), "<office:font-face-decls>", `<office:settings xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0"><config:config-item-set config:name="ooo:configuration-settings">`+
				`<config:config-item config:name="UseFormerTextWrapping" config:type="boolean">true</config:config-item></config:config-item-set></office:settings><office:font-face-decls>`, 1))
		}
		pg := convertDoc(t, data, office.Options{}).Pages[0]
		wrapped := false
		for _, l := range lines(pg) {
			if strings.HasPrefix(l.text, "word") && !near(l.x, 56.69, 0.1) {
				wrapped = true
			}
		}
		if wrapped != former {
			t.Errorf("%s, former wrapping %v: header lines wrapped %v", wrap, former, wrapped)
		}
	}
}

// TestHeaderFrameOverBody locks that a header's drawing in the
// foreground paints over the body's text, and one the text runs through
// in the background under it (see [pageFlow.marginFront]).
func TestHeaderFrameOverBody(t *testing.T) {
	for _, tc := range []struct {
		wrap string
		over bool
	}{{`style:wrap="dynamic"`, true}, {`style:wrap="run-through" style:run-through="foreground"`, true}, {`style:wrap="run-through" style:run-through="background"`, false}} {
		auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties ` + tc.wrap + ` style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph"/></style:style>` +
			`<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm"/><style:header-style><style:header-footer-properties fo:min-height="0cm"/></style:header-style></style:page-layout>`
		masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p><draw:frame draw:style-name="fr" text:anchor-type="char" svg:x="0cm" svg:y="0.3cm" svg:width="3cm" svg:height="4cm"><draw:text-box><text:p>FRAME</text:p></draw:text-box></draw:frame>Head</text:p></style:header></style:master-page>`
		pg := convertDoc(t, doc{autoStyles: auto, masters: masters, body: `<text:p>Body</text:p>`}.flat(), office.Options{}).Pages[0]
		frame, body := -1, -1
		for i, r := range runs(pg) {
			switch strings.TrimSpace(r.text) {
			case "FRAME":
				frame = i
			case "Body":
				body = i
			}
		}
		if frame < 0 || body < 0 {
			t.Fatalf("%s: FRAME at %d, Body at %d in the paint order", tc.wrap, frame, body)
		}
		if over := frame > body; over != tc.over {
			t.Errorf("%s: the frame painted over the body %v, want %v", tc.wrap, over, tc.over)
		}
	}
}

// TestGroupMembersAtTheirOffsets locks that the members of a draw:g print
// at their offsets from one another, the group a box of their bounds (see
// [builder.group]).
func TestGroupMembersAtTheirOffsets(t *testing.T) {
	auto := `<style:style style:name="gr" style:family="graphic"><style:graphic-properties style:vertical-pos="top" style:vertical-rel="baseline"/></style:style>`
	member := func(name, x, y string) string {
		return `<draw:frame svg:x="` + x + `" svg:y="` + y + `" svg:width="2cm" svg:height="1cm"><draw:text-box><text:p>` + name + `</text:p></draw:text-box></draw:frame>`
	}
	body := `<text:p>x<draw:g text:anchor-type="as-char" draw:style-name="gr">` + member("AAA", "1cm", "1cm") + `<draw:g>` + member("BBB", "4cm", "3cm") + `</draw:g></draw:g>y</text:p>`
	pg := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
	pos := map[string]run{}
	for _, r := range runs(pg) {
		pos[strings.TrimSpace(r.text)] = r
	}
	a, okA := pos["AAA"]
	c, okB := pos["BBB"]
	if !okA || !okB {
		t.Fatalf("AAA found %v, BBB found %v", okA, okB)
	}
	if !near(c.x-a.x, 85.04, 0.1) || !near(c.y-a.y, 56.69, 0.1) {
		t.Errorf("BBB %.2f, %.2f from AAA, want 85.04, 56.69", c.x-a.x, c.y-a.y)
	}
}

// TestHeaderFrameAgainstPage locks that a header's drawing placed against
// the page sits at its offsets from the page's left and top edges, not
// from the header's (see [hfFields.pagePlace]).
func TestHeaderFrameAgainstPage(t *testing.T) {
	auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties fo:padding="0cm" fo:border="none" style:wrap="none" style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left" style:horizontal-rel="page"/></style:style>` +
		`<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="3cm" fo:margin-right="2cm"/><style:header-style><style:header-footer-properties fo:min-height="0cm"/></style:header-style><style:footer-style><style:header-footer-properties fo:min-height="0cm"/></style:footer-style></style:page-layout>`
	frame := func(name, y string) string {
		return `<text:p><draw:frame draw:style-name="fr" text:anchor-type="paragraph" svg:x="1cm" svg:y="` + y + `" svg:width="3cm" svg:height="2cm"><draw:text-box><text:p>` + name + `</text:p></draw:text-box></draw:frame>Part</text:p>`
	}
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header>` + frame("HEAD", "5cm") + `</style:header><style:footer>` + frame("FOOT", "20cm") + `</style:footer></style:master-page>`
	pg := convertDoc(t, doc{autoStyles: auto, masters: masters, body: `<text:p>Body</text:p>`}.flat(), office.Options{}).Pages[0]
	want := map[string]float64{"HEAD": 141.73, "FOOT": 566.93}
	for _, r := range runs(pg) {
		name := strings.TrimSpace(r.text)
		top, ok := want[name]
		if !ok {
			continue
		}
		delete(want, name)
		if !near(r.x, 28.35, 0.1) || r.y < top || r.y > top+20 {
			t.Errorf("%s at %.2f, %.2f, want x 28.35 and its line under y %.2f", name, r.x, r.y, top)
		}
	}
	if len(want) > 0 {
		t.Errorf("not printed: %v", want)
	}
}

// TestHeaderFrameWrapsBody locks that the body's lines wrap around a
// header's or footer's drawing that reaches into the page area (see
// pageFlow.hfExclusions, which holds the measurements): beside a 6 by 4
// cm frame of right wrap anchored 0.5 cm below the header's paragraph,
// 3 cm in, below one of none wrap, through one of run-through wrap or
// nested in a header's text box, and beside a footer's frame reaching
// up 4 cm into the page area.
func TestHeaderFrameWrapsBody(t *testing.T) {
	layoutStyle := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="3cm" fo:margin-right="2cm"/><style:header-style><style:header-footer-properties fo:min-height="0cm" fo:margin-bottom="0.5cm"/></style:header-style><style:footer-style><style:header-footer-properties fo:min-height="0cm" fo:margin-top="0.5cm"/></style:footer-style></style:page-layout>`
	style := func(name, wrap string) string {
		return `<style:style style:name="` + name + `" style:family="graphic"><style:graphic-properties fo:margin="0cm" fo:padding="0cm" fo:border="none" style:wrap="` + wrap + `" style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph"/></style:style>`
	}
	frame := func(style, y string) string {
		return `<draw:frame draw:style-name="` + style + `" text:anchor-type="paragraph" svg:x="3cm" svg:y="` + y + `" svg:width="6cm" svg:height="4cm"><draw:text-box><text:p>FRAME</text:p></draw:text-box></draw:frame>`
	}
	nested := `<draw:frame draw:style-name="through" text:anchor-type="paragraph" svg:x="0cm" svg:y="0cm" svg:width="2cm" svg:height="1cm"><draw:text-box><text:p>` + frame("none", "0.5cm") + `Box</text:p></draw:text-box></draw:frame>`
	body := `<text:p>` + strings.Repeat("Lorem ipsum dolor sit amet. ", 200) + `</text:p>`
	for _, tc := range []struct {
		name, header, footer string
		page                 int
		x, y                 float64
	}{
		{"right", frame("right", "0.5cm"), "", 0, 340.16, 98.4},
		{"none", frame("none", "0.5cm"), "", 0, 85.04, 198.1},
		{"run-through", frame("through", "0.5cm"), "", 0, 85.04, 98.4},
		{"nested in a text box", nested, "", 0, 85.04, 98.4},
		{"footer", "", frame("right", "-4cm"), 0, 340.16, 691.8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auto := style("right", "right") + style("none", "none") + style("through", "run-through") + layoutStyle
			masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p>` + tc.header + `Head</text:p></style:header><style:footer><text:p>` + tc.footer + `Foot</text:p></style:footer></style:master-page>`
			d := convertDoc(t, doc{autoStyles: auto, masters: masters, body: body}.flat(), office.Options{})
			if len(d.Pages) <= tc.page {
				t.Fatalf("%d pages", len(d.Pages))
			}
			// The first body line at or below y, its baseline within a
			// line of it.
			for _, l := range lines(d.Pages[tc.page]) {
				if !strings.HasPrefix(l.text, "Lorem") && !strings.HasPrefix(l.text, "ipsum") && !strings.HasPrefix(l.text, "dolor") && !strings.HasPrefix(l.text, "sit") && !strings.HasPrefix(l.text, "amet") {
					continue
				}
				if l.y < tc.y-10 {
					continue
				}
				if !near(l.x, tc.x, 0.5) || !near(l.y, tc.y, 3) {
					t.Errorf("first body line at %.2f, %.2f, want %.2f, %.2f", l.x, l.y, tc.x, tc.y)
				}
				return
			}
			t.Errorf("no body line near y %.2f", tc.y)
		})
	}
}

// TestTextBoxFrameWraps locks that a frame anchored to a paragraph of a
// text box stands at its offsets from that paragraph and the box's text
// wraps beside it as style:wrap says (see builder.offsetAnchored): a
// frame of left wrap 8 cm into a 17 cm box keeps the text on its left,
// one of right wrap 2 cm in on its right.
func TestTextBoxFrameWraps(t *testing.T) {
	style := func(name, wrap, rel string) string {
		return `<style:style style:name="` + name + `" style:family="graphic"><style:graphic-properties fo:margin="0cm" fo:padding="0cm" fo:border="none" style:wrap="` + wrap + `" style:vertical-pos="from-top" style:vertical-rel="` + rel + `" style:horizontal-pos="from-left" style:horizontal-rel="` + rel + `"/></style:style>`
	}
	for _, tc := range []struct {
		wrap, x  string
		inner, a float64
	}{{"left", "8cm", 56.69 + 226.77, 56.69}, {"right", "2cm", 56.69 + 56.69, 56.69 + 56.69 + 170.08}} {
		inner := `<draw:frame draw:style-name="in" text:anchor-type="paragraph" svg:x="` + tc.x + `" svg:y="0cm" svg:width="6cm" svg:height="4cm"><draw:text-box><text:p>INNER</text:p></draw:text-box></draw:frame>`
		outer := `<draw:frame draw:style-name="out" text:anchor-type="page" text:anchor-page-number="1" svg:x="2cm" svg:y="2cm" svg:width="17cm" svg:height="9cm"><draw:text-box><text:p>` + inner + strings.Repeat("Lorem ipsum dolor sit amet. ", 20) + `</text:p></draw:text-box></draw:frame>`
		auto := style("out", "run-through", "page") + style("in", tc.wrap, "paragraph")
		pg := convertDoc(t, doc{contentAuto: auto, body: outer + `<text:p/>`}.pack(t), office.Options{}).Pages[0]
		got := map[string][2]float64{}
		for _, r := range runs(pg) {
			if w := strings.Fields(r.text); len(w) > 0 {
				if _, seen := got[w[0]]; !seen {
					got[w[0]] = [2]float64{r.x, r.y}
				}
			}
		}
		if p := got["INNER"]; !near(p[0], tc.inner, 0.5) || p[1] > 80 {
			t.Errorf("wrap %s: frame text at %.2f, %.2f, want x %.2f on the first line", tc.wrap, p[0], p[1], tc.inner)
		}
		if p := got["Lorem"]; !near(p[0], tc.a, 0.5) || p[1] > 80 {
			t.Errorf("wrap %s: box text at %.2f, %.2f, want x %.2f on the first line", tc.wrap, p[0], p[1], tc.a)
		}
	}
}

// TestCharFrameDrop locks where a text frame anchored as a character
// stands against its line's baseline (see charDrop): a 1 cm frame of
// vertical-pos bottom stands 1 cm lower than one of top, which ends at
// the baseline, one of middle half as far, one of from-top and svg:y
// 0.3 cm 0.3 cm lower than one of bottom.
func TestCharFrameDrop(t *testing.T) {
	drop := map[string]float64{}
	for _, vpos := range []string{"top", "bottom", "middle", "from-top"} {
		auto := `<style:style style:name="fa" style:family="graphic"><style:graphic-properties fo:padding="0cm" fo:border="0.5pt solid #000000" style:vertical-pos="` + vpos + `" style:vertical-rel="baseline"/></style:style>`
		frame := `<draw:frame draw:style-name="fa" text:anchor-type="as-char" svg:y="0.3cm" svg:width="3cm" svg:height="1cm"><draw:text-box><text:p>INNER</text:p></draw:text-box></draw:frame>`
		pg := convertDoc(t, doc{contentAuto: auto, body: `<text:p>Lorem ` + frame + ` ipsum</text:p>`}.pack(t), office.Options{}).Pages[0]
		got := map[string]float64{}
		for _, r := range runs(pg) {
			if w := strings.Fields(r.text); len(w) > 0 {
				if _, seen := got[w[0]]; !seen {
					got[w[0]] = r.y
				}
			}
		}
		drop[vpos] = got["INNER"] - got["Lorem"]
	}
	const cm = 72 / 2.54
	for _, tc := range []struct {
		vpos string
		want float64
	}{{"bottom", cm}, {"middle", cm / 2}, {"from-top", 1.3 * cm}} {
		if d := drop[tc.vpos] - drop["top"]; !near(d, tc.want, 0.3) {
			t.Errorf("vertical-pos %s: frame %.2f below one of top, want %.2f", tc.vpos, d, tc.want)
		}
	}
}

// TestFrameTouchesLineBefore locks that a frame whose top meets the bottom
// of the paragraph before its own wraps that paragraph's line, and that
// one a bottom margin away from it does not (see
// collectWordWraps in the layout, which holds the measurements).
func TestFrameTouchesLineBefore(t *testing.T) {
	auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties fo:margin="0cm" style:wrap="right" style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph"/></style:style>` +
		`<style:style style:name="PB" style:family="paragraph"><style:paragraph-properties fo:margin-bottom="0.2cm"/></style:style>`
	frame := `<draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="paragraph" svg:x="0cm" svg:y="0cm" svg:width="3cm" svg:height="2cm"><draw:text-box><text:p>FRAME</text:p></draw:text-box></draw:frame>`
	for _, tc := range []struct {
		style string
		x     float64
	}{{"", 56.69 + 85.04}, {"PB", 56.69}} {
		body := `<text:p text:style-name="` + tc.style + `">Before</text:p><text:p>` + frame + `After</text:p>`
		pg := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
		for _, r := range runs(pg) {
			if strings.TrimSpace(r.text) == "Before" && !near(r.x, tc.x, 0.1) {
				t.Errorf("style %q: Before at x %.2f, want %.2f", tc.style, r.x, tc.x)
			}
		}
	}
}

// TestPageFrameInParagraph locks that a page-anchored frame a producer
// nests in a paragraph prints at its page offsets, on the page its
// paragraph lands on or on the page its text:anchor-page-number names.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a 3 by 2 cm frame
//     anchored to the page at svg:x 8 cm and svg:y 10 cm inside a
//     paragraph that starts page 2 prints on page 2 with its text at
//     226.75, 283.96; with text:anchor-page-number 1 it prints on page 1
//     at the same place; a draw:rect so nested prints too.
func TestPageFrameInParagraph(t *testing.T) {
	auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties fo:margin="0cm" fo:padding="0cm" fo:border="none" style:wrap="right" style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left" style:horizontal-rel="page"/></style:style>` +
		`<style:style style:name="PB" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`
	for _, tc := range []struct {
		number string
		page   int
	}{{"", 1}, {` text:anchor-page-number="1"`, 0}} {
		frame := `<draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="page"` + tc.number + ` svg:x="8cm" svg:y="10cm" svg:width="3cm" svg:height="2cm"><draw:text-box><text:p>FRAME</text:p></draw:text-box></draw:frame>`
		body := `<text:p>One</text:p><text:p text:style-name="PB">Two ` + frame + `text</text:p>`
		d := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
		if len(d.Pages) != 2 {
			t.Fatalf("number %q: %d pages, want 2", tc.number, len(d.Pages))
		}
		found := false
		for _, r := range runs(d.Pages[tc.page]) {
			if strings.TrimSpace(r.text) == "FRAME" {
				found = true
				if !near(r.x, 226.77, 0.2) {
					t.Errorf("number %q: FRAME at x %.2f, want 226.77", tc.number, r.x)
				}
			}
		}
		if !found {
			t.Errorf("number %q: no FRAME on page %d", tc.number, tc.page+1)
		}
	}
}

// pathColours returns the fill and stroke colours of the paths of frags,
// groups walked.
func pathColours(frags []typeset.Fragment) map[typeset.Color]bool {
	out := map[typeset.Color]bool{}
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Path:
				if v.Fill != nil {
					out[v.Fill.Color] = true
				}
				if v.Stroke != nil {
					out[v.Stroke.Color] = true
				}
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(frags)
	return out
}

// TestBareFrame locks the fill and outline Writer paints a text frame
// whose style is an automatic style of no parent with (see
// [builder.bareFrame], which holds the measurements).
func TestBareFrame(t *testing.T) {
	rgb := func(r, g, b int) typeset.Color {
		return typeset.Color{R: float64(r) / 255, G: float64(g) / 255, B: float64(b) / 255, A: 1}
	}
	fill, line, red := rgb(0x72, 0x9f, 0xcf), rgb(0x34, 0x65, 0xa4), rgb(255, 0, 0)
	for _, tc := range []struct {
		name, parent, props string
		want, not           []typeset.Color
	}{
		{"bare", "", "", []typeset.Color{fill, line}, nil},
		{"background ignored", "", `fo:background-color="#ff0000"`, []typeset.Color{fill, line}, []typeset.Color{red}},
		{"border ignored", "", `fo:border="1pt solid #ff0000"`, []typeset.Color{fill, line}, []typeset.Color{red}},
		{"no fill", "", `draw:fill="none"`, []typeset.Color{line}, []typeset.Color{fill}},
		{"no stroke", "", `draw:stroke="none"`, []typeset.Color{fill}, []typeset.Color{line}},
		{"own colours", "", `draw:fill-color="#ff0000" svg:stroke-color="#00ff00"`, []typeset.Color{red, rgb(0, 255, 0)}, []typeset.Color{fill, line}},
		{"parent", ` style:parent-style-name="Frame"`, "", nil, []typeset.Color{fill, line}},
	} {
		auto := `<style:style style:name="fr" style:family="graphic"` + tc.parent + `><style:graphic-properties ` + tc.props + ` style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left" style:horizontal-rel="page"/></style:style>`
		body := `<text:p><draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="page" text:anchor-page-number="1" svg:x="3cm" svg:y="5cm" svg:width="4cm" svg:height="2cm"><draw:text-box><text:p>A</text:p></draw:text-box></draw:frame></text:p>`
		got := pathColours(convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0].Content)
		for _, c := range tc.want {
			if !got[c] {
				t.Errorf("%s: no path of %v in %v", tc.name, c, got)
			}
		}
		for _, c := range tc.not {
			if got[c] {
				t.Errorf("%s: a path of %v", tc.name, c)
			}
		}
	}
}

// TestPictureColourAdjustments locks that a frame's picture takes the
// colour adjustments of its graphic style (see [odf.AdjustPicture]): the
// black stroke of an SVG picture of luminance 0%, contrast 0% and red
// 100% is stroked red, and black without them.
func TestPictureColourAdjustments(t *testing.T) {
	svgData := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="30" height="10" style="fill:none;stroke-width:3;stroke:rgb(0,0,0)"/></svg>`))
	black, red := typeset.Color{A: 1}, typeset.Color{R: 1, A: 1}
	for _, tc := range []struct {
		props     string
		want, not typeset.Color
	}{
		{`draw:luminance="0%" draw:contrast="0%" draw:red="100%"`, red, black},
		{``, black, red},
	} {
		auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties ` + tc.props + `/></style:style>`
		body := `<text:p><draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="as-char" svg:width="4cm" svg:height="2cm"><draw:image><office:binary-data>` + svgData + `</office:binary-data></draw:image></draw:frame></text:p>`
		got := pathColours(convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0].Content)
		if !got[tc.want] || got[tc.not] {
			t.Errorf("props %q: colours %v, want %v and not %v", tc.props, got, tc.want, tc.not)
		}
	}
}

// TestSVGPictureByItsContent locks that a picture is told SVG as
// [imagefile.Sniff] tells it, whatever its opening: an XML declaration,
// comments, processing instructions and a DOCTYPE, its internal subset's
// entities expanded, before an svg root; and that an XML file of another
// root holding an svg element is no SVG picture.
//
// # Corpus evidence
//
//   - probe, svg: LibreOffice in gotenberg/gotenberg:9.10.3 draws each
//     such SVG in an ODT, whatever its name and manifest media type, and
//     draws nothing for an XHTML file holding an svg element.
func TestSVGPictureByItsContent(t *testing.T) {
	green := typeset.Color{G: 128.0 / 255, A: 1}
	const root = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="30" height="10" fill="&c;"/></svg>`
	const subset = `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [<!ENTITY c "#008000">]>` + "\n"
	const decl, comment = `<?xml version="1.0" encoding="UTF-8"?>` + "\n", "<!-- Generator: Adobe Illustrator 24.0.0, SVG Export Plug-In -->\n"
	for _, tc := range []struct {
		name, data string
		want       bool
	}{
		{"declaration, comment, DOCTYPE with an entity", decl + comment + subset + root, true},
		{"comment first", comment + subset + root, true},
		{"DOCTYPE first", subset + root, true},
		{"a long licence comment", decl + "<!-- " + strings.Repeat("licence text ", 400) + "-->\n" + subset + root, true},
		{"an XHTML root holding an svg", decl + `<html xmlns="http://www.w3.org/1999/xhtml"><body>` + strings.ReplaceAll(root, "&c;", "#008000") + `</body></html>`, false},
	} {
		body := `<text:p><draw:frame draw:name="F" text:anchor-type="as-char" svg:width="4cm" svg:height="2cm"><draw:image><office:binary-data>` +
			base64.StdEncoding.EncodeToString([]byte(tc.data)) + `</office:binary-data></draw:image></draw:frame></text:p>`
		got := pathColours(convertDoc(t, doc{body: body}.pack(t), office.Options{}).Pages[0].Content)
		if got[green] != tc.want {
			t.Errorf("%s: green %v, want %v", tc.name, got[green], tc.want)
		}
	}
}

// TestDefaultFillFillsNoFrame locks that the default graphic style's
// draw:fill fills no text frame whose own styles state none, while its
// draw:fill-color serves the frames that fill (see [builder.bareFrame]).
func TestDefaultFillFillsNoFrame(t *testing.T) {
	yellow := typeset.Color{R: 1, G: 1, B: 0, A: 1}
	styles := `<style:default-style style:family="graphic"><style:graphic-properties draw:fill="solid" draw:fill-color="#ffff00"/></style:default-style>` +
		`<style:style style:name="Frame" style:family="graphic"/>`
	for _, tc := range []struct {
		parent string
		want   bool
	}{{` style:parent-style-name="Frame"`, false}, {"", true}} {
		auto := `<style:style style:name="fr" style:family="graphic"` + tc.parent + `><style:graphic-properties style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left" style:horizontal-rel="page"/></style:style>`
		body := `<text:p><draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="page" text:anchor-page-number="1" svg:x="3cm" svg:y="5cm" svg:width="4cm" svg:height="2cm"><draw:text-box><text:p>A</text:p></draw:text-box></draw:frame></text:p>`
		got := pathColours(convertDoc(t, doc{styles: styles, contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0].Content)
		if got[yellow] != tc.want {
			t.Errorf("parent %q: yellow fill %v, want %v", tc.parent, got[yellow], tc.want)
		}
	}
}

// TestBuiltinFrame locks that a frame whose style's parent is Frame, which
// the document does not define, takes Writer's built-in Frame (see
// [builtinFrame], which holds the measurements): centred, its text inside
// a padding and a border, and that a document's own Frame replaces it.
func TestBuiltinFrame(t *testing.T) {
	auto := `<style:style style:name="fr1" style:family="graphic" style:parent-style-name="Frame"/>`
	words := strings.Repeat("word ", 120)
	body := `<text:p>Before.</text:p><text:p><draw:frame draw:style-name="fr1" draw:name="F" text:anchor-type="paragraph" svg:width="4cm" svg:height="2cm"><draw:text-box><text:p>IN</text:p></draw:text-box></draw:frame>` + words + `</text:p>`
	for _, tc := range []struct {
		styles string
		x      float64
	}{{"", 245.26}, {`<style:style style:name="Frame" style:family="graphic"/>`, 56.69}} {
		pg := convertDoc(t, doc{styles: tc.styles, contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
		found := false
		for _, r := range runs(pg) {
			if strings.TrimSpace(r.text) == "IN" {
				found = true
				if !near(r.x, tc.x, 0.3) {
					t.Errorf("styles %q: IN at x %.2f, want %.2f", tc.styles, r.x, tc.x)
				}
			}
		}
		if !found {
			t.Errorf("styles %q: no IN", tc.styles)
		}
	}
}

// TestFrameCentredInCell locks that a run-through frame centred on its
// paragraph is centred in the paragraph of the table cell holding it,
// not across the page (see [alignInParagraph]).
func TestFrameCentredInCell(t *testing.T) {
	auto := `<style:style style:name="T" style:family="table"><style:table-properties style:width="17cm" table:align="left"/></style:style>` +
		`<style:style style:name="T.A" style:family="table-column"><style:table-column-properties style:column-width="8.5cm"/></style:style>` +
		`<style:style style:name="T.A1" style:family="table-cell"><style:table-cell-properties fo:padding="0cm" fo:border="none"/></style:style>` +
		`<style:style style:name="fr" style:family="graphic" style:parent-style-name="Frame"><style:graphic-properties fo:margin="0cm" fo:padding="0cm" fo:border="none" style:wrap="run-through" style:vertical-pos="top" style:vertical-rel="paragraph" style:horizontal-pos="center" style:horizontal-rel="paragraph"/></style:style>`
	frame := `<draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="char" svg:width="4.5cm" svg:height="2cm"><draw:text-box><text:p>IN</text:p></draw:text-box></draw:frame>`
	body := `<table:table table:name="T" table:style-name="T"><table:table-column table:style-name="T.A" table:number-columns-repeated="2"/>` +
		`<table:table-row><table:table-cell table:style-name="T.A1"><text:p>a</text:p></table:table-cell><table:table-cell table:style-name="T.A1"><text:p>` + frame + `</text:p></table:table-cell></table:table-row></table:table>`
	pg := convertDoc(t, doc{styles: `<style:style style:name="Frame" style:family="graphic"/>`, contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
	// The second cell starts at 2 + 8.5 cm; the frame 2 cm inside it.
	want := (2 + 8.5 + 2) / 2.54 * 72
	for _, r := range runs(pg) {
		if strings.TrimSpace(r.text) == "IN" {
			if !near(r.x, want, 0.5) {
				t.Errorf("IN at x %.2f, want %.2f", r.x, want)
			}
			return
		}
	}
	t.Error("no IN")
}

// TestFrameOverflowsItsCell sizes a table cell by its text alone when
// the frame anchored in it does not follow the text flow, and grows it to
// the frame when it does.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, a 3 cm rectangle
//     anchored 0.5 cm below the top of a one-line cell's paragraph,
//     wrapped parallel, leaves the row one line tall under
//     flow-with-text false or none and grows it to the rectangle under
//     flow-with-text true.
func TestFrameOverflowsItsCell(t *testing.T) {
	for flow, grows := range map[string]bool{"": false, ` style:flow-with-text="false"`: false, ` style:flow-with-text="true"`: true} {
		auto := `<style:style style:name="gr1" style:family="graphic"><style:graphic-properties style:wrap="parallel" style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph"` + flow + `/></style:style>`
		body := `<table:table table:name="T"><table:table-column/><table:table-row><table:table-cell><text:p>Cell<draw:rect text:anchor-type="paragraph" draw:style-name="gr1" svg:width="3cm" svg:height="3cm" svg:x="2cm" svg:y="0.5cm"/></text:p></table:table-cell></table:table-row></table:table><text:p>After</text:p>`
		ls := lines(convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0])
		if len(ls) != 2 {
			t.Fatalf("flow %q: lines %+v", flow, ls)
		}
		// The rectangle ends 3.5 cm, 99 pt, below the cell's top.
		if got := ls[1].y-ls[0].y > 90; got != grows {
			t.Errorf("flow %q: After %.1f pt below Cell, grown %v, want %v", flow, ls[1].y-ls[0].y, got, grows)
		}
	}
}

// TestCharacterBorder locks that a character border draws around its run,
// its spacing between them, casts its shadow, and grows the line by the
// spacing, the border and the shadow above and below the text, as Writer
// lays a character border out (see [applyText] and the layout's
// writerEdges): a 0.2 cm spacing, a 1 point border and a shadow 0.1 cm
// down lower the next line by 0.2 cm, 1 point and 0.1 cm below the run,
// and the run's own text by 0.2 cm and 1 point above it.
func TestCharacterBorder(t *testing.T) {
	red := typeset.Color{R: 1, A: 1}
	plain := convertDoc(t, doc{body: `<text:p>ab<text:line-break/>cd</text:p>`}.pack(t), office.Options{}).Pages[0]
	auto := `<style:style style:name="T1" style:family="text"><style:text-properties fo:border="1pt solid #ff0000" fo:padding="0.2cm" style:shadow="#000000 0.1cm 0.1cm"/></style:style>`
	pg := convertDoc(t, doc{contentAuto: auto, body: `<text:p><text:span text:style-name="T1">ab</text:span><text:line-break/>cd</text:p>`}.pack(t), office.Options{}).Pages[0]
	if !pathColours(pg.Content)[red] {
		t.Errorf("no red border")
	}
	ys := func(pg *typeset.Page) map[string]float64 {
		out := map[string]float64{}
		for _, r := range runs(pg) {
			out[strings.TrimSpace(r.text)] = r.y
		}
		return out
	}
	p, b := ys(plain), ys(pg)
	cm := 72 / 2.54
	if d := b["ab"] - p["ab"]; !near(d, 0.2*cm+1, 0.05) {
		t.Errorf("bordered run lowered by %.2f, want %.2f", d, 0.2*cm+1)
	}
	if d := b["cd"] - p["cd"]; !near(d, 2*(0.2*cm+1)+0.1*cm, 0.05) {
		t.Errorf("next line lowered by %.2f, want %.2f", d, 2*(0.2*cm+1)+0.1*cm)
	}
}

// TestPageFrameRelations locks the area a frame anchored to the page
// measures svg:x from (see [pageAnchorWholePage], which holds the
// measurements): the page box under the relations to the paragraph, the
// frame and the character, the content area under their -content forms.
func TestPageFrameRelations(t *testing.T) {
	for _, tc := range []struct {
		rel  string
		want float64
	}{
		{"", 85.04}, {"paragraph", 85.04}, {"frame", 85.04}, {"char", 85.04}, {"paragraph-start-margin", 85.04},
		{"paragraph-content", 141.73}, {"frame-content", 141.73}, {"page-content", 141.73}, {"page", 85.04},
	} {
		rel := ""
		if tc.rel != "" {
			rel = ` style:horizontal-rel="` + tc.rel + `"`
		}
		auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties fo:margin="0cm" fo:padding="0cm" fo:border="none" style:wrap="none" style:vertical-pos="from-top" style:vertical-rel="page" style:horizontal-pos="from-left"` + rel + `/></style:style>`
		body := `<draw:frame draw:style-name="fr" draw:name="F" text:anchor-type="page" text:anchor-page-number="1" svg:x="3cm" svg:y="10cm" svg:width="8cm" svg:height="1cm"><draw:text-box><text:p>FRAME</text:p></draw:text-box></draw:frame><text:p>Body</text:p>`
		d := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
		found := false
		for _, r := range runs(d.Pages[0]) {
			if strings.TrimSpace(r.text) == "FRAME" {
				found = true
				if !near(r.x, tc.want, 0.2) {
					t.Errorf("rel %q: FRAME at x %.2f, want %.2f", tc.rel, r.x, tc.want)
				}
			}
		}
		if !found {
			t.Errorf("rel %q: no FRAME", tc.rel)
		}
	}
}

// TestEmbeddedPDFPage checks that a frame whose first picture is a PDF
// file draws the file's first page, as LibreOffice prints it, rather than
// the bitmap replacement after it.
func TestEmbeddedPDFPage(t *testing.T) {
	var pdf bytes.Buffer
	if err := typeset.Write(context.Background(), &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 50}}}, &pdf, typeset.Options{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	body := `<text:p><draw:frame draw:name="F" text:anchor-type="as-char" svg:width="4cm" svg:height="2cm"><draw:image><office:binary-data>` + base64.StdEncoding.EncodeToString(pdf.Bytes()) + `</office:binary-data></draw:image>` +
		`<draw:image><office:binary-data>` + png + `</office:binary-data></draw:image></draw:frame></text:p>`
	var widths []int
	var walk func([]typeset.Fragment)
	walk = func(fs []typeset.Fragment) {
		for _, f := range fs {
			switch v := f.(type) {
			case *typeset.Image:
				widths = append(widths, v.Source.Width)
			case *typeset.Group:
				walk(v.Content)
			}
		}
	}
	walk(convertDoc(t, doc{body: body}.pack(t), office.Options{}).Pages[0].Content)
	if len(widths) != 1 || widths[0] != 100 {
		t.Errorf("images of widths %v, want the PDF page of 100 points alone", widths)
	}
}

// TestEmbeddedPDFFallsBack checks that a frame whose PDF does not draw,
// encrypted or cut short, draws the replacement picture after it, as
// LibreOffice shows it, and says so.
func TestEmbeddedPDFFallsBack(t *testing.T) {
	encrypted, err := os.ReadFile(filepath.Join("..", "..", "typeset", "testdata", "encrypted.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	for name, data := range map[string][]byte{"encrypted": encrypted, "truncated": encrypted[:40]} {
		body := `<text:p><draw:frame draw:name="F" text:anchor-type="as-char" svg:width="4cm" svg:height="2cm"><draw:image><office:binary-data>` + base64.StdEncoding.EncodeToString(data) + `</office:binary-data></draw:image>` +
			`<draw:image><office:binary-data>` + png + `</office:binary-data></draw:image></draw:frame></text:p>`
		var widths []int
		var walk func([]typeset.Fragment)
		walk = func(fs []typeset.Fragment) {
			for _, f := range fs {
				switch v := f.(type) {
				case *typeset.Image:
					widths = append(widths, v.Source.Width)
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		d := convertDoc(t, doc{body: body}.pack(t), office.Options{})
		walk(d.Pages[0].Content)
		if len(widths) != 1 || widths[0] != 1 {
			t.Errorf("%s: images of widths %v, want the replacement bitmap alone", name, widths)
		}
		said := false
		for _, w := range d.Warnings {
			said = said || strings.Contains(w.Message, "drawn as its frame's replacement picture")
		}
		if !said {
			t.Errorf("%s: warnings %+v, want one saying the replacement is drawn", name, d.Warnings)
		}
	}
}

// TestConvert_ChartObjectDrawn draws a chart object from its chart
// document and the table it holds, at its frame's size, in place of its
// replacement picture, a StarView metafile litho does not draw, with no
// warning; an object that is no chart still warns of its replacement.
func TestConvert_ChartObjectDrawn(t *testing.T) {
	object := `<text:p><draw:frame draw:name="Object1" text:anchor-type="as-char" svg:width="8cm" svg:height="5cm">` +
		`<draw:object><office:document xmlns:chart="urn:oasis:names:tc:opendocument:xmlns:chart:1.0" office:mimetype="application/vnd.oasis.opendocument.chart"><office:body><office:chart>` +
		`<chart:chart chart:class="chart:bar"><chart:title><text:p>Sales</text:p></chart:title><chart:legend chart:legend-position="end"/><chart:plot-area>` +
		`<chart:axis chart:dimension="x" chart:name="primary-x"><chart:categories table:cell-range-address="local-table.A2:local-table.A3"/></chart:axis><chart:axis chart:dimension="y" chart:name="primary-y"/>` +
		`<chart:series chart:values-cell-range-address="local-table.B2:local-table.B3" chart:label-cell-address="local-table.B1:local-table.B1"/></chart:plot-area>` +
		`<table:table table:name="local-table"><table:table-header-rows><table:table-row><table:table-cell/><table:table-cell office:value-type="string"><text:p>North</text:p></table:table-cell></table:table-row></table:table-header-rows>` +
		`<table:table-rows><table:table-row><table:table-cell office:value-type="string"><text:p>Q1</text:p></table:table-cell><table:table-cell office:value-type="float" office:value="1"/></table:table-row>` +
		`<table:table-row><table:table-cell office:value-type="string"><text:p>Q2</text:p></table:table-cell><table:table-cell office:value-type="float" office:value="2"/></table:table-row></table:table-rows></table:table>` +
		`</chart:chart></office:chart></office:body></office:document></draw:object>` +
		`<draw:image><office:binary-data>VkNMTVRGAQAxAAAA</office:binary-data></draw:image></draw:frame></text:p>`
	out, err := Convert(context.Background(), bytes.NewReader(doc{body: object}.flat()), fixtureFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if text := docText(out); !strings.Contains(text, "Sales") || !strings.Contains(text, "North") || !strings.Contains(text, "Q2") {
		t.Errorf("page text %q, want the chart's title, legend and categories", text)
	}
	if len(out.Warnings) != 0 {
		t.Errorf("warnings %+v", out.Warnings)
	}
}

// TestConvert_NoWordBrokenBesideAFrame moves a word too wide for the
// room two frames of parallel wrap leave beside them below the frames,
// whole, where the layout would break it in that room: Writer breaks no
// word beside a frame. LibreOffice prints the same paragraphs, four lines
// of "Title" at 18 points beside 1 cm gaps, below the frames (probe
// through the pinned image).
func TestConvert_NoWordBrokenBesideAFrame(t *testing.T) {
	auto := `<style:style style:name="fr" style:family="graphic"><style:graphic-properties style:wrap="parallel" style:vertical-pos="from-top" style:vertical-rel="paragraph" style:horizontal-pos="from-left" style:horizontal-rel="paragraph" fo:margin-left="0cm" fo:margin-right="0cm" fo:margin-top="0cm" fo:margin-bottom="0cm"/></style:style>` +
		`<style:style style:name="B" style:family="paragraph"><style:text-properties fo:font-size="18pt"/></style:style>`
	frame := func(name, x string) string {
		return `<draw:frame draw:style-name="fr" draw:name="` + name + `" text:anchor-type="paragraph" svg:x="` + x + `" svg:y="0cm" svg:width="7cm" svg:height="3cm"><draw:text-box><text:p>frame</text:p></draw:text-box></draw:frame>`
	}
	body := `<text:p>` + frame("F", "1cm") + frame("G", "9cm") + `</text:p>` + strings.Repeat(`<text:p text:style-name="B">Title</text:p>`, 4)
	res := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
	n := 0
	for _, r := range runs(res.Pages[0]) {
		if r.size != 18 {
			continue
		}
		if r.text != "Title" || r.y < 2/2.54*72+3/2.54*72 {
			t.Errorf("run %q at y %.2f, want a whole word below the frames", r.text, r.y)
		}
		n++
	}
	if n != 4 {
		t.Errorf("%d runs at 18 points, want 4", n)
	}
}

// TestFramePictures_IconAndJPEG2000 checks that an ICO and a JPEG 2000
// picture, which Writer prints as its broken-picture placeholder, are left
// out with a warning naming their format.
func TestFramePictures_IconAndJPEG2000(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 4, 4))
	var buf bytes.Buffer
	if err := png.Encode(&buf, gray); err != nil {
		t.Fatal(err)
	}
	frame := `<text:p><draw:frame draw:name="I" text:anchor-type="as-char" svg:width="1in" svg:height="1in"><draw:image xlink:href="Pictures/p"/></draw:frame></text:p>`
	for name, data := range map[string][]byte{
		"ICO":       imagetest.ICO(imagetest.ICOImage{Width: 4, Height: 4, Bits: 32, Data: buf.Bytes()}),
		"JPEG 2000": imagetest.JPX(gray, imagetest.JPXOptions{}),
	} {
		b := newTestBuilder(t, doc{body: frame, pictures: map[string][]byte{"Pictures/p": data}})
		root, _ := b.document(odfBody(b))
		walkNodes(root, func(n *layout.Node) {
			if n.Picture != nil {
				t.Errorf("%s: a picture is drawn", name)
			}
		})
		if len(b.warnings) != 1 || b.warnings[0].Code != warn.PictureFormatUnsupported || b.warnings[0].Message != name+" pictures are not drawn" {
			t.Errorf("%s: warnings %+v, want one naming the format", name, b.warnings)
		}
	}
}
