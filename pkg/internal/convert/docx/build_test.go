package docx

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestTrailingLineBreak gives the mark of a paragraph that ends with a
// text wrapping break a line of its own, as Word prints it, and leaves a
// break inside the text as it is.
func TestTrailingLineBreak(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
		want int
	}{
		{"trailing", `<w:p><w:r><w:t>a</w:t><w:br/></w:r></w:p>`, 2},
		{"alone", `<w:p><w:r><w:br/></w:r></w:p>`, 2},
		{"inside", `<w:p><w:r><w:t>a</w:t><w:br/><w:t>b</w:t></w:r></w:p>`, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := build(t, tt.body, nil)
			ps := role(b.root, "P")
			if len(ps) != 1 {
				t.Fatalf("paragraphs %d, want 1", len(ps))
			}
			if got := countBreaks(ps[0]); got != tt.want {
				t.Errorf("line breaks %d, want %d", got, tt.want)
			}
		})
	}
}

// countBreaks counts the line breaks under n.
func countBreaks(n *layout.Node) int {
	c := 0
	if n.Kind == layout.LineBreak {
		c++
	}
	for _, k := range n.Children {
		c += countBreaks(k)
	}
	return c
}

// TestBuild_TextEdgeSpaces locks the white space at the edges of a w:t:
// dropped unless the element keeps it with xml:space "preserve", as Word
// reads it (see [wordText]).
func TestBuild_TextEdgeSpaces(t *testing.T) {
	b := build(t, `<w:p><w:r><w:t>SDT </w:t></w:r><w:r><w:t> Run</w:t></w:r>`+
		`<w:r><w:t xml:space="preserve"> kept </w:t></w:r><w:r><w:t>end</w:t></w:r></w:p>`, nil)
	if got, want := textOf(b.root), "SDTRun kept end"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
}

// TestBuild_TextLineEnds locks a line end inside a w:t: a space on the
// line, not a break, as Word reads it (see [wordText]).
func TestBuild_TextLineEnds(t *testing.T) {
	b := build(t, "<w:p><w:r><w:t xml:space=\"preserve\">One.\r\nTwo.\nThree.</w:t></w:r></w:p>", nil)
	if got, want := textOf(b.root), "One. Two. Three."; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
	if n := countBreaks(b.root); n != 0 {
		t.Errorf("%d breaks, want none", n)
	}
}

