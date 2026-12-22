package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// withMaxStructElems lowers the most structure elements a conversion tags
// its file with.
func withMaxStructElems(n int) ConvertOption {
	return convertOption(func(c *convertConfig) { c.structElems = n })
}

// untaggedCase is a document whose structure tree passes limit elements.
type untaggedCase struct {
	name   string
	format testFormat
	data   []byte
	limit  int
}

// untaggedCases returns a document of every source format, those that hand
// pages over one at a time long enough for the cap to fall between two.
func untaggedCases(t *testing.T) []untaggedCase {
	t.Helper()
	var html, csv strings.Builder
	html.WriteString(`<!doctype html><html lang="en"><title>Notes</title><h1 id="top">Notes</h1><p>Go to <a href="#end">the end</a> or <a href="https://example.com/">away</a>.</p>` +
		`<div style="opacity: .5"><p>Faded text.</p></div><table><tr><th>A</th><td>1</td></tr></table><img src="` + testPNGDataURL(t) + `" alt="A blue square">`)
	for i := range 80 {
		fmt.Fprintf(&html, "<p>Paragraph %d</p>", i)
		fmt.Fprintf(&csv, "row %d,%d,https://example.com/\n", i, i*7)
	}
	html.WriteString(`<h2 id="end">End</h2><p><a href="#top">Back</a></p></html>`)
	return []untaggedCase{
		{"text", formatText, []byte(strings.Repeat("A line of text.\n", 150)), 70},
		{"html", formatHTML, []byte(html.String()), 20},
		{"markdown", formatMarkdown, []byte("# One\n\nSome *text* and [a link](https://example.com/).\n\n" + strings.Repeat("- item\n", 90) + "\n## Two\n\nMore.\n"), 20},
		{"docx", formatDOCX, testDOCX(t), 2},
		{"odt", formatODT, targetODT(t), 1},
		{"csv", formatCSV, []byte(csv.String()), 100},
		{"xlsx", formatXLSX, testXLSX(t), 3},
		{"ods", formatODS, []byte(outputODS(3)), 3},
		{"pptx", formatPPTX, slidesPPTX(t, 4), 6},
		{"odp", formatODP, []byte(outputODP(3)), 3},
	}
}

// untaggedView is what a reader sees of a file: its pages drawn,
// its bookmarks and its links.
type untaggedView struct {
	pages     []image.Image
	bookmarks []models.Bookmark
	links     int
	tagged    bool
}

// untaggedViewOf reads data.
func untaggedViewOf(t *testing.T, data []byte) untaggedView {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close() //nolint:errcheck // test reader
	v := untaggedView{links: bytes.Count(data, []byte("/Subtype /Link"))}
	if v.tagged, err = r.IsTagged(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := r.PageCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for p := 1; p <= n; p++ {
		img, err := r.RenderPage(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		v.pages = append(v.pages, img)
	}
	if v.bookmarks, err = r.Bookmarks(ctx); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestConvert_PastTheElementCapDrawsTheSamePagesUntagged converts a
// document of every format whose structure tree passes a lowered cap: the
// file has no tags, the report says so first, and the pages, the bookmarks
// and the links are those of the tagged file.
func TestConvert_PastTheElementCapDrawsTheSamePagesUntagged(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	for _, tc := range untaggedCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			convert := func(opts ...ConvertOption) ([]byte, *models.ConvertReport) {
				t.Helper()
				var out bytes.Buffer
				rep, err := fromFormat(tc.format, bytes.NewReader(tc.data), append(opts, WithConvertFontDirs(dir))...).WriteTo(context.Background(), &out)
				if err != nil {
					t.Fatalf("WriteTo: %v", err)
				}
				return out.Bytes(), rep
			}
			tagged, plain := convert()
			untagged, rep := convert(withMaxStructElems(tc.limit))
			want, got := untaggedViewOf(t, tagged), untaggedViewOf(t, untagged)
			if !want.tagged || got.tagged {
				t.Fatalf("tagged %v without the cap and %v past it", want.tagged, got.tagged)
			}
			for _, key := range []string{"/StructParent", "/StructElem", "/MarkInfo", "/Tabs"} {
				if bytes.Contains(untagged, []byte(key)) {
					t.Errorf("the untagged file holds %s", key)
				}
			}
			if !reflect.DeepEqual(got.pages, want.pages) {
				t.Errorf("%d pages drawn otherwise than the %d tagged ones", len(got.pages), len(want.pages))
			}
			if got.links != want.links || len(got.bookmarks) != len(want.bookmarks) {
				t.Errorf("%d links and %d bookmarks, want %d and %d", got.links, len(got.bookmarks), want.links, len(want.bookmarks))
			}
			if len(rep.Warnings) != len(plain.Warnings)+1 {
				t.Fatalf("warnings %+v, want one more than %+v", rep.Warnings, plain.Warnings)
			}
			w := rep.Warnings[0]
			if w.Code != models.WarningLimitReached || w.Effect != models.EffectApproximated || !strings.Contains(w.Message, "written without tags") {
				t.Errorf("first warning %+v, want the missing tags", w)
			}
		})
	}
}

