package docx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// lineNumbers returns the line numbers printed on pg, the artifacts left
// of the text area that starts at left, top to bottom.
func lineNumbers(pg *typeset.Page, left float64) []string {
	var out []string
	for _, pt := range placedTexts(pg.Content, 0) {
		if pt.text.Parent == nil && pt.text.Origin.X < left {
			out = append(out, glyphText(pt.text))
		}
	}
	return out
}

// TestLineNumbers_Section numbers every countBy-th line of the body left
// of the text, as artifacts, counting from start + 1 and again on each
// page, leaving out tables and the paragraphs that suppress their
// numbers (ECMA-376 Part 1, 17.6.8 lnNumType, 17.3.1.34).
func TestLineNumbers_Section(t *testing.T) {
	t.Parallel()
	p := func(s string) string { return `<w:p><w:r><w:t>` + s + `</w:t></w:r></w:p>` }
	body := p("one") + p("two") + `<w:p><w:pPr><w:suppressLineNumbers/></w:pPr><w:r><w:t>skip</w:t></w:r></w:p>` +
		`<w:tbl><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		p("three") + p("four") + `<w:p><w:r><w:br w:type="page"/><w:t>five</w:t></w:r></w:p>` + p("six") +
		`<w:sectPr><w:pgMar w:top="1440" w:left="1440" w:bottom="1440" w:right="1440"/><w:lnNumType w:countBy="2" w:start="10"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	if len(doc.Pages) != 2 {
		t.Fatalf("%d pages", len(doc.Pages))
	}
	// Page 1 counts one, two, three, four from 11: 12 and 14; page 2
	// restarts: five 11, six 12.
	want := [][]string{{"12", "14"}, {"12"}}
	for i, pg := range doc.Pages {
		if got := lineNumbers(pg, 72); strings.Join(got, ",") != strings.Join(want[i], ",") {
			t.Errorf("page %d numbers %q, want %q", i+1, got, want[i])
		}
	}
}

// TestLineNumbers_Fixtures states the line numbers Word prints on the
// litho/docx fixtures that number their lines, which pass the rig's
// thresholds without them.
func TestLineNumbers_Fixtures(t *testing.T) {
	t.Parallel()
	fonts := pinnedFonts(t)
	for _, tt := range []struct {
		name string
		want [][]string
	}{
		{"sections-line-numbering", [][]string{
			{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14", "15"},
			{"20", "25", "30"},
			{"2", "4", "6", "8", "10", "12", "14", "16", "18", "20", "22", "24", "26"},
		}},
		{"sink-contract", [][]string{{"5", "10", "15", "20", "25"}, nil, nil}},
	} {
		doc, err := Convert(context.Background(), bytes.NewReader(corpusPackage(t, tt.name)), fonts, office.Options{})
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if len(doc.Pages) != len(tt.want) {
			t.Fatalf("%s: %d pages, want %d", tt.name, len(doc.Pages), len(tt.want))
		}
		for i, w := range tt.want {
			if got := lineNumbers(doc.Pages[i], 60); strings.Join(got, ",") != strings.Join(w, ",") {
				t.Errorf("%s page %d numbers %q, want %q", tt.name, i+1, got, w)
			}
		}
	}
}

// TestLineNumbers_RightToLeft numbers a right-to-left section's lines
// right of the text, and none of a section whose lnNumType states no
// countBy.
func TestLineNumbers_RightToLeft(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>one</w:t></w:r></w:p><w:p><w:pPr><w:sectPr><w:lnNumType w:restart="newSection"/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:left="1440" w:bottom="1440" w:right="1440"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:r><w:t>two</w:t></w:r></w:p><w:sectPr><w:lnNumType w:countBy="1"/><w:bidi/><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:left="1440" w:bottom="1440" w:right="1440"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, nil), office.Options{})
	if len(doc.Pages) != 2 {
		t.Fatalf("%d pages", len(doc.Pages))
	}
	if got := lineNumbers(doc.Pages[0], 72); len(got) != 0 {
		t.Errorf("section without countBy numbers %q", got)
	}
	var right []string
	for _, pt := range placedTexts(doc.Pages[1].Content, 0) {
		if pt.text.Parent == nil && pt.text.Origin.X >= 540+lineNumberGap-0.01 {
			right = append(right, glyphText(pt.text))
		}
	}
	if strings.Join(right, ",") != "1" {
		t.Errorf("numbers right of the text %q, want 1", right)
	}
}
