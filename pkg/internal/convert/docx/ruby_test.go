package docx

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestRuby_DrawsBaseAndAnnotation locks that a w:ruby in a run draws its
// base in line and its annotation as a ruby annotation over it, aligned
// as w:rubyAlign says, and that the text of both reaches the page.
func TestRuby_DrawsBaseAndAnnotation(t *testing.T) {
	ruby := func(align string) string {
		return `<w:r><w:ruby><w:rubyPr><w:rubyAlign w:val="` + align + `"/><w:hps w:val="10"/><w:hpsRaise w:val="18"/><w:hpsBaseText w:val="20"/></w:rubyPr>` +
			`<w:rt><w:r><w:rPr><w:sz w:val="10"/></w:rPr><w:t>abcdef</w:t></w:r></w:rt>` +
			`<w:rubyBase><w:r><w:t>XY</w:t></w:r></w:rubyBase></w:ruby></w:r>`
	}
	body := `<w:p><w:r><w:t>Before </w:t></w:r>` + ruby("distributeLetter") + `<w:r><w:t> after</w:t></w:r></w:p>`
	b := build(t, body, nil)
	rubies := find(b.root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Ruby })
	if len(rubies) != 1 {
		t.Fatalf("%d rubies, want 1", len(rubies))
	}
	if got := rubies[0].Style.RubyAlign; got != css.RubyDistributeLetter {
		t.Errorf("ruby-align %v, want Word's distributeLetter", got)
	}
	ann := find(rubies[0], func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.RubyText })
	if len(ann) != 1 || textOf(ann[0]) != "abcdef" {
		t.Fatalf("annotation %v, want one holding abcdef", ann)
	}
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	// ISO 32005, Table 5: a Ruby holds RB, RT and RP alone.
	var walk func(e *typeset.StructElem, depth int)
	found := false
	walk = func(e *typeset.StructElem, depth int) {
		if e == nil || depth > 64 {
			return
		}
		if e.Role == "Ruby" {
			found = true
			for _, k := range e.Kids {
				if k.Role != "RB" && k.Role != "RT" && k.Role != "RP" {
					t.Errorf("a Ruby holds a %s", k.Role)
				}
			}
		}
		for _, k := range e.Kids {
			walk(k, depth+1)
		}
	}
	walk(doc.Structure, 0)
	if !found {
		t.Error("no Ruby structure element")
	}
	text := docText(doc)
	for _, want := range []string{"Before", "XY", "abcdef", "after"} {
		if !strings.Contains(text, want) {
			t.Errorf("page text %q lacks %q", text, want)
		}
	}
}

// TestRuby_TextTakesHps locks that the runs of ruby text take the size
// w:hps states, whatever their own w:sz says, and that the base keeps its
// runs' size.
func TestRuby_TextTakesHps(t *testing.T) {
	body := `<w:p><w:r><w:ruby><w:rubyPr><w:hps w:val="10"/><w:hpsRaise w:val="18"/><w:hpsBaseText w:val="24"/></w:rubyPr>` +
		`<w:rt><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>ab</w:t></w:r></w:rt>` +
		`<w:rubyBase><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>XY</w:t></w:r></w:rubyBase></w:ruby></w:r>` +
		`<w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>after</w:t></w:r></w:p>`
	b := build(t, body, nil)
	sizes := map[string]float64{}
	for _, n := range find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text }) {
		sizes[n.Text] = n.Style.FontSize
	}
	for text, want := range map[string]float64{"ab": 5, "XY": 12, "after": 12} {
		if got := sizes[text]; got != want {
			t.Errorf("%q at %v points, want %v", text, got, want)
		}
	}
}