// TestConvert_StrictLimitsFailPastTheElementCap converts the same documents
// under WithStrictLimits: each fails and writes nothing.
func TestConvert_StrictLimitsFailPastTheElementCap(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	for _, tc := range untaggedCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			_, err := fromFormat(tc.format, bytes.NewReader(tc.data), WithConvertFontDirs(dir), withMaxStructElems(tc.limit), WithStrictLimits()).WriteTo(context.Background(), &out)
			if !errors.Is(err, ErrConvertInputTooLarge) || !strings.Contains(err.Error(), fmt.Sprintf("more than %d structure elements", tc.limit)) {
				t.Errorf("error %v, want ErrConvertInputTooLarge naming the cap", err)
			}
			if out.Len() != 0 {
				t.Errorf("%d bytes written", out.Len())
			}
		})
	}
}

// TestConvert_UntaggedFileRemediates remediates a file written past the
// element cap to the profiles that require tags: the remediation tags it
// from its pages, and its report agrees with the validators on what is
// left.
func TestConvert_UntaggedFileRemediates(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	targets := []convertTargetCase{
		{name: "PDF/A-1a", version: "1.4", pdfa: models.PDFA1a},
		{name: "PDF/A-2a", version: "1.7", pdfa: models.PDFA2a},
		{name: "PDF/A-3a", version: "1.7", pdfa: models.PDFA3a},
		{name: "PDF/UA-1", version: "1.7", pdfua: models.PDFUA1},
		{name: "PDF/UA-2", version: "2.0", pdfua: models.PDFUA2},
	}
	for _, src := range untaggedCases(t) {
		if src.format != formatHTML && src.format != formatCSV && src.format != formatPPTX {
			continue
		}
		for _, tc := range targets {
			t.Run(src.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				data, rep := convertToTarget(t, src.format, src.data, tc, "en-GB", "Untagged", WithConvertFontDirs(dir), WithDefaultLanguage("en-GB"), withMaxStructElems(src.limit))
				lang := "en-GB"
				if src.format == formatHTML {
					lang = "en"
				}
				checkTarget(t, data, rep, tc, lang)
				t.Logf("fixed %d, residual %v", len(rep.Fixed), rep.Residual)
				if !untaggedViewOf(t, data).tagged {
					for _, v := range rep.Residual {
						t.Logf("residual: %v", v)
					}
					if len(rep.Residual) == 0 {
						t.Error("no tags and nothing reported left")
					}
				}
			})
		}
	}
}

// budgetWorkbooks returns a workbook of rows of ten short numbers and
// words in each spreadsheet format, with a link.
func budgetWorkbooks(t *testing.T, rows int) map[testFormat][]byte {
	t.Helper()
	var csv, xlsx, ods strings.Builder
	for r := range rows {
		fmt.Fprintf(&xlsx, `<row r="%d">`, r+1)
		ods.WriteString(`<table:table-row>`)
		for c := range 10 {
			if c == 3 {
				fmt.Fprintf(&csv, "w%d,", r)
				fmt.Fprintf(&xlsx, `<c r="%c%d" t="inlineStr"><is><t>w%d</t></is></c>`, 'A'+c, r+1, r)
				fmt.Fprintf(&ods, `<table:table-cell office:value-type="string"><text:p>w%d</text:p></table:table-cell>`, r)
				continue
			}
			n := (r*7 + c*13) % 1000
			fmt.Fprintf(&csv, "%d,", n)
			fmt.Fprintf(&xlsx, `<c r="%c%d"><v>%d</v></c>`, 'A'+c, r+1, n)
			fmt.Fprintf(&ods, `<table:table-cell office:value-type="float" office:value="%d"><text:p>%d</text:p></table:table-cell>`, n, n)
		}
		csv.WriteByte('\n')
		xlsx.WriteString(`</row>`)
		ods.WriteString(`</table:table-row>`)
	}
	return map[testFormat][]byte{
		formatCSV: []byte(csv.String()),
		formatXLSX: withPictureParts(t, testXLSX(t), map[string]string{
			"xl/worksheets/sheet1.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheetData>` + xlsx.String() +
				`</sheetData><hyperlinks><hyperlink ref="A1" location="Sales!A150"/></hyperlinks></worksheet>`,
		}),
		formatODS: []byte(`<?xml version="1.0" encoding="UTF-8"?><office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">` +
			`<office:body><office:spreadsheet><table:table table:name="S">` + ods.String() + `</table:table></office:spreadsheet></office:body></office:document>`),
	}
}

