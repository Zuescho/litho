package docx

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// visualLine returns the characters of the glyphs of runs, which lie on
// one line, from left to right.
func visualLine(runs []*typeset.Text) string {
	type glyph struct {
		x    float64
		text string
	}
	var gs []glyph
	for _, r := range runs {
		for gi, g := range r.Glyphs {
			if r.GlyphText(gi) != "" {
				gs = append(gs, glyph{r.Origin.X + g.X, r.GlyphText(gi)})
			}
		}
	}
	slices.SortStableFunc(gs, func(a, b glyph) int { return cmp.Compare(a.x, b.x) })
	var b strings.Builder
	for _, g := range gs {
		b.WriteString(g.text)
	}
	return b.String()
}

// wordRun is a run of the order tests: its text and whether it is marked
// w:rtl.
type wordRun struct {
	text string
	rtl  bool
}

// wordParagraph returns a w:p holding runs, marked w:bidi when bidi.
func wordParagraph(bidi bool, runs ...wordRun) string {
	var b strings.Builder
	b.WriteString("<w:p>")
	if bidi {
		b.WriteString("<w:pPr><w:bidi/></w:pPr>")
	}
	for _, r := range runs {
		b.WriteString("<w:r>")
		if r.rtl {
			b.WriteString("<w:rPr><w:rtl/></w:rPr>")
		}
		b.WriteString(`<w:t xml:space="preserve">` + r.text + "</w:t></w:r>")
	}
	b.WriteString("</w:p>")
	return b.String()
}

