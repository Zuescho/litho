package sheet

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestConvert_SheetLinks locks the links into the book: to the page that
// prints their sheet, whether a workbook or an OpenDocument spreadsheet
// names it; a link to no sheet is dropped.
func TestConvert_SheetLinks(t *testing.T) {
	a := &Sheet{Name: "A", Rows: []Row{{Index: 0, Cells: []Cell{
		{Column: 0, Value: Value{Kind: Text, Text: "x"}, Href: "#Other!$B$2"},
		{Column: 1, Value: Value{Kind: Text, Text: "y"}, Href: "#'Other'.B2"},
		{Column: 2, Value: Value{Kind: Text, Text: "z"}, Href: "#Nowhere!A1"},
		{Column: 3, Value: Value{Kind: Text, Text: "w"}, Href: "https://example.com/"},
	}}}}
	b := &Sheet{Name: "Other", Rows: []Row{{Index: 1, Cells: []Cell{textCell(1, "target", nil)}}}}
	doc := newDoc(a)
	b.DefaultColumnWidth, b.DefaultRowHeight, b.Page = 64, 12.78, a4()
	doc.Sheets = append(doc.Sheets, b)
	out := convert(t, doc, office.Options{})
	if len(out.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(out.Pages))
	}
	var dests []int
	uris := 0
	for _, l := range out.Pages[0].Links {
		switch {
		case l.Dest != nil:
			dests = append(dests, l.Dest.Page)
		case l.URI == "https://example.com/":
			uris++
		default:
			t.Errorf("link %+v", l)
		}
	}
	if len(dests) != 2 || dests[0] != 2 || dests[1] != 2 || uris != 1 {
		t.Errorf("destinations %v and %d web links, want [2 2] and 1", dests, uris)
	}
}

// TestConvert_LinkToSheetNotPrinted locks that under Calc's rules a link
// to a cell of a sheet that prints no page leads to the first page, and
// that under Excel's it is dropped (see [pageIndex.targetPage]).
func TestConvert_LinkToSheetNotPrinted(t *testing.T) {
	for _, excel := range []bool{false, true} {
		a := &Sheet{Name: "A", Rows: []Row{{Index: 0, Cells: []Cell{
			{Column: 0, Value: Value{Kind: Text, Text: "x"}, Href: "#'1.1.1.1'.C1"},
		}}}}
		b := &Sheet{Name: "1.1.1.1", Hidden: true, Rows: []Row{{Index: 0, Cells: []Cell{textCell(2, "target", nil)}}}}
		doc := newDoc(a)
		doc.ExcelRules = excel
		b.DefaultColumnWidth, b.DefaultRowHeight, b.Page = 64, 12.78, a4()
		doc.Sheets = append(doc.Sheets, b)
		out := convert(t, doc, office.Options{})
		var dests []int
		for _, l := range out.Pages[0].Links {
			if l.Dest != nil {
				dests = append(dests, l.Dest.Page)
			}
		}
		if want := !excel; (len(dests) == 1 && dests[0] == 1) != want {
			t.Errorf("Excel's rules %v: destinations %v", excel, dests)
		}
	}
}

// TestConvert_LinkToCellCorner locks that under Excel's rules a link to a
// cell opens its page at the cell's top-left corner, where the cell's
// text prints, and under Calc's at the page's corner (see [cellCorner]).
func TestConvert_LinkToCellCorner(t *testing.T) {
	for _, excel := range []bool{false, true} {
		a := &Sheet{Name: "A", Rows: []Row{{Index: 0, Cells: []Cell{
			{Column: 0, Value: Value{Kind: Text, Text: "x"}, Href: "#Other!C3"},
		}}}}
		b := &Sheet{Name: "Other", Rows: []Row{{Index: 2, Cells: []Cell{textCell(2, "target", nil)}}}}
		doc := newDoc(a)
		doc.ExcelRules = excel
		b.DefaultColumnWidth, b.DefaultRowHeight, b.Page = 64, 12.78, a4()
		doc.Sheets = append(doc.Sheets, b)
		out := convert(t, doc, office.Options{})
		if len(out.Pages) != 2 || len(out.Pages[0].Links) != 1 || out.Pages[0].Links[0].Dest == nil {
			t.Fatalf("Excel's rules %v: %d pages, want 2 and a link to the second", excel, len(out.Pages))
		}
		d := out.Pages[0].Links[0].Dest
		wantX, wantY := 0.0, 0.0
		if excel {
			wantX, wantY = 36+2*64, 36+2*12.78
		}
		if math.Abs(d.X-wantX) > 0.01 || math.Abs(d.Y-wantY) > 0.01 {
			t.Errorf("Excel's rules %v: destination (%.2f, %.2f), want (%.2f, %.2f)", excel, d.X, d.Y, wantX, wantY)
		}
	}
}

