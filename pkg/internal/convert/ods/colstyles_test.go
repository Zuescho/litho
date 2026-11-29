package ods

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
)

// TestColumnStylesEnd ends the columns' default styles after the rows a
// sheet writes, and drops them from a sheet that writes none.
func TestColumnStylesEnd(t *testing.T) {
	st := &sheet.Style{}
	sh := &sheet.Sheet{Columns: []sheet.Column{{Style: st}}}
	columnStylesEnd(sh, 3)
	if sh.ColumnStylesEnd != 3 || sh.Columns[0].Style != st {
		t.Errorf("three rows: end %d, style %p", sh.ColumnStylesEnd, sh.Columns[0].Style)
	}
	sh = &sheet.Sheet{Columns: []sheet.Column{{Style: st}}}
	columnStylesEnd(sh, 0)
	if sh.ColumnStylesEnd != 0 || sh.Columns[0].Style != nil {
		t.Errorf("no row: end %d, style %p", sh.ColumnStylesEnd, sh.Columns[0].Style)
	}
}