// TestBuild_RunBorder draws a run's border around its text on every side,
// its space between them, and none for a run without one or the paragraph
// whose mark has one.
func TestBuild_RunBorder(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:pPr><w:rPr><w:bdr w:val="single" w:sz="8" w:space="2"/></w:rPr></w:pPr>` +
		`<w:r><w:rPr><w:bdr w:val="single" w:sz="8" w:space="2"/></w:rPr><w:t>boxed</w:t></w:r><w:r><w:t>plain</w:t></w:r></w:p>`
	b := build(t, body, nil)
	runs := find(b.root, func(n *layout.Node) bool {
		return n.Kind == layout.Element && n.Role == "" && len(n.Children) > 0 && n.Children[0].Kind == layout.Text
	})
	if len(runs) != 2 {
		t.Fatalf("%d runs, want 2", len(runs))
	}
	for _, r := range runs {
		boxed := textOf(r) == "boxed"
		for side := range r.Style.Border {
			if got := r.Style.Border[side].Width == 1 && r.Style.Padding[side] == css.Pts(2); got != boxed {
				t.Errorf("%q side %d: border %v padding %v", textOf(r), side, r.Style.Border[side], r.Style.Padding[side])
			}
		}
	}
	if p := role(b.root, "P")[0]; p.Style.Border[css.Top].Width != 0 {
		t.Errorf("the paragraph took its mark's border")
	}
}

// TestBlocks_StrayBreaks locks the breaks written outside a run: each
// opens the paragraph after it, between paragraphs, at a cell's start or
// among a paragraph's runs.
func TestBlocks_StrayBreaks(t *testing.T) {
	t.Parallel()
	breaks := func(n *layout.Node) int {
		return len(find(n, func(k *layout.Node) bool { return k.Kind == layout.LineBreak }))
	}
	b := build(t, `<w:p><w:r><w:t>a</w:t></w:r></w:p><w:br w:type="textWrapping"/>`+
		`<w:tbl><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid><w:tr><w:tc><w:br/><w:br/><w:p><w:br/><w:r><w:t>b</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`, nil)
	if got := breaks(role(b.root, "TD")[0]); got != 4 {
		t.Errorf("the cell's paragraph opens with %d breaks, want 4", got)
	}
	// A page break before an empty paragraph leaves its line on the first
	// page: the next paragraph starts the new one.
	b = build(t, `<w:p><w:r><w:t>a</w:t></w:r></w:p><w:br w:type="page"/><w:p/><w:p><w:r><w:t>c</w:t></w:r></w:p>`, nil)
	ps := role(b.root, "P")
	if len(ps) != 3 || ps[1].Style.BreakBefore == css.Page || ps[2].Style.BreakBefore != css.Page {
		t.Errorf("%d paragraphs, the empty one breaking %v, the next %v", len(ps), ps[1].Style.BreakBefore, ps[2].Style.BreakBefore)
	}
	b = build(t, `<w:p><w:r><w:t>a</w:t></w:r></w:p><w:br w:type="page"/><w:p><w:r><w:t>c</w:t></w:r></w:p>`, nil)
	if ps := role(b.root, "P"); len(ps) != 2 || ps[1].Style.BreakBefore != css.Page || breaks(ps[1]) != 0 {
		t.Errorf("a page break before a paragraph of text: %d paragraphs", len(ps))
	}
}

// TestRunPieces_OnePieceSharesItsString holds the text of a run of one
// piece: the string the part's tree holds, not a copy, so a document of
// long runs holds its text once; a run of several pieces joins them.
func TestRunPieces_OnePieceSharesItsString(t *testing.T) {
	text := strings.Repeat("word ", 1000)
	var b runPieces
	b.add(text)
	if got := b.String(); unsafe.StringData(got) != unsafe.StringData(text) {
		t.Error("one piece was copied")
	}
	b.addByte('\t')
	b.add("x")
	b.addRune('‑')
	if got, want := b.String(), text+"\tx‑"; got != want || b.Len() != len(want) {
		t.Errorf("pieces joined into %d bytes, want %d", len(got), len(want))
	}
	b.Reset()
	if b.Len() != 0 || b.String() != "" {
		t.Errorf("reset holds %q", b.String())
	}
}

// TestParagraph_TextAlignment reads a paragraph's textAlignment (17.3.1.39)
// into css.Office.RunAlign, from its style too: top, center and bottom
// as they say, auto and baseline on the baseline.
func TestParagraph_TextAlignment(t *testing.T) {
	t.Parallel()
	styles := stylesPart(`<w:style w:type="paragraph" w:styleId="Top"><w:pPr><w:textAlignment w:val="top"/></w:pPr></w:style>`)
	para := func(ppr string) string { return `<w:p><w:pPr>` + ppr + `</w:pPr><w:r><w:t>x</w:t></w:r></w:p>` }
	body := para(`<w:textAlignment w:val="top"/>`) + para(`<w:textAlignment w:val="center"/>`) + para(`<w:textAlignment w:val="bottom"/>`) +
		para(`<w:textAlignment w:val="auto"/>`) + para(`<w:pStyle w:val="Top"/>`) + para(`<w:pStyle w:val="Top"/><w:textAlignment w:val="baseline"/>`)
	b := build(t, body, map[string]string{"word/styles.xml": styles})
	want := []css.RunAlign{css.RunAlignTop, css.RunAlignCenter, css.RunAlignBottom, css.RunAlignBaseline, css.RunAlignTop, css.RunAlignBaseline}
	ps := role(b.root, "P")
	if len(ps) != len(want) {
		t.Fatalf("%d paragraphs", len(ps))
	}
	for i, p := range ps {
		if p.Style.RunAlign != want[i] {
			t.Errorf("paragraph %d: %v, want %v", i, p.Style.RunAlign, want[i])
		}
	}
}

// TestRun_FontSlots sets each character of a run in the typeface of its
// w:rFonts slot (17.3.2.26): the ideograph in the East Asian one, the
// General Punctuation in the high ANSI one, or the East Asian one under
// hint eastAsia, the spaces and Basic Latin in the ASCII one. A run whose
// slots name one face keeps its text whole.
func TestRun_FontSlots(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		fonts string
		// want is the run's text nodes, each its text and first face.
		want []string
	}{
		{`w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="SimSun" w:hint="eastAsia"`, []string{"a ", "Calibri", "“引”…", "SimSun", " b", "Calibri"}},
		{`w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="SimSun"`, []string{"a “", "Calibri", "引", "SimSun", "”… b", "Calibri"}},
		{`w:ascii="Calibri" w:hAnsi="Georgia" w:eastAsia="SimSun"`, []string{"a ", "Calibri", "“", "Georgia", "引", "SimSun", "”…", "Georgia", " b", "Calibri"}},
		{`w:ascii="SimSun" w:hAnsi="SimSun" w:eastAsia="SimSun" w:hint="eastAsia"`, []string{"a “引”… b", "SimSun"}},
		{`w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="Times New Roman"`, []string{"a “引”… b", "Calibri"}},
	} {
		b := build(t, `<w:p><w:r><w:rPr><w:rFonts `+tc.fonts+`/></w:rPr><w:t xml:space="preserve">a “引”… b</w:t></w:r></w:p>`, nil)
		var got []string
		for _, n := range find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text }) {
			got = append(got, n.Text, n.Style.FontFamilies[0])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.fonts, got, tc.want)
		}
	}
}

// TestSpacing_AddedUnderHTMLSpacingOff adds the space after a paragraph
// and the space before the next in a document that sets
// doNotUseHTMLParagraphAutoSpacing, and spaces them by the larger
// otherwise; across a page break nothing is added.
func TestSpacing_AddedUnderHTMLSpacingOff(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:pPr><w:spacing w:after="120"/></w:pPr><w:r><w:t>a</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:spacing w:before="160" w:after="120"/></w:pPr><w:r><w:t>b</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pageBreakBefore/><w:spacing w:before="160"/></w:pPr><w:r><w:t>c</w:t></w:r></w:p>`
	settings := `<w:settings ` + nsDecl + `><w:compat><w:doNotUseHTMLParagraphAutoSpacing/></w:compat></w:settings>`
	for _, c := range []struct {
		extra  map[string]string
		before float64
	}{{nil, 8}, {map[string]string{"word/settings.xml": settings}, 14}} {
		ps := role(build(t, body, c.extra).root, "P")
		if len(ps) != 3 {
			t.Fatalf("%d paragraphs", len(ps))
		}
		if got := ps[1].Style.Margin[css.Top].Value; got != c.before || ps[0].Style.Margin[css.Bottom].Value != 6 {
			t.Errorf("settings %v: the second paragraph's space before is %v, want %v", c.extra != nil, got, c.before)
		}
		// A page break parts the paragraphs: nothing is added.
		if got := ps[2].Style.Margin[css.Top].Value; got != 8 {
			t.Errorf("settings %v: the paragraph after a page break has %v before, want its own 8", c.extra != nil, got)
		}
	}
}

