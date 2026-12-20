package odt

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestScriptTextProperties checks that each script of a paragraph prints
// in its own size: the Western, Asian and complex sizes a style sets,
// Writer's 12 points for the Asian and complex text a style leaves in a
// package, and 10.5 points for its Asian text in a flat document,
// whatever fo:font-size says (see [defaultAsianSize]). The Hebrew word
// reads in the order it is drawn.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.4.1, "abc 漢字 עברית def
//     12" under sizes of 10, 20 and 30 points prints "abc " at 10, "漢字 "
//     at 20, "עברית " at 30 and "def 12" at 10; under a style setting
//     fo:font-size 20pt alone, the package this test writes prints "abc
//     漢字 עברית" at 20, 12 and 12, and a flat document at 20, 10.5 and
//     12.
func TestScriptTextProperties(t *testing.T) {
	for _, tc := range []struct {
		name, props string
		flat        bool
		want        map[string]float64
	}{
		{"three sizes", `fo:font-size="10pt" style:font-size-asian="20pt" style:font-size-complex="30pt"`, false,
			map[string]float64{"abc": 10, "漢字": 20, "תירבע": 30, "12": 10}},
		{"western size alone", `fo:font-size="20pt"`, false,
			map[string]float64{"abc": 20, "漢字": 12, "תירבע": 12, "12": 20}},
		{"western size alone, flat", `fo:font-size="20pt"`, true,
			map[string]float64{"abc": 20, "漢字": 10.5, "תירבע": 12, "12": 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := doc{
				styles: `<style:style style:name="P" style:family="paragraph"><style:text-properties ` + tc.props + `/></style:style>`,
				body:   `<text:p text:style-name="P">abc 漢字 עברית def 12</text:p>`,
			}
			src := d.pack(t)
			if tc.flat {
				src = d.flat()
			}
			out := convertDoc(t, src, office.Options{})
			got := map[string]float64{}
			for _, r := range runs(out.Pages[0]) {
				for word := range tc.want {
					if strings.Contains(r.text, word) {
						got[word] = r.size
					}
				}
			}
			for word, size := range tc.want {
				if !near(got[word], size, 0.01) {
					t.Errorf("%q prints at %v points, want %v", word, got[word], size)
				}
			}
		})
	}
}

// TestPercentFontSizes checks the font sizes in percent of each script
// as Writer reads them: a common paragraph style's multiplies its parent
// style's size, a common text style's the size of its own chain from the
// default paragraph style's, whatever the paragraph sets; an automatic
// style's leaves the size below it (see [stylePercent], which holds the
// measurements).
func TestPercentFontSizes(t *testing.T) {
	size := func(name, family, parent, w, a, c string) string {
		if parent != "" {
			parent = ` style:parent-style-name="` + parent + `"`
		}
		return `<style:style style:name="` + name + `" style:family="` + family + `"` + parent + `><style:text-properties fo:font-size="` + w +
			`" style:font-size-asian="` + a + `" style:font-size-complex="` + c + `"/></style:style>`
	}
	common := size("P20", "paragraph", "Standard", "20pt", "20pt", "20pt") +
		size("C50", "paragraph", "P20", "50%", "50%", "50%") +
		size("C200", "paragraph", "C50", "200%", "200%", "200%") +
		size("N50", "text", "", "50%", "50%", "50%")
	auto := size("A50", "paragraph", "P20", "50%", "50%", "50%") +
		size("T50", "text", "", "50%", "50%", "50%")
	const words = "abc 漢字 עברית"
	for _, tc := range []struct {
		name, body string
		want       [3]float64
	}{
		{"common style under a 20-point parent", `<text:p text:style-name="C50">` + words + `</text:p>`, [3]float64{10, 10, 10}},
		{"common style under a percentage parent", `<text:p text:style-name="C200">` + words + `</text:p>`, [3]float64{20, 20, 20}},
		{"automatic paragraph style", `<text:p text:style-name="A50">` + words + `</text:p>`, [3]float64{20, 20, 20}},
		{"automatic text style", `<text:p text:style-name="P20"><text:span text:style-name="T50">` + words + `</text:span></text:p>`, [3]float64{20, 20, 20}},
		{"common text style", `<text:p text:style-name="P20"><text:span text:style-name="N50">` + words + `</text:span></text:p>`, [3]float64{6, 6, 6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := doc{styles: common, contentAuto: auto, body: tc.body}
			out := convertDoc(t, d.pack(t), office.Options{})
			got := map[string]float64{}
			for _, r := range runs(out.Pages[0]) {
				for _, word := range []string{"abc", "漢字", "תירבע"} {
					if strings.Contains(r.text, word) {
						got[word] = r.size
					}
				}
			}
			for i, word := range []string{"abc", "漢字", "תירבע"} {
				if !near(got[word], tc.want[i], 0.01) {
					t.Errorf("%q prints at %v points, want %v", word, got[word], tc.want[i])
				}
			}
		})
	}
}

