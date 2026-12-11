package chart

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// pivotRect is a chart of PivotChartRoundTrip's size, 15.986 by 9.006 cm.
var pivotRect = typeset.Rect{X: 0, Y: 0, Width: 453.12, Height: 255.26}

// buttonRects returns the boxes of the paths of frags filled with col.
func buttonRects(frags []typeset.Fragment, col typeset.Color) []typeset.Rect {
	var out []typeset.Rect
	for _, p := range paths(frags, col) {
		out = append(out, bounds(p))
	}
	return out
}

// closeRect reports two rectangles within 0.02 pt of each other.
func closeRect(a, b typeset.Rect) bool {
	return math.Abs(a.X-b.X) < 0.02 && math.Abs(a.Y-b.Y) < 0.02 && math.Abs(a.Width-b.Width) < 0.02 && math.Abs(a.Height-b.Height) < 0.02
}

// TestRender_PivotFieldButtons locks the buttons LibreOffice draws on a
// pivot chart and the room they take: the row buttons at the bottom left,
// the page buttons at the top left, the data field's button over the
// legend's entries, in a legend 0.1625 of the chart wide and 0.3444 of it
// high; the plot area's bars stand on the row buttons' band.
//
// # Corpus evidence
//
//   - libreoffice/ods: chart2/PivotChartRoundTrip.ods prints its "Group
//     Segment" button at 8.51, 2.84 pt from the chart's bottom-left
//     corner, 85.04 by 19.84 pt, and its "Data" button 67.95 pt wide,
//     2.83 pt inside the right legend's top and sides.
//   - probe, ods: PivotChartRoundTrip with a page field prints its button
//     at 2.84, 2.83 pt from the chart's top-left corner, 113.38 by 19.84
//     pt.
func TestRender_PivotFieldButtons(t *testing.T) {
	c := barChart(1, 2, 3)
	c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10}}
	plain := Render(context.Background(), ahem(t), c, pivotRect)
	c.FieldButtons = &FieldButtons{
		Page:   []FieldButton{{Label: "R | all"}},
		Row:    []FieldButton{{Label: "Seg"}, {Label: "Size", Filtered: true}},
		Legend: []FieldButton{{Label: "D", Data: true}},
	}
	frags := Render(context.Background(), ahem(t), c, pivotRect)
	grey := buttonRects(frags, fieldButtonFill)
	want := []typeset.Rect{
		{X: 2.835, Y: 2.835, Width: 113.386, Height: 19.843},
		{X: 8.504, Y: 255.26 - 2.835 - 19.843, Width: 85.039, Height: 19.843},
		{X: 96.378, Y: 255.26 - 2.835 - 19.843, Width: 85.039, Height: 19.843},
	}
	if len(grey) != len(want) {
		t.Fatalf("%d grey buttons, want %d", len(grey), len(want))
	}
	for i := range want {
		if !closeRect(grey[i], want[i]) {
			t.Errorf("button %d = %+v, want %+v", i, grey[i], want[i])
		}
	}
	data := buttonRects(frags, dataButtonFill)
	legendW := 453.12 * 13 / 80
	if len(data) != 1 || math.Abs(data[0].Width-(legendW-5.669)) > 0.02 || math.Abs(data[0].X+data[0].Width-(453.12-5.953-2.835)) > 0.02 {
		t.Errorf("data button = %+v, want %.2f wide, 8.79 pt from the right", data, legendW-5.669)
	}
	if got := len(paths(frags, filteredArrow)); got != 1 {
		t.Errorf("%d blue arrows, want 1", got)
	}
	if got := len(paths(frags, typeset.Black)); got < 2 {
		t.Errorf("%d black paths, want the two black arrows at least", got)
	}
	// The legend's key comes first, the bars after it.
	before, after := paths(plain, red), paths(frags, red)
	if len(before) != 4 || len(after) != 4 {
		t.Fatalf("%d and %d red paths", len(before), len(after))
	}
	b0, b1 := bounds(before[3]), bounds(after[3])
	if math.Abs(b1.Y+b1.Height-(b0.Y+b0.Height-fieldBand)) > 0.01 || b1.Y <= b0.Y {
		t.Errorf("bar %+v did not give up both bands from %+v", b1, b0)
	}
}

// TestRender_PivotLegendBelow holds a pivot chart's legend below the plot
// area to its least size, standing on the row buttons' band, its button
// 2 cm wide.
func TestRender_PivotLegendBelow(t *testing.T) {
	c := barChart(1, 2, 3)
	c.Legend = &Legend{Position: LegendBottom, Style: TextStyle{Size: 10}, Frame: Frame{Fill: &Paint{Color: blue}}}
	c.FieldButtons = &FieldButtons{Row: []FieldButton{{Label: "Segment"}}, Legend: []FieldButton{{Label: "Yr"}}}
	frags := Render(context.Background(), ahem(t), c, pivotRect)
	lg := buttonRects(frags, blue)
	if len(lg) != 1 {
		t.Fatalf("%d legend boxes", len(lg))
	}
	want := typeset.Rect{X: 453.12/2 - 453.12*13/160, Y: 255.26 - fieldBand - 255.26*31/90, Width: 453.12 * 13 / 80, Height: 255.26 * 31 / 90}
	if !closeRect(lg[0], want) {
		t.Errorf("legend = %+v, want %+v", lg[0], want)
	}
	grey := buttonRects(frags, fieldButtonFill)
	if len(grey) != 2 || !closeRect(grey[0], typeset.Rect{X: want.X + 2.835, Y: want.Y + 2.835, Width: 56.693, Height: 19.843}) {
		t.Errorf("legend buttons = %+v", grey)
	}
}
