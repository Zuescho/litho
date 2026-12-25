package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// bandPages is an HTML document of three pages, titled Report.
const bandPages = `<html><head><title>Report</title><style>p { break-after: page } p:last-child { break-after: auto }</style></head>` +
	`<body><p>one</p><p>two</p><p>three</p></body></html>`

// bandTexts returns the text of every page of data, artifacts included,
// its white space collapsed.
func bandTexts(t *testing.T, data []byte) []string {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	pages, err := r.PageCount(ctx)
	if err != nil {
		t.Fatalf("PageCount: %v", err)
	}
	var out []string
	for n := 1; n <= pages; n++ {
		text, err := r.ExtractText(ctx, n, WithHiddenText())
		if err != nil {
			t.Fatalf("ExtractText(%d): %v", n, err)
		}
		out = append(out, strings.Join(strings.Fields(text), " "))
	}
	return out
}

func TestConvert_HeaderAndFooterBands(t *testing.T) {
	t.Parallel()
	data, rep := convertHTMLTest(t, convertFontDir(t), bandPages,
		WithMargins(72, 36, 72, 36),
		WithHeader(models.PageBand{HTML: `<span class="t"></span>`, CSS: `.t::after { content: string(document-title) " " counter(page) "/" counter(pages) }`}),
		WithHeader(models.PageBand{Pages: models.FirstPage()}),
		WithFooter(models.PageBand{HTML: "Last", Pages: models.LastPage()}),
		WithFooter(models.PageBand{HTML: "Left", Pages: models.LeftPages(), IgnoreDocumentStyles: true}),
		WithFirstPageNumber(7),
	)
	if rep.Pages != 3 || len(rep.Warnings) != 0 {
		t.Errorf("report %+v, want 3 pages and no warning", rep)
	}
	got := bandTexts(t, data)
	for i, want := range [][]string{{"one"}, {"Report 8/3", "two", "Left"}, {"Report 9/3", "three", "Last"}} {
		for _, w := range want {
			if !strings.Contains(got[i], w) {
				t.Errorf("page %d reads %q, want %q in it", i+1, got[i], w)
			}
		}
	}
	if strings.Contains(got[0], "Report") {
		t.Errorf("page 1 reads %q: the empty header did not remove the band", got[0])
	}
}

func TestConvert_BandsInMarkdown(t *testing.T) {
	t.Parallel()
	src := "# Field notes\n\nIntro.\n\n## Tides\n\nLow water at noon.\n"
	var out bytes.Buffer
	rep, err := FromMarkdown(strings.NewReader(src), WithConvertFontDirs(convertFontDir(t)),
		WithUserStylesheet(`h2 { string-set: section content(text); break-before: page }`),
		WithFooter(models.PageBand{
			HTML: `<span class="t"></span><span class="s"></span>`,
			CSS:  `.t::after { content: string(document-title) } .s::before { content: " | " string(section) }`,
		}),
	).WriteTo(context.Background(), &out)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if rep.Pages != 2 {
		t.Fatalf("%d pages, want 2", rep.Pages)
	}
	got := bandTexts(t, out.Bytes())
	if !strings.Contains(got[0], "Field notes |") || strings.Contains(got[0], "Tides |") {
		t.Errorf("page 1 reads %q, want the title and no section", got[0])
	}
	if !strings.Contains(got[1], "Field notes | Tides") {
		t.Errorf("page 2 reads %q, want the title and the section", got[1])
	}
}

