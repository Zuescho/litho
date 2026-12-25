package pdf

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_SourceFileName checks what the fields that show the name of
// their document print with [WithSourceFileName] and without it, in each
// format that has them, and that the folders of a path never print.
func TestConvert_SourceFileName(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	field := func(fld, instr string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"` + fld + `/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr + ` </w:instrText></w:r>` +
			`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>old.docx</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t xml:space="preserve"> </w:t></w:r>`
	}
	docx := wordDOCX(t, `<w:p>`+field("", "FILENAME")+field("", `FILENAME \* Upper \* MERGEFORMAT`)+field(` w:fldLock="1"`, "FILENAME")+field("", `FILENAME \p`)+`</w:p>`)
	names := `<text:p><text:file-name text:display="name-and-extension">old.x</text:file-name> <text:file-name text:display="name">old</text:file-name> ` +
		`<text:file-name text:display="name" text:fixed="true">fixed</text:file-name> <text:file-name text:display="full">/home/bob/old.x</text:file-name></text:p>`
	odp := flatODF("presentation", pageLayout("PM1", "28cm", "15.75cm", ""), `<style:master-page style:name="Default" style:page-layout-name="PM1"/>`,
		`<office:presentation><draw:page draw:name="S1" draw:master-page-name="Default"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="26cm" svg:height="3cm"><draw:text-box>`+names+`</draw:text-box></draw:frame></draw:page></office:presentation>`)
	ods := flatODF("spreadsheet", `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm"/><style:header-style><style:header-footer-properties fo:min-height="1cm"/></style:header-style></style:page-layout>`+
		`<style:style style:name="ta1" style:family="table" style:master-page-name="M1"/>`,
		`<style:master-page style:name="M1" style:page-layout-name="pm1"><style:header><text:p><text:file-name text:display="name">???</text:file-name> <text:file-name text:display="full">???</text:file-name></text:p></style:header></style:master-page>`,
		`<office:spreadsheet><table:table table:name="Budget" table:style-name="ta1"><table:table-row><table:table-cell table:formula="of:=CELL(&quot;filename&quot;)" office:value-type="string"><text:p>old</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet>`)
	setup := letterSetup()
	setup.more = `<headerFooter><oddHeader>&amp;L&amp;F &amp;Z&amp;F &amp;Z.</oddHeader></headerFooter>`
	xlsx := marginXLSX(t, setup, "S!$A$1:$A$1")
	for _, tc := range []struct {
		name            string
		from            func(...ConvertOption) *Conversion
		stored, renamed string
		// unnamed tells a warning without a name, folder one with it.
		unnamed, folder bool
	}{
		{"docx", func(o ...ConvertOption) *Conversion {
			return FromDOCX(bytes.NewReader(docx), optionsAs[WordProcessingOption](o)...)
		}, "old.docx old.docx old.docx old.docx", "Q3 é.v2.x Q3 É.V2.X old.docx old.docx", false, false},
		{"odt", func(o ...ConvertOption) *Conversion {
			return FromODT(strings.NewReader(wordODT("", names)), optionsAs[WordProcessingOption](o)...)
		}, "old.x old fixed /home/bob/old.x", "Q3 é.v2.x Q3 é.v2 fixed /home/bob/old.x", false, false},
		{"odp", func(o ...ConvertOption) *Conversion {
			return FromODP(strings.NewReader(odp), optionsAs[PresentationOption](o)...)
		}, "old.x old fixed /home/bob/old.x", "Q3 é.v2.x Q3 é.v2 fixed /home/bob/old.x", false, false},
		{"ods", func(o ...ConvertOption) *Conversion {
			return FromODS(strings.NewReader(ods), optionsAs[SpreadsheetOption](o)...)
		}, "old", "Q3 é.v2.x Q3 é.v2.x 'Q3 é.v2.x'#$Budget", true, false},
		{"xlsx", func(o ...ConvertOption) *Conversion {
			return FromXLSX(bytes.NewReader(xlsx), optionsAs[SpreadsheetOption](o)...)
		}, ". r0c0", "Q3 é.v2.x Q3 é.v2.x . r0c0", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := joined(t, tc.from(fonts)); got != tc.stored {
				t.Errorf("without a name: %q, want %q", got, tc.stored)
			}
			for _, name := range []string{"Q3 é.v2.x", "/tmp/9f1c/Q3 é.v2.x", `C:\in\Q3 é.v2.x`} {
				if got := joined(t, tc.from(fonts, WithSourceFileName(name))); got != tc.renamed {
					t.Errorf("%q: %q, want %q", name, got, tc.renamed)
				}
			}
			for name, want := range map[string]bool{"": tc.unnamed, "a.x": tc.folder} {
				rep, err := tc.from(fonts, WithSourceFileName(name)).WriteTo(context.Background(), &bytes.Buffer{})
				if err != nil {
					t.Fatal(err)
				}
				if got := slices.ContainsFunc(rep.Warnings, func(w models.ConvertWarning) bool {
					return strings.Contains(w.Message, "fields of headers and footers")
				}); got != want {
					t.Errorf("named %q: a warning of a field left out: %v, want %v", name, got, want)
				}
			}
		})
	}
	_, titles := convertedPages(t, FromCSV(strings.NewReader("a,b\n"), fonts, WithOutline(true), WithSourceFileName("week 12.csv")))
	if len(titles) != 1 || titles[0] != "week 12" {
		t.Errorf("csv: outline %q, want the file's name without its extension", titles)
	}
}

// joined returns the text of c's pages, headers and footers included.
func joined(t *testing.T, c *Conversion) string {
	t.Helper()
	var out []string
	for _, page := range placedWords(t, c) {
		for _, w := range page {
			out = append(out, w.text)
		}
	}
	return strings.Join(strings.Fields(strings.Join(out, " ")), " ")
}
