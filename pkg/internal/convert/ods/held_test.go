package ods

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// pageSink takes the pages of a conversion and drops them.
type pageSink struct{ pages int }

func (*pageSink) Expect(int) {}

func (*pageSink) Elements(context.Context, int64) (bool, error) { return true, nil }

func (s *pageSink) Page(context.Context, *typeset.Page) error { s.pages++; return nil }

// TestConvert_ShapeTextHeldByThePagesItShows locks that the glyph runs of
// a text box's text are charged to the budget by the pages that keep
// them: a box drawn on each of the pages it crosses lays all its lines
// out on each, and a page gives back the charge of the lines it does not
// show, so the pages of a conversion that hands them over add nothing of
// the text's runs to what the read workbook holds once they are done, only
// the structure element the text has on each page.
func TestConvert_ShapeTextHeldByThePagesItShows(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "..", "test", "integration", "testdata", "fonts", "liberation-2.1.5")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("fixture fonts not fetched (make corpus-fetch CORPUS=fonts)")
	}
	fonts, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	held := func(lines int) (int64, int) {
		f := flat{
			body: `<table:table table:name="S"><table:shapes>` +
				`<draw:frame draw:name="box" svg:x="1in" svg:y="1in" svg:width="3in" svg:height="40in"><draw:text-box>` +
				strings.Repeat(`<text:p>A line of the text box</text:p>`, lines) +
				`</draw:text-box></draw:frame>` +
				`</table:shapes><table:table-row><table:table-cell/></table:table-row></table:table>`,
		}
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		opts := office.Options{Sink: &pageSink{}}
		doc, _, err := Read(ctx, f.bytes(), fonts, opts)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		read := mem.Held()
		if _, err := sheet.Convert(ctx, doc, fonts, opts); err != nil {
			t.Fatalf("Convert: %v", err)
		}
		return mem.Held() - read, opts.Sink.(*pageSink).pages
	}
	line, _ := held(1)
	got, pages := held(200)
	if pages < 4 {
		t.Fatalf("%d pages, want the box across 4 or more", pages)
	}
	// The text keeps its font, which one line loads whole, and one structure
	// element on each page until the document is written, a charge under a
	// kibibyte; the glyph runs of one line alone are charged more.
	if extra := got - line; extra < 0 || extra/int64(pages) > 1<<10 {
		t.Errorf("the pages add %d bytes held after the conversion, %d with one line in the box: more than a structure element on each of %d pages", got, line, pages)
	}
}