func TestConvert_BandsRefuseOptionsOutOfRange(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	many := make([]HTMLOption, 0, 65)
	for range 65 {
		many = append(many, WithHeader(models.PageBand{}))
	}
	for name, opts := range map[string][]HTMLOption{
		"page range from 0":    {WithHeader(models.PageBand{Pages: models.PageRange(0, 2)})},
		"page range backwards": {WithFooter(models.PageBand{Pages: models.FirstPage().Or(models.PageRange(4, 3))})},
		"empty page name":      {WithHeader(models.PageBand{Pages: models.NamedPages("")})},
		"page range to 0":      {WithHeader(models.PageBand{Pages: models.PageRange(2, 0)})},
		"pages from 0":         {WithHeader(models.PageBand{Pages: models.PagesFrom(0)})},
		"too many bands":       many,
		"negative first page":  {WithFirstPageNumber(-1)},
		"first page past 2^30": {WithFirstPageNumber(1<<30 + 1)},
		"band past its size":   {WithHeader(models.PageBand{HTML: strings.Repeat("x", 1<<20+1)})},
	} {
		_, err := FromHTML(strings.NewReader("<p>x</p>"), append([]HTMLOption{WithConvertFontDirs(dir)}, opts...)...).WriteTo(context.Background(), &bytes.Buffer{})
		if !errors.Is(err, ErrInvalidConvertOptions) {
			t.Errorf("%s: err %v, want ErrInvalidConvertOptions", name, err)
		}
	}
	for n, want := range map[int]string{
		-1:        "first page number -1 is not in [0, 1073741824]",
		-100:      "first page number -100 is not in [0, 1073741824]",
		1<<30 + 1: "first page number 1073741825 is not in [0, 1073741824]",
	} {
		_, err := FromHTML(strings.NewReader("<p>x</p>"), WithConvertFontDirs(dir), WithFirstPageNumber(n)).WriteTo(context.Background(), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("WithFirstPageNumber(%d): err %v, want it to name the value passed and the documented range: %q", n, err, want)
		}
	}
	for _, n := range []int{0, 1 << 30} {
		if _, err := FromHTML(strings.NewReader("<p>x</p>"), WithConvertFontDirs(dir), WithFirstPageNumber(n)).WriteTo(context.Background(), &bytes.Buffer{}); err != nil {
			t.Errorf("WithFirstPageNumber(%d): %v", n, err)
		}
	}
}

func TestPageSet_OrWithEveryPageSelectsEveryPage(t *testing.T) {
	t.Parallel()
	data, _ := convertHTMLTest(t, convertFontDir(t), bandPages,
		WithMargins(72, 36, 72, 36),
		WithHeader(models.PageBand{HTML: "Band", Pages: models.PageSet{}.Or(models.FirstPage())}),
		WithFooter(models.PageBand{HTML: "Foot", Pages: models.PagesFrom(2).Or(models.NamedPages("none"))}),
	)
	for i, got := range bandTexts(t, data) {
		if !strings.Contains(got, "Band") {
			t.Errorf("page %d reads %q, want the band of every page", i+1, got)
		}
		if strings.Contains(got, "Foot") != (i > 0) {
			t.Errorf("page %d reads %q: the footer of pages 2 to the last", i+1, got)
		}
	}
}

func TestConvert_BandGrowMarginWritesTheTwinOfItsMargin(t *testing.T) {
	t.Parallel()
	dir := convertFontDir(t)
	band := `<div style="height: 120pt">Letterhead</div>`
	src := strings.Repeat("<p>line</p>", 60)
	data, rep := convertHTMLTest(t, dir, src, WithMargins(36, 36, 36, 36), WithHeader(models.PageBand{HTML: band, GrowMargin: true}))
	twin, _ := convertHTMLTest(t, dir, src, WithMargins(120, 36, 36, 36), WithHeader(models.PageBand{HTML: band}))
	if !bytes.Equal(data, twin) {
		t.Error("GrowMargin writes other bytes than the margin it measured, set by hand")
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings %+v, want none", rep.Warnings)
	}
	_, rep = convertHTMLTest(t, dir, src, WithMargins(36, 36, 36, 36), WithHeader(models.PageBand{HTML: band}))
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0].Message, "the header is 120 points tall") {
		t.Errorf("warnings %+v, want the header's overflow", rep.Warnings)
	}
}

func TestConvert_BandCrossReferenceWithFirstPageNumber(t *testing.T) {
	t.Parallel()
	src := `<p style="break-after: page">one</p><p style="break-after: page">two</p><p id="end">three</p>`
	data, rep := convertHTMLTest(t, convertFontDir(t), src,
		WithMargins(72, 36, 72, 36),
		WithFirstPageNumber(5),
		WithFooter(models.PageBand{HTML: `<span class="r"></span>`, CSS: `.r::after { content: "end at " target-counter(url(#end), page) ", here " counter(page) }`, GrowMargin: true}),
	)
	if rep.Pages != 3 || len(rep.Warnings) != 0 {
		t.Errorf("report %+v, want 3 pages and no warning", rep)
	}
	for i, got := range bandTexts(t, data) {
		if want := fmt.Sprintf("end at 7, here %d", 5+i); !strings.Contains(got, want) {
			t.Errorf("page %d reads %q, want %q", i+1, got, want)
		}
	}
}

