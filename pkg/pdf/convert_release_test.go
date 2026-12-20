package pdf

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// bigBookSheets and bigBookRows shape the workbooks of the release tests:
// sheets of rows of eight numbers, whose XML trees cost about as much as
// their cells.
const (
	bigBookSheets = 4
	bigBookRows   = 600
)

// bigXLSX returns an XLSX workbook of bigBookSheets sheets of bigBookRows
// rows of eight numbers.
func bigXLSX(t *testing.T) []byte {
	t.Helper()
	const ns = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	const relNS = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`
	files := [][2]string{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships ` + relNS + `><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
	}
	var wb, rels strings.Builder
	wb.WriteString(`<workbook ` + ns + `><sheets>`)
	rels.WriteString(`<Relationships ` + relNS + `>`)
	for s := range bigBookSheets {
		fmt.Fprintf(&wb, `<sheet name="S%d" sheetId="%d" r:id="rIdS%d"/>`, s+1, s+1, s+1)
		fmt.Fprintf(&rels, `<Relationship Id="rIdS%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, s+1, s+1)
		var data strings.Builder
		for r := 1; r <= bigBookRows; r++ {
			fmt.Fprintf(&data, `<row r="%d">`, r)
			for c := range 8 {
				fmt.Fprintf(&data, `<c r="%c%d"><v>%d</v></c>`, 'A'+c, r, r*10+c)
			}
			data.WriteString(`</row>`)
		}
		files = append(files, [2]string{fmt.Sprintf("xl/worksheets/sheet%d.xml", s+1), `<worksheet ` + ns + `><sheetData>` + data.String() + `</sheetData></worksheet>`})
	}
	wb.WriteString(`</sheets></workbook>`)
	rels.WriteString(`</Relationships>`)
	files = append(files, [2]string{"xl/workbook.xml", wb.String()}, [2]string{"xl/_rels/workbook.xml.rels", rels.String()})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// bigODS returns a flat ODS workbook of bigBookSheets sheets of
// bigBookRows rows of eight numbers.
func bigODS() string {
	var body strings.Builder
	body.WriteString(`<office:spreadsheet>`)
	for s := range bigBookSheets {
		fmt.Fprintf(&body, `<table:table table:name="S%d"><table:table-column table:number-columns-repeated="8"/>`, s+1)
		for r := 1; r <= bigBookRows; r++ {
			body.WriteString(`<table:table-row>`)
			for c := range 8 {
				fmt.Fprintf(&body, `<table:table-cell office:value-type="float" office:value="%d"><text:p>%d</text:p></table:table-cell>`, r*10+c, r*10+c)
			}
			body.WriteString(`</table:table-row>`)
		}
		body.WriteString(`</table:table>`)
	}
	body.WriteString(`</office:spreadsheet>`)
	return flatODF("spreadsheet", pageLayout("pm1", "21cm", "29.7cm", ""), `<style:master-page style:name="Default" style:page-layout-name="pm1"/>`, body.String())
}

