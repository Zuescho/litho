package docx

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// tocStyles are heading and "toc n" styles, and two styles a \t switch
// may name.
var tocStyles = stylesPart(`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:pPr><w:outlineLvl w:val="1"/></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading4"><w:name w:val="heading 4"/><w:pPr><w:outlineLvl w:val="3"/></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="TOC1"><w:name w:val="toc 1"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/><w:pPr><w:ind w:left="400"/></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="TableofFigures"><w:name w:val="table of figures"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="MyTitle"><w:name w:val="My Title"/></w:style>`)

// staleTOC returns a TOC field of instr whose stored result lists a
// heading since renamed, one removed and a wrong page number, the field
// ending in a paragraph of its own.
func staleTOC(instr string) string {
	entry := func(text, page, mark string) string {
		return `<w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="` + mark + `"><w:r><w:t>` + text + `</w:t></w:r><w:r><w:tab/></w:r>` +
			`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF ` + mark + ` \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + page + `</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p>`
	}
	first := strings.Replace(entry("Old one", "9", "_Toc1"), `<w:hyperlink`, `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> `+instr+` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:hyperlink`, 1)
	return `<w:p><w:r><w:t>Contents</w:t></w:r></w:p>` + first + entry("Removed", "3", "_Toc9") + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
}

// tocBody is the headings and paragraphs the tables are built from: One
// (level 1, page 1), Two (level 2, page 2), Four (level 4), a paragraph of
// the style My Title, one of an outline level of its own (2), and a
// heading of no text.
func tocBody() string {
	h := func(style, mark, text string, pageBreak bool) string {
		ppr := `<w:pStyle w:val="` + style + `"/>`
		if pageBreak {
			ppr += `<w:pageBreakBefore/>`
		}
		return `<w:p><w:pPr>` + ppr + `</w:pPr><w:bookmarkStart w:id="1" w:name="` + mark + `"/><w:r><w:t>` + text + `</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	}
	return h("Heading1", "_Toc1", "One", false) + `<w:p><w:r><w:t>Body.</w:t></w:r></w:p>` +
		h("Heading2", "_Toc2", "Two", true) + h("Heading4", "_Toc4", "Four", false) +
		`<w:p><w:pPr><w:pStyle w:val="MyTitle"/></w:pPr><w:r><w:t>Styled</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:outlineLvl w:val="1"/></w:pPr><w:r><w:t>Own level</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr></w:p>`
}

// entries returns the lines of a page from the second on, the line after
// the table's title, up to the first line holding no dot leader nor
// page number, its spaces dropped and a leader written as one dot.
func entries(pg *typeset.Page) string {
	leader := regexp.MustCompile(`\.{2,}`)
	lines := strings.Split(pageText(pg), "\n")
	var out []string
	for _, l := range lines[1:] {
		l = leader.ReplaceAllString(strings.Join(strings.Fields(l), ""), ".")
		if l == "One" || l == "Body." {
			break
		}
		out = append(out, l)
	}
	return strings.Join(out, "|")
}

// TestConvert_UpdatedTOCBySwitches rebuilds a stale table of contents from
// the document by its switches, as Word's update does (ECMA-376 Part 1,
// 17.16.5.68): \o from the outline levels the styles set, \u from those
// the paragraphs set, \t from the styles it names, \n leaving page
// numbers out, \p separating them by its character, a heading of no text
// making no entry; without the update the stored entries print.
//
// # Corpus evidence
//
//   - probe, docx: gotenberg/gotenberg:9.10.3 with updateIndexes drops
//     the stored entries of a stale table and lists the headings of
//     levels 1 to 3 with their pages, a paragraph of a \t style at its
//     level, and no page numbers for the levels \n names.
func TestConvert_UpdatedTOCBySwitches(t *testing.T) {
	cases := []struct {
		instr, want string
	}{
		{`TOC \o "1-3" \h \z \u`, "One.1|Two.2|Ownlevel.2"},
		{`TOC \o "1-3"`, "One.1|Two.2"},
		{`TOC \o "1-1" \t "My Title,2"`, "One.1|Styled.2"},
		{`TOC \o "1-3" \n "2-2"`, "One.1|Two"},
		{`TOC \o "1-3" \p "-"`, "One-1|Two-2"},
		{`TOC \t "heading 4,1"`, "Four.2"},
		{`TOC \h`, "One.1|Two.2|Four.2"},
	}
	for _, tc := range cases {
		t.Run(tc.instr, func(t *testing.T) {
			data := docx(t, staleTOC(tc.instr)+tocBody(), map[string]string{"word/styles.xml": tocStyles})
			doc := convertBytes(t, data, office.Options{UpdateIndexes: true})
			if got := entries(doc.Pages[0]); got != tc.want {
				t.Errorf("entries %q, want %q", got, tc.want)
			}
			stored := convertBytes(t, data, office.Options{})
			if got := entries(stored.Pages[0]); got != "Oldone9|Removed3" {
				t.Errorf("stored entries %q", got)
			}
		})
	}
}

