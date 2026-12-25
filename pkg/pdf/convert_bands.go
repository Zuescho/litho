package pdf

import (
	"fmt"

	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/models"
)

// configBand is a band of [WithHeader] or [WithFooter].
type configBand struct {
	band   models.PageBand
	footer bool
}

// htmlBands returns the bands of c as the HTML converter takes them.
func (c *convertConfig) htmlBands() []htmlconv.Band {
	if len(c.bands) == 0 {
		return nil
	}
	out := make([]htmlconv.Band, len(c.bands))
	for i, b := range c.bands {
		room := htmlconv.RoomMargin
		if b.band.GrowMargin {
			room = htmlconv.RoomContent
		}
		out[i] = htmlconv.Band{
			Footer:   b.footer,
			HTML:     b.band.HTML,
			CSS:      b.band.CSS,
			Pages:    b.band.Pages,
			Selects:  pageSelector(b.band.PageRanges),
			Room:     room,
			Fill:     b.band.FillMargin,
			Isolated: b.band.IgnoreDocumentStyles,
		}
	}
	return out
}

// pageCounterStart returns the page counter's value before the first page
// [WithFirstPageNumber] asks for.
func (c *convertConfig) pageCounterStart() int {
	if !c.firstPageNumberSet {
		return 0
	}
	return c.firstPageNumber - 1
}

// pageSelector returns whether spec, the PageRanges of a band, selects page n
// of a document of pages pages, nil when it selects every page.
// [convertConfig.checkBandPages] accepted spec. The function resolves spec once
// for a page count and keeps the answer, for the few page counts the layouts
// of one conversion have: it belongs to that conversion, whose layout calls it
// from one goroutine.
func pageSelector(spec string) func(n, pages int) bool {
	if spec == "" {
		return nil
	}
	var parts []pagePart
	if err := scanPageRanges(spec, openPageEnd, func(p pagePart) { parts = append(parts, p) }); err != nil {
		// checkBandPages refused the conversion already.
		return nil
	}
	resolved := map[int][]bool{}
	return func(n, pages int) bool {
		selected, ok := resolved[pages]
		if !ok {
			selected = partPages(parts, pages)
			resolved[pages] = selected
		}
		return n >= 1 && n < len(selected) && selected[n]
	}
}

// partPages returns, at the index of each page of a document of pages
// pages, whether parts select it. They were read before the page count was
// known: the part "last" is the page [openPageEnd], and one past the last page
// selects nothing.
func partPages(parts []pagePart, pages int) []bool {
	included, excluded := newPageSet(pages), newPageSet(pages)
	all := true
	for _, p := range parts {
		all = all && p.exclude
		if p.first == openPageEnd {
			p.first = pages
		}
		if p.last = min(p.last, pages); p.first > p.last {
			continue
		}
		if p.exclude {
			excluded.add(p, nil)
		} else {
			included.add(p, nil)
		}
	}
	selected := make([]bool, pages+1)
	for n := 1; n <= pages; n++ {
		selected[n] = (all || included.has(n)) && !excluded.has(n)
	}
	return selected
}

// checkBandPages returns an error for a band whose PageRanges does not read
// as [ParsePageRanges] reads it, the page count aside.
func (c *convertConfig) checkBandPages() error {
	for _, b := range c.bands {
		if b.band.PageRanges == "" {
			continue
		}
		if err := scanPageRanges(b.band.PageRanges, openPageEnd, nil); err != nil {
			name := "header"
			if b.footer {
				name = "footer"
			}
			return fmt.Errorf("%w: the pages of a %s: %w", ErrInvalidConvertOptions, name, err)
		}
	}
	return nil
}
