package docx

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// corpusPackage returns the DOCX package of the litho/docx fixture name,
// zipped from its part tree.
func corpusPackage(t *testing.T, name string) []byte {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..", "test", "integration", "corpus", "litho", "docx", "parts", name)
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("reading the parts of %s: %v", name, err)
	}
	return zipFiles(t, files)
}

// styleRefStyles declares the Heading 1 style the STYLEREF tests name.
const styleRefStyles = `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style></w:styles>`

// styleRefField returns a complex field of instruction instr whose cached
// result is "Cached".
func styleRefField(instr string) string {
	return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr + ` </w:instrText></w:r>` +
		`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>Cached</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
}

// TestStyleRef_HeaderFollowsPage prints in a header's STYLEREF the first
// paragraph of the style on each page, the last with \l, else the last
// before the page, else the first after it (ECMA-376 Part 1, 17.16.5.59),
// not the cached result.
func TestStyleRef_HeaderFollowsPage(t *testing.T) {
	t.Parallel()
	head := func(s string) string {
		return `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>` + s + `</w:t></w:r></w:p>`
	}
	para := func(s string) string { return `<w:p><w:r><w:t>` + s + `</w:t></w:r></w:p>` }
	brk := `<w:p><w:r><w:br w:type="page"/></w:r></w:p>`
	body := para("Title") + brk + head("Alpha") + head("Beta") + brk + para("Text") + brk + head("Gamma") +
		`<w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:footerReference w:type="default" r:id="rIdfooter1"/></w:sectPr>`
	extra := map[string]string{
		"word/styles.xml":  styleRefStyles,
		"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p><w:r><w:t xml:space="preserve">H:</w:t></w:r>` + styleRefField(`STYLEREF "Heading 1" \* MERGEFORMAT`) + `</w:p></w:hdr>`,
		"word/footer1.xml": `<w:ftr ` + nsDecl + `><w:p><w:r><w:t xml:space="preserve">F:</w:t></w:r><w:fldSimple w:instr=" STYLEREF Heading1 \l "><w:r><w:t>Cached</w:t></w:r></w:fldSimple></w:p></w:ftr>`,
	}
	doc := convertBytes(t, docx(t, body, extra), office.Options{})
	want := []struct{ head, foot string }{
		{"H:Alpha", "F:Alpha"},
		{"H:Alpha", "F:Beta"},
		{"H:Beta", "F:Beta"},
		{"H:Gamma", "F:Gamma"},
	}
	if len(doc.Pages) != len(want) {
		t.Fatalf("%d pages, want %d: %q", len(doc.Pages), len(want), docText(doc))
	}
	squash := strings.NewReplacer(" ", "", "\n", "")
	for i, pg := range doc.Pages {
		got := squash.Replace(pageText(pg))
		if strings.Contains(got, "Cached") || !strings.Contains(got, want[i].head) || !strings.Contains(got, want[i].foot) {
			t.Errorf("page %d = %q, want %q and %q", i+1, got, want[i].head, want[i].foot)
		}
	}
}

// TestStyleRef_Body keeps the cached result of a body STYLEREF, as Word
// prints the fields of the body.
func TestStyleRef_Body(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>One</w:t></w:r></w:p><w:p>` + styleRefField(`STYLEREF "Heading 1"`) + `</w:p><w:sectPr/>`
	got := docText(convertBytes(t, docx(t, body, map[string]string{"word/styles.xml": styleRefStyles}), office.Options{}))
	if !strings.Contains(got, "Cached") {
		t.Errorf("text %q lacks the cached result", got)
	}
}

// TestStyleRef_GrowsHeader lays out again a page whose running head wraps
// to more lines than the cached one measured, its body moved below the
// taller header, in a bounded number of layouts.
func TestStyleRef_GrowsHeader(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("Long heading words ", 30)
	body := `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>` + long + `</w:t></w:r></w:p><w:p><w:r><w:t>Body</w:t></w:r></w:p>` +
		`<w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="720" w:header="360" w:bottom="720" w:footer="360" w:left="1440" w:right="1440"/></w:sectPr>`
	extra := map[string]string{
		"word/styles.xml":  styleRefStyles,
		"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p>` + styleRefField(`STYLEREF "Heading 1"`) + `</w:p></w:hdr>`,
	}
	doc := convertBytes(t, docx(t, body, extra), office.Options{})
	if len(doc.Pages) != 1 {
		t.Fatalf("%d pages", len(doc.Pages))
	}
	// The header's lines end above the first line of the body, which
	// repeats the heading's first words.
	lines := strings.Split(pageText(doc.Pages[0]), "\n")
	headLines := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "Long heading") {
			headLines++
		}
	}
	if headLines < 4 {
		t.Fatalf("%d lines start with the heading, want the header's and the body's: %q", headLines, lines)
	}
	lastHead, firstBody := 0.0, 1e9
	for _, pt := range placedTexts(doc.Pages[0].Content, 0) {
		if !strings.HasPrefix(glyphText(pt.text), "Long") {
			continue
		}
		if pt.text.Parent == nil {
			lastHead = max(lastHead, pt.y)
		} else {
			firstBody = min(firstBody, pt.y)
		}
	}
	if firstBody <= lastHead {
		t.Errorf("the body's first line at %.1f is not below the header's last at %.1f", firstBody, lastHead)
	}
}

