package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// blankPagesDOCX returns a DOCX of a title page and three chapters, each a
// section of type kind (oddPage or evenPage), every page's footer showing
// its page number as "on N", which the page's text starts with.
func blankPagesDOCX(t *testing.T, kind string) []byte {
	t.Helper()
	w := `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	sect := func(typ string) string {
		return `<w:sectPr><w:footerReference w:type="default" r:id="rIdF"/><w:type w:val="` + typ + `"/></w:sectPr>`
	}
	body := `<w:p><w:r><w:t>Title</w:t></w:r></w:p><w:p><w:pPr>` + sect("nextPage") + `</w:pPr></w:p>`
	for i, name := range []string{"one", "two", "three"} {
		body += `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>Chapter ` + name + `</w:t></w:r></w:p>`
		if i < 2 {
			body += `<w:p><w:pPr>` + sect(kind) + `</w:pPr></w:p>`
		}
	}
	return zipParts(t, map[string]string{
		"[Content_Types].xml": `<Types ` + ctNS + `>` + ctXML +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
			`<Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`,
		"_rels/.rels":                  `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="` + relDoc + `" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<Relationships ` + relsNS + `><Relationship Id="rIdF" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/></Relationships>`,
		"word/document.xml":            `<w:document ` + w + `><w:body>` + body + sect(kind) + `</w:body></w:document>`,
		"word/footer1.xml":             `<w:ftr ` + w + `><w:p><w:r><w:t xml:space="preserve">on </w:t></w:r><w:fldSimple w:instr=" PAGE "><w:r><w:t>1</w:t></w:r></w:fldSimple></w:p></w:ftr>`,
	})
}

// pagesText converts c and returns the text of each page.
func pagesText(t *testing.T, c *Conversion) ([]string, *Reader) {
	t.Helper()
	ctx := context.Background()
	var out bytes.Buffer
	if _, err := c.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	n, err := r.PageCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	texts := make([]string, n)
	for i := range n {
		txt, err := r.ExtractText(ctx, i+1, WithArtifacts())
		if err != nil {
			t.Fatal(err)
		}
		texts[i] = strings.Join(strings.Fields(txt), " ")
	}
	return texts, r
}

// TestConvert_BlankPages locks WithBlankPages on a DOCX whose sections
// start on odd or even pages: true, the default, writes the blank pages
// Word prints; false leaves them out, the pages keeping their numbers, a
// page range counting the pages written, the outline leading to the
// headings.
//
// # Corpus evidence
//
//   - probe, docx: gotenberg/gotenberg:9.10.3 (LibreOffice 26.8.3.1)
//     with IsSkipEmptyPages false prints three chapters of oddPage
//     sections on pages 3, 5 and 7 of 7 with blank pages between; with it
//     true, on four pages numbered 1, 3, 5 and 7 of 7, and a page range
//     2-3 prints those numbered 3 and 5. evenPage sections print on pages
//     2, 4 and 6 of 6, and on four pages without the blanks.
func TestConvert_BlankPages(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	for _, tc := range []struct {
		kind  string
		keep  bool
		spec  string
		pages []string
	}{
		{"oddPage", true, "", []string{"on 1 Title", "", "on 3 Chapter one", "", "on 5 Chapter two", "", "on 7 Chapter three"}},
		{"oddPage", false, "", []string{"on 1 Title", "on 3 Chapter one", "on 5 Chapter two", "on 7 Chapter three"}},
		{"oddPage", false, "2-3", []string{"on 3 Chapter one", "on 5 Chapter two"}},
		{"oddPage", true, "2-3", []string{"", "on 3 Chapter one"}},
		{"evenPage", false, "", []string{"on 1 Title", "on 2 Chapter one", "on 4 Chapter two", "on 6 Chapter three"}},
		{"evenPage", false, "!1", []string{"on 2 Chapter one", "on 4 Chapter two", "on 6 Chapter three"}},
	} {
		name := fmt.Sprintf("%s keep %t %q", tc.kind, tc.keep, tc.spec)
		opts := []WordProcessingOption{fonts, WithBlankPages(tc.keep)}
		if tc.spec != "" {
			opts = append(opts, WithPageRanges(tc.spec))
		}
		got, r := pagesText(t, FromDOCX(bytes.NewReader(blankPagesDOCX(t, tc.kind)), opts...))
		if strings.Join(got, "|") != strings.Join(tc.pages, "|") {
			t.Errorf("%s: pages %q, want %q", name, got, tc.pages)
		}
		if tc.spec != "" {
			continue
		}
		marks, err := r.Bookmarks(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var at []string
		for _, m := range marks {
			at = append(at, fmt.Sprintf("%s>%d", m.Title, m.PageNumber))
		}
		for _, m := range marks {
			if p := m.PageNumber; p < 1 || p > len(got) || !strings.HasSuffix(got[p-1], m.Title) {
				t.Errorf("%s: outline %q", name, at)
				break
			}
		}
		if len(marks) != 3 {
			t.Errorf("%s: outline %q, want the three chapters", name, at)
		}
	}
}

// TestConvert_BlankPagesODT locks WithBlankPages(false) on an ODT whose
// chapters break to an odd page: the blank pages go.
func TestConvert_BlankPagesODT(t *testing.T) {
	t.Parallel()
	auto := `<style:style style:name="P1" style:family="paragraph"><style:paragraph-properties fo:break-before="odd-page"/></style:style>`
	body := `<text:p>Title</text:p>`
	for _, name := range []string{"one", "two"} {
		body += `<text:p text:style-name="P1">Chapter ` + name + `</text:p>`
	}
	src := wordODT(auto, body)
	fonts := WithConvertFontDirs(convertFontDir(t))
	got, _ := pagesText(t, FromODT(strings.NewReader(src), fonts))
	if want := "Title||Chapter one||Chapter two"; strings.Join(got, "|") != want {
		t.Errorf("kept: pages %q, want %q", got, want)
	}
	got, _ = pagesText(t, FromODT(strings.NewReader(src), fonts, WithBlankPages(false)))
	if want := "Title|Chapter one|Chapter two"; strings.Join(got, "|") != want {
		t.Errorf("left out: pages %q, want %q", got, want)
	}
}

// TestConvert_BlankPagesRangeCountsWrittenPages checks that a page range
// past the pages written, the blank pages left out, fails as an option
// error.
func TestConvert_BlankPagesRangeCountsWrittenPages(t *testing.T) {
	t.Parallel()
	c := FromDOCX(bytes.NewReader(blankPagesDOCX(t, "oddPage")), WithConvertFontDirs(convertFontDir(t)), WithBlankPages(false), WithPageRanges("5"))
	if _, err := c.WriteTo(context.Background(), &bytes.Buffer{}); !errors.Is(err, ErrInvalidConvertOptions) {
		t.Errorf("WriteTo: %v, want ErrInvalidConvertOptions", err)
	}
}