// TestRuby_RaisesTextByHpsRaise locks Word's placement of ruby text: its
// baseline w:hpsRaise above its base's, and the line holding it as high
// as a run raised so far: a guide raised 5 points more puts its line's
// baseline 5 points lower below the line before, and on double spaced
// lines the line after 10 points lower, the guide's room doubled with
// the line's.
func TestRuby_RaisesTextByHpsRaise(t *testing.T) {
	rpr := func(hps int) string {
		return `<w:rPr><w:rFonts w:ascii="Test Sans" w:hAnsi="Test Sans" w:eastAsia="Test Sans"/><w:sz w:val="` + strconv.Itoa(hps) + `"/></w:rPr>`
	}
	para := func(content string) string {
		return `<w:p><w:pPr><w:spacing w:after="0" w:line="480" w:lineRule="auto"/>` + rpr(20) + `</w:pPr>` + content + `</w:p>`
	}
	placed := func(raise int) map[string]float64 {
		body := para(`<w:r>`+rpr(20)+`<w:t>ab</w:t></w:r>`) +
			para(`<w:r><w:ruby><w:rubyPr><w:rubyAlign w:val="center"/><w:hps w:val="10"/><w:hpsRaise w:val="`+strconv.Itoa(raise)+`"/><w:hpsBaseText w:val="20"/></w:rubyPr>`+
				`<w:rt><w:r>`+rpr(10)+`<w:t>xy</w:t></w:r></w:rt>`+
				`<w:rubyBase><w:r>`+rpr(20)+`<w:t>XY</w:t></w:r></w:rubyBase></w:ruby></w:r>`) +
			para(`<w:r>`+rpr(20)+`<w:t>cd</w:t></w:r>`)
		doc := convertBytes(t, docx(t, body, nil), office.Options{})
		y := map[string]float64{}
		for _, pt := range placedTexts(doc.Pages[0].Content, 0) {
			y[glyphText(pt.text)] = pt.y
		}
		for _, s := range []string{"ab", "XY", "xy", "cd"} {
			if _, ok := y[s]; !ok {
				t.Fatalf("no run reads %q in %v", s, y)
			}
		}
		return y
	}
	low, high := placed(20), placed(30)
	for _, c := range []struct {
		y    map[string]float64
		want float64
	}{{low, 10}, {high, 15}} {
		if got := c.y["XY"] - c.y["xy"]; math.Abs(got-c.want) > 0.01 {
			t.Errorf("ruby text %.2f points above its base, want %g", got, c.want)
		}
	}
	if got := (high["XY"] - high["ab"]) - (low["XY"] - low["ab"]); math.Abs(got-5) > 0.06 {
		t.Errorf("raising the ruby text 5 points more lowers its line by %.2f points, want 5", got)
	}
	if got := (high["cd"] - high["ab"]) - (low["cd"] - low["ab"]); math.Abs(got-10) > 0.06 {
		t.Errorf("raising the ruby text 5 points more lowers the next line by %.2f points, want 10", got)
	}
}

// TestRuby_RaiseInWholePoints locks the raise of Word's ruby text: its
// w:hpsRaise in whole points, an odd half-point dropped, 0 on the base's
// baseline, and without w:hpsRaise 2 half-points below w:hpsBaseText, or
// below the base's size when that is missing too.
func TestRuby_RaiseInWholePoints(t *testing.T) {
	for _, c := range []struct {
		pr   string
		want float32
	}{
		{`<w:hpsRaise w:val="19"/><w:hpsBaseText w:val="21"/>`, 9},
		{`<w:hpsRaise w:val="30"/>`, 15},
		{`<w:hpsRaise w:val="0"/>`, 0},
		{`<w:hpsBaseText w:val="21"/>`, 9},
		{`<w:hpsBaseText w:val="30"/>`, 14},
		{``, 11},
	} {
		body := `<w:p><w:r><w:ruby><w:rubyPr><w:hps w:val="10"/>` + c.pr + `</w:rubyPr>` +
			`<w:rt><w:r><w:t>ab</w:t></w:r></w:rt>` +
			`<w:rubyBase><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>XY</w:t></w:r></w:rubyBase></w:ruby></w:r></w:p>`
		rubies := find(build(t, body, nil).root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Ruby })
		if len(rubies) != 1 {
			t.Fatalf("%s: %d ruby containers, want 1", c.pr, len(rubies))
		}
		if st := rubies[0].Style; !st.RubyRaised || st.RubyRaise != c.want {
			t.Errorf("%s: raised %v by %v points, want true and %v", c.pr, st.RubyRaised, st.RubyRaise, c.want)
		}
	}
}

