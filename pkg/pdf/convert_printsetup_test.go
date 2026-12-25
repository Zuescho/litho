package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
)

// numbered returns a CSV source of a line of titles and n rows.
func numbered(n int) string {
	var b strings.Builder
	b.WriteString("Code,Name\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "c%d,n%d\n", i, i)
	}
	return b.String()
}

// TestConvert_RepeatedRows checks that the first rows of a sheet print once
// at the top of every page, in place of those the file repeats, with a fit,
// several print ranges and small margins, and that rows that leave no room
// for another one are refused.
func TestConvert_RepeatedRows(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	pages, _ := convertedPages(t, FromCSV(strings.NewReader(numbered(150)), fonts, WithRepeatedRows(1)))
	if len(pages) < 3 {
		t.Fatalf("%d pages, want 3 or more", len(pages))
	}
	seen := 0
	for i, p := range pages {
		if !strings.HasPrefix(p, "Code Name ") || strings.Count(p, "Code") != 1 {
			t.Errorf("page %d starts with %.30q, want the titles once", i+1, p)
		}
		seen += strings.Count(p, "c")
	}
	if seen != 150 {
		t.Errorf("%d rows on the pages, want each of the 150 once", seen)
	}
	plain, _ := convertedPages(t, FromCSV(strings.NewReader(numbered(150)), fonts))
	if strings.HasPrefix(plain[1], "Code") {
		t.Error("the titles repeat without the option")
	}
	// More rows than the sheet holds print the sheet.
	if pages, _ := convertedPages(t, FromCSV(strings.NewReader("a,b\nc,d\n"), fonts, WithRepeatedRows(math.MaxInt32))); len(pages) != 1 || pages[0] != "a b c d" {
		t.Errorf("more rows than the sheet: %q", pages)
	}
	_, err := FromCSV(strings.NewReader(numbered(150)), fonts, WithRepeatedRows(100)).WriteTo(context.Background(), &bytes.Buffer{})
	if !errors.Is(err, ErrInvalidConvertOptions) || !strings.Contains(err.Error(), "100 repeated rows") {
		t.Errorf("rows past the page: %v, want ErrInvalidConvertOptions", err)
	}
	// Every print range repeats the sheet's rows, those above it too.
	ps := letterSetup()
	xlsx := marginXLSX(t, ps, "S!$A$3:$B$6,S!$A$10:$B$12")
	own := placedWords(t, FromXLSX(bytes.NewReader(xlsx), fonts))
	got := placedWords(t, FromXLSX(bytes.NewReader(xlsx), fonts, WithRepeatedRows(1), WithFitToPages(1, 0), WithMargins(20, 20, 20, 20)))
	if len(own) != len(got) {
		t.Fatalf("%d pages, want the %d of the file", len(got), len(own))
	}
	for i := range got {
		if len(got[i]) <= len(own[i]) {
			t.Errorf("page %d holds %d words, want the first row over the %d of the file", i+1, len(got[i]), len(own[i]))
		}
	}
}

// TestConvert_GridLinesAndHeadings checks that the caller's setting wins
// over the sheet's both ways, and that without it the sheet's stands.
func TestConvert_GridLinesAndHeadings(t *testing.T) {
	t.Parallel()
	fonts := WithConvertFontDirs(convertFontDir(t))
	// convert returns the words of the first page, the headings and the
	// other artifacts included, and the size of the file.
	convert := func(c func() *Conversion) (string, int) {
		var out bytes.Buffer
		if _, err := c().WriteTo(context.Background(), &out); err != nil {
			t.Fatal(err)
		}
		var words []string
		for _, w := range placedWords(t, c())[0] {
			words = append(words, w.text)
		}
		return " " + strings.Join(words, " ") + " ", out.Len()
	}
	src := testODS("210mm", "297mm", ` style:print="headers grid"`, 3)
	ods := func(opts ...SpreadsheetOption) (string, int) {
		return convert(func() *Conversion { return FromODS(strings.NewReader(src), append(opts, fonts)...) })
	}
	csv := func(opts ...CSVOption) (string, int) {
		return convert(func() *Conversion { return FromCSV(strings.NewReader("x,y\nz,w\n"), append(opts, fonts)...) })
	}
	plain, plainSize := csv()
	headed, _ := csv(WithRowAndColumnHeadings(true))
	_, gridSize := csv(WithGridLines(true))
	if strings.Contains(plain, " B ") || !strings.Contains(headed, " B ") {
		t.Errorf("CSV headings: %q, then %q", plain, headed)
	}
	if gridSize <= plainSize {
		t.Errorf("CSV grid: %d bytes, want more than %d", gridSize, plainSize)
	}
	own, size := ods()
	bare, _ := ods(WithRowAndColumnHeadings(false))
	same, sameSize := ods(WithRowAndColumnHeadings(true), WithGridLines(true))
	_, noGrid := ods(WithGridLines(false))
	if !strings.Contains(own, " B ") || strings.Contains(bare, " B ") {
		t.Errorf("ODS headings: %q, then %q", own, bare)
	}
	if same != own || sameSize != size {
		t.Error("asking for what the sheet asks changes the file")
	}
	if noGrid >= size {
		t.Errorf("ODS without grid: %d bytes, want fewer than %d", noGrid, size)
	}
}
