package odt

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// tocLines returns the first n lines of a page, their spaces dropped and
// a dot leader written as one dot.
func tocLines(t *testing.T, pg *typeset.Page, n int) string {
	t.Helper()
	leader := regexp.MustCompile(`\.{2,}`)
	ls := lines(pg)
	if len(ls) < n {
		n = len(ls)
	}
	got := make([]string, 0, n)
	for _, l := range ls[:n] {
		got = append(got, leader.ReplaceAllString(strings.Join(strings.Fields(l.text), ""), "."))
	}
	return strings.Join(got, "|")
}

// tocSource returns a table of contents of outline levels 1 to 3 whose
// source holds attrs and extra, storing a stale entry.
func tocSource(attrs, extra string) string {
	tmpl := func(level string) string {
		return `<text:table-of-content-entry-template text:outline-level="` + level + `"><text:index-entry-link-start/><text:index-entry-text/><text:index-entry-tab-stop style:type="right" style:leader-char="."/><text:index-entry-page-number/><text:index-entry-link-end/></text:table-of-content-entry-template>`
	}
	return `<text:table-of-content text:name="T"><text:table-of-content-source text:outline-level="3" ` + attrs + `>` +
		`<text:index-title-template>Contents</text:index-title-template>` + tmpl("1") + tmpl("2") + tmpl("3") + extra +
		`</text:table-of-content-source><text:index-body><text:p>stale<text:tab/>9</text:p></text:index-body></text:table-of-content>`
}

// TestConvert_UpdatedTOCTakesMarksAndStyles takes the entries of an
// updated table of contents from the headings, the table of contents
// marks unless the source turns them off, and the paragraphs of its
// additional styles, in document order, as LibreOffice's update does.
//
// # Corpus evidence
//
//   - probe, odt: gotenberg/gotenberg:9.10.3 with updateIndexes prints a
//     text:toc-mark of level 2 as an entry at level 2 on its page, a
//     paragraph of an index-source-style at that style's level, leaves
//     marks out under use-index-marks false and a level 4 heading out of
//     a table of outline level 3.
func TestConvert_UpdatedTOCTakesMarksAndStyles(t *testing.T) {
	styles := `<style:style style:name="MyTitle" style:family="paragraph"/>`
	auto := `<style:style style:name="PB" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`
	body := `<text:h text:outline-level="1">One</text:h>` +
		`<text:p text:style-name="MyTitle">Styled</text:p>` +
		`<text:p>Mark <text:toc-mark text:string-value="Point mark" text:outline-level="2"/>here, ` +
		`<text:toc-mark-start text:id="m1"/>range mark<text:toc-mark-end text:id="m1"/>.</text:p>` +
		`<text:h text:outline-level="4">Four</text:h>` +
		`<text:p text:style-name="PB">x</text:p><text:h text:outline-level="2">Two</text:h>`
	extra := `<text:index-source-styles text:outline-level="2"><text:index-source-style text:style-name="MyTitle"/></text:index-source-styles>`
	cases := []struct {
		name, toc, want string
	}{
		{"marks", tocSource("", ""), "Contents|One.1|Pointmark.1|rangemark.1|Two.2"},
		{"no marks", tocSource(`text:use-index-marks="false"`, ""), "Contents|One.1|Two.2|One"},
		{"styles", tocSource(`text:use-index-source-styles="true"`, extra), "Contents|One.1|Styled.1|Pointmark.1|rangemark.1|Two.2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, doc{styles: styles, contentAuto: auto, body: tc.toc + body}.pack(t), office.Options{UpdateIndexes: true})
			if got := tocLines(t, res.Pages[0], strings.Count(tc.want, "|")+1); got != tc.want {
				t.Errorf("table = %q, want %q", got, tc.want)
			}
			stored := convertDoc(t, doc{styles: styles, contentAuto: auto, body: tc.toc + body}.pack(t), office.Options{})
			if got := tocLines(t, stored.Pages[0], 1); got != "stale9" {
				t.Errorf("stored table = %q", got)
			}
		})
	}
}