// TestConvert_WorkbookWhoseTagsPassTheBudgetIsUntagged converts a workbook
// of each spreadsheet format under budgets from one that refuses it to one
// that holds it with its tags, whatever is being read, laid out or written
// when the budget runs out. Between the two the file is the tagged one
// without its tags, and the first warning names the budget; a larger budget
// never writes less, and strict limits refuse every file that would lose
// its tags.
func TestConvert_WorkbookWhoseTagsPassTheBudgetIsUntagged(t *testing.T) {
	if raceEnabled {
		t.Skip("measures the memory account, not races: the account is the same without the detector")
	}
	t.Parallel()
	dir := convertFontDir(t)
	for format, src := range budgetWorkbooks(t, 200) {
		t.Run(string(format), func(t *testing.T) {
			t.Parallel()
			convert := func(limit int64, opts ...ConvertOption) ([]byte, *models.ConvertReport, error) {
				var out bytes.Buffer
				rep, err := fromFormat(format, bytes.NewReader(src), append(opts, WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertMemoryBytes: limit}))...).WriteTo(context.Background(), &out)
				return out.Bytes(), rep, err
			}
			tagged, plain, err := convert(0)
			if err != nil {
				t.Fatal(err)
			}
			const (
				refused = iota
				untagged
				whole
			)
			var first []byte
			var seen [whole + 1]int
			last := refused
			for limit := int64(512 << 10); limit <= 16<<20 && last != whole; limit += 64 << 10 {
				out, rep, err := convert(limit)
				got := whole
				switch {
				case err != nil:
					if !errors.Is(err, ErrConvertMemoryBudget) || len(out) > 0 {
						t.Fatalf("under %d bytes: %v and %d bytes written, want ErrConvertMemoryBudget", limit, err, len(out))
					}
					got = refused
				case !bytes.Equal(out, tagged):
					got = untagged
					w := rep.Warnings[0]
					if len(rep.Warnings) != len(plain.Warnings)+1 || w.Code != models.WarningLimitReached || w.Effect != models.EffectApproximated ||
						!strings.Contains(w.Message, fmt.Sprintf("memory budget of %d bytes; the PDF is written without tags", limit)) {
						t.Fatalf("under %d bytes: warnings %+v, want the missing tags first", limit, rep.Warnings)
					}
					for _, key := range []string{"/StructParent", "/StructElem", "/StructTreeRoot", "/MarkInfo", "/Tabs"} {
						if bytes.Contains(out, []byte(key)) {
							t.Fatalf("under %d bytes: the untagged file holds %s", limit, key)
						}
					}
				}
				if got < last {
					t.Fatalf("under %d bytes: outcome %d after %d under a smaller budget", limit, got, last)
				}
				last = got
				seen[got]++
				if got == whole {
					continue
				}
				if _, _, err := convert(limit, WithStrictLimits()); !errors.Is(err, ErrConvertMemoryBudget) {
					t.Fatalf("under %d bytes and strict limits: %v, want ErrConvertMemoryBudget", limit, err)
				}
				if got == untagged && first == nil {
					first = out
				}
			}
			if seen[refused] == 0 || seen[untagged] < 3 || seen[whole] == 0 {
				t.Fatalf("%v budgets refused, untagged and tagged, want some of each", seen)
			}
			t.Logf("%v budgets refused, untagged and tagged", seen)
			want, got := untaggedViewOf(t, tagged), untaggedViewOf(t, first)
			if !reflect.DeepEqual(got.pages, want.pages) || got.links != want.links || len(got.bookmarks) != len(want.bookmarks) {
				t.Errorf("%d pages, %d links and %d bookmarks, not the %d, %d and %d of the tagged file", len(got.pages), got.links, len(got.bookmarks), len(want.pages), want.links, len(want.bookmarks))
			}
		})
	}
}
