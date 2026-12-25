package sheet

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// sheetLink marks the target of a cell's link into the book itself while
// the pages are laid out: the layout engine keeps it as a URI, and
// a [sheetLinker] turns it into the page that shows its cell.
const sheetLink = "x-litho-sheet:"

// cellHref returns the link target a cell's Href is laid out with: a
// target in the book ("#Sheet!A1") marked as a [sheetLink], any other
// unchanged.
func cellHref(href string) string {
	if rest, ok := strings.CutPrefix(href, "#"); ok {
		return sheetLink + rest
	}
	return href
}

// linkHref returns the link target a cell's or a drawing's Href is laid
// out with ([cellHref]), "" for none: a target in the book that leads to
// no page links nowhere, and its text or picture is no Link element, which
// would name no link annotation (ISO 14289-1, 7.18.5).
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/hyperlink.xlsx links a shape to Sheet2!A1, a
//     sheet that prints nothing: its Figure stood in a Link element
//     without an annotation; litho/xlsx: options_hidden_sheets links
//     cells to hidden sheets alike.
func (b *builder) linkHref(href string) string {
	h := cellHref(href)
	if target, ok := strings.CutPrefix(h, sheetLink); ok && b.links != nil {
		if page, _, _, _ := b.links.pageIndex().targetPage(b.doc, target, b.links.pages); page == 0 {
			return ""
		}
	}
	return h
}

// sheetTarget reads a link target in the book: a sheet's name, quoted or
// not, then optionally "!" (a workbook's) or "." (an OpenDocument's) and
// an A1 cell, its "$" signs ignored (ECMA-376 Part 1, 18.3.1.47 location;
// ODF 1.3 Part 3, 19.910 xlink:href). It returns the index sheetIndex
// gives the sheet's name, the cell, whether a cell is named, and false
// when no sheet has that name.
func sheetTarget(sheetIndex func(string) int, target string) (sheet, row, col int, cell, ok bool) {
	name, ref := target, ""
	if strings.HasPrefix(target, "'") {
		if end := strings.Index(target[1:], "'"); end >= 0 {
			name, ref = target[1:end+1], strings.TrimLeft(target[end+2:], "!.")
		}
	} else if i := strings.LastIndexAny(target, "!."); i >= 0 {
		name, ref = target[:i], target[i+1:]
		if sheetIndex(name) < 0 && sheetIndex(target) >= 0 {
			name, ref = target, ""
		}
	}
	sheet = sheetIndex(name)
	if sheet < 0 {
		return 0, 0, 0, false, false
	}
	if ref != "" {
		p := &fparser{src: ref}
		if r, c, okRef := p.cellRef(); okRef {
			return sheet, r, c, true, true
		}
	}
	return sheet, 0, 0, false, true
}

// pageIndex finds the page that prints a cell in a time that does not
// grow with the pages: a book of thousands of pages and a hundred
// thousand links into it resolves each link in a few steps rather than a
// walk of every page and every sheet name.
//
// # Corpus evidence
//
//   - probe, xlsx: 100,000 cells linked each to a cell of a second sheet
//     print on 4,256 pages in 9.8 seconds and 1.0 GB at most, where the
//     same cells without links take 6.7 seconds and 0.61 GB: the links'
//     annotations and Link elements, not their resolution; a walk of
//     every page per link takes 6.8 seconds for 100,000 links into the
//     last of four sheets of 16,384 pages, the index 0.07.
type pageIndex struct {
	// sheets maps each sheet's name, lower-cased, to its index, the
	// first sheet of a name standing.
	sheets map[string]int
	// first is the first page, 1-based, of each sheet that prints.
	first map[int]int
	// runs holds, by sheet, the runs of the sheet's pages of cells that
	// follow one another in one print area, each ordered by its row band
	// and then its column band: the bands of one area do not overlap.
	runs map[int][][]int
}

