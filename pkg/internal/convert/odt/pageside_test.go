package odt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// sidedDoc returns a document of master pages Standard (all pages),
// Right (right pages only) and Left (left pages only), each with a footer
// naming it, the page number and the page count, and the given body; its
// paragraph styles are R, L and S (a break to Right, Left and Standard),
// R2 (to Right, restarting at 2) and S1 (to Standard, restarting at 1).
func sidedDoc(body string) doc {
	layout := func(name, usage string) string {
		attr := ""
		if usage != "" {
			attr = ` style:page-usage="` + usage + `"`
		}
		return `<style:page-layout style:name="` + name + `"` + attr + `><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm"/><style:footer-style><style:header-footer-properties fo:min-height="0.6cm"/></style:footer-style></style:page-layout>`
	}
	master := func(name, pl string) string {
		return `<style:master-page style:name="` + name + `" style:page-layout-name="` + pl + `"><style:footer><text:p>` + name + ` <text:page-number text:select-page="current">1</text:page-number> of <text:page-count>1</text:page-count></text:p></style:footer></style:master-page>`
	}
	para := func(name, mp, restart string) string {
		props := ""
		if restart != "" {
			props = `<style:paragraph-properties style:page-number="` + restart + `"/>`
		}
		return `<style:style style:name="` + name + `" style:family="paragraph" style:master-page-name="` + mp + `">` + props + `</style:style>`
	}
	return doc{
		autoStyles:  layout("pm1", "") + layout("pmR", "right") + layout("pmL", "left"),
		masters:     master("Standard", "pm1") + master("Right", "pmR") + master("Left", "pmL"),
		contentAuto: para("R", "Right", "") + para("L", "Left", "") + para("S", "Standard", "") + para("R2", "Right", "2") + para("S1", "Standard", "1"),
		body:        body,
	}
}

// TestConvert_PageUsageInsertsBlankPages locks the blank pages Writer
// inserts before a page whose master page lays out right or left pages
// only, or whose number restarts on the other side: the page numbers and
// the count count them, and no page is written for them.
func TestConvert_PageUsageInsertsBlankPages(t *testing.T) {
	long := strings.Repeat(`<text:p>Filler line of the long chapter.</text:p>`, 70)
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"right after a title", `<text:p>Title</text:p><text:p text:style-name="R">One</text:p><text:p text:style-name="R">Two</text:p><text:p text:style-name="S1">Three</text:p>`,
			[]string{"Standard 1 of 7", "Right 3 of 7", "Right 5 of 7", "Standard 1 of 7"}},
		{"left after a title", `<text:p>Title</text:p><text:p text:style-name="L">One</text:p><text:p text:style-name="L">Two</text:p>`,
			[]string{"Standard 1 of 4", "Left 2 of 4", "Left 4 of 4"}},
		{"left first page", `<text:p text:style-name="L">One</text:p>`, []string{"Left 2 of 2"}},
		{"right over two pages", `<text:p>Title</text:p><text:p text:style-name="R">One</text:p>` + long,
			[]string{"Standard 1 of 5", "Right 3 of 5", "Right 5 of 5"}},
		{"even restart on a right page", `<text:p>Title</text:p><text:p text:style-name="R2">One</text:p><text:p text:style-name="S">Two</text:p><text:p text:style-name="R">Three</text:p>`,
			[]string{"Standard 1 of 5", "Right 2 of 5", "Standard 3 of 5", "Right 4 of 5"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := convertDoc(t, sidedDoc(tc.body).pack(t), office.Options{})
			if len(res.Pages) != len(tc.want) {
				t.Fatalf("%d pages, want %d", len(res.Pages), len(tc.want))
			}
			for i, w := range tc.want {
				if text := pageText(res.Pages[i]); !strings.Contains(text, w) {
					t.Errorf("page %d text %q lacks %q", i+1, text, w)
				}
			}
		})
	}
}

// TestConvert_HiddenRightPageCountsNoBlank locks the count of a document
// whose hidden section names a master page of right pages only: the page
// the layout asks for it is left out, and so is the blank page before it.
//
// # Corpus evidence
//
//   - libreoffice/odt: layout/U-min.fodt prints one page whose footer's
//     page number of the next page (text:page-adjust 1) shows nothing.
func TestConvert_HiddenRightPageCountsNoBlank(t *testing.T) {
	body := `<text:p>Title</text:p><text:section text:name="S" text:condition="ooow:TRUE" text:is-hidden="true" text:display="condition"><text:p text:style-name="R">Hidden</text:p></text:section>`
	res := convertDoc(t, sidedDoc(body).pack(t), office.Options{})
	if len(res.Pages) != 1 {
		t.Fatalf("%d pages, want 1", len(res.Pages))
	}
	if text := pageText(res.Pages[0]); !strings.Contains(text, "Standard 1 of 1") {
		t.Errorf("page text %q lacks %q", text, "Standard 1 of 1")
	}
}

// TestConvert_OddPageBreakInsertsNoBlankPage locks fo:break-before and
// fo:break-after odd-page and even-page as Writer prints them: a page
// break, with no blank page.
func TestConvert_OddPageBreakInsertsNoBlankPage(t *testing.T) {
	for _, brk := range []string{`fo:break-before="odd-page"`, `fo:break-before="even-page"`} {
		d := sidedDoc(`<text:p>Title</text:p><text:p text:style-name="B">One</text:p><text:p text:style-name="B">Two</text:p>`)
		d.contentAuto += `<style:style style:name="B" style:family="paragraph"><style:paragraph-properties ` + brk + `/></style:style>`
		res := convertDoc(t, d.pack(t), office.Options{})
		want := []string{"Standard 1 of 3", "Standard 2 of 3", "Standard 3 of 3"}
		if len(res.Pages) != len(want) {
			t.Fatalf("%s: %d pages, want %d", brk, len(res.Pages), len(want))
		}
		for i, w := range want {
			if text := pageText(res.Pages[i]); !strings.Contains(text, w) || res.Pages[i].Blank {
				t.Errorf("%s: page %d text %q lacks %q, or is blank", brk, i+1, text, w)
			}
		}
	}
}
