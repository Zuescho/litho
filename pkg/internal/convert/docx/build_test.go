package docx

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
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

// TestRuns_LeftToRightInRightToLeftParagraphs embeds a run without w:rtl
// in a right-to-left paragraph as left-to-right text (ECMA-376 Part 1,
// 17.3.2.30), and leaves a run of w:rtl, and any run of a left-to-right
// paragraph, in the paragraph's direction.
func TestRuns_LeftToRightInRightToLeftParagraphs(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:pPr><w:bidi/></w:pPr><w:r><w:t>in M$</w:t></w:r><w:r><w:rPr><w:rtl/></w:rPr><w:t>rtl</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>plain</w:t></w:r></w:p>`
	runs := find(build(t, body, nil).root, func(n *layout.Node) bool { return n.Kind == layout.Text })
	want := map[string][2]any{
		"in M$": {css.LTR, css.Embed},
		"rtl":   {css.RTL, css.BidiNormal},
		"plain": {css.LTR, css.BidiNormal},
	}
	for _, r := range runs {
		w, ok := want[r.Text]
		if !ok {
			continue
		}
		delete(want, r.Text)
		if r.Style.Direction != w[0] || r.Style.UnicodeBidi != w[1] {
			t.Errorf("run %q: direction %v, unicode-bidi %v; want %v", r.Text, r.Style.Direction, r.Style.UnicodeBidi, w)
		}
	}
	if len(want) > 0 {
		t.Errorf("runs not found: %v", want)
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
// into css.Office.RunAlign, from its style too: top and center as they
// say, auto, baseline and bottom on the baseline.
func TestParagraph_TextAlignment(t *testing.T) {
	t.Parallel()
	styles := stylesPart(`<w:style w:type="paragraph" w:styleId="Top"><w:pPr><w:textAlignment w:val="top"/></w:pPr></w:style>`)
	para := func(ppr string) string { return `<w:p><w:pPr>` + ppr + `</w:pPr><w:r><w:t>x</w:t></w:r></w:p>` }
	body := para(`<w:textAlignment w:val="top"/>`) + para(`<w:textAlignment w:val="center"/>`) + para(`<w:textAlignment w:val="bottom"/>`) +
		para(`<w:textAlignment w:val="auto"/>`) + para(`<w:pStyle w:val="Top"/>`) + para(`<w:pStyle w:val="Top"/><w:textAlignment w:val="baseline"/>`)
	b := build(t, body, map[string]string{"word/styles.xml": styles})
	want := []css.RunAlign{css.RunAlignTop, css.RunAlignCenter, css.RunAlignBaseline, css.RunAlignBaseline, css.RunAlignTop, css.RunAlignBaseline}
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
