package docx

import (
	"bytes"
	"cmp"
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func TestNotes(t *testing.T) {
	t.Parallel()
	notes := func(kind string) string {
		return `<w:` + kind + `s ` + nsDecl + `><w:` + kind + ` w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:` + kind + `>` +
			`<w:` + kind + ` w:id="1"><w:p><w:r><w:` + kind + `Ref/></w:r><w:r><w:t xml:space="preserve"> ` + kind + ` body</w:t></w:r></w:p></w:` + kind + `></w:` + kind + `s>`
	}
	body := `<w:p><w:r><w:t>Text</w:t></w:r><w:r><w:footnoteReference w:id="1"/></w:r><w:r><w:t xml:space="preserve"> and </w:t></w:r><w:r><w:endnoteReference w:id="1"/></w:r></w:p>`
	extra := map[string]string{"word/footnotes.xml": notes("footnote"), "word/endnotes.xml": notes("endnote")}
	b := build(t, body, extra)
	calls := find(b.root, func(n *layout.Node) bool { return n.Footnote != nil })
	if len(calls) != 1 || textOf(calls[0]) != "1" || !strings.Contains(textOf(calls[0].Footnote), "1 footnote body") || calls[0].Footnote.Role != "Note" {
		t.Fatalf("footnote calls %d", len(calls))
	}
	if len(b.d.endnoteBodies) != 1 || !strings.Contains(textOf(b.d.endnoteBodies[0]), "i endnote body") {
		t.Errorf("endnote bodies %d", len(b.d.endnoteBodies))
	}
	doc := convertBytes(t, docx(t, body, extra), office.Options{})
	if got := docText(doc); !strings.Contains(got, "footnote body") || !strings.Contains(got, "endnote body") {
		t.Errorf("notes not drawn: %q", got)
	}
	// Each call links to its note's number and the number back, as
	// LibreOffice exports a note.
	// Each hangs from a Link element (ISO 14289-1, 7.18.1).
	var dests []int
	for _, p := range doc.Pages {
		for _, l := range p.Links {
			if l.Dest != nil {
				dests = append(dests, l.Dest.Page)
			}
			if l.Parent == nil || l.Parent.Role != "Link" {
				t.Errorf("note link to %+v hangs from %+v", l.Dest, l.Parent)
			}
		}
	}
	if len(dests) != 4 {
		t.Errorf("note links %v, want 4", dests)
	}
}

// TestNotes_CustomMarkIsTheLink reads a customMarkFollows reference's mark,
// the text after it, as its Link's text, so that the note follows its mark
// in reading order and the link has text (ISO 14289-1, 7.18.5).
func TestNotes_CustomMarkIsTheLink(t *testing.T) {
	t.Parallel()
	notes := `<w:footnotes ` + nsDecl + `><w:footnote w:id="1"><w:p><w:r><w:t>* Custom note</w:t></w:r></w:p></w:footnote></w:footnotes>`
	body := `<w:p><w:r><w:t>Text</w:t></w:r><w:r><w:footnoteReference w:customMarkFollows="1" w:id="1"/></w:r>` +
		`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>*</w:t></w:r><w:r><w:t xml:space="preserve"> after</w:t></w:r></w:p>`
	extra := map[string]string{"word/footnotes.xml": notes}
	b := build(t, body, extra)
	calls := find(b.root, func(n *layout.Node) bool { return n.Footnote != nil })
	if len(calls) != 1 || calls[0].Role != "Link" || textOf(calls[0]) != "*" {
		t.Fatalf("calls %d, want one Link holding the mark", len(calls))
	}
	if b := calls[0].Footnote; b == nil || b.Role != "Note" || !strings.Contains(textOf(b), "Custom note") {
		t.Error("the Link does not carry its note")
	}
}

// TestNotes_EndnotesAtSectionEnd prints a section's endnotes after its
// text under pos sectEnd, those of a section of noEndnote with the next
// section's, and every endnote at the document's end otherwise (see
// endnotesAtSectionEnd).
func TestNotes_EndnotesAtSectionEnd(t *testing.T) {
	t.Parallel()
	var en strings.Builder
	en.WriteString(`<w:endnotes ` + nsDecl + `>`)
	for i, word := range []string{"one", "two", "three"} {
		en.WriteString(`<w:endnote w:id="` + string(rune('1'+i)) + `"><w:p><w:r><w:t>note ` + word + `</w:t></w:r></w:p></w:endnote>`)
	}
	en.WriteString(`</w:endnotes>`)
	call := func(id string) string {
		return `<w:r><w:t>text</w:t></w:r><w:r><w:endnoteReference w:id="` + id + `"/></w:r>`
	}
	body := `<w:p><w:pPr><w:sectPr/></w:pPr>` + call("1") + `</w:p><w:p><w:pPr><w:sectPr><w:noEndnote/></w:sectPr></w:pPr>` + call("2") + `</w:p>` +
		`<w:p>` + call("3") + `</w:p><w:sectPr/>`
	for _, tc := range []struct {
		pos  string
		want [3]string
	}{
		{"sectEnd", [3]string{"note one", "", "note two note three"}},
		{"docEnd", [3]string{"", "", "note one note two note three"}},
	} {
		settings := `<w:settings ` + nsDecl + `><w:endnotePr><w:pos w:val="` + tc.pos + `"/></w:endnotePr></w:settings>`
		doc := convertBytes(t, docx(t, body, map[string]string{"word/endnotes.xml": en.String(), "word/settings.xml": settings}), office.Options{})
		if len(doc.Pages) != 3 {
			t.Fatalf("%s: %d pages", tc.pos, len(doc.Pages))
		}
		for i, pg := range doc.Pages {
			var notes []string
			for _, f := range strings.Fields(pageText(pg)) {
				if f == "one" || f == "two" || f == "three" {
					notes = append(notes, "note "+f)
				}
			}
			if got := strings.Join(notes, " "); got != tc.want[i] {
				t.Errorf("%s: page %d notes %q, want %q", tc.pos, i+1, got, tc.want[i])
			}
		}
	}
}

// TestNotes_NumberFormat numbers notes in the format of their section's
// note properties, else the document's, from their numStart on, counted
// again in a section that restarts them (see noteMark).
func TestNotes_NumberFormat(t *testing.T) {
	t.Parallel()
	var en strings.Builder
	en.WriteString(`<w:endnotes ` + nsDecl + `>`)
	for i := 1; i <= 4; i++ {
		en.WriteString(`<w:endnote w:id="` + string(rune('0'+i)) + `"><w:p><w:r><w:t>note</w:t></w:r></w:p></w:endnote>`)
	}
	en.WriteString(`</w:endnotes>`)
	call := func(id string) string { return `<w:r><w:endnoteReference w:id="` + id + `"/></w:r>` }
	settings := `<w:settings ` + nsDecl + `><w:endnotePr><w:numFmt w:val="upperRoman"/></w:endnotePr></w:settings>`
	body := `<w:p><w:pPr><w:sectPr/></w:pPr>` + call("1") + `</w:p><w:p><w:pPr><w:sectPr><w:endnotePr><w:numFmt w:val="decimal"/><w:numStart w:val="4"/></w:endnotePr></w:sectPr></w:pPr>` + call("2") + `</w:p>` +
		`<w:p>` + call("3") + call("4") + `</w:p><w:sectPr><w:endnotePr><w:numFmt w:val="lowerLetter"/><w:numRestart w:val="eachSect"/></w:endnotePr></w:sectPr>`
	b := build(t, body, map[string]string{"word/endnotes.xml": en.String(), "word/settings.xml": settings})
	var marks []string
	for _, c := range find(b.root, func(n *layout.Node) bool { return n.Role == "Link" && strings.HasPrefix(n.Href, "#") }) {
		marks = append(marks, textOf(c))
	}
	if got, want := strings.Join(marks, " "), "I 5 a b"; got != want {
		t.Errorf("marks %q, want %q", got, want)
	}
}

func TestFields(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ instr, want string }{
		{` HYPERLINK "https://example.com/a b" \o "tip"`, "https://example.com/a b"},
		{` HYPERLINK \l "_Toc1" `, "#_Toc1"},
		{`HYPERLINK "https://x.test/" \l "frag"`, "https://x.test/#frag"},
		{` PAGEREF _Toc1 \h `, ""},
	} {
		if got := hyperlinkTarget(tc.instr); got != tc.want {
			t.Errorf("hyperlinkTarget(%q) = %q, want %q", tc.instr, got, tc.want)
		}
	}
	fld := func(instr, result string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">` + instr + `</w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + result + `</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	body := `<w:p>` + fld(` DATE \@ "d MMMM yyyy" `, "7 November 2026") + `<w:r><w:t xml:space="preserve"> / </w:t></w:r>` +
		fld(` HYPERLINK "https://example.com/" `, "site") + `<w:r><w:t xml:space="preserve"> / </w:t></w:r>` +
		fld(` PAGE `, "3") + `</w:p>` +
		`<w:p><w:hyperlink r:id="rIdlink"><w:r><w:t>rel link</w:t></w:r></w:hyperlink><w:hyperlink w:anchor="mark"><w:r><w:t>inner link</w:t></w:r></w:hyperlink></w:p>` +
		`<w:p><w:bookmarkStart w:id="0" w:name="mark"/><w:r><w:t>target</w:t></w:r><w:bookmarkEnd w:id="0"/></w:p>`
	b := build(t, body, nil)
	if got := textOf(role(b.root, "P")[0]); got != "7 November 2026 / site / 3" {
		t.Errorf("cached field results %q", got)
	}
	links := role(b.root, "Link")
	if len(links) != 3 || links[0].Href != "https://example.com/" || textOf(links[0]) != "site" ||
		links[1].Href != "https://example.com/" || links[2].Href != "#mark" {
		for _, l := range links {
			t.Logf("link %q %q", l.Href, textOf(l))
		}
		t.Errorf("%d links", len(links))
	}
	if role(b.root, "P")[2].ID != "mark" {
		t.Errorf("bookmark not anchored on its paragraph")
	}
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	if len(doc.Pages[0].Links) != 3 {
		t.Errorf("%d PDF links", len(doc.Pages[0].Links))
	}
}

func TestSymbolsAndBreaks(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>a</w:t><w:tab/><w:t>b</w:t><w:br/><w:t>c</w:t><w:cr/><w:sym w:font="Symbol" w:char="F0B7"/><w:noBreakHyphen/><w:softHyphen/></w:r></w:p>`
	b := build(t, body, nil)
	p := role(b.root, "P")[0]
	if got := textOf(p); got != "a\tbc•\u2011\u00ad" {
		t.Errorf("text %q", got)
	}
	if n := len(find(p, func(n *layout.Node) bool { return n.Kind == layout.LineBreak })); n != 2 {
		t.Errorf("%d line breaks", n)
	}
}

// TestFields_Set hides the result of a SET field, complex or simple, as
// LibreOffice imports it, and keeps the results of the fields around it.
func TestFields_Set(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body, want string
	}{
		{"complex", `<w:r><w:t>a</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> SET TEST_VAR 99 </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>99</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t>b</w:t></w:r>`, "ab"},
		{"simple", `<w:r><w:t>a</w:t></w:r><w:fldSimple w:instr=" set X 1 "><w:r><w:t>1</w:t></w:r></w:fldSimple><w:r><w:t>b</w:t></w:r>`, "ab"},
		{"other", `<w:r><w:t>a</w:t></w:r><w:fldSimple w:instr=" SEQ X "><w:r><w:t>1</w:t></w:r></w:fldSimple><w:r><w:t>b</w:t></w:r>`, "a1b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := build(t, `<w:p>`+tt.body+`</w:p>`, nil)
			if got := textOf(role(b.root, "P")[0]); got != tt.want {
				t.Errorf("text %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTOCEntriesDropTheHyperlinkStyle(t *testing.T) {
	t.Parallel()
	styles := stylesPart(`<w:style w:type="character" w:styleId="Hyperlink"><w:name w:val="Hyperlink"/><w:rPr><w:color w:val="0000FF"/><w:u w:val="single"/></w:rPr></w:style>`)
	link := `<w:hyperlink w:anchor="h"><w:r><w:rPr><w:rStyle w:val="Hyperlink"/></w:rPr><w:t>Entry</w:t></w:r></w:hyperlink>`
	for _, tc := range []struct {
		name, body string
		blue       bool
	}{
		{"in a TOC", `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` + link + `<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`, false},
		{"outside", `<w:p>` + link + `</w:p>`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := build(t, tc.body, map[string]string{"word/styles.xml": styles})
			texts := find(b.root, func(n *layout.Node) bool { return n.Kind == layout.Text && n.Text == "Entry" })
			if len(texts) != 1 {
				t.Fatalf("%d entries", len(texts))
			}
			if blue := texts[0].Style.Color.B == 1 && texts[0].Style.Color.R == 0; blue != tc.blue {
				t.Errorf("entry colour %+v, blue %v want %v", texts[0].Style.Color, blue, tc.blue)
			}
		})
	}
}

// TestSymbol_SetInItsFont locks that a w:sym is set in the font it names,
// not the run's (ECMA-376 Part 1, 17.3.3.30): a Wingdings code the fixture
// fonts lack is drawn in OpenSymbol and read as Wingdings's, where the
// run's font drew the code's Latin-1 letter.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlexport/fdo78384.docx prints Wingdings 0xE7, a
//     w:sym in a run of the default font, as Wingdings's arrow, where
//     the run's font drew "ç".
func TestSymbol_SetInItsFont(t *testing.T) {
	t.Parallel()
	fonts := pinnedFonts(t)
	body := `<w:p><w:r><w:t xml:space="preserve">a </w:t><w:sym w:font="Wingdings" w:char="F0E7"/><w:t xml:space="preserve"> b</w:t></w:r></w:p>`
	pkg, err := ooxml.Open(t.Context(), docx(t, body, nil))
	if err != nil {
		t.Fatal(err)
	}
	d, err := load(t.Context(), pkg, fonts, office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := &layout.Node{Kind: layout.Element, Style: d.blockStyle()}
	for _, s := range d.body(d.root) {
		root.Children = append(root.Children, d.sectionNode(s, nil))
	}
	sym := find(root, func(n *layout.Node) bool { return n.Kind == layout.Text && n.ActualText != "" })
	if len(sym) != 1 {
		t.Fatalf("%d runs with an ActualText, want the symbol's alone", len(sym))
	}
	if fam := sym[0].Style.FontFamilies; len(fam) == 0 || fam[0] != "OpenSymbol" || strings.ContainsRune(textOf(root), 'ç') {
		t.Errorf("symbol %q in %v, text %q; want it drawn in OpenSymbol", sym[0].Text, fam, textOf(root))
	}
}

// TestSymbol_StandIn locks that a w:sym of a symbol font no face draws,
// Webdings in the fixture fonts, prints its Latin-1 letter in the run's
// font, scaled to the advance Word's font gives the code, with the code
// the source wrote as its text and what it stands for as its ActualText.
//
// # Corpus evidence
//
//   - openxmlsdk/docx: v2FxTestFiles/wordprocessing/Normalize/sdsd.docx
//     and sym_sym.docx print Webdings 0x45, 0x4A and 0x49 in the
//     Webdings Word embeds, their text U+F045, U+F04A and U+F049, and
//     break sdsd's lines of glued words where those advances put them.
func TestSymbol_StandIn(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>a</w:t><w:sym w:font="Webdings" w:char="F045"/><w:t>b</w:t></w:r></w:p>`
	doc, err := Convert(t.Context(), bytes.NewReader(docx(t, body, nil)), pinnedFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var stand *typeset.Text
	var got strings.Builder
	x := map[string]float64{}
	var walk func([]typeset.Fragment)
	walk = func(frags []typeset.Fragment) {
		for _, f := range frags {
			switch tx := f.(type) {
			case *typeset.Group:
				walk(tx.Content)
			case *typeset.Text:
				for gi, g := range tx.Glyphs {
					got.WriteString(tx.GlyphText(gi))
					x[tx.GlyphText(gi)] = tx.Origin.X + float64(g.X*cmp.Or(tx.HScale, 1))
					if tx.GlyphText(gi) == "\uf045" {
						stand = tx
					}
				}
			}
		}
	}
	walk(doc.Pages[0].Content)
	if got.String() != "a\uf045b" || stand == nil {
		t.Fatalf("text %q, want a, the code U+F045, b", got.String())
	}
	if stand.Parent == nil || stand.Parent.ActualText == "" {
		t.Errorf("stand-in without an ActualText")
	}
	adv, _ := symbolfont.OfficeAdvance("Webdings", 0x45)
	if w := x["b"] - x["\uf045"]; stand.HScale == 0 || math.Abs(w-float64(adv*stand.Size)) > 0.01 {
		t.Errorf("stand-in advances %.3f, want Webdings's %.3f", w, adv*stand.Size)
	}
}

// TestNotes_ContinuationNotice ends the footnote area of a page whose
// footnote continues on the next with the continuationNotice footnote
// (17.11.6), and prints it on no other page.
func TestNotes_ContinuationNotice(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("The quick brown fox jumps over the lazy dog while the committee reviews the figures. ", 40)
	notes := `<w:footnotes ` + nsDecl + `><w:footnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:footnote>` +
		`<w:footnote w:type="continuationNotice" w:id="0"><w:p><w:pPr><w:jc w:val="right"/></w:pPr><w:r><w:t>(continued)</w:t></w:r></w:p></w:footnote>` +
		`<w:footnote w:id="1"><w:p><w:r><w:footnoteRef/></w:r><w:r><w:t xml:space="preserve"> ` + long + `</w:t></w:r></w:p></w:footnote></w:footnotes>`
	var body strings.Builder
	for range 30 {
		body.WriteString(`<w:p><w:r><w:t>Body line.</w:t></w:r></w:p>`)
	}
	body.WriteString(`<w:p><w:r><w:t>Call</w:t></w:r><w:r><w:footnoteReference w:id="1"/></w:r></w:p>`)
	for range 10 {
		body.WriteString(`<w:p><w:r><w:t>More.</w:t></w:r></w:p>`)
	}
	doc := convertBytes(t, docx(t, body.String(), map[string]string{"word/footnotes.xml": notes}), office.Options{})
	if len(doc.Pages) < 2 {
		t.Fatalf("%d pages, want the footnote to continue", len(doc.Pages))
	}
	// The call's page ends its area with the notice; the page where the
	// footnote ends shows none.
	for i, pg := range doc.Pages {
		text := pageText(pg)
		got := strings.Count(text, "(continued)")
		want := 0
		if strings.Contains(text, "Call") {
			want = 1
		}
		if i == len(doc.Pages)-1 {
			want = 0
		}
		if got != want {
			t.Errorf("page %d shows the notice %d times, want %d", i+1, got, want)
		}
	}
}

// TestNotes_EachPage numbers the footnotes of a section restarting on
// each page from its start on every page their calls land on (ECMA-376
// Part 1, 17.11.19 numRestart eachPage), in the call and before the
// note's text.
func TestNotes_EachPage(t *testing.T) {
	t.Parallel()
	var notes strings.Builder
	notes.WriteString(`<w:footnotes ` + nsDecl + `>`)
	var body strings.Builder
	for i := 1; i <= 5; i++ {
		id := strconv.Itoa(i)
		notes.WriteString(`<w:footnote w:id="` + id + `"><w:p><w:r><w:footnoteRef/></w:r><w:r><w:t xml:space="preserve">body` + id + `</w:t></w:r></w:p></w:footnote>`)
		brk := ""
		if i == 3 || i == 5 {
			brk = `<w:r><w:br w:type="page"/></w:r>`
		}
		body.WriteString(`<w:p>` + brk + `<w:r><w:t>call</w:t></w:r><w:r><w:footnoteReference w:id="` + id + `"/></w:r></w:p>`)
	}
	notes.WriteString(`</w:footnotes>`)
	body.WriteString(`<w:sectPr><w:footnotePr><w:numFmt w:val="lowerLetter"/><w:numRestart w:val="eachPage"/></w:footnotePr></w:sectPr>`)
	doc := convertBytes(t, docx(t, body.String(), map[string]string{"word/footnotes.xml": notes.String()}), office.Options{})
	got := regexp.MustCompile(`[a-z]body[0-9]|call[a-z]`).FindAllString(strings.Join(strings.Fields(docText(doc)), ""), -1)
	want := "calla|callb|abody1|bbody2|calla|callb|abody3|bbody4|calla|abody5"
	if strings.Join(got, "|") != want {
		t.Errorf("numbers %q, want %q", strings.Join(got, "|"), want)
	}
}

// TestNotes_EachPageFixture states the chicago numbers Word prints for the
// notes of the section of litho/docx footnotes-formats-sections that
// restarts on each page.
func TestNotes_EachPageFixture(t *testing.T) {
	t.Parallel()
	doc, err := Convert(t.Context(), bytes.NewReader(corpusPackage(t, "footnotes-formats-sections")), pinnedFonts(t), office.Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Fields(docText(doc)), "")
	for _, w := range []string{"*Note4.", "†Note5.", "‡Note6."} {
		if !strings.Contains(got, w) {
			t.Errorf("text lacks %q", w)
		}
	}
}

// TestNotes_OneNoteReferencedOftenIsBuiltFewTimes builds a note's body for
// at most [maxNoteBuilds] references to it, with a warning: each would
// lay the body out again.
func TestNotes_OneNoteReferencedOftenIsBuiltFewTimes(t *testing.T) {
	t.Parallel()
	notes := `<w:footnotes ` + nsDecl + `><w:footnote w:id="1"><w:p><w:r><w:t>Shared body</w:t></w:r></w:p></w:footnote></w:footnotes>`
	body := `<w:p>` + strings.Repeat(`<w:r><w:t>x</w:t></w:r><w:r><w:footnoteReference w:id="1"/></w:r>`, 10*maxNoteBuilds) + `</w:p>`
	b := build(t, body, map[string]string{"word/footnotes.xml": notes})
	calls := find(b.root, func(n *layout.Node) bool { return n.Footnote != nil })
	if len(calls) != maxNoteBuilds {
		t.Errorf("%d notes built, want %d", len(calls), maxNoteBuilds)
	}
	found := false
	for _, w := range b.d.warnings {
		found = found || strings.Contains(w.Message, "references past")
	}
	if !found {
		t.Errorf("warnings %+v, want the references left out named", b.d.warnings)
	}
}

// TestNotes_EachPageGivesBackTheFirstLayout lays a document whose
// footnotes restart on each page out twice, the second time with the
// numbers the first placed: the first layout's runs are given back, so the
// conversion holds about what the same document numbered once holds.
func TestNotes_EachPageGivesBackTheFirstLayout(t *testing.T) {
	held := func(restart string) (int64, int) {
		var notes, body strings.Builder
		notes.WriteString(`<w:footnotes ` + nsDecl + `>`)
		for i := 1; i <= 60; i++ {
			id := strconv.Itoa(i)
			notes.WriteString(`<w:footnote w:id="` + id + `"><w:p><w:r><w:footnoteRef/></w:r><w:r><w:t xml:space="preserve">note ` + id + `</w:t></w:r></w:p></w:footnote>`)
			body.WriteString(`<w:p><w:r><w:t>` + strings.Repeat("call words of a paragraph ", 40) + `</w:t></w:r><w:r><w:footnoteReference w:id="` + id + `"/></w:r></w:p>`)
		}
		notes.WriteString(`</w:footnotes>`)
		body.WriteString(`<w:sectPr><w:footnotePr><w:numRestart w:val="` + restart + `"/></w:footnotePr></w:sectPr>`)
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 256 << 20})
		defer done()
		doc, err := Convert(ctx, bytes.NewReader(docx(t, body.String(), map[string]string{"word/footnotes.xml": notes.String()})), testFonts(t), office.Options{})
		if err != nil {
			t.Fatalf("Convert: %v", err)
		}
		var runs int64
		for _, pg := range doc.Pages {
			runs += typeset.TextHeld(pg)
		}
		return mem.Held(), int(runs)
	}
	once, runs := held("continuous")
	twice, _ := held("eachPage")
	if twice-once > int64(runs)/10 {
		t.Errorf("numbered on each page, the conversion holds %d bytes, %d past the %d numbered once, whose pages' runs cost %d", twice, twice-once, once, runs)
	}
}

// TestInlineSink_LinkedTextBoxIsAFigure locks a text box a hyperlink
// holds: a Figure described by its text, as a Link holds no paragraph
// (ISO 32005, Table 5).
func TestInlineSink_LinkedTextBoxIsAFigure(t *testing.T) {
	t.Parallel()
	box := &layout.Node{Kind: layout.Element, Style: &css.Style{}, Role: "Div", Children: []*layout.Node{
		{Kind: layout.Element, Children: []*layout.Node{{Kind: layout.Text, Text: "In the box"}}},
	}}
	k := &inlineSink{}
	k.openLink("https://example.com/")
	k.add(box)
	k.closeLink()
	segs := k.finish()
	if len(segs[0].nodes) != 1 || segs[0].nodes[0].Role != "Link" || box.Role != "Figure" || box.Alt != "In the box" {
		t.Errorf("box %s %q, want a Figure described by its text in the Link", box.Role, box.Alt)
	}
}