// TestRuns_RowsOrderTheLine locks the order of the runs of a line by the
// rows [document.directionRows] wraps: a run of w:rtl reads right to left
// in a left-to-right paragraph, runs without it read left to right in a
// w:bidi paragraph as one row, and the paragraph orders each row as one
// neutral character. Each case is a line of the probe prints, as Word for
// the web lays it out, read from the left.
//
// # Corpus evidence
//
//   - probe, docx: wordbidi1-runs.docx and wordbidi2-runs.docx, printed by
//     Word for the web at 06:54 and 06:56 UTC on 8 December 2026, print
//     every line below as it is written here, but for the zero-width
//     space Word draws at the start of the run " עולם" of w:rtl after the
//     run ",".
func TestRuns_RowsOrderTheLine(t *testing.T) {
	t.Parallel()
	rev := func(s string) string {
		r := []rune(s)
		slices.Reverse(r)
		return string(r)
	}
	const he, he2 = "שלום", "עולם"
	hw, hw2 := rev(he), rev(he2)
	plain := func(s string) wordRun { return wordRun{s, false} }
	rtl := func(s string) wordRun { return wordRun{s, true} }
	for _, tc := range []struct {
		name string
		bidi bool
		runs []wordRun
		want string
	}{
		{"Latin, Hebrew, year", false, []wordRun{plain("abc " + he + " 2026 def")}, "abc 2026 " + hw + " def"},
		{"rtl Hebrew, number, Latin", false, []wordRun{rtl(he + " 123 abc")}, "abc 123 " + hw},
		{"rtl number, Latin", false, []wordRun{rtl("123 abc")}, "abc 123"},
		{"rtl Hebrew, full stop", false, []wordRun{rtl(he + ".")}, "." + hw},
		{"rtl Latin, full stop", false, []wordRun{rtl("abc.")}, ".abc"},
		{"rtl Latin words", false, []wordRun{rtl("abc def")}, "abc def"},
		{"rtl Hebrew words, comma", false, []wordRun{rtl(he + ", " + he2)}, hw2 + " ," + hw},
		{"rtl bracketed number, Latin", false, []wordRun{rtl(he + " (123)"), plain(" abc")}, ")123( " + hw + " abc"},
		{"rtl year between Latin", false, []wordRun{plain("abc "), rtl(he + " 2026"), plain(" def")}, "abc 2026 " + hw + " def"},
		{"rtl Hebrew before a year", false, []wordRun{plain("abc "), rtl(he), plain(" 2026")}, "abc " + hw + " 2026"},
		{"runs, Hebrew between", false, []wordRun{plain("abc "), plain(he), plain(" 2026")}, "abc 2026 " + hw},
		{"rtl Hebrew between Latin and a full stop", false, []wordRun{plain("abc"), rtl(he), plain(".")}, "abc" + hw + "."},
		{"rtl Hebrew words, a space run", false, []wordRun{rtl(he), plain(" "), rtl(he2)}, hw + " " + hw2},
		{"rtl Hebrew words, a comma run", false, []wordRun{rtl(he), plain(","), rtl(" " + he2)}, hw + "," + hw2 + " "},
		{"rtl Hebrew words between Latin", false, []wordRun{plain("abc "), rtl(he), plain(" "), rtl(he2), plain(" def")}, "abc " + hw + " " + hw2 + " def"},
		{"rtl Hebrew, a year", false, []wordRun{rtl(he), plain(" 2026")}, hw + " 2026"},
		{"Hebrew, an rtl year", false, []wordRun{plain(he), rtl(" 2026")}, hw + "2026 "},
		// The rtl row is an isolate: the number after it follows the
		// Hebrew word before it (UAX #9, W7 and N1 on the isolating run
		// sequence), not the Latin letters in it.
		{"Hebrew, rtl Latin, a number", false, []wordRun{plain(he + " "), rtl("abc"), plain(" 123")}, "123 abc " + hw},
		{"rtl Hebrew between letters", false, []wordRun{plain("x"), rtl(" " + he + " "), plain("y")}, "x " + hw + " y"},
		{"bidi: Latin, Hebrew, year", true, []wordRun{plain("abc " + he + " 2026 def")}, "abc 2026 " + hw + " def"},
		{"bidi: rtl year between Latin", true, []wordRun{plain("abc "), rtl(he + " 2026"), plain(" def")}, " def2026 " + hw + "abc "},
		{"bidi: rtl Hebrew, number, Latin", true, []wordRun{rtl(he + " 123 abc")}, "abc 123 " + hw},
		{"bidi: runs, Hebrew between", true, []wordRun{plain("abc "), plain(he), plain(" 2026")}, "abc 2026 " + hw},
		{"bidi: rtl Hebrew before a year", true, []wordRun{plain("abc "), rtl(he), plain(" 2026")}, " 2026" + hw + "abc "},
		{"bidi: rtl bracketed number", true, []wordRun{rtl(he + " (123)")}, ")123( " + hw},
		{"bidi: rtl bracketed number, Latin", true, []wordRun{rtl(he + " (123)"), plain(" abc")}, " abc)123( " + hw},
		{"bidi: rtl Latin, full stop", true, []wordRun{rtl("abc.")}, ".abc"},
		{"bidi: rtl Hebrew between Latin and a full stop", true, []wordRun{plain("abc"), rtl(he), plain(".")}, "." + hw + "abc"},
		{"bidi: rtl Hebrew words, a comma run", true, []wordRun{rtl(he), plain(","), rtl(" " + he2)}, hw2 + " ," + hw},
		{"bidi: rtl Hebrew, a year", true, []wordRun{rtl(he), plain(" 2026")}, " 2026" + hw},
		{"bidi: Hebrew, an rtl year", true, []wordRun{plain(he), rtl(" 2026")}, "2026 " + hw},
		{"bidi: rtl Hebrew words, a space run", true, []wordRun{rtl(he), plain(" "), rtl(he2)}, hw2 + " " + hw},
		{"bidi: rtl Hebrew words between Latin", true, []wordRun{plain("abc "), rtl(he), plain(" "), rtl(he2), plain(" def")}, " def" + hw2 + " " + hw + "abc "},
		{"bidi: rtl Hebrew between letters", true, []wordRun{plain("x"), rtl(" " + he + " "), plain("y")}, "y " + hw + " x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := convertBytes(t, docx(t, wordParagraph(tc.bidi, tc.runs...), nil), office.Options{})
			if got := visualLine(textRuns(doc)); got != tc.want {
				t.Errorf("line %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRuns_RowsWrapAgainstTheParagraph locks which runs a row wraps: the
// runs without w:rtl of a w:bidi paragraph in one left-to-right isolate
// across a bookmark, each run in the paragraph's direction alone, and
// nothing in a left-to-right paragraph without a run of w:rtl.
func TestRuns_RowsWrapAgainstTheParagraph(t *testing.T) {
	t.Parallel()
	isolates := func(body string) []*layout.Node {
		return find(build(t, body, nil).root, func(n *layout.Node) bool {
			return n.Kind == layout.Element && n.Style != nil && n.Style.UnicodeBidi == css.Isolate
		})
	}
	body := `<w:p><w:pPr><w:bidi/></w:pPr><w:r><w:t xml:space="preserve">in M$ </w:t></w:r><w:bookmarkStart w:id="1" w:name="b"/>` +
		`<w:r><w:t>two</w:t></w:r><w:r><w:rPr><w:rtl/></w:rPr><w:t>rtl</w:t></w:r></w:p>`
	rows := isolates(body)
	if len(rows) != 1 || textOf(rows[0]) != "in M$ two" || rows[0].Style.Direction != css.LTR {
		t.Fatalf("rows %d, want one left-to-right row of the two runs without w:rtl", len(rows))
	}
	for _, n := range find(rows[0], func(n *layout.Node) bool { return n.Kind == layout.Text }) {
		if n.Style.Direction != css.LTR || n.Style.UnicodeBidi != css.BidiNormal {
			t.Errorf("run %q: direction %v, unicode-bidi %v", n.Text, n.Style.Direction, n.Style.UnicodeBidi)
		}
	}
	if rows := isolates(`<w:p><w:r><w:t>plain</w:t></w:r><w:r><w:t>text</w:t></w:r></w:p>`); len(rows) != 0 {
		t.Errorf("a left-to-right paragraph without w:rtl has %d rows", len(rows))
	}
	rows = isolates(`<w:p><w:r><w:t xml:space="preserve">a </w:t></w:r><w:r><w:rPr><w:rtl/></w:rPr><w:t>b</w:t></w:r>` +
		`<w:r><w:rPr><w:rtl/></w:rPr><w:t>c</w:t></w:r><w:r><w:t>d</w:t></w:r></w:p>`)
	if len(rows) != 1 || textOf(rows[0]) != "bc" || rows[0].Style.Direction != css.RTL {
		t.Errorf("rows %d, want one right-to-left row of the runs of w:rtl", len(rows))
	}
}

// TestDirection_BidiJustification locks Word's reading of a right-to-left
// paragraph's jc: left is its start, the right margin, and right its end,
// the left margin.
func TestDirection_BidiJustification(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		jc   string
		want css.TextAlign
	}{
		{"left", css.AlignStart},
		{"right", css.AlignEnd},
	} {
		b := build(t, `<w:p><w:pPr><w:bidi/><w:jc w:val="`+c.jc+`"/></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`, nil)
		p := role(b.root, "P")[0]
		if p.Style.Direction != css.RTL || p.Style.TextAlign != c.want {
			t.Errorf("jc %s: direction %v, align %v, want right to left and %v", c.jc, p.Style.Direction, p.Style.TextAlign, c.want)
		}
	}
}