// TestSheetLinker_ManyLinks locks the cost of links into a book of many
// pages: a hundred thousand links into the last of four sheets of 16,384
// pages each resolve in a few steps each, where a walk of every page per
// link takes billions of steps ([pageIndex]).
func TestSheetLinker_ManyLinks(t *testing.T) {
	const sheets, bands, size, links = 4, 128, 10, 100_000
	doc := &Document{}
	var pages []*pagePlan
	for s := range sheets {
		doc.Sheets = append(doc.Sheets, &Sheet{Name: fmt.Sprintf("S%d", s+1)})
		sp := &sheetPlan{idx: s}
		area := Range{LastRow: bands*size - 1, LastColumn: bands*size - 1}
		for cb := range bands {
			for rb := range bands {
				pages = append(pages, &pagePlan{sp: sp, area: area, rows: band{first: rb * size, last: rb*size + size - 1}, cols: band{first: cb * size, last: cb*size + size - 1}})
			}
		}
	}
	pg := &typeset.Page{}
	want := make([]int, links)
	for i := range links {
		// In 64 bits: i*104729 passes a 32-bit int from i = 20,506.
		r, c := int(int64(i)*7919%(bands*size)), int(int64(i)*104729%(bands*size))
		pg.Links = append(pg.Links, typeset.Link{URI: sheetLink + "S4!" + cellName(r, c)})
		want[i] = (sheets-1)*bands*bands + (c/size)*bands + r/size + 1
	}
	sl := &sheetLinker{doc: doc, pages: pages, waiting: map[int][]*typeset.Dest{}}
	start := time.Now()
	sl.resolve(pg)
	if took := time.Since(start); took > testlimit.Duration(3*time.Second) {
		t.Errorf("%d links took %v", links, took)
	}
	if len(pg.Links) != links {
		t.Fatalf("%d links resolved, want %d", len(pg.Links), links)
	}
	for i, l := range pg.Links {
		if l.Dest == nil || l.Dest.Page != want[i] {
			t.Fatalf("link %d (%s): destination %+v, want page %d", i, l.Contents, l.Dest, want[i])
		}
	}
}

// TestConvert_LinkNowhereUntagged locks that a cell or a drawing linked
// to a place in the book that prints on no page is no Link element, which
// would name no link annotation, and writes no link (see
// [builder.linkHref]).
func TestConvert_LinkNowhereUntagged(t *testing.T) {
	a := &Sheet{Name: "A", Rows: []Row{{Index: 0, Cells: []Cell{
		{Column: 0, Value: Value{Kind: Text, Text: "x"}, Href: "#Empty!B2"},
	}}}, Drawings: []Drawing{{
		From: Anchor{Row: 2}, Width: 100, Height: 50, Name: "Picture 1", Alt: "Logo", Href: "#Empty!A1",
		Picture: &layout.Picture{Width: 1, Height: 1, Source: &typeset.ImageSource{Width: 1, Height: 1}},
	}}}
	b := &Sheet{Name: "Other", Rows: []Row{{Index: 0, Cells: []Cell{textCell(0, "target", nil)}}}}
	doc := excelDoc(a)
	b.DefaultColumnWidth, b.DefaultRowHeight, b.Page = 64, 12.78, a4()
	doc.Sheets = append(doc.Sheets, b, &Sheet{Name: "Empty", DefaultColumnWidth: 64, DefaultRowHeight: 12.78, Page: a4()})
	out := convert(t, doc, office.Options{})
	if len(out.Pages) != 2 || len(out.Pages[0].Links) != 0 {
		t.Fatalf("%d pages, first with links %+v, want 2 and none", len(out.Pages), out.Pages[0].Links)
	}
	links, figures := 0, 0
	stack := []*typeset.StructElem{out.Structure}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch e.Role {
		case "Link":
			links++
		case "Figure":
			figures++
		}
		stack = append(stack, e.Kids...)
	}
	if links != 0 || figures != 1 {
		t.Errorf("%d Link and %d Figure elements, want none and the picture", links, figures)
	}
}