// TestSpacing_NoAutomaticSpacingUnderHTMLSpacingOff drops automatic
// spacing in a document that sets doNotUseHTMLParagraphAutoSpacing:
// paragraphs stating none before and after with automatic spacing keep
// none.
func TestSpacing_NoAutomaticSpacingUnderHTMLSpacingOff(t *testing.T) {
	t.Parallel()
	auto := `<w:p><w:pPr><w:spacing w:before="0" w:beforeAutospacing="1" w:after="0" w:afterAutospacing="1"/></w:pPr><w:r><w:t>a</w:t></w:r></w:p>`
	body := `<w:p><w:pPr><w:spacing w:after="0"/></w:pPr><w:r><w:t>x</w:t></w:r></w:p>` + auto + auto
	settings := `<w:settings ` + nsDecl + `><w:compat><w:doNotUseHTMLParagraphAutoSpacing/></w:compat></w:settings>`
	for _, c := range []struct {
		extra map[string]string
		space float64
	}{{nil, 14}, {map[string]string{"word/settings.xml": settings}, 0}} {
		ps := role(build(t, body, c.extra).root, "P")
		if len(ps) != 3 {
			t.Fatalf("%d paragraphs", len(ps))
		}
		for i, p := range ps[1:] {
			if b, a := p.Style.Margin[css.Top].Value, p.Style.Margin[css.Bottom].Value; b != c.space || a != c.space {
				t.Errorf("settings %v: paragraph %d spaced %v before and %v after, want %v", c.extra != nil, i+1, b, a, c.space)
			}
		}
	}
}