// TestConvert_UpdatedTOCLinksAndOutline links the entries of a table of
// \h to their headings, writes no link without it, and leaves the
// outline as the headings make it.
func TestConvert_UpdatedTOCLinksAndOutline(t *testing.T) {
	for _, tc := range []struct {
		instr string
		links int
	}{{`TOC \o "1-3" \h`, 2}, {`TOC \o "1-3"`, 0}} {
		data := docx(t, staleTOC(tc.instr)+tocBody(), map[string]string{"word/styles.xml": tocStyles})
		doc := convertBytes(t, data, office.Options{UpdateIndexes: true})
		if n := len(doc.Pages[0].Links); n != tc.links {
			t.Errorf("%s: %d links, want %d", tc.instr, n, tc.links)
		}
		for _, l := range doc.Pages[0].Links {
			if l.Dest == nil || l.Dest.Page < 1 {
				t.Errorf("%s: a link leads nowhere", tc.instr)
			}
		}
		stored := convertBytes(t, data, office.Options{})
		if fmt.Sprint(outlineTitles(doc.Outline)) != fmt.Sprint(outlineTitles(stored.Outline)) {
			t.Errorf("%s: outline %v, stored %v", tc.instr, outlineTitles(doc.Outline), outlineTitles(stored.Outline))
		}
	}
}

// outlineTitles returns the titles of an outline, depth first.
func outlineTitles(o []typeset.Outline) []string {
	var out []string
	for _, e := range o {
		out = append(out, e.Title)
		out = append(out, outlineTitles(e.Kids)...)
	}
	return out
}

