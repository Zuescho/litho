package sheet

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestConvert_CalcTurnedWrap locks how Calc wraps and places turned text
// that wraps: at 30 degrees in a 30 mm square cell the text breaks into
// two lines whose block's box stands against the padded left and bottom
// edges, top-aligned text moves the block to the padded top, and a
// quarter turn breaks at the room and right-aligns each line under top
// alignment. The positions are Calc's print of the same cells (probe, ods).
func TestConvert_CalcTurnedWrap(t *testing.T) {
	const text = "Alpha beta gamma delta epsilon zeta eta theta iota kappa lambda"
	fill := Fill{Color: css.Color{R: 0.9, G: 0.9, B: 0.9, A: 1}}
	for _, tc := range []struct {
		name  string
		align Alignment
		// want are the lines and their baselines' starts from the cell's
		// bottom-left corner.
		want []struct {
			text string
			x, y float64
		}
	}{
		{"30 bottom", Alignment{Rotation: 30, Wrap: true}, []struct {
			text string
			x, y float64
		}{{"Alpha beta gamma delta epsilon", 5.59, 12.53}, {"zeta eta theta iota kappa lambda", 11.17, 2.83}}},
		{"30 top", Alignment{Rotation: 30, Wrap: true, Vertical: VTop, Horizontal: HRight}, []struct {
			text string
			x, y float64
		}{{"Alpha beta gamma delta epsilon", 5.59, 3.63}, {"zeta eta theta iota kappa lambda", 11.17, -6.07}}},
		{"90 top", Alignment{Rotation: 90, Wrap: true, Vertical: VTop}, []struct {
			text string
			x, y float64
		}{{"Alpha beta", 10.12, 36.25}, {"gamma delta", 21.32, 26.25}, {"lambda", 54.91, 51.25}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &Style{Fill: fill, Align: tc.align}
			sh := &Sheet{Name: "S", DefaultColumnWidth: 85.07, Rows: []Row{{
				Index: 0, Height: 85.07, CustomHeight: true,
				Cells: []Cell{textCell(0, text, st)},
			}}}
			pg := convert(t, newDoc(sh), office.Options{}).Pages[0]
			cell := filledPaths(pg)
			if len(cell) == 0 {
				t.Fatal("no cell filled")
			}
			x0, bottom := cell[0][0].X, cell[0][0].Y
			for _, p := range cell[0] {
				x0, bottom = min(x0, p.X), min(bottom, p.Y)
			}
			for _, w := range tc.want {
				var got *run
				for _, r := range runs(pg) {
					if strings.TrimSpace(r.text) == w.text {
						got = &r
						break
					}
				}
				if got == nil {
					t.Fatalf("no line %q:\n%s", w.text, dump(pg))
				}
				if !near(got.x-x0, w.x, 0.2) || !near(got.y-bottom, w.y, 0.2) {
					t.Errorf("%q starts at (%.2f, %.2f) of the cell, want (%.2f, %.2f)", w.text, got.x-x0, got.y-bottom, w.x, w.y)
				}
			}
		})
	}
}

// TestConvert_CalcTurnedUnwrapped locks how Calc places turned text that
// does not wrap: one line whose upright box the horizontal alignment
// places across the cell, centred under the general alignment, and the
// vertical alignment along it; a quarter turn sets the line along the
// room, past its far end when longer, and the general alignment sets a
// number at the end. The positions are Calc's print of the same cells
// (probe, ods), the line's start from the cell's bottom-left corner.
func TestConvert_CalcTurnedUnwrapped(t *testing.T) {
	const long = "Alpha beta gamma delta epsilon zeta eta theta"
	fill := Fill{Color: css.Color{R: 0.9, G: 0.9, B: 0.9, A: 1}}
	for _, tc := range []struct {
		name  string
		align Alignment
		cell  Cell
		x, y  float64
	}{
		{"30 start bottom", Alignment{Rotation: 30, Horizontal: HLeft, Vertical: VBottom}, textCell(0, long, nil), 5.59, 2.80},
		{"30 centre top", Alignment{Rotation: 30, Horizontal: HCenter, Vertical: VTop}, textCell(0, long, nil), -45.01, -26.96},
		{"30 end middle", Alignment{Rotation: 30, Horizontal: HRight, Vertical: VMiddle}, textCell(0, long, nil), -95.61, -12.08},
		{"330 general", Alignment{Rotation: -30}, textCell(0, "Short", nil), 30.42, 14.77},
		{"90 centre top", Alignment{Rotation: 90, Horizontal: HCenter, Vertical: VTop}, textCell(0, long, nil), 46.04, -122.20},
		{"270 end bottom", Alignment{Rotation: -90, Horizontal: HRight, Vertical: VBottom}, textCell(0, long, nil), 74.95, 207.24},
		{"90 general number", Alignment{Rotation: 90}, numCell(0, 12345, nil), 81.95, 0.99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.cell
			c.Style = &Style{Fill: fill, Align: tc.align}
			sh := &Sheet{Name: "S", DefaultColumnWidth: 85.07, Rows: []Row{{Index: 0, Height: 85.07, CustomHeight: true, Cells: []Cell{c}}}}
			pg := convert(t, newDoc(sh), office.Options{}).Pages[0]
			cell := filledPaths(pg)
			if len(cell) == 0 {
				t.Fatal("no cell filled")
			}
			x0, bottom := cell[0][0].X, cell[0][0].Y
			for _, p := range cell[0] {
				x0, bottom = min(x0, p.X), min(bottom, p.Y)
			}
			rs := runs(pg)
			if len(rs) != 1 {
				t.Fatalf("%d runs, want one line:\n%s", len(rs), dump(pg))
			}
			if got := rs[0]; !near(got.x-x0, tc.x, 0.2) || !near(got.y-bottom, tc.y, 0.2) {
				t.Errorf("%q starts at (%.2f, %.2f) of the cell, want (%.2f, %.2f)", got.text, got.x-x0, got.y-bottom, tc.x, tc.y)
			}
		})
	}
}