// TestConvert_UpdatedCaptionIndexes rebuilds an illustration index and a
// table index from the captions their sequences number, by the caption
// format each names, linked to the captions.
//
// # Corpus evidence
//
//   - probe, odt: gotenberg/gotenberg:9.10.3 with updateIndexes prints
//     "Illustration 1: First picture" and "Illustration 2: Second
//     picture" with their pages for an illustration index of format text
//     whose stored entry was stale, and an empty table index's entry.
func TestConvert_UpdatedCaptionIndexes(t *testing.T) {
	index := func(kind, seq, format string) string {
		return `<text:` + kind + ` text:name="` + kind + `"><text:` + kind + `-source text:caption-sequence-name="` + seq + `" text:caption-sequence-format="` + format + `">` +
			`<text:index-title-template>` + seq + `s</text:index-title-template>` +
			`<text:` + kind + `-entry-template><text:index-entry-link-start/><text:index-entry-text/><text:index-entry-tab-stop style:type="right" style:leader-char="."/><text:index-entry-page-number/><text:index-entry-link-end/></text:` + kind + `-entry-template>` +
			`</text:` + kind + `-source><text:index-body><text:p>stale<text:tab/>7</text:p></text:index-body></text:` + kind + `>`
	}
	auto := `<style:style style:name="PB" style:family="paragraph"><style:paragraph-properties fo:break-before="page"/></style:style>`
	captions := `<text:p>Illustration <text:sequence text:name="Illustration" text:formula="ooow:Illustration+1" style:num-format="1">1</text:sequence>: First</text:p>` +
		`<text:p text:style-name="PB">Table <text:sequence text:name="Table" text:formula="ooow:Table+1" style:num-format="1">1</text:sequence>: Prices</text:p>`
	cases := []struct {
		format, want string
	}{
		{"text", "Illustrations|Illustration1:First.1|Tables|Table1:Prices.2"},
		{"category-and-value", "Illustrations|Illustration1.1|Tables|Table1.2"},
		{"caption", "Illustrations|First.1|Tables|Prices.2"},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			body := index("illustration-index", "Illustration", tc.format) + index("table-index", "Table", tc.format) + captions
			res := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{UpdateIndexes: true})
			if got := tocLines(t, res.Pages[0], 4); got != tc.want {
				t.Errorf("indexes = %q, want %q", got, tc.want)
			}
			if n := len(res.Pages[0].Links); n != 2 {
				t.Errorf("%d links, want one an entry", n)
			}
			stored := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
			if got := tocLines(t, stored.Pages[0], 2); got != "stale7|stale7" {
				t.Errorf("stored indexes = %q", got)
			}
		})
	}
}

// TestConvert_NoIndexSameUnderUpdate converts a document that holds no
// index to the same pages with and without the update.
func TestConvert_NoIndexSameUnderUpdate(t *testing.T) {
	body := `<text:h text:outline-level="1">One</text:h><text:p>Mark <text:toc-mark text:string-value="M"/>here.</text:p>` +
		`<text:p>Illustration <text:sequence text:name="Illustration">1</text:sequence>: First</text:p>`
	data := doc{body: body}.pack(t)
	a, b := convertDoc(t, data, office.Options{}), convertDoc(t, data, office.Options{UpdateIndexes: true})
	if pageText(a.Pages[0]) != pageText(b.Pages[0]) || len(a.Pages[0].Links) != len(b.Pages[0].Links) {
		t.Errorf("pages differ: %q, %q", pageText(a.Pages[0]), pageText(b.Pages[0]))
	}
}

// TestConvert_UpdatedTOCCapsItsEntries leaves the entries past
// office.MaxIndexEntries out of the updated indexes of a document of one
// heading more, with a warning.
func TestConvert_UpdatedTOCCapsItsEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("lays out a long document")
	}
	// The pages of twenty thousand lines are held at once; a collection
	// at a fifth of the live heap keeps the heap, and the race detector's
	// shadow of it, near what the pages hold, and a collection once done
	// hands the next tests an empty heap. Not parallel: the setting is the
	// process's.
	defer runtime.GC()
	defer debug.SetGCPercent(debug.SetGCPercent(20))
	var body bytes.Buffer
	body.WriteString(`<text:table-of-content text:name="T"><text:table-of-content-source text:outline-level="1"/><text:index-body/></text:table-of-content>`)
	for i := range office.MaxIndexEntries + 1 {
		fmt.Fprintf(&body, `<text:h text:outline-level="1">H%d</text:h>`, i)
	}
	res := convertDoc(t, doc{body: body.String()}.pack(t), office.Options{UpdateIndexes: true, MaxPages: 100_000})
	found := false
	for _, w := range res.Warnings {
		found = found || w.Code == warn.LimitReached
	}
	if !found {
		t.Error("no warning of the cap")
	}
	entries := 0
	for _, pg := range res.Pages {
		for _, l := range lines(pg) {
			if strings.Contains(l.text, "..") {
				entries++
			}
		}
	}
	if entries != office.MaxIndexEntries {
		t.Errorf("%d entries, want %d", entries, office.MaxIndexEntries)
	}
}

