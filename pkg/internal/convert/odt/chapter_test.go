package odt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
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
