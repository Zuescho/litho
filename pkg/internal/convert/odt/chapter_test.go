package odt

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestChapter_HeaderFollowsPage prints a header's text:chapter as the
// heading in effect at the page's first paragraph, else the first on the
// page, and a footer's as the one in effect at its last, as Writer
// prints them, not the content the document saved.
//
// # Corpus evidence
//
//   - probe, odt: this document through the pinned LibreOffice prints
//     the headers and footers the test wants.
func TestChapter_HeaderFollowsPage(t *testing.T) {
	p := func(s string) string { return `<text:p text:style-name="Standard">` + s + `</text:p>` }
	h := func(l int, s string) string {
		return fmt.Sprintf(`<text:h text:style-name="H%d" text:outline-level="%d">%s</text:h>`, l, l, s)
	}
	filler := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(p(fmt.Sprintf("Filler %d", i)))
		}
		return b.String()
	}
	brk := `<text:p text:style-name="Brk"/>`
	body := p("Title") + brk + h(1, "Alpha") + filler(3) + h(1, "Beta") + brk + filler(3) + brk + filler(3) + h(1, "Gamma") + h(2, "Gamma sub") + brk + h(2, "Delta sub")
	field := func(label, display string, level int) string {
		return fmt.Sprintf(`%s[<text:chapter text:display="%s" text:outline-level="%d">saved</text:chapter>]`, label, display, level)
	}
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p>` + field("H1", "name", 1) + field("H2", "name", 2) +
		`</text:p></style:header><style:footer><text:p>` + field("F1", "name", 1) + `</text:p></style:footer></style:master-page>`
	auto := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm"/></style:page-layout>`
	styles := `<style:style style:name="H1" style:family="paragraph" style:default-outline-level="1"/><style:style style:name="H2" style:family="paragraph" style:default-outline-level="2"/>`
	contentAuto := `<style:style style:name="Brk" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`
	res := convertDoc(t, doc{styles: styles, autoStyles: auto, masters: masters, contentAuto: contentAuto, body: body}.pack(t), office.Options{})
	want := []string{
		"H1[]H2[]F1[]",
		"H1[Alpha]H2[Alpha]F1[Beta]",
		"H1[Beta]H2[Beta]F1[Beta]",
		"H1[Beta]H2[Beta]F1[Gamma]",
		"H1[Gamma]H2[Gammasub]F1[Gamma]",
	}
	if len(res.Pages) != len(want) {
		t.Fatalf("%d pages, want %d: %q", len(res.Pages), len(want), docText(res))
	}
	squash := strings.NewReplacer(" ", "", "\n", "")
	for i, pg := range res.Pages {
		got := squash.Replace(pageText(pg))
		for _, part := range strings.SplitAfter(want[i], "]") {
			if part != "" && !strings.Contains(got, part) {
				t.Errorf("page %d = %q, want %q in it", i+1, got, part)
			}
		}
		if strings.Contains(got, "saved") {
			t.Errorf("page %d = %q shows the saved content", i+1, got)
		}
	}
}