// TestRuby checks that a ruby annotation prints at 6 points centred above
// its base, its descent on the base's ascent, and below it under
// style:ruby-position below; no warning.
//
// # Corpus evidence
//
//   - litho/odt: ja-ruby prints "にんげん" at 6 points over "人間" at 12,
//     both 24 points wide, starting where the base starts, its baseline
//     15.65 points above the base's in Noto Sans CJK JP.
func TestRuby(t *testing.T) {
	auto := `<style:style style:name="B" style:family="ruby"><style:ruby-properties style:ruby-position="below"/></style:style>`
	body := `<text:p>ab<text:ruby><text:ruby-base>xx</text:ruby-base><text:ruby-text>yyyy</text:ruby-text></text:ruby>cd</text:p>` +
		`<text:p>ab<text:ruby text:style-name="B"><text:ruby-base>xx</text:ruby-base><text:ruby-text>yyyy</text:ruby-text></text:ruby>cd</text:p>`
	out := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
	if len(out.Warnings) != 0 {
		t.Errorf("warnings = %+v, want none", out.Warnings)
	}
	var bases, annots []run
	for _, r := range runs(out.Pages[0]) {
		switch r.text {
		case "xx":
			bases = append(bases, r)
		case "yyyy":
			annots = append(annots, r)
		}
	}
	if len(bases) != 2 || len(annots) != 2 {
		t.Fatalf("bases %+v, annotations %+v", bases, annots)
	}
	for i, above := range []bool{true, false} {
		b, a := bases[i], annots[i]
		if a.size != rubySize {
			t.Errorf("annotation %d at %v points, want %v", i, a.size, rubySize)
		}
		// "xx" at 12 points and "yyyy" at 6 are both 12 points wide in
		// Liberation Serif: the annotation starts where its base does.
		if !near(a.x, b.x, 0.05) {
			t.Errorf("annotation %d at x %.2f, base at %.2f", i, a.x, b.x)
		}
		if (a.y < b.y) != above {
			t.Errorf("annotation %d at y %.2f, base at %.2f, want above %v", i, a.y, b.y, above)
		}
	}
}

// TestRuby_ProportionalSpacing checks that a ruby annotation grows its
// line in a paragraph of proportional spacing as Writer spaces it: the
// line moves down by the annotation and the spacing adds its share of
// the annotation below the line, so that the paragraph after it moves
// down by twice the annotation at 200%; a second annotated line of the
// paragraph takes the room the first line's spacing leaves.
//
// # Corpus evidence
//
//   - probe, odt: through gotenberg/gotenberg:9.10.3, a one-line
//     paragraph at 200% after a 2 point margin prints its 6 point
//     annotation 2 points under the line before, its 12 point base 8.69
//     points lower, and the next paragraph 2 × (17.38 + 8.69) points
//     below the base's top.
func TestRuby_ProportionalSpacing(t *testing.T) {
	// DejaVu Sans has no line gap: the lines are their glyphs' ascent
	// and descent alone.
	auto := `<style:style style:name="B" style:family="paragraph"><style:paragraph-properties fo:line-height="200%"/>` +
		`<style:text-properties style:font-name="DejaVu Sans"/></style:style>`
	base := func(ruby, next string) (float64, float64) {
		body := `<text:p>a</text:p><text:p text:style-name="B">b` + ruby + `c</text:p><text:p>` + next + `</text:p>`
		var b, n float64
		for _, r := range runs(convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]) {
			switch {
			case strings.HasPrefix(r.text, "b"):
				b = r.y
			case r.text == next:
				n = r.y
			}
		}
		return b, n
	}
	plainC, plainD := base("xx", "d")
	rubyC, rubyD := base(`<text:ruby><text:ruby-base>xx</text:ruby-base><text:ruby-text>yyyy</text:ruby-text></text:ruby>`, "d")
	grow := rubyC - plainC
	if grow < 5 {
		t.Fatalf("the annotated line moved %.2f points down, want its annotation's line", grow)
	}
	if got := rubyD - plainD; !near(got, 2*grow, 0.05) {
		t.Errorf("the next paragraph moved %.2f points down, want twice the annotation, %.2f", got, 2*grow)
	}
}