// TestCalcTurnLines locks the length Calc wraps turned text at: the room
// over the sine shortened, pass by pass, by calcTurnShorten of the lines'
// height times the cosine, and half the room over the sine when a pass
// leaves no length.
//
// # Corpus evidence
//
//   - probe, ods: 40, 75, 150 and 300 words "i" in Liberation Sans 10
//     turned 30 degrees in a 30 mm row keep 31, 30, 27 and 3 words a
//     line; 75, 150 and 300 in a 60 mm row keep 65, 64 and 62.
func TestCalcTurnLines(t *testing.T) {
	b := &pageBuilder{builder: &builder{m: newMeasurer(t.Context(), pinnedFonts(t), "")}}
	f := font{families: []string{"Liberation Sans"}, size: 10}
	sin, cos := 0.5, math.Sqrt(0.75)
	for _, tc := range []struct {
		n    int
		row  float64
		want int
	}{
		{40, 85.04, 31},
		{75, 85.04, 30},
		{150, 85.04, 27},
		{300, 85.04, 3},
		{75, 170.08, 65},
		{150, 170.08, 64},
		{300, 170.08, 62},
	} {
		d := &display{text: strings.TrimSpace(strings.Repeat("i ", tc.n))}
		lines := b.calcTurnLines(d, f, tc.row-1.98, sin, cos, b.m.lineHeight(f))
		if got := strings.Count(lines[0].text, "i"); got != tc.want {
			t.Errorf("%d words in a row of %.2f: %d a line, want %d", tc.n, tc.row, got, tc.want)
		}
	}
}

// TestCalcTurnBreak locks how Calc breaks wrapped turned text: a word that
// does not fit beside the line's start begins the next line, one longer
// than a line breaks after its last fitting letter and its rest begins a
// line the next words join, and a line breaks after a hyphen. The lines
// are Calc's print of the same cells turned 30 degrees (probe, ods).
func TestCalcTurnBreak(t *testing.T) {
	b := &pageBuilder{builder: &builder{m: newMeasurer(t.Context(), pinnedFonts(t), "")}}
	f := font{families: []string{"Liberation Sans"}, size: 10}
	sin, cos := 0.5, math.Sqrt(0.75)
	for _, tc := range []struct {
		text string
		row  float64
		want []string
	}{
		{"ab cd Pneumonoultramicroscopicsilicovolcanoconiosis ef gh", 56.69,
			[]string{"ab cd", "Pneumonoultramicr", "oscopicsilicovolcan", "oconiosis ef gh"}},
		{"a Supercalifragilisticexpialidocious b Antidisestablishmentarianism c", 56.69,
			[]string{"a", "Supercalifragilistic", "expialidocious b", "Antidisestablishm", "entarianism c"}},
		{"well-known-long-hyphenated-compound-word-list here", 56.69,
			[]string{"well-known-long-", "hyphenated-", "compound-word-list", "here"}},
		{"Pneumonoultramicroscopic silicovolcanoconiosisxyzxyzxyzxyzxyz", 28.35,
			[]string{"Pneu", "mono", "ultra", "micro", "scopi", "c", "silico", "volca", "noco", "niosis", "xyzxy", "zxyzx", "yzxyz"}},
	} {
		d := &display{text: tc.text}
		var got []string
		for _, l := range b.calcTurnLines(d, f, tc.row-2, sin, cos, b.m.lineHeight(f)) {
			got = append(got, strings.TrimSpace(l.text))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q in a row of %.2f:\n got %q\nwant %q", tc.text, tc.row, got, tc.want)
		}
	}
}
