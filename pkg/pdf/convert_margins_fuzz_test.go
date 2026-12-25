package pdf

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// FuzzConvert_PageSetup converts a small source of each kind under any
// margins and any fit: it writes pages, or fails with the error of an
// invalid option or of the page limit, and neither panics nor loops. No
// word of a sheet or a body starts left of the margin asked for.
func FuzzConvert_PageSetup(f *testing.F) {
	for kind := range uint8(5) {
		f.Add(kind, uint8(15), 0.0, 0.0, 0.0, 0.0, 1, 0)
		f.Add(kind, uint8(1), 700.0, 0.0, 0.0, 0.0, 0, 1)
		f.Add(kind, uint8(10), 0.0, 300.0, 0.0, 300.0, 1, 1)
		f.Add(kind, uint8(5), 390.0, 0.0, 385.0, 0.0, 0, 0)
	}
	f.Add(uint8(2), uint8(8), 0.0, 0.0, 0.0, math.Inf(1), -1, math.MaxInt)
	dir := f.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "convert_serif.ttf"), convertTestFont(), 0o600); err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, kind, sides uint8, top, right, bottom, left float64, wide, tall int) {
		opts := []MarginOption{}
		for i, m := range []MarginOption{WithMarginTop(top), WithMarginRight(right), WithMarginBottom(bottom), WithMarginLeft(left)} {
			if sides&(1<<i) != 0 {
				opts = append(opts, m)
			}
		}
		common := []ConvertOption{WithConvertFontDirs(dir), WithConvertLimits(models.Limits{MaxConvertPages: 20})}
		var words []WordProcessingOption
		var sheets []SpreadsheetOption
		var cells []CSVOption
		for _, o := range common {
			words, sheets, cells = append(words, o), append(sheets, o), append(cells, o)
		}
		for _, o := range opts {
			words, sheets, cells = append(words, o), append(sheets, o), append(cells, o)
		}
		if wide != 0 || tall != 0 {
			sheets, cells = append(sheets, WithFitToPages(wide, tall)), append(cells, WithFitToPages(wide, tall))
		}
		ps := letterSetup()
		ps.bands = true
		var c *Conversion
		switch kind % 5 {
		case 0:
			c = FromDOCX(bytes.NewReader(marginDOCX(t, ps)), words...)
		case 1:
			c = FromODT(bytes.NewReader([]byte(marginODT(ps))), words...)
		case 2:
			c = FromXLSX(bytes.NewReader(marginXLSX(t, ps, "S!$A$1:$C$20")), sheets...)
		case 3:
			c = FromODS(bytes.NewReader([]byte(marginODS(ps, "S.A1:S.C20"))), sheets...)
		case 4:
			c = FromCSV(bytes.NewReader([]byte("a,b\n1,2\n")), cells...)
		}
		ctx := context.Background()
		var out bytes.Buffer
		rep, err := c.WriteTo(ctx, &out)
		if errors.Is(err, ErrInvalidConvertOptions) || errors.Is(err, ErrConvertTooManyPages) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if rep.Pages < 1 {
			t.Fatal("no page without an error")
		}
		if sides&8 == 0 {
			return
		}
		r, err := Open(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		els, err := r.ExtractTextElements(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range els {
			// A workbook's margins print in whole printer pixels.
			if e.X < left-1 {
				t.Fatalf("%q starts %v points in, left of the margin of %v", e.Text, e.X, left)
			}
		}
	})
}
