package sheet

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
)

// TestMeasure_ExcelSetsHangulAndSpacesApart locks the width of Korean
// text of a Latin face under Excel's rules: each Hangul character is 1 em
// wide, in the Korean face of the font's design, and each space between
// the words is the Latin face's own.
//
// # Corpus evidence
//
//   - probe, xlsx: xlsx-cjk-named prints 한국어 스프레드시트 of Calibri 11 at
//     11.04 points as nine Malgun Gothic characters 11.04 wide around a
//     Calibri space 2.50 wide; of Times New Roman 11 as Batang characters
//     11.04 wide around a Times New Roman space 2.76 wide.
func TestMeasure_ExcelSetsHangulAndSpacesApart(t *testing.T) {
	m := newMeasurer(context.Background(), pinnedFonts(t), "")
	m.fallback = text.FallbackExcel
	for _, face := range []string{"Calibri", "Times New Roman"} {
		f := font{families: []string{face}, size: 11}
		space := m.width(f, "A A") - m.width(f, "AA")
		if got, want := m.width(f, "한국어 스프레드시트"), 9*11+space; !near(got, want, 0.01) {
			t.Errorf("%s: %v wide, want %v: nine Hangul 1 em wide and a space of %v", face, got, want, space)
		}
	}
}