// TestConvert_UpdatedTOCInControlAndCaptions rebuilds a table inside a
// content control, and a table of figures from the captions its SEQ
// identifier numbers, the full caption under \c and the text after the
// number under \a.
func TestConvert_UpdatedTOCInControlAndCaptions(t *testing.T) {
	sdt := `<w:sdt><w:sdtPr><w:docPartObj><w:docPartGallery w:val="Table of Contents"/></w:docPartObj></w:sdtPr><w:sdtContent>` + staleTOC(`TOC \o "1-2" \h`) + `</w:sdtContent></w:sdt>`
	doc := convertBytes(t, docx(t, sdt+tocBody(), map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true})
	if got := entries(doc.Pages[0]); got != "One.1|Two.2" {
		t.Errorf("entries in a control %q", got)
	}
	caption := func(n, text string) string {
		return `<w:p><w:r><w:t xml:space="preserve">Figure </w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> SEQ Figure \* ARABIC </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + n + `</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t xml:space="preserve">: ` + text + `</w:t></w:r></w:p>`
	}
	for _, tc := range []struct{ sw, want string }{{`\c "Figure"`, "Figure1:First.1|Figure2:Second.2"}, {`\a "Figure"`, "First.1|Second.2"}} {
		tof := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \h ` + tc.sw + ` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>Stale caption</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
		body := `<w:p><w:r><w:t>Figures</w:t></w:r></w:p>` + tof + `<w:p><w:r><w:t>Body.</w:t></w:r></w:p>` + caption("1", "First") + `<w:p><w:pPr><w:pageBreakBefore/></w:pPr></w:p>` + caption("2", "Second")
		doc := convertBytes(t, docx(t, body, map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true})
		if got := entries(doc.Pages[0]); got != tc.want {
			t.Errorf("%s: entries %q, want %q", tc.sw, got, tc.want)
		}
	}
}

// TestConvert_UpdatedTOCSettlesPages numbers the entries of a table that
// grows past its page, moving the headings after it, with the pages
// they land on once the table is laid out.
func TestConvert_UpdatedTOCSettlesPages(t *testing.T) {
	var body strings.Builder
	for i := range 80 {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:bookmarkStart w:id="%d" w:name="_Toc%d"/><w:r><w:t>H%d</w:t></w:r><w:bookmarkEnd w:id="%d"/></w:p>`, i, i, i, i)
	}
	data := docx(t, staleTOC(`TOC \o "1-1" \h`)+body.String(), map[string]string{"word/styles.xml": tocStyles})
	doc := convertBytes(t, data, office.Options{UpdateIndexes: true})
	// Each heading's entry names the page its heading's link leads to.
	links := map[string]int{}
	for _, pg := range doc.Pages {
		for _, l := range pg.Links {
			if l.Dest != nil {
				links[fmt.Sprint(len(links))] = l.Dest.Page
			}
		}
	}
	text := strings.ReplaceAll(docText(doc), "\f", "\n")
	for i := range 80 {
		re := regexp.MustCompile(fmt.Sprintf(`(?m)^H%d\.+\s*(\d+)$`, i))
		m := re.FindStringSubmatch(strings.ReplaceAll(text, " ", ""))
		if m == nil {
			t.Fatalf("no entry for H%d", i)
		}
		if want := fmt.Sprint(links[fmt.Sprint(i)]); m[1] != want {
			t.Errorf("H%d: page %s, its link leads to %s", i, m[1], want)
		}
	}
}

// TestConvert_UpdatedTOCKeepsUnendedField prints the stored result of a
// TOC field that never ends, and the rest of the document after it.
func TestConvert_UpdatedTOCKeepsUnendedField(t *testing.T) {
	body := strings.Replace(staleTOC(`TOC \o "1-3"`), `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`, "", 1) + tocBody()
	doc := convertBytes(t, docx(t, body, map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true})
	if got := docText(doc); !strings.Contains(got, "Old one") || !strings.Contains(got, "Styled") {
		t.Errorf("text %q", got)
	}
}

// TestConvert_UpdatedTOCCapsItsEntries takes the entries of a table of
// contents from the first office.MaxIndexEntries headings of a document of
// one heading more, with the warning of that cap.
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
	var body strings.Builder
	body.WriteString(staleTOC(`TOC \o "1-1"`))
	for i := range office.MaxIndexEntries + 1 {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>H%d</w:t></w:r></w:p>`, i)
	}
	doc := convertBytes(t, docx(t, body.String(), map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true, MaxPages: 100_000})
	found := false
	for _, w := range doc.Warnings {
		found = found || w.Code == warn.LimitReached && strings.Contains(w.Message, "take entries from")
	}
	if !found {
		t.Error("no warning of the cap on the paragraphs entries come from")
	}
	if n := tocEntries(doc); n != office.MaxIndexEntries {
		t.Errorf("%d entries, want %d", n, office.MaxIndexEntries)
	}
}

// TestConvert_UpdatedTOCCapsEntriesInAll stops the entries of the tables
// of contents at office.MaxIndexEntries in all, with the warning of that
// cap: two tables over half as many headings and one more, each source
// under the cap, hold one entry past it twice over.
func TestConvert_UpdatedTOCCapsEntriesInAll(t *testing.T) {
	if testing.Short() {
		t.Skip("lays out a long document")
	}
	// As in TestConvert_UpdatedTOCCapsItsEntries: the pages are held at
	// once. Not parallel: the setting is the process's.
	defer runtime.GC()
	defer debug.SetGCPercent(debug.SetGCPercent(20))
	var body strings.Builder
	body.WriteString(staleTOC(`TOC \o "1-1"`) + staleTOC(`TOC \o "1-1"`))
	for i := range office.MaxIndexEntries/2 + 1 {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>H%d</w:t></w:r></w:p>`, i)
	}
	doc := convertBytes(t, docx(t, body.String(), map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true, MaxPages: 100_000})
	found := false
	for _, w := range doc.Warnings {
		found = found || w.Code == warn.LimitReached && strings.Contains(w.Message, "hold more than")
	}
	if !found {
		t.Error("no warning of the cap on the entries")
	}
	if n := tocEntries(doc); n != office.MaxIndexEntries {
		t.Errorf("%d entries, want %d", n, office.MaxIndexEntries)
	}
}