// TestTabs_PastTheMarginBeforeMode15 takes a tab to its stop past the
// right indent in a document of a mode before 15, the text after it on
// the same line; from mode 15 the text after a right or centred stop
// there ends at the right indent, on the tab's line.
func TestTabs_PastTheMarginBeforeMode15(t *testing.T) {
	t.Parallel()
	para := func(align, text string) string {
		return `<w:p><w:pPr><w:tabs><w:tab w:val="` + align + `" w:pos="10500"/></w:tabs></w:pPr><w:r><w:t>` + text + `</w:t><w:tab/><w:t>` + align + `</w:t></w:r></w:p>`
	}
	body := para("right", "one") + para("center", "two")
	mode15 := map[string]string{"word/settings.xml": `<w:settings ` + nsDecl + `><w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat></w:settings>`}
	for _, c := range []struct {
		extra map[string]string
		over  bool
	}{{nil, true}, {mode15, false}} {
		ps := role(build(t, body, c.extra).root, "P")
		if len(ps) != 2 || ps[0].Style.TabOverMargin != c.over {
			t.Errorf("mode 15 %v: TabOverMargin is not %v", c.extra != nil, c.over)
		}
		doc := convertBytes(t, docx(t, body, c.extra), office.Options{})
		runs := map[string]*typeset.Text{}
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					runs[glyphText(v)] = v
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		walk(doc.Pages[0].Content)
		for _, pair := range [][2]string{{"one", "right"}, {"two", "center"}} {
			a, b := runs[pair[0]], runs[pair[1]]
			if a == nil || b == nil || a.Origin.Y != b.Origin.Y {
				t.Errorf("mode 15 %v: the text after the %s tab past the margin left its line", c.extra != nil, pair[1])
				continue
			}
			// The line ends at 468 points, the stop lies at 525; the
			// test face sets each letter one advance on.
			n := len(b.Glyphs)
			if n < 2 {
				t.Fatalf("%d glyphs", n)
			}
			adv := b.Glyphs[1].X - b.Glyphs[0].X
			end, want := b.Origin.X+b.Glyphs[n-1].X+adv, 468.0
			if c.over {
				want = 525
			}
			if pair[1] == "center" && c.over {
				end -= float64(n) * adv / 2
			}
			if math.Abs(end-want) > 0.01 {
				t.Errorf("mode 15 %v: the %s tab's text ends at %v, want %v", c.extra != nil, pair[1], end, want)
			}
		}
	}
}