// newPageIndex indexes the sheets of doc and the pages planned for it.
func newPageIndex(doc *Document, pages []*pagePlan) *pageIndex {
	ix := &pageIndex{sheets: make(map[string]int, len(doc.Sheets)), first: map[int]int{}, runs: map[int][][]int{}}
	for i, sh := range doc.Sheets {
		if sh == nil {
			continue
		}
		if _, ok := ix.sheets[strings.ToLower(sh.Name)]; !ok {
			ix.sheets[strings.ToLower(sh.Name)] = i
		}
	}
	for k, p := range pages {
		si := p.sp.idx
		if _, ok := ix.first[si]; !ok {
			ix.first[si] = k + 1
		}
		if p.notes != nil {
			continue
		}
		runs := ix.runs[si]
		if n := len(runs); n > 0 {
			if prev := pages[runs[n-1][len(runs[n-1])-1]]; prev.area == p.area && k > 0 && pages[k-1] == prev {
				runs[n-1] = append(runs[n-1], k)
				continue
			}
		}
		ix.runs[si] = append(runs, []int{k})
	}
	for _, runs := range ix.runs {
		for _, run := range runs {
			slices.SortFunc(run, func(a, b int) int {
				return cmp.Or(cmp.Compare(pages[a].rows.first, pages[b].rows.first), cmp.Compare(pages[a].cols.first, pages[b].cols.first))
			})
		}
	}
	return ix
}

// sheetIndex returns the index of the sheet named name, ignoring case, -1
// for none.
func (ix *pageIndex) sheetIndex(name string) int {
	if i, ok := ix.sheets[strings.ToLower(name)]; ok {
		return i
	}
	return -1
}

// cellPage returns the 0-based page of pages that prints cell (r, c) of
// sheet si in its bands, the first in page order, -1 for none.
func (ix *pageIndex) cellPage(pages []*pagePlan, si, r, c int) int {
	at := func(run []int, r, c int) int {
		i, _ := slices.BinarySearchFunc(run, [2]int{r, c}, func(k int, at [2]int) int {
			return cmp.Or(cmp.Compare(pages[k].rows.first, at[0]), cmp.Compare(pages[k].cols.first, at[1]))
		})
		return i
	}
	for _, run := range ix.runs[si] {
		// The row band is the last that starts at or before r, the page
		// the last of that band whose columns start at or before c.
		end := at(run, r+1, math.MinInt)
		if end == 0 {
			continue
		}
		rows := pages[run[end-1]].rows
		i := at(run[:end], rows.first, c+1)
		if i == 0 {
			continue
		}
		if p := pages[run[i-1]]; p.rows == rows && r <= rows.last && c >= p.cols.first && c <= p.cols.last {
			return run[i-1]
		}
	}
	return -1
}

// sheetLinker turns the links of the pages that mark a target in the
// book into links to the page that prints their cell, or the first page
// of their sheet, as LibreOffice exports a link into the book; a link to a
// sheet or a name that prints no page is dropped. pages are the planned
// pages, pages[k] printing as page k+1, tables[i] the Table element of
// page i+1, which the link names as its structure destination (ISO
// 14289-2, 8.8).
//
// A page's links are resolved once the page is laid out, before it is
// handed over: a link to a later page names that page's Table once the
// page is laid out, through the destination it keeps in waiting, which
// the sink reads at the end.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/hyperlinks.xlsx links "#Offering!$B$2", which LibreOffice
//     exports as a link to page 3, the first of sheet Offering.
type sheetLinker struct {
	doc    *Document
	pages  []*pagePlan
	tables []*typeset.StructElem
	// waiting holds, by 1-based page, the destinations to that page made
	// before it was laid out.
	waiting map[int][]*typeset.Dest
	// index finds the pages of the links' targets, built for the first.
	index *pageIndex
}

// pageIndex returns the index of the pages, built at the first call.
func (sl *sheetLinker) pageIndex() *pageIndex {
	if sl.index == nil {
		sl.index = newPageIndex(sl.doc, sl.pages)
	}
	return sl.index
}