// bigDOCX returns a DOCX document of 2,000 one-line paragraphs, each
// of a run of ten properties: a body whose XML tree costs more than its
// layout.
func bigDOCX(t *testing.T) []byte {
	t.Helper()
	var body strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:spacing w:before="0" w:after="0"/><w:ind w:left="0"/><w:jc w:val="left"/><w:rPr><w:b/></w:rPr></w:pPr>`+
			`<w:r><w:rPr><w:b/><w:i/><w:color w:val="000000"/><w:sz w:val="20"/><w:szCs w:val="20"/><w:u w:val="none"/><w:lang w:val="en-US"/><w:kern w:val="0"/><w:spacing w:val="0"/><w:position w:val="0"/></w:rPr>`+
			`<w:t>Line %d</w:t></w:r></w:p>`, i)
	}
	return []byte(docxOfBody(t, body.String()))
}

// bigODT returns a flat ODT document of 2,000 one-line paragraphs, each
// holding ten soft page breaks: a body whose XML tree costs more than its
// layout.
func bigODT() string {
	var body strings.Builder
	body.WriteString(`<office:text>`)
	for i := range 2000 {
		fmt.Fprintf(&body, `<text:p>%sLine %d</text:p>`, strings.Repeat(`<text:soft-page-break/>`, 10), i)
	}
	body.WriteString(`</office:text>`)
	return flatODF("text", pageLayout("pm1", "21cm", "29.7cm", ""), `<style:master-page style:name="Default" style:page-layout-name="pm1"/>`, body.String())
}

// TestConvert_ReadTreesLeaveTheBudget pins the release of the XML trees a
// reader is done with: a workbook's sheet trees once each sheet is read,
// a text document's body once its layout tree is built, DOCX and ODT.
// Each document
// converts under a budget that holding every tree at once would pass, to
// the bytes the default budget writes.
func TestConvert_ReadTreesLeaveTheBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	for name, tc := range map[string]struct {
		format testFormat
		src    []byte
		// limit is the lowered budget: past what the document needs here,
		// under what it needs with every tree held.
		limit int64
	}{
		// Every tree held, the workbooks peak at 45 and 64 MB; each tree
		// given back once read, at 35 and 38 MB. The body held, the
		// document peaks at 23.5 MB; given back, at 19.2 MB. The ODT's
		// body held, it peaks at 26.3 MB; given back, at 21.9 MB.
		"xlsx sheets": {formatXLSX, bigXLSX(t), 40 << 20},
		"ods sheets":  {formatODS, []byte(bigODS()), 50 << 20},
		"docx body":   {formatDOCX, bigDOCX(t), 21 << 20},
		"odt body":    {formatODT, []byte(bigODT()), 24 << 20},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, full, err := convertPeak(t, tc.format, tc.src, WithConvertFontDirs(dir))
			if err != nil {
				t.Fatal(err)
			}
			limit := tc.limit
			got, low, err := convertPeak(t, tc.format, tc.src, WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit}))
			t.Logf("%s: peak %d bytes under the default budget, %d under %d: %v", name, full, low, limit, err)
			if err != nil {
				t.Fatalf("under %d bytes: %v", limit, err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("under %d bytes: %d bytes of PDF, not the %d the default budget writes", limit, len(got), len(want))
			}
		})
	}
}

// keptTextBytes is the text of the sources of
// TestConvert_ReadTreesKeepTheirTextCharged, which the model keeps.
const keptTextBytes = 4 << 20

// keptText returns n bytes of text that does not compress past
// office.MaxInflateRatio, the seed-th piece of it.
func keptText(seed, n int) string {
	var b strings.Builder
	for j := 0; b.Len() < n; j++ {
		fmt.Fprintf(&b, "%08x", uint32(seed*n+j)*2654435761)
	}
	return b.String()[:n]
}

// textXLSX returns a workbook of four sheets, each of a printed cell and
// sixteen hidden rows of a 64 KiB string: keptTextBytes of text that the
// cells keep and no page draws.
func textXLSX(t *testing.T) []byte {
	t.Helper()
	sheets := make([]testBookSheet, 4)
	for s := range sheets {
		var rows strings.Builder
		for r := 2; r <= 17; r++ {
			fmt.Fprintf(&rows, `</row><row r="%d" hidden="1">%s`, r, inlineCell(fmt.Sprintf("A%d", r), keptText(s*100+r, keptTextBytes/64)))
		}
		sheets[s] = testBookSheet{name: fmt.Sprintf("S%d", s+1), row: inlineCell("A1", "kept") + rows.String()}
	}
	return testWorkbook(t, "Microsoft Excel", sheets...)
}

// TestConvert_ReadTreesKeepTheirTextCharged pins that a released tree
// leaves its strings charged, which the model keeps without charging them
// again: a source whose weight is text the model keeps holds that text at
// the budget's peak, and a budget of that text refuses it.
func TestConvert_ReadTreesKeepTheirTextCharged(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	for name, tc := range map[string]struct {
		format testFormat
		src    []byte
	}{
		"xlsx inline strings": {formatXLSX, textXLSX(t)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, peak, err := convertPeak(t, tc.format, tc.src, WithConvertFontDirs(dir))
			if err != nil {
				t.Fatal(err)
			}
			if peak < keptTextBytes {
				t.Errorf("the budget peaks at %d bytes, under the %d bytes of text the model keeps", peak, keptTextBytes)
			}
			_, _, err = convertPeak(t, tc.format, tc.src, WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: keptTextBytes}))
			t.Logf("%s: peak %d bytes under the default budget; under %d: %v", name, peak, keptTextBytes, err)
			if !errors.Is(err, ErrConvertMemoryBudget) {
				t.Errorf("under %d bytes: %v, want the budget's refusal", keptTextBytes, err)
			}
		})
	}
}