// TestChapter_HeaderGrows lays a page whose chapter field shows a heading
// of two lines, where the saved content holds one, on a page box whose
// header holds them: LibreOffice prints the body of that page a line
// lower and the first page's body where it was (probe through the
// pinned image; see [maxRunningHeadPasses]).
func TestChapter_HeaderGrows(t *testing.T) {
	long := "A very long chapter title that runs over more than one line of the header, so that the header grows when the field resolves on this page, as wide as it is"
	auto := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm"/>` +
		`<style:header-style><style:header-footer-properties fo:min-height="0.1cm" fo:margin-bottom="0.3cm"/></style:header-style></style:page-layout>`
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p><text:chapter text:display="name" text:outline-level="1">Short</text:chapter></text:p></style:header></style:master-page>`
	contentAuto := `<style:style style:name="Brk" style:family="paragraph" style:parent-style-name="Standard"><style:paragraph-properties fo:break-before="page"/></style:style>`
	body := `<text:h text:outline-level="1">Short</text:h><text:p>Body one.</text:p><text:h text:style-name="Brk" text:outline-level="1">` + long + `</text:h><text:p>Body two.</text:p>`
	res := convertDoc(t, doc{autoStyles: auto, masters: masters, contentAuto: contentAuto, body: body}.pack(t), office.Options{})
	if len(res.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(res.Pages))
	}
	at := func(pg int, text string) float64 {
		for _, l := range lines(res.Pages[pg]) {
			if strings.HasPrefix(l.text, text) {
				return l.y
			}
		}
		t.Fatalf("page %d: no line %q", pg+1, text)
		return 0
	}
	// LibreOffice: 128.90 and 131.60, 117.80 were the header not grown.
	if one, two := at(0, "Body one."), at(1, "Body two."); !near(one, 128.9, 0.1) || !near(two, 131.6, 0.1) {
		t.Errorf("bodies on baselines %.2f and %.2f, want 128.90 and 131.60", one, two)
	}
}

// TestChapterText states what each text:display shows of a numbered
// heading, as Writer prints it.
func TestChapterText(t *testing.T) {
	h := heading{label: "Ch 1.\t", text: "Alpha", plain: "1"}
	for display, want := range map[string]string{
		"name": "Alpha", "number": "Ch 1.", "number-and-name": "Ch 1. Alpha", "": "Ch 1. Alpha",
		"plain-number": "1", "plain-number-and-name": "1 Alpha",
	} {
		if got := chapterText(h, display); got != want {
			t.Errorf("display %q = %q, want %q", display, got, want)
		}
	}
	if got := chapterText(heading{text: "Plain"}, "number-and-name"); got != "Plain" {
		t.Errorf("unnumbered heading = %q", got)
	}
}

// callPattern matches a note's number before its body's text, which
// names the note.
var callPattern = regexp.MustCompile(`[0-9]body[0-9]`)

// TestNotes_RestartNumbering numbers footnotes again on each page under
// text:start-numbering-at page and from each heading of outline level 1
// under chapter, whatever their saved citations say (ODF 1.3, Part 3,
// 19.796), as Writer prints them.
//
// # Corpus evidence
//
//   - probe, odt: Writer prints these documents so.
func TestNotes_RestartNumbering(t *testing.T) {
	note := func(i int, saved bool) string {
		cit := `<text:note-citation/>`
		if saved {
			cit = fmt.Sprintf(`<text:note-citation>%d</text:note-citation>`, i)
		}
		return fmt.Sprintf(`<text:note text:note-class="footnote">%s<text:note-body><text:p>body%d</text:p></text:note-body></text:note>`, cit, i)
	}
	contentAuto := `<style:style style:name="Brk" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`
	styles := `<style:style style:name="H1" style:family="paragraph" style:default-outline-level="1"/>`
	for _, tc := range []struct {
		mode  string
		saved bool
		want  string
	}{
		{"page", true, "1body1|2body2|1body3|2body4|1body5"},
		{"chapter", false, "1body1|2body2|3body3|1body4|2body5"},
		{"chapter", true, "1body1|2body2|3body3|1body4|2body5"},
	} {
		body := `<text:h text:style-name="H1" text:outline-level="1">One</text:h><text:p>a` + note(1, tc.saved) + `</text:p><text:p>b` + note(2, tc.saved) + `</text:p>` +
			`<text:p text:style-name="Brk">c` + note(3, tc.saved) + `</text:p><text:h text:style-name="H1" text:outline-level="1">Two</text:h><text:p>d` + note(4, tc.saved) + `</text:p>` +
			`<text:p text:style-name="Brk">e` + note(5, tc.saved) + `</text:p>`
		cfg := `<text:notes-configuration text:note-class="footnote" style:num-format="1" text:start-value="0" text:footnotes-position="page" text:start-numbering-at="` + tc.mode + `"/>`
		res := convertDoc(t, doc{styles: styles + cfg, contentAuto: contentAuto, body: body}.pack(t), office.Options{})
		got := callPattern.FindAllString(strings.Join(strings.Fields(docText(res)), ""), -1)
		if strings.Join(got, "|") != tc.want {
			t.Errorf("%s: notes %q, want %q", tc.mode, strings.Join(got, "|"), tc.want)
		}
	}
}

// TestNotes_SectionRestart numbers the footnotes of a section whose own
// text:notes-configuration states a start value from it, under chapter
// numbering: LibreOffice prints two sections that collect their notes
// with 1 and 2 each (libreoffice/odt
// odfexport/footnote-collect-at-end-of-section.fodt).
func TestNotes_SectionRestart(t *testing.T) {
	note := func(i int) string {
		return fmt.Sprintf(`<text:note text:note-class="footnote"><text:note-citation>%d</text:note-citation><text:note-body><text:p>body%d</text:p></text:note-body></text:note>`, i, i)
	}
	sect := `<style:style style:name="S" style:family="section"><style:section-properties><text:notes-configuration text:note-class="footnote" text:start-value="1"/></style:section-properties></style:style>`
	cfg := `<text:notes-configuration text:note-class="footnote" style:num-format="1" text:start-value="0" text:footnotes-position="page" text:start-numbering-at="chapter"/>`
	body := `<text:section text:style-name="S" text:name="A"><text:p>a` + note(1) + note(2) + `</text:p></text:section>` +
		`<text:section text:style-name="S" text:name="B"><text:p>b` + note(3) + note(4) + `</text:p></text:section>`
	res := convertDoc(t, doc{styles: cfg, contentAuto: sect, body: body}.pack(t), office.Options{})
	got := callPattern.FindAllString(strings.Join(strings.Fields(docText(res)), ""), -1)
	if want := "1body1|2body2|1body3|2body4"; strings.Join(got, "|") != want {
		t.Errorf("notes %q, want %q", strings.Join(got, "|"), want)
	}
}

// TestChapter_HeaderGrowsNoPastThePage lays a page whose chapter field
// shows a heading taller than the page: the grown header leaves the body
// its least area, and the page converts.
func TestChapter_HeaderGrowsNoPastThePage(t *testing.T) {
	auto := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm"/>` +
		`<style:header-style><style:header-footer-properties fo:min-height="0cm" style:dynamic-spacing="true"/></style:header-style></style:page-layout>`
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header><text:p>` +
		strings.Repeat(`<text:chapter text:display="name" text:outline-level="1">c</text:chapter>`, 40) + `</text:p></style:header></style:master-page>`
	var body strings.Builder
	for i := range 30 {
		fmt.Fprintf(&body, `<text:h text:outline-level="1">Heading %d %s</text:h>`, i, strings.Repeat("long ", 30))
	}
	res := convertDoc(t, doc{autoStyles: auto, masters: masters, body: body.String()}.pack(t), office.Options{})
	if len(res.Pages) == 0 {
		t.Fatal("no page")
	}
}

// chapterAtByScan is what [chapters.at] answers, by a scan of every block
// and heading.
func chapterAtByScan(ch *chapters, page, level int, foot bool) (heading, bool) {
	first, last := -1, -1
	for i, n := range ch.blocks {
		d, ok := ch.anchors[n.ID]
		if !ok {
			continue
		}
		if d.Page == page {
			if first < 0 {
				first = i
			}
			last = i
		}
		if d.Page > page {
			break
		}
	}
	if first < 0 {
		return heading{}, false
	}
	upTo := first
	if foot {
		upTo = last
	}
	var hit *chapterHead
	for i := range ch.heads {
		h := &ch.heads[i]
		if h.level > level {
			continue
		}
		if h.at > upTo {
			if hit == nil && !foot && h.at <= last {
				hit = h
			}
			break
		}
		hit = h
	}
	if hit == nil {
		return heading{}, false
	}
	return hit.heading, true
}

// TestChapter_AtByIndex answers a chapter field from an index of the
// blocks by page and the headings by level as a scan of them does, blocks
// without a page and pages out of order included, and answers every page
// of a long document without a scan a field.
func TestChapter_AtByIndex(t *testing.T) {
	t.Parallel()
	build := func(n int, page func(i int) int, level func(i int) int) *chapters {
		ch := &chapters{}
		anchors := map[string]typeset.Dest{}
		for i := range n {
			b := &layout.Node{ID: fmt.Sprintf("b%d", i)}
			ch.blocks = append(ch.blocks, b)
			if p := page(i); p > 0 {
				anchors[b.ID] = typeset.Dest{Page: p}
			}
			if l := level(i); l > 0 {
				ch.heads = append(ch.heads, chapterHead{heading: heading{node: b, level: l, text: b.ID}, at: i})
			}
		}
		ch.setAnchors(anchors)
		return ch
	}
	small := build(400, func(i int) int {
		switch {
		case i%37 == 0:
			return 0
		case i%53 == 0:
			return 2
		}
		return 1 + i/9
	}, func(i int) int {
		if i%5 == 0 {
			return 1 + i%3
		}
		return 0
	})
	for page := 0; page <= 50; page++ {
		for level := 1; level <= 4; level++ {
			for _, foot := range []bool{false, true} {
				got, ok := small.at(page, level, foot)
				want, wantOK := chapterAtByScan(small, page, level, foot)
				if ok != wantOK || got.text != want.text {
					t.Errorf("page %d level %d foot %v: %q %v, want %q %v", page, level, foot, got.text, ok, want.text, wantOK)
				}
			}
		}
	}
	large := build(maxChapterBlocks, func(i int) int { return 1 + i/20 }, func(i int) int {
		if i%50 == 0 {
			return 1
		}
		return 0
	})
	start := time.Now()
	for page := 1; page <= maxChapterBlocks/20; page++ {
		if _, ok := large.at(page, 1, page%2 == 0); !ok {
			t.Fatalf("page %d shows no chapter", page)
		}
	}
	if d := time.Since(start); d > testlimit.Duration(5*time.Second) {
		t.Errorf("%d pages answered in %v", maxChapterBlocks/20, d)
	}
}