// TestBlocks_PageBreakBeforeTable locks that a page break ending the
// paragraph before a table starts the table on the next page, as a
// paragraph after it would, and that the table's cells are left as they
// are.
func TestBlocks_PageBreakBeforeTable(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>a</w:t></w:r></w:p><w:p><w:r><w:br w:type="page"/></w:r></w:p>` +
		`<w:tbl><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid><w:tr><w:tc><w:p><w:r><w:t>b</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p><w:r><w:t>c</w:t></w:r></w:p>`
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	if len(doc.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(doc.Pages))
	}
	if got := strings.Fields(pageText(doc.Pages[1])); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Errorf("page 2 reads %q, want the table and the paragraph after it", got)
	}
	b := build(t, body, nil)
	if p := role(role(b.root, "TD")[0], "P"); len(p) != 1 || p[0].Style.BreakBefore == css.Page {
		t.Error("the cell's paragraph carries the break")
	}
}

// TestTabs_StopsBounded keeps at most maxTabStops of a paragraph's tab
// stops, its own and its style's alike, so that a list of a hundred
// thousand costs the layout no more than a list of a few dozen.
func TestTabs_StopsBounded(t *testing.T) {
	t.Parallel()
	var stops strings.Builder
	stops.WriteString(`<w:tabs>`)
	for i := range 100_000 {
		fmt.Fprintf(&stops, `<w:tab w:val="left" w:pos="%d"/>`, (i*7919)%20000)
	}
	stops.WriteString(`</w:tabs>`)
	styles := map[string]string{"word/styles.xml": `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:styleId="T"><w:pPr>` + stops.String() + `</w:pPr></w:style></w:styles>`}
	body := `<w:p><w:pPr><w:pStyle w:val="T"/>` + stops.String() + `</w:pPr><w:r><w:t>a</w:t><w:tab/><w:t>b</w:t></w:r></w:p>`
	ps := role(build(t, body, styles).root, "P")
	if len(ps) != 1 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	if n := len(ps[0].Style.TabStops); n == 0 || n > maxTabStops+1 {
		t.Errorf("the paragraph keeps %d tab stops, want 1 to %d", n, maxTabStops+1)
	}
}

// TestTabs_CutStopsReported reports the tab stops past maxTabStops once a
// conversion, whether a paragraph's own list passes the cap or its style's
// and its own pass it together, and reports nothing at the cap.
func TestTabs_CutStopsReported(t *testing.T) {
	t.Parallel()
	tabs := func(n, from int) string {
		var b strings.Builder
		b.WriteString(`<w:tabs>`)
		for i := range n {
			fmt.Fprintf(&b, `<w:tab w:val="left" w:pos="%d"/>`, (from+i)*100)
		}
		b.WriteString(`</w:tabs>`)
		return b.String()
	}
	para := func(style string, n, from int) string {
		return `<w:p><w:pPr><w:pStyle w:val="` + style + `"/>` + tabs(n, from) + `</w:pPr><w:r><w:t>a</w:t></w:r></w:p>`
	}
	styles := map[string]string{"word/styles.xml": `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:styleId="T"><w:pPr>` + tabs(40, 0) + `</w:pPr></w:style></w:styles>`}
	for name, c := range map[string]struct {
		body string
		cuts int
	}{
		"at the cap":          {para("", maxTabStops, 0) + para("T", maxTabStops-40, 40), 0},
		"own list past it":    {para("", maxTabStops+1, 0), 1},
		"with its style":      {para("T", 40, 40), 1},
		"two paragraphs past": {para("", maxTabStops+1, 0) + para("T", 40, 40), 1},
	} {
		doc := convertBytes(t, docx(t, c.body, styles), office.Options{})
		cuts := 0
		for _, w := range doc.Warnings {
			if w.Code == warn.LimitReached && strings.Contains(w.Message, "tab stops") {
				cuts++
				if w.Effect != warn.Omitted {
					t.Errorf("%s: effect %v, want omitted", name, w.Effect)
				}
			}
		}
		if cuts != c.cuts {
			t.Errorf("%s: %d tab stop warnings, want %d: %+v", name, cuts, c.cuts, doc.Warnings)
		}
	}
}