// TestTOCReadStoredCapsThePages keeps the page numbers of the first
// office.MaxIndexEntries PAGEREF fields of a stored table of one more. The
// cap shows in no output: the update writes every entry's page number from
// the layout, the stored one only starting it.
func TestTOCReadStoredCapsThePages(t *testing.T) {
	t.Parallel()
	ev := make([]fieldEvent, 0, 5*(office.MaxIndexEntries+1))
	for i := range office.MaxIndexEntries + 1 {
		ev = append(ev,
			fieldEvent{kind: 'b'},
			fieldEvent{kind: 'i', text: fmt.Sprintf(" PAGEREF _Toc%d \\h ", i)},
			fieldEvent{kind: 's'},
			fieldEvent{kind: 't', text: "7"},
			fieldEvent{kind: 'e'},
		)
	}
	var tc tocs
	tc.readStored(ev)
	if len(tc.stored) != office.MaxIndexEntries {
		t.Errorf("%d page numbers kept, want %d", len(tc.stored), office.MaxIndexEntries)
	}
	if got := tc.stored["_Toc0"]; got != "7" {
		t.Errorf("_Toc0 kept %q, want %q", got, "7")
	}
}

// tocEntries counts the lines of doc with a dot leader, the entries of
// its tables of contents.
func tocEntries(doc *typeset.Document) int {
	n := 0
	for _, pg := range doc.Pages {
		for _, l := range strings.Split(pageText(pg), "\n") {
			if strings.Contains(l, "..") {
				n++
			}
		}
	}
	return n
}

// TestConvert_NoTOCSameUnderUpdate converts a document without a table
// of contents to the same pages under both values.
func TestConvert_NoTOCSameUnderUpdate(t *testing.T) {
	data := docx(t, tocBody(), map[string]string{"word/styles.xml": tocStyles})
	a, b := convertBytes(t, data, office.Options{}), convertBytes(t, data, office.Options{UpdateIndexes: true})
	if docText(a) != docText(b) {
		t.Errorf("text %q, %q", docText(a), docText(b))
	}
}

// TestConvert_UpdatedTOCCapsTheFields rebuilds at most maxTOCFields
// tables of a document of many, the rest printing as stored, so that
// a document of many tables over many headings costs no more than the
// cap's worth of tables.
func TestConvert_UpdatedTOCCapsTheFields(t *testing.T) {
	var body strings.Builder
	for range 2 * maxTOCFields {
		body.WriteString(`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-1" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>stored</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`)
	}
	for i := range 50 {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>H%d</w:t></w:r></w:p>`, i)
	}
	doc := convertBytes(t, docx(t, body.String(), map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true, MaxPages: 10_000})
	text := docText(doc)
	if n := strings.Count(text, "stored"); n != maxTOCFields {
		t.Errorf("%d tables print as stored, want %d", n, maxTOCFields)
	}
	if n := strings.Count(text, "H49"); n != maxTOCFields+1 {
		t.Errorf("H49 printed %d times, want %d", n, maxTOCFields+1)
	}
	warned := 0
	for _, w := range doc.Warnings {
		if w.Code == warn.LimitReached && w.Effect == warn.Omitted && strings.Contains(w.Message, "print as stored") {
			warned++
		}
	}
	if warned != 1 {
		t.Errorf("warnings = %v, want one of the tables left as stored", doc.Warnings)
	}
}

// TestConvert_UpdatedTOCRelaysOutAShortDocument lays out again a short
// document whose stored page number is wrong, its entry's dot leader
// drawing more glyphs than its text: the layout dropped gives back what
// its pages held, and no more.
func TestConvert_UpdatedTOCRelaysOutAShortDocument(t *testing.T) {
	body := staleTOC(`TOC \o "1-1"`) + `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:bookmarkStart w:id="1" w:name="_Toc1"/><w:r><w:t>One</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 256 << 20})
	defer done()
	doc, err := Convert(ctx, bytes.NewReader(docx(t, body, map[string]string{"word/styles.xml": tocStyles})), testFonts(t), office.Options{UpdateIndexes: true})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if mem.Held() < 0 {
		t.Errorf("the budget holds %d bytes", mem.Held())
	}
	if got := entries(doc.Pages[0]); got != "One.1" {
		t.Errorf("entries %q", got)
	}
}