// TestConvert_UpdatedIndexesCapped rebuilds at most maxUpdatedIndexes
// indexes of a document of many, the rest printing as stored.
func TestConvert_UpdatedIndexesCapped(t *testing.T) {
	var body strings.Builder
	for range 2 * maxUpdatedIndexes {
		body.WriteString(`<text:table-of-content text:name="T"><text:table-of-content-source text:outline-level="1"><text:index-title-template>C</text:index-title-template></text:table-of-content-source><text:index-body><text:p>stored</text:p></text:index-body></text:table-of-content>`)
	}
	for i := range 50 {
		fmt.Fprintf(&body, `<text:h text:outline-level="1">H%d</text:h>`, i)
	}
	res := convertDoc(t, doc{body: body.String()}.pack(t), office.Options{UpdateIndexes: true, MaxPages: 10_000})
	var text strings.Builder
	for _, pg := range res.Pages {
		text.WriteString(pageText(pg) + "\n")
	}
	if n := strings.Count(text.String(), "stored"); n != maxUpdatedIndexes {
		t.Errorf("%d indexes print as stored, want %d", n, maxUpdatedIndexes)
	}
	warned := 0
	for _, w := range res.Warnings {
		if w.Code == warn.LimitReached && w.Effect == warn.Omitted && strings.Contains(w.Message, "print as stored") {
			warned++
		}
	}
	if warned != 1 {
		t.Errorf("warnings = %v, want one of the indexes left as stored", res.Warnings)
	}
}