// TestRuby_TaggedAndVertical checks that a ruby is tagged Ruby, its base
// RB and its annotation RT (ISO 32005, Table 5), that an annotation wider
// than its base widens it, the text after the ruby moving by the
// difference, and that on a tb-rl page the annotation stands on the right
// of its base, the line's other characters centred on the line it grows.
//
// # Corpus evidence
//
//   - litho/odt: ja-ruby prints, through gotenberg/gotenberg:9.10.3,
//     "平等" 3 points after the text before it under "びょうどう", 6
//     points wider, and "で" where the annotation ends.
//   - probe, odt: through gotenberg/gotenberg:9.10.3, "人間" under
//     "にんげん" on a tb-rl page has its annotation on its right, the kana
//     of its line 4.35 points right of the base.
func TestRuby_TaggedAndVertical(t *testing.T) {
	body := `<text:p>a<text:ruby><text:ruby-base>x</text:ruby-base><text:ruby-text>yyyyyy</text:ruby-text></text:ruby>b</text:p>`
	out := convertDoc(t, doc{body: body}.pack(t), office.Options{})
	if r := roles(out.Structure); !strings.Contains(r, "Ruby,RB") || !strings.Contains(r, "RT") {
		t.Errorf("roles %s, want a Ruby holding RB and RT", r)
	}
	pos := map[string]run{}
	for _, r := range runs(out.Pages[0]) {
		pos[r.text] = r
	}
	// "yyyyyy" at 6 points and "x" at 12 are 18 and 6 points wide in
	// Liberation Serif: the base sits in the middle of an 18 point column.
	if a, x, b := pos["a"], pos["x"], pos["b"]; !near(x.x-a.x, 5.33+6, 0.1) || !near(b.x-x.x, 6+6, 0.1) {
		t.Errorf("a at %.2f, x at %.2f, b at %.2f: want x 6 points into the 18 point column after a", a.x, x.x, b.x)
	}
	pl := `<style:page-layout style:name="pv"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" ` +
		`fo:margin-top="2cm" fo:margin-bottom="2cm" fo:margin-left="2cm" fo:margin-right="2cm" style:writing-mode="tb-rl"/></style:page-layout>`
	v := doc{autoStyles: pl, masters: `<style:master-page style:name="Standard" style:page-layout-name="pv"/>`,
		body: `<text:p>§<text:ruby><text:ruby-base>×</text:ruby-base><text:ruby-text>yy</text:ruby-text></text:ruby>±</text:p>`}
	gs := pageGlyphs(convertDoc(t, v.pack(t), office.Options{}).Pages[0])
	at := map[string]pageGlyph{}
	for _, g := range gs {
		at[g.text] = g
	}
	if at["y"].x <= at["×"].x+6 {
		t.Errorf("annotation at x %.2f, base at %.2f: want it on the base's right", at["y"].x, at["×"].x)
	}
	if at["§"].x <= at["×"].x+1 {
		t.Errorf("§ at x %.2f, base at %.2f: want the line's text centred right of the base", at["§"].x, at["×"].x)
	}
}