// TestConvert_UpdatedTOCWithinABookmark lists under \b the paragraphs from
// the one its bookmark starts in to the one its end, matched by id, is in.
func TestConvert_UpdatedTOCWithinABookmark(t *testing.T) {
	body := strings.Replace(tocBody(), `<w:r><w:t>Two</w:t></w:r>`, `<w:bookmarkStart w:id="50" w:name="part"/><w:r><w:t>Two</w:t></w:r>`, 1)
	body = strings.Replace(body, `<w:r><w:t>Own level</w:t></w:r>`, `<w:r><w:t>Own level</w:t></w:r><w:bookmarkEnd w:id="50"/>`, 1)
	doc := convertBytes(t, docx(t, staleTOC(`TOC \o "1-3" \u \b "part"`)+body, map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true})
	if got := entries(doc.Pages[0]); got != "Two.2|Ownlevel.2" {
		t.Errorf("entries %q", got)
	}
}

// TestConvert_UpdatedTOCIgnoresTheBodysEnd builds the entries of a table
// whose body ends with a page break, or with a field left open, as
// entries of their own: the break and the field belong to the end of the
// body.
func TestConvert_UpdatedTOCIgnoresTheBodysEnd(t *testing.T) {
	for name, end := range map[string]string{
		"break": `<w:p><w:r><w:t>Last</w:t></w:r><w:r><w:br w:type="page"/></w:r></w:p>`,
		"field": `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGE </w:instrText></w:r></w:p>`,
	} {
		doc := convertBytes(t, docx(t, staleTOC(`TOC \o "1-3"`)+tocBody()+end, map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true})
		if got := entries(doc.Pages[0]); got != "One.1|Two.2" {
			t.Errorf("%s: entries %q", name, got)
		}
	}
}

// TestSourceRuns_CapsAnEntrysText copies at most four times
// maxOutlineTitleRunes bytes of a heading's text, and as many runs, into
// its entry: a heading of one run of many texts, or of one long text,
// would otherwise be copied whole by every table rebuilt.
func TestSourceRuns_CapsAnEntrysText(t *testing.T) {
	limit := 4 * maxOutlineTitleRunes
	text := func(s string) *ooxml.Element {
		el := wEl("t", nil)
		el.Text = s
		return el
	}
	many := wEl("r", nil)
	for range 20_000 {
		many.Children = append(many.Children, text("ab"))
	}
	for name, p := range map[string]*ooxml.Element{
		"many texts":  wEl("p", nil, many),
		"long text":   wEl("p", nil, wEl("r", nil, text(strings.Repeat("é", 100_000)))),
		"empty texts": wEl("p", nil, wEl("r", nil, slices.Repeat([]*ooxml.Element{text("")}, 20_000)...)),
	} {
		runs := (&document{}).sourceRuns(tocSource{p: p}, tocSwitches{})
		size := 0
		for _, r := range runs {
			s := r.Child(w, "t").Text
			if !utf8.ValidString(s) {
				t.Errorf("%s: text cut inside a character", name)
			}
			size += len(s)
		}
		if len(runs) > limit || size > limit {
			t.Errorf("%s: %d runs, %d bytes, want at most %d of each", name, len(runs), size, limit)
		}
	}
	short := (&document{}).sourceRuns(tocSource{p: wEl("p", nil, wEl("r", nil, text("Heading")))}, tocSwitches{})
	if len(short) != 1 || short[0].Child(w, "t").Text != "Heading" {
		t.Errorf("a short heading's runs %v", short)
	}
}