// TestConvert_BandPageRanges holds PageBand.PageRanges: the grammar of
// ParsePageRanges resolved against the pages the document lays out on, a
// page past the last one drawing no band rather than failing, the pages
// counted from 1 whatever their number and whatever pages are written, and
// the text of a page at the same place with the band and without it.
func TestConvert_BandPageRanges(t *testing.T) {
	t.Parallel()
	fonts := convertFontDir(t)
	for _, tt := range []struct {
		ranges string
		pages  models.PageSet
		opts   []HTMLOption
		want   string
	}{
		{"", models.PageSet{}, nil, "111"},
		{"1", models.PageSet{}, nil, "100"},
		{"2-", models.PageSet{}, nil, "011"},
		{"-2", models.PageSet{}, nil, "110"},
		{"odd", models.PageSet{}, nil, "101"},
		{"EVEN", models.PageSet{}, nil, "010"},
		{"last", models.PageSet{}, nil, "001"},
		{"!1", models.PageSet{}, nil, "011"},
		{"! last", models.PageSet{}, nil, "110"},
		{"!1,!last", models.PageSet{}, nil, "010"},
		{"!2,1-3", models.PageSet{}, nil, "101"},
		{"3,1", models.PageSet{}, nil, "101"},
		{"7", models.PageSet{}, nil, "000"},
		{"4-", models.PageSet{}, nil, "000"},
		{"1-9", models.PageSet{}, nil, "111"},
		{"1-3,!1-3", models.PageSet{}, nil, "000"},
		{"2-", models.PagesFrom(3), nil, "001"},
		{"2", models.PageSet{}, []HTMLOption{WithFirstPageNumber(2)}, "010"},
		{"2-", models.PageSet{}, []HTMLOption{WithPageRanges("2-3")}, "11"},
		{"1", models.PageSet{}, []HTMLOption{WithPageRanges("2-3")}, "00"},
		{"!1", models.PageSet{}, []HTMLOption{WithSinglePage(true)}, "0"},
	} {
		data, _ := convertHTMLTest(t, fonts, bandPages, append(tt.opts,
			WithMargins(72, 36, 72, 36),
			WithHeader(models.PageBand{HTML: "HEAD", PageRanges: tt.ranges, Pages: tt.pages}))...)
		var got strings.Builder
		for _, text := range bandTexts(t, data) {
			if strings.Contains(text, "HEAD") {
				got.WriteByte('1')
			} else {
				got.WriteByte('0')
			}
		}
		if got.String() != tt.want {
			t.Errorf("%q: header on pages %s, want %s", tt.ranges, got.String(), tt.want)
		}
	}
	for _, spec := range []string{" ", ",", "0", "3-1", "1-last", "!!1", "a", "99999999999"} {
		_, err := FromHTML(strings.NewReader(bandPages), WithConvertFontDirs(fonts),
			WithFooter(models.PageBand{HTML: "x", PageRanges: spec})).WriteTo(context.Background(), &bytes.Buffer{})
		if !errors.Is(err, ErrInvalidConvertOptions) || !errors.Is(err, ErrInvalidPageRange) || !strings.Contains(err.Error(), "footer") {
			t.Errorf("%q: err %v, want ErrInvalidConvertOptions and ErrInvalidPageRange, naming the footer", spec, err)
		}
	}
}

// TestPageSelector_LongSpecification holds that a specification of many parts
// is resolved once: its cost does not grow with the parts times the pages.
func TestPageSelector_LongSpecification(t *testing.T) {
	t.Parallel()
	const pages = 10_000
	selects := pageSelector(strings.Repeat("1-,odd,!2,", 100_000) + "last")
	n := 0
	for p := 1; p <= pages; p++ {
		if selects(p, pages) {
			n++
		}
	}
	if n != pages-1 {
		t.Errorf("%d pages selected, want every page but the second", n)
	}
}