// TestRuby_Align checks that the narrower of a ruby's base and annotation
// spreads over the other as style:ruby-align says, as Writer spreads it:
// a 12 point base "xx", 12 points wide in Liberation Serif, under the 24
// points of "yyyyyyyy" at 6 points starts 0, 6 and 12 points into it
// under left, center and right, its letters 18 points apart under
// distribute-letter and 6 points apart 3 points in under
// distribute-space.
//
// # Corpus evidence
//
//   - litho/odt: ruby-align-position sets 東京 under とうきょう at 0, 3
//     and 6 points into it under left, center and right, its ideographs
//     at 0 and 18 under distribute-letter, and at 1.5 and 16.5 under
//     distribute-space.
func TestRuby_Align(t *testing.T) {
	want := map[string][2]float64{"left": {0, 6}, "center": {6, 12}, "right": {12, 18}, "distribute-letter": {0, 18}, "distribute-space": {3, 15}}
	var auto, body strings.Builder
	order := []string{"left", "center", "right", "distribute-letter", "distribute-space"}
	for i, a := range order {
		fmt.Fprintf(&auto, `<style:style style:name="R%d" style:family="ruby"><style:ruby-properties style:ruby-align="%s"/></style:style>`, i, a)
		fmt.Fprintf(&body, `<text:p>ab<text:ruby text:style-name="R%d"><text:ruby-base>xx</text:ruby-base><text:ruby-text>yyyyyyyy</text:ruby-text></text:ruby>cd</text:p>`, i)
	}
	out := convertDoc(t, doc{contentAuto: auto.String(), body: body.String()}.pack(t), office.Options{})
	type glyph struct{ x, y float64 }
	var xs, ys []glyph
	var walk func(frags []typeset.Fragment, dx, dy float64)
	walk = func(frags []typeset.Fragment, dx, dy float64) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				for gi, g := range v.Glyphs {
					at := glyph{v.Origin.X + dx + g.X, v.Origin.Y + dy}
					switch v.GlyphText(gi) {
					case "x":
						xs = append(xs, at)
					case "y":
						ys = append(ys, at)
					}
				}
			case *typeset.Group:
				walk(v.Content, dx+v.Transform.E, dy+v.Transform.F)
			}
		}
	}
	walk(out.Pages[0].Content, 0, 0)
	if len(xs) != 2*len(order) || len(ys) != 8*len(order) {
		t.Fatalf("%d base and %d annotation glyphs, want %d and %d", len(xs), len(ys), 2*len(order), 8*len(order))
	}
	sort.SliceStable(xs, func(i, j int) bool { return xs[i].y < xs[j].y })
	sort.SliceStable(ys, func(i, j int) bool { return ys[i].y < ys[j].y })
	for i, a := range order {
		start := ys[8*i].x
		for _, y := range ys[8*i : 8*i+8] {
			start = min(start, y.x)
		}
		got := [2]float64{xs[2*i].x - start, xs[2*i+1].x - start}
		if got[0] > got[1] {
			got[0], got[1] = got[1], got[0]
		}
		if w := want[a]; !near(got[0], w[0], 0.05) || !near(got[1], w[1], 0.05) {
			t.Errorf("%s: base letters %.2f and %.2f points into the annotation, want %v", a, got[0], got[1], w)
		}
	}
}

// TestRubyAutospace checks the space Writer puts before a ruby: the
// autospace of an ideograph before it, nested or not, from a base that
// starts with a letter or a digit, 0.2 em of the ideograph's size; none
// from a base of ideographs, after a letter, or under
// style:text-autospace none.
func TestRubyAutospace(t *testing.T) {
	txt := func(s string, size float64) *layout.Node {
		return &layout.Node{Kind: layout.Text, Text: s, Style: &css.Style{FontSize: size}}
	}
	span := func(kids ...*layout.Node) *layout.Node {
		return &layout.Node{Kind: layout.Element, Style: &css.Style{}, Children: kids}
	}
	for _, c := range []struct {
		name         string
		before, base []*layout.Node
		off          bool
		want         float64
	}{
		{"letter base", []*layout.Node{txt("ab前", 12)}, []*layout.Node{txt("HTML", 12)}, false, 2.4},
		{"digit base in a span", []*layout.Node{span(txt("前", 20))}, []*layout.Node{span(txt("18", 12))}, false, 4},
		{"ideograph base", []*layout.Node{txt("前", 12)}, []*layout.Node{txt("東京", 12)}, false, 0},
		{"after a letter", []*layout.Node{txt("ab", 12)}, []*layout.Node{txt("HTML", 12)}, false, 0},
		{"after a space", []*layout.Node{txt("前 ", 12)}, []*layout.Node{txt("HTML", 12)}, false, 0},
		{"autospace none", []*layout.Node{txt("前", 12)}, []*layout.Node{txt("HTML", 12)}, true, 0},
		{"first in its paragraph", nil, []*layout.Node{txt("HTML", 12)}, false, 0},
	} {
		if got := rubyAutospace(c.before, c.base, textState{noAutospace: c.off}); !near(got, c.want, 1e-9) {
			t.Errorf("%s: %v points, want %v", c.name, got, c.want)
		}
	}
}