// table records t as the Table element of the next page laid out and
// gives it to the destinations waiting for that page.
func (sl *sheetLinker) table(t *typeset.StructElem) {
	sl.tables = append(sl.tables, t)
	page := len(sl.tables)
	for _, d := range sl.waiting[page] {
		d.Elem = t
	}
	delete(sl.waiting, page)
}

// untag forgets the elements of the pages laid out so far, which a
// document written without tags does not name.
func (sl *sheetLinker) untag() {
	clear(sl.tables)
}

// resolve resolves the links of pg, the last page laid out.
func (sl *sheetLinker) resolve(pg *typeset.Page) {
	links := pg.Links[:0]
	for _, l := range pg.Links {
		target, ok := strings.CutPrefix(l.URI, sheetLink)
		if !ok {
			links = append(links, l)
			continue
		}
		if page, r, c, cell := sl.pageIndex().targetPage(sl.doc, target, sl.pages); page > 0 {
			d := &typeset.Dest{Page: page}
			if cell && sl.doc.ExcelRules {
				d.X, d.Y = cellCorner(sl.pages[page-1], r, c)
			}
			if page <= len(sl.tables) {
				d.Elem = sl.tables[page-1]
			} else {
				sl.waiting[page] = append(sl.waiting[page], d)
			}
			l.URI, l.Dest = "", d
			links = append(links, l)
		}
	}
	pg.Links = links
}

// targetPage returns the 1-based page that prints the link target in the
// book target, 0 for none, with the cell it names and whether it prints
// on that page. Under Calc's rules a target on a sheet that
// prints no page, hidden or empty, leads to the first page: LibreOffice
// exports such a link as a link to the document itself, which opens at
// its start.
//
// # Corpus evidence
//
//   - libreoffice/ods: sc/sheet_name_with_dots.ods links "#'1.1.1.1'.C1"
//     and "#'1.1.1.1'!C2", cells of an empty sheet, and LibreOffice
//     exports both as links to the uploaded file.
//   - litho/ods: sheet-selection links "#Data.A1" on a hidden sheet, which
//     LibreOffice exports as a link to the uploaded file.
func (ix *pageIndex) targetPage(doc *Document, target string, pages []*pagePlan) (page, row, col int, onPage bool) {
	si, r, c, cell, ok := sheetTarget(ix.sheetIndex, target)
	if !ok {
		return 0, 0, 0, false
	}
	first, prints := ix.first[si]
	if !doc.ExcelRules && len(pages) > 0 && !prints {
		return 1, 0, 0, false
	}
	if cell {
		if k := ix.cellPage(pages, si, r, c); k >= 0 {
			return k + 1, r, c, true
		}
	}
	return first, 0, 0, false
}

// cellCorner returns the top-left corner of cell (r, c) on page p, which
// prints it in its band, in page points: where a link to the cell opens
// the page, so that a reader lands on the cell rather than at the top of
// the page.
//
// # Corpus evidence
//
//   - poi/xlsx: openxml4j/50154.xlsx links a picture to
//     #'Апаче ПОИ'!A1, spreadsheet/47504.xlsx a rectangle to #Sheet1!A1,
//     and libreoffice/xlsx: sc/hyperlinks.xlsx cells to Offering!$B$2,
//     $G$3 and $B$4: Excel writes each as a URI of the location, which
//     no reader can follow, and LibreOffice as a link to the sheet's first
//     page; the link goes to the cell, as following it in Excel shows it.
func cellCorner(p *pagePlan, r, c int) (x, y float64) {
	sp := p.sp
	pb := pageBuilder{g: sp.g, p: p}
	regs := pb.layoutRegions()
	rg := regs[len(regs)-1]
	ox, oy := cellsOrigin(p, pb.dataW, pb.dataH)
	return ox + float64(rg.left(sp.g, c, c)*p.zoom()), oy + float64(rg.y(sp.g, r)*p.zoom())
}