// TestRuby_TextDropsLetterSpacing locks that the runs of Word's ruby text
// print without the letter spacing they state, as Word prints them.
func TestRuby_TextDropsLetterSpacing(t *testing.T) {
	body := `<w:p><w:r><w:ruby><w:rubyPr><w:hps w:val="10"/><w:hpsRaise w:val="18"/></w:rubyPr>` +
		`<w:rt><w:r><w:rPr><w:spacing w:val="60"/></w:rPr><w:t>ab</w:t></w:r></w:rt>` +
		`<w:rubyBase><w:r><w:rPr><w:spacing w:val="60"/></w:rPr><w:t>XY</w:t></w:r></w:rubyBase></w:ruby></w:r></w:p>`
	spacing := map[string]css.Dimension{}
	for _, n := range find(build(t, body, nil).root, func(n *layout.Node) bool { return n.Kind == layout.Text }) {
		spacing[n.Text] = n.Style.LetterSpacing
	}
	if got := spacing["ab"]; got.Value != 0 {
		t.Errorf("ruby text spaced %v, want none", got)
	}
	if got := spacing["XY"]; got.Value != 3 {
		t.Errorf("ruby base spaced %v, want its 3 points", got)
	}
}

// TestTwoLines_BuildsRubyOfHalves locks Word's two lines in one
// (eastAsianLayout combine): the run's text cut in two, the longer half
// first, both at half the run's size, the first as the annotation over
// the second, lowered by twoLinesDrop and raised by half the size more,
// from the start, between the brackets combineBrackets names
// at the run's own size, the run's text in its order its actual text; a
// run of no combine stays plain.
func TestTwoLines_BuildsRubyOfHalves(t *testing.T) {
	body := `<w:p><w:r><w:rPr><w:sz w:val="22"/><w:eastAsianLayout w:id="1" w:combine="1" w:combineBrackets="round"/></w:rPr><w:t>二行で一行</w:t></w:r>` +
		`<w:r><w:rPr><w:sz w:val="22"/></w:rPr><w:t>plain</w:t></w:r></w:p>`
	b := build(t, body, nil)
	rubies := find(b.root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Ruby })
	if len(rubies) != 1 {
		t.Fatalf("%d rubies, want 1", len(rubies))
	}
	rs := rubies[0].Style
	if rs.RubyAlign != css.RubyStart || !rs.RubyRaised || math.Abs(float64(rs.RubyRaise)-7) > 1e-6 {
		t.Errorf("ruby align %v raised %v by %v, want from the start, raised 7", rs.RubyAlign, rs.RubyRaised, rs.RubyRaise)
	}
	if v := rs.VerticalAlign; v.Kind != css.AlignLength || math.Abs(v.Length.Value+1.5) > 1e-6 {
		t.Errorf("ruby lowered by %v, want 1.5", v)
	}
	ann := find(rubies[0], func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.RubyText })
	if len(ann) != 1 || textOf(ann[0]) != "二行で" || textOf(rubies[0]) != "一行二行で" {
		t.Fatalf("ruby %q, annotation %v, want 一行 under 二行で", textOf(rubies[0]), ann)
	}
	if spans := find(b.root, func(n *layout.Node) bool { return n.ActualText != "" }); len(spans) != 1 || spans[0].ActualText != "(二行で一行)" {
		t.Errorf("actual text %v, want (二行で一行) once", spans)
	}
	sizes := map[string]float64{}
	for _, n := range find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text }) {
		sizes[n.Text] = n.Style.FontSize
		if n.Style.TextCombineUpright != css.CombineNone {
			t.Errorf("%q combined upright", n.Text)
		}
	}
	for text, want := range map[string]float64{"二行で": 5.5, "一行": 5.5, "(": 11, ")": 11, "plain": 11} {
		if got := sizes[text]; got != want {
			t.Errorf("%q at %v points, want %v", text, got, want)
		}
	}
}