// TestRuby_InterCharacter checks that an annotation of
// loext:ruby-position inter-character stands as an upright column after
// its base: its 6 point characters an em apart on one x, a fifteenth of
// an em into the base's last cell, the text after the ruby moved by the
// line height of the annotation's face, the lines as far apart as plain
// ones; and that a column longer in a line than its base and itself
// moves the base on by none of the difference under left, half under
// center and all of it under right, the text after it staying.
//
// # Corpus evidence
//
//   - probe, odt: ic-horizontal.fodt, through gotenberg/gotenberg:9.15.0,
//     sets あい beside 東京 at 10.5 points 0.4 points short of the base's
//     end, its first baseline 5.3 points above the base's, 6 points
//     apart, の 8.7 points later than without the ruby (Noto Sans CJK's
//     line height at 6 points), the lines 15.2 points apart as plain
//     ones; あいうえおか beside 東京 3.15 points on, の 8.7 points on.
//   - litho/odt: ruby-align-position moves HTML on by 0, 18.75 and 37.45
//     points beside HyperText Markup Language under left, center and
//     right.
func TestRuby_InterCharacter(t *testing.T) {
	var auto string
	for _, a := range []string{"left", "center", "right"} {
		auto += `<style:style style:name="` + a + `" style:family="ruby"><style:ruby-properties style:ruby-position="above" loext:ruby-position="inter-character" style:ruby-align="` + a + `"/></style:style>`
	}
	ruby := func(align, annot string) string {
		return `<text:p>q <text:ruby text:style-name="` + align + `"><text:ruby-base>xx</text:ruby-base><text:ruby-text>` + annot + `</text:ruby-text></text:ruby> yz</text:p>`
	}
	// DejaVu Sans draws the stars upright: the fixture fonts hold no kana.
	long := strings.Repeat("★", 8)
	body := `<text:p>q xx yz</text:p>` + ruby("center", "★☆") + ruby("left", long) + ruby("center", long) + ruby("right", long) + `<text:p>q xx yz</text:p>`
	out := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
	if len(out.Warnings) != 0 {
		t.Errorf("warnings = %+v, want none", out.Warnings)
	}
	type glyph struct{ x, y float64 }
	var xs, ys, stars []glyph
	var walk func(frags []typeset.Fragment, dx, dy float64)
	walk = func(frags []typeset.Fragment, dx, dy float64) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				for gi, g := range v.Glyphs {
					at := glyph{v.Origin.X + dx + g.X, v.Origin.Y + dy}
					switch {
					case v.GlyphText(gi) == "x":
						xs = append(xs, at)
					case v.GlyphText(gi) == "y":
						ys = append(ys, at)
					case v.Size == rubySize:
						stars = append(stars, at)
					}
				}
			case *typeset.Group:
				walk(v.Content, dx+v.Transform.E, dy+v.Transform.F)
			}
		}
	}
	walk(out.Pages[0].Content, 0, 0)
	if len(xs) != 12 || len(ys) != 6 || len(stars) != 2+3*8 {
		t.Fatalf("%d x, %d y and %d annotation glyphs, want 12, 6 and 26", len(xs), len(ys), len(stars))
	}
	sort.SliceStable(xs, func(i, j int) bool { return xs[i].y < xs[j].y })
	sort.SliceStable(ys, func(i, j int) bool { return ys[i].y < ys[j].y })
	sort.SliceStable(stars, func(i, j int) bool { return stars[i].y < stars[j].y })
	step := ys[5].y - ys[4].y
	for i := 1; i < 6; i++ {
		if d := ys[i].y - ys[i-1].y; !near(d, step, 0.05) {
			t.Errorf("line %d %.2f points below the one before, want %.2f as plain lines", i, d, step)
		}
	}
	adv := xs[1].x - xs[0].x
	end := xs[3].x + adv
	a, b := stars[0], stars[1]
	if !near(a.x, end-rubySize/15.0, 0.05) || !near(b.x, a.x, 0.01) || !near(b.y-a.y, rubySize, 0.01) {
		t.Errorf("annotation at %.2f, %.2f and %.2f, %.2f beside a base ending at %.2f, want x %.2f, %v points apart", a.x, a.y, b.x, b.y, end, end-rubySize/15.0, rubySize)
	}
	col := ys[1].x - ys[0].x
	if col <= rubySize {
		t.Errorf("text after the ruby %.2f points later than without it, want the annotation's line height", col)
	}
	var on [3]float64
	for i := range on {
		on[i] = xs[2*(i+2)].x - xs[0].x
		if d := ys[i+2].x - ys[0].x; !near(d, col, 0.01) {
			t.Errorf("text after column %d %.2f points on, want %.2f", i, d, col)
		}
	}
	if !near(on[0], 0, 0.01) || on[1] <= 0 || !near(on[2], 2*on[1], 0.05) {
		t.Errorf("base on by %.2f, %.2f and %.2f under left, center and right, want 0, d and 2d", on[0], on[1], on[2])
	}
}
