package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// marginNumbers returns the numbers a page prints left of left, top to
// bottom, and reports whether every one is an artifact.
func marginNumbers(pg *typeset.Page, left float64) ([]string, bool) {
	var out []string
	artifact := true
	var walk func(frags []typeset.Fragment, dx float64)
	walk = func(frags []typeset.Fragment, dx float64) {
		for _, f := range frags {
			switch v := f.(type) {
			case *typeset.Text:
				if v.Origin.X+dx >= left {
					continue
				}
				var b strings.Builder
				for gi := range v.Glyphs {
					b.WriteString(v.GlyphText(gi))
				}
				out = append(out, b.String())
				artifact = artifact && v.Parent == nil
			case *typeset.Group:
				walk(v.Content, dx+v.Transform.E)
			}
		}
	}
	walk(pg.Content, 0)
	return out, artifact
}

// TestLineNumbers numbers every increment-th line of the body's
// paragraphs, an empty one included, left of the text as artifacts,
// restarted at a paragraph's text:line-number, leaving out a table's
// lines and a paragraph of text:number-lines false, as Writer prints them
// (ODF 1.3, Part 3, 16.29).
//
// # Corpus evidence
//
//   - probe, odt: Writer numbers such a document so.
func TestLineNumbers(t *testing.T) {
	cfg := `<text:linenumbering-configuration text:number-lines="true" text:increment="2" style:num-format="1" text:number-position="left" text:offset="0.5cm"/>`
	contentAuto := `<style:style style:name="NoNum" style:family="paragraph"><style:paragraph-properties text:number-lines="false"/></style:style>` +
		`<style:style style:name="Restart" style:family="paragraph"><style:paragraph-properties text:line-number="10"/></style:style>`
	p := func(s string) string { return `<text:p>` + s + `</text:p>` }
	body := p("one") + `<text:p/>` + p("three") + `<table:table><table:table-column/><table:table-row><table:table-cell><text:p>cell</text:p></table:table-cell></table:table-row></table:table>` +
		`<text:p text:style-name="NoNum">skip</text:p>` + p("four") + `<text:p text:style-name="Restart">ten</text:p>` + p("eleven") + p("twelve")
	res := convertDoc(t, doc{styles: cfg, contentAuto: contentAuto, body: body}.pack(t), office.Options{})
	got, artifact := marginNumbers(res.Pages[0], 56)
	if want := []string{"2", "4", "10", "12"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("numbers %q, want %q", got, want)
	}
	if !artifact {
		t.Error("a line number is tagged as content")
	}
}