// TestTwoLinesDrop locks where Word sets the baselines of two lines in one
// at the sizes combine-sizes printed: the first half the size above the
// line's, the second the face's descent below it, to the nearest half
// point.
func TestTwoLinesDrop(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ size, drop float64 }{{9, 1.5}, {11, 1.5}, {14, 2}, {20, 3}, {10.5, 1.5}} {
		if got := twoLinesDrop(tc.size); got != tc.drop {
			t.Errorf("at %v points: second line %v below, want %v", tc.size, got, tc.drop)
		}
	}
	body := `<w:p><w:r><w:rPr><w:sz w:val="40"/><w:eastAsianLayout w:id="1" w:combine="1"/></w:rPr><w:t>一二三四</w:t></w:r></w:p>`
	rubies := find(build(t, body, nil).root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Ruby })
	if len(rubies) != 1 {
		t.Fatalf("%d rubies, want 1", len(rubies))
	}
	if rs := rubies[0].Style; rs.RubyRaise != 13 || rs.VerticalAlign.Length.Value != -3 {
		t.Errorf("at 20 points raised %v, lowered %v, want 13 and 3", rs.RubyRaise, rs.VerticalAlign.Length.Value)
	}
}

// TestTwoLines_Brackets locks the brackets Word sets around two lines in
// one: each combineBrackets value's pair, angle included, in the run's
// East Asian face before its Latin one, and none for none or no value.
func TestTwoLines_Brackets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ attr, open, close string }{
		{` w:combineBrackets="round"`, "(", ")"},
		{` w:combineBrackets="square"`, "[", "]"},
		{` w:combineBrackets="angle"`, "<", ">"},
		{` w:combineBrackets="curly"`, "{", "}"},
		{` w:combineBrackets="none"`, "", ""},
		{``, "", ""},
	} {
		body := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="MS Mincho"/><w:eastAsianLayout w:id="1" w:combine="1"` + tc.attr + `/></w:rPr><w:t>二行合一</w:t></w:r></w:p>`
		root := build(t, body, nil).root
		var marks []*layout.Node
		for _, n := range find(root, func(n *layout.Node) bool { return n.Kind == layout.Text }) {
			if strings.ContainsAny(n.Text, "()[]<>{}") {
				marks = append(marks, n)
			}
		}
		if tc.open == "" {
			if len(marks) != 0 {
				t.Errorf("%q: brackets %v, want none", tc.attr, marks)
			}
			continue
		}
		if len(marks) != 2 || marks[0].Text != tc.open || marks[1].Text != tc.close {
			t.Fatalf("%q: brackets %v, want %s and %s", tc.attr, marks, tc.open, tc.close)
		}
		if f := marks[0].Style.FontFamilies; len(f) == 0 || f[0] != "MS Mincho" {
			t.Errorf("%q: brackets in %v, want MS Mincho first", tc.attr, f)
		}
	}
}

// TestTwoLines_AcrossRuns locks two lines in one over runs that share one
// eastAsianLayout id: one block, cut over the whole text, each piece in
// its own run's style, one pair of brackets; a run of another id stays a
// block of its own.
func TestTwoLines_AcrossRuns(t *testing.T) {
	t.Parallel()
	layout1 := `<w:eastAsianLayout w:id="7" w:combine="1" w:combineBrackets="round"/>`
	body := `<w:p><w:r><w:rPr>` + layout1 + `</w:rPr><w:t>二行</w:t></w:r>` +
		`<w:r><w:rPr><w:b/>` + layout1 + `</w:rPr><w:t>合一文</w:t></w:r>` +
		`<w:r><w:rPr><w:eastAsianLayout w:id="8" w:combine="1"/></w:rPr><w:t>甲乙</w:t></w:r></w:p>`
	root := build(t, body, nil).root
	rubies := find(root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Ruby })
	if len(rubies) != 2 {
		t.Fatalf("%d rubies, want 2", len(rubies))
	}
	ann := find(rubies[0], func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.RubyText })
	if len(ann) != 1 || textOf(ann[0]) != "二行合" || textOf(rubies[0]) != "一文二行合" {
		t.Fatalf("ruby %q, want 一文 under 二行合", textOf(rubies[0]))
	}
	bold := map[string]bool{}
	for _, n := range find(rubies[0], func(n *layout.Node) bool { return n.Kind == layout.Text }) {
		bold[n.Text] = n.Style.FontWeight >= 700
	}
	if bold["二行"] || !bold["合"] || !bold["一文"] {
		t.Errorf("weights %v, want 合 and 一文 bold, 二行 not", bold)
	}
	if spans := find(root, func(n *layout.Node) bool { return n.ActualText != "" }); len(spans) != 2 || spans[0].ActualText != "(二行合一文)" || spans[1].ActualText != "甲乙" {
		t.Errorf("actual texts %v, want (二行合一文) and 甲乙", spans)
	}
	brackets := find(root, func(n *layout.Node) bool { return n.Kind == layout.Text && strings.ContainsAny(n.Text, "()") })
	if len(brackets) != 2 {
		t.Errorf("%d brackets, want one pair", len(brackets))
	}
}

// TestRuby_RightVertical locks Word's rightVertical phonetic guide in
// horizontal text: each base character condensed by a fifth of the
// guide's size in whole half-points, the guide an upright column of
// characters an em apart that quarter point less after the base, the
// text after the ruby as far after the column, a tone mark beside the
// letter before it, the line no taller for a column shorter than it,
// taller by the rest of a longer one, and a proportional spacing scaling
// the column's line with the column.
//
// # Corpus evidence
//
//   - probe, docx: rv-horizontal.docx, printed by Word for the web
//     (compatibility mode 15): 東京 of 10.5 points under あい of 5 points
//     step 9.5 points, the column 0.75 points after them and の 0.75
//     points after the column, the lines 13.5 and 13.75 points apart as
//     plain ones; under あいうえおか the line after it 12 points lower.
func TestRuby_RightVertical(t *testing.T) {
	rpr := func(hps int) string {
		return `<w:rPr><w:rFonts w:ascii="Test Sans" w:hAnsi="Test Sans" w:eastAsia="Test Sans"/><w:sz w:val="` + strconv.Itoa(hps) + `"/></w:rPr>`
	}
	line := "240"
	para := func(content string) string {
		return `<w:p><w:pPr><w:spacing w:after="0" w:line="` + line + `" w:lineRule="auto"/>` + rpr(40) + `</w:pPr>` + content + `</w:p>`
	}
	ruby := func(guide string) string {
		return para(`<w:r>` + rpr(40) + `<w:t>P</w:t></w:r><w:r><w:ruby><w:rubyPr><w:rubyAlign w:val="rightVertical"/><w:hps w:val="10"/><w:hpsRaise w:val="38"/><w:hpsBaseText w:val="40"/></w:rubyPr>` +
			`<w:rt><w:r>` + rpr(10) + `<w:t>` + guide + `</w:t></w:r></w:rt>` +
			`<w:rubyBase><w:r>` + rpr(40) + `<w:t>XYZ</w:t></w:r></w:rubyBase></w:ruby></w:r><w:r>` + rpr(40) + `<w:t>Q</w:t></w:r>`)
	}
	plain := para(`<w:r>` + rpr(40) + `<w:t>PXYZQ</w:t></w:r>`)
	type glyph struct{ x, y float64 }
	place := func(body string) map[string][]glyph {
		doc := convertBytes(t, docx(t, body, nil), office.Options{})
		at := map[string][]glyph{}
		var walk func(frags []typeset.Fragment, dx, dy float64)
		walk = func(frags []typeset.Fragment, dx, dy float64) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					for gi, g := range v.Glyphs {
						at[v.GlyphText(gi)] = append(at[v.GlyphText(gi)], glyph{v.Origin.X + dx + g.X, v.Origin.Y + dy})
					}
				case *typeset.Group:
					walk(v.Content, dx+v.Transform.E, dy+v.Transform.F)
				}
			}
		}
		walk(doc.Pages[0].Content, 0, 0)
		return at
	}
	short := place(plain + ruby("あい") + plain)
	long := place(plain + ruby("あいうえおか") + plain)
	if len(short["X"]) != 3 || len(short["あ"]) != 1 || len(long["か"]) != 1 {
		t.Fatalf("glyphs %v", short)
	}
	x, y, z, q, p := short["X"][1], short["Y"][1], short["Z"][1], short["Q"][1], short["P"][1]
	if !within(y.x-x.x, 9, 0.01) || !within(z.x-y.x, 9, 0.01) {
		t.Errorf("base steps %.2f and %.2f, want 9: 10 less a fifth of the 5 point guide", y.x-x.x, z.x-y.x)
	}
	a, b := short["あ"][0], short["い"][0]
	if col := z.x + 9 + 0.75; !within(a.x, col, 0.01) || !within(b.x, a.x, 0.01) || !within(b.y-a.y, 5, 0.01) {
		t.Errorf("guide at %.2f, %.2f and %.2f, %.2f, want x %.2f, 5 points apart", a.x, a.y, b.x, b.y, col)
	}
	if want := a.x + 5 + 0.75; !within(q.x, want, 0.01) {
		t.Errorf("text after the ruby at %.2f, want %.2f", q.x, want)
	}
	if a.y >= x.y || b.y <= a.y {
		t.Errorf("guide baselines %.2f and %.2f beside a base on %.2f", a.y, b.y, x.y)
	}
	step := short["P"][2].y - short["P"][1].y
	if plainStep := p.y - short["P"][0].y; !within(step, plainStep, 0.06) {
		t.Errorf("the line after a two-character column %.2f points lower, want %.2f as plain lines", step, plainStep)
	}
	// A tone mark takes no cell: the column stands as without it, the
	// mark beside its last letter.
	toned := place(plain + ruby("あいˊ") + plain)
	if a2, b2, m := toned["あ"][0], toned["い"][0], toned["ˊ"]; len(m) != 1 || !within(a2.y, a.y, 0.01) || !within(b2.y, b.y, 0.01) ||
		!within(m[0].x, b.x+3, 0.01) || !within(m[0].y, b.y-float64(5*2)/3, 0.01) {
		t.Errorf("toned guide at %v, %v and %v, want the column of あい and the mark 3 points right of い and 3.33 above it", a2, b2, m)
	}
	grown := long["P"][2].y - long["P"][1].y
	if grown <= step+0.01 {
		t.Errorf("the line after a six-character column %.2f points lower, want more than %.2f", grown, step)
	}
	// Double spacing doubles the column's line, the column included.
	line = "480"
	double := place(plain + ruby("あいうえおか") + plain)
	if got := (double["P"][2].y - double["P"][1].y) - grown; !within(got, 30, 0.06) {
		t.Errorf("double spacing lowers the line after a 30-point column %.2f points more, want 30", got)
	}
}

// within reports a within tol of b.
func within(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// TestRuby_RightVerticalInVerticalText locks Word's rightVertical ruby in
// vertical text: in a tbRl section it stands over its base, the base
// keeping its spacing, and in a tbRl table cell of a horizontal section,
// whose lines are horizontal ones turned, it stays beside its condensed
// base.
func TestRuby_RightVerticalInVerticalText(t *testing.T) {
	ruby := `<w:p><w:r><w:ruby><w:rubyPr><w:rubyAlign w:val="rightVertical"/><w:hps w:val="10"/><w:hpsRaise w:val="19"/><w:hpsBaseText w:val="21"/></w:rubyPr>` +
		`<w:rt><w:r><w:rPr><w:sz w:val="10"/></w:rPr><w:t>ab</w:t></w:r></w:rt>` +
		`<w:rubyBase><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>XY</w:t></w:r></w:rubyBase></w:ruby></w:r></w:p>`
	cell := `<w:tbl><w:tblGrid><w:gridCol w:w="4000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:tcW w:w="4000" w:type="dxa"/><w:textDirection w:val="tbRl"/></w:tcPr>` + ruby + `</w:tc></w:tr></w:tbl><w:p/>`
	for _, c := range []struct {
		name, body string
		want       css.RubyPosition
		spacing    float64
	}{
		{"tbRl section", ruby + `<w:sectPr><w:textDirection w:val="tbRl"/></w:sectPr>`, css.RubyOver, 0},
		{"tbRl cell", cell, css.RubyInterCharacter, -1},
	} {
		b := build(t, c.body, nil)
		b.d.sectionModes(b.root, b.secs)
		b.d.uprightRubies(b.root)
		rubies := find(b.root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Ruby })
		if len(rubies) != 1 {
			t.Fatalf("%s: %d rubies, want 1", c.name, len(rubies))
		}
		if got := rubies[0].Style.RubyPosition; got != c.want {
			t.Errorf("%s: ruby-position %v, want %v", c.name, got, c.want)
		}
		for _, n := range find(rubies[0], func(n *layout.Node) bool { return n.Kind == layout.Text }) {
			want := c.spacing
			if n.Text == "ab" {
				want = 0
			}
			if got := n.Style.LetterSpacing.Value; got != want {
				t.Errorf("%s: %q spaced %v, want %v", c.name, n.Text, got, want)
			}
		}
	}
}