// TestScanSource_ManyOpenRangesReadTheTextOnce reads the text of each of
// many table of contents ranges of one paragraph, some closed and the
// rest open to its end, without copying the paragraph's text into each
// range as it is read.
func TestScanSource_ManyOpenRangesReadTheTextOnce(t *testing.T) {
	const n = 300
	p := &odf.Element{Name: xmlName(odf.NSText, "p")}
	for i := range n {
		p.Children = append(p.Children, &odf.Element{Name: xmlName(odf.NSText, "toc-mark-start"), Attr: []xml.Attr{xmlAttr(odf.NSText, "id", fmt.Sprint(i))}})
	}
	for i := range n {
		p.Children = append(p.Children, &odf.Element{Text: "ab"})
		if i == 0 {
			// The first range ends after its first text; the others stay
			// open to the paragraph's end.
			p.Children = append(p.Children, &odf.Element{Name: xmlName(odf.NSText, "toc-mark-end"), Attr: []xml.Attr{xmlAttr(odf.NSText, "id", "0")}})
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	var src indexSource
	scanSource(p, indexNeeds{}, &src)
	runtime.ReadMemStats(&after)
	if len(src.marks) != n || src.marks[0].text != "ab" || src.marks[1].text != strings.Repeat("ab", n) {
		t.Fatalf("%d marks, first %q", len(src.marks), src.marks[0].text)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Errorf("reading the ranges allocated %d bytes", got)
	}
}

// TestEntryText_CapsAMarksOrCaptionsText cuts the text an entry takes
// from a mark or a caption at maxEntryText bytes, at a character
// boundary, and keeps a short one whole.
func TestEntryText_CapsAMarksOrCaptionsText(t *testing.T) {
	if got := entryText(" Figure ", "1", ": a picture "); got != "Figure 1: a picture" {
		t.Errorf("short text %q", got)
	}
	long := strings.Repeat("é", maxEntryText)
	for _, parts := range [][]string{{long}, {"Figure ", "1", long}, {"x", long, long}} {
		got := entryText(parts...)
		if len(got) > maxEntryText || !utf8.ValidString(got) || len(got) < maxEntryText-2 {
			t.Errorf("%d bytes, valid %v", len(got), utf8.ValidString(got))
		}
	}
	var src indexSource
	scanSource(&odf.Element{Name: xmlName(odf.NSText, "p"), Children: []*odf.Element{
		{Name: xmlName(odf.NSText, "toc-mark"), Attr: []xml.Attr{xmlAttr(odf.NSText, "string-value", long)}},
		{Name: xmlName(odf.NSText, "toc-mark-start"), Attr: []xml.Attr{xmlAttr(odf.NSText, "id", "r")}},
		{Text: long},
	}}, indexNeeds{}, &src)
	for i, m := range src.marks {
		if len(m.text) > maxEntryText {
			t.Errorf("mark %d holds %d bytes", i, len(m.text))
		}
	}
}

// TestConvert_UpdatedTOCChargesItsEntries charges every entry an index
// builds as it builds it, by the parts its template makes: a template of
// many parts over many headings is refused within its budget, not built
// whole first.
func TestConvert_UpdatedTOCChargesItsEntries(t *testing.T) {
	parts := strings.Repeat(`<text:index-entry-text/><text:index-entry-tab-stop style:type="right"/>`, 500)
	toc := `<text:table-of-content text:name="T"><text:table-of-content-source text:outline-level="10">` +
		`<text:table-of-content-entry-template text:outline-level="1">` + parts + `</text:table-of-content-entry-template>` +
		`</text:table-of-content-source><text:index-body/></text:table-of-content>`
	var body strings.Builder
	body.WriteString(toc)
	for i := range 100 {
		fmt.Fprintf(&body, `<text:h text:outline-level="1">Heading %d</text:h>`, i)
	}
	data := doc{body: body.String()}.pack(t)
	const budget = 32 << 20
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
	defer done()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Convert(ctx, bytes.NewReader(data), fixtureFonts(t), office.Options{UpdateIndexes: true})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Fatalf("Convert: %v, want the budget's refusal", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 8*budget {
		t.Errorf("allocated %d MiB before the refusal", got>>20)
	}
}

// TestConvert_EntryNumberIsSpacedFromItsText separates an updated
// contents entry's chapter number from the text right after it by a
// space, whatever follows the number in the heading, unless the number
// ends with a space itself or something else comes between the two.
//
// # Corpus evidence
//
//   - probe, odt: gotenberg/gotenberg:9.10.3 with updateIndexes prints
//     "[1. Level" for headings of suffix "." followed by a tab, a space or
//     nothing and in label width and position mode, "[1. Level" for suffix
//     ". ", and "[1.|Level" when a span "|" comes between the number and
//     the text.
func TestConvert_EntryNumberIsSpacedFromItsText(t *testing.T) {
	align := func(follow string) string {
		return `<style:list-level-properties text:list-level-position-and-space-mode="label-alignment"><style:list-level-label-alignment text:label-followed-by="` + follow + `" text:list-tab-stop-position="1cm" fo:text-indent="-1cm" fo:margin-left="1cm"/></style:list-level-properties>`
	}
	levels := []struct{ suffix, props string }{
		{".", align("listtab")},
		{".", align("space")},
		{".", align("nothing")},
		{". ", align("nothing")},
		{".", `<style:list-level-properties text:min-label-distance="0.381cm"/>`},
	}
	styles := `<text:outline-style style:name="Outline">`
	var body string
	for i, l := range levels {
		styles += fmt.Sprintf(`<text:outline-level-style text:level="%d" style:num-format="1" style:num-prefix="[" style:num-suffix="%s">%s</text:outline-level-style>`, i+1, l.suffix, l.props)
		body += fmt.Sprintf(`<text:h text:outline-level="%d">Level</text:h>`, i+1)
	}
	styles += `</text:outline-style>`
	toc := func(parts string) string {
		var tm string
		for l := 1; l <= len(levels); l++ {
			tm += fmt.Sprintf(`<text:table-of-content-entry-template text:outline-level="%d">%s</text:table-of-content-entry-template>`, l, parts)
		}
		return `<text:table-of-content text:name="T"><text:table-of-content-source text:outline-level="5">` + tm +
			`</text:table-of-content-source><text:index-body><text:p>stale</text:p></text:index-body></text:table-of-content>`
	}
	cases := []struct {
		name, parts string
		want        []string
	}{
		{"text next", `<text:index-entry-chapter/><text:index-entry-text/>`, []string{"[1. Level", "[1. Level", "[1. Level", "[1. Level", "[1. Level"}},
		{"span between", `<text:index-entry-chapter/><text:index-entry-span>|</text:index-entry-span><text:index-entry-text/>`, []string{"[1.|Level", "[1.|Level", "[1.|Level", "[1. |Level", "[1.|Level"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, doc{styles: styles, body: toc(tc.parts) + body}.pack(t), office.Options{UpdateIndexes: true})
			// The first line is the index's title.
			ls := lines(res.Pages[0])
			if len(ls) < 1+len(tc.want) {
				t.Fatalf("got %d lines", len(ls))
			}
			for i, want := range tc.want {
				if got := strings.TrimSpace(ls[1+i].text); got != want {
					t.Errorf("entry of level %d = %q, want %q", i+1, got, want)
				}
			}
		})
	}
}