// placedText is a text run and the page height of its origin.
type placedText struct {
	text *typeset.Text
	y    float64
}

// placedTexts returns the text runs of frags, groups opened and moved by
// their translation, dy the groups' around frags.
func placedTexts(frags []typeset.Fragment, dy float64) []placedText {
	var out []placedText
	for _, f := range frags {
		switch v := f.(type) {
		case *typeset.Text:
			out = append(out, placedText{v, v.Origin.Y + dy})
		case *typeset.Group:
			out = append(out, placedTexts(v.Content, dy+v.Transform.F)...)
		}
	}
	return out
}

// artifactText returns the text of a page's runs outside the structure
// tree, its headers and footers, runs joined by a space.
func artifactText(pg *typeset.Page) string {
	var parts []string
	for _, pt := range placedTexts(pg.Content, 0) {
		if pt.text.Parent == nil {
			parts = append(parts, glyphText(pt.text))
		}
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

// TestStyleRef_Fixtures states the running heads Word prints for the
// litho/docx fixtures that hold one, which pass the rig's thresholds with
// the cached text.
func TestStyleRef_Fixtures(t *testing.T) {
	t.Parallel()
	fonts := pinnedFonts(t)
	for _, tt := range []struct {
		name string
		want []string
	}{
		// The cover prints no header; the contents page holds no Heading
		// 1, and Word takes the next one.
		{"sink-report", []string{"", "Executive summary", "Executive summary", "Financial results", "Outlook"}},
		// The third page's header shows the Heading 1 on that page.
		{"headers-content", []string{"", "", "Floating header image anchored to the page; Section 2 header: floating picture and STYLEREF", "", ""}},
	} {
		doc, err := Convert(context.Background(), bytes.NewReader(corpusPackage(t, tt.name)), fonts, office.Options{})
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		for i, w := range tt.want {
			if w == "" || i >= len(doc.Pages) {
				continue
			}
			got := artifactText(doc.Pages[i])
			if !strings.Contains(got, w) {
				t.Errorf("%s page %d = %q, want %q", tt.name, i+1, got, w)
			}
		}
		if got := docText(doc); strings.Contains(got, "Chapter title") {
			t.Errorf("%s shows the cached result: %q", tt.name, got)
		}
	}
}

// TestStyleRef_CharacterStyle prints in a header's STYLEREF of a
// character style the text of the body's run of that style.
//
// # Corpus evidence
//
//   - probe, docx: Word prints "strong word", a run of the character
//     style Strong, for STYLEREF "Strong" in the header of every page.
func TestStyleRef_CharacterStyle(t *testing.T) {
	t.Parallel()
	styles := `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="character" w:styleId="Strong"><w:name w:val="Strong"/><w:rPr><w:b/></w:rPr></w:style></w:styles>`
	body := `<w:p><w:r><w:t xml:space="preserve">A </w:t></w:r><w:r><w:rPr><w:rStyle w:val="Strong"/></w:rPr><w:t>strong word</w:t></w:r></w:p>` +
		`<w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/></w:sectPr>`
	extra := map[string]string{
		"word/styles.xml":  styles,
		"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p>` + styleRefField(`STYLEREF "Strong"`) + `</w:p></w:hdr>`,
	}
	doc := convertBytes(t, docx(t, body, extra), office.Options{})
	if got := artifactText(doc.Pages[0]); got != "strong word" {
		t.Errorf("header %q, want %q", got, "strong word")
	}
}

// TestStyleRef_CharacterStyleStretch prints in a header's STYLEREF of a
// character style the adjacent runs of that style as one text, up to a
// run of another style or a plain run (see document.recordRunRef).
func TestStyleRef_CharacterStyleStretch(t *testing.T) {
	t.Parallel()
	styles := `<w:styles ` + nsDecl + `><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="character" w:styleId="Strong"><w:name w:val="Strong"/><w:rPr><w:b/></w:rPr></w:style>` +
		`<w:style w:type="character" w:styleId="Emph"><w:name w:val="Emph"/><w:rPr><w:i/></w:rPr></w:style></w:styles>`
	run := func(style, text string) string {
		rpr := ``
		if style != "" {
			rpr = `<w:rPr><w:rStyle w:val="` + style + `"/></w:rPr>`
		}
		return `<w:r>` + rpr + `<w:t xml:space="preserve">` + text + `</w:t></w:r>`
	}
	for _, tc := range []struct{ name, para, want string }{
		{"adjacent", run("", "A ") + run("Strong", "Alpha ") + run("Strong", "Beta") + run("", " c ") + run("Strong", "Gamma"), "Alpha Beta"},
		{"other style", run("Strong", "Delta") + run("Emph", "Epsilon") + run("Strong", "Zeta"), "Delta"},
		{"plain space", run("Strong", "Eta") + run("", " ") + run("Strong", "Theta"), "Eta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := `<w:p>` + tc.para + `</w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/></w:sectPr>`
			extra := map[string]string{
				"word/styles.xml":  styles,
				"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p>` + styleRefField(`STYLEREF "Strong"`) + `</w:p></w:hdr>`,
			}
			doc := convertBytes(t, docx(t, body, extra), office.Options{})
			if got := artifactText(doc.Pages[0]); got != tc.want {
				t.Errorf("header %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStyleRef_OnPageAtScale answers a field on every page of a long
// document from an index of its paragraphs: the first paragraph of the
// style on the page, the last with \l, else the last before the page,
// else the first after it, each lookup without a scan of every paragraph.
func TestStyleRef_OnPageAtScale(t *testing.T) {
	t.Parallel()
	const paras, pages = maxStyleRefParas, 10_000
	r := &styleRefs{}
	anchors := map[string]typeset.Dest{}
	for i := range paras {
		id := "p" + strconv.Itoa(i)
		name := "heading 1"
		if i%3 == 0 {
			name = "other"
		}
		r.paras = append(r.paras, refPara{node: &layout.Node{ID: id, Children: []*layout.Node{{Kind: layout.Text, Text: id}}}, name: name, id: name})
		// Pages 1 to 9 hold no paragraph; the others hold ten each.
		anchors[id] = typeset.Dest{Page: 10 + i/10}
	}
	r.setAnchors(anchors)
	start := time.Now()
	for page := 1; page <= pages; page++ {
		first, ok := r.onPage(styleRef{style: "heading 1"}, page)
		last, okLast := r.onPage(styleRef{style: "heading 1", last: true}, page)
		if !ok || !okLast {
			t.Fatalf("page %d: no paragraph", page)
		}
		if page < 10 && (first != "p1" || last != "p1") {
			t.Errorf("page %d: %q and %q, want the first after it, p1", page, first, last)
		}
		if page >= 10 && page < 10+paras/10 {
			base := (page - 10) * 10
			wantFirst, wantLast := base, base+9
			if wantFirst%3 == 0 {
				wantFirst++
			}
			if wantLast%3 == 0 {
				wantLast--
			}
			if first != "p"+strconv.Itoa(wantFirst) || last != "p"+strconv.Itoa(wantLast) {
				t.Errorf("page %d: %q and %q, want p%d and p%d", page, first, last, wantFirst, wantLast)
			}
		}
	}
	lastHeading := paras - 1
	for lastHeading%3 == 0 {
		lastHeading--
	}
	if got, _ := r.onPage(styleRef{style: "heading 1"}, 10+paras/10); got != "p"+strconv.Itoa(lastHeading) {
		t.Errorf("past the last page: %q, want the last before it", got)
	}
	if d := time.Since(start); d > testlimit.Duration(5*time.Second) {
		t.Errorf("%d pages answered in %v", pages, d)
	}
}
