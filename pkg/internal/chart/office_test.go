package chart

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestOfficeIntervals_ProbeCharts holds Office's automatic scale to the
// charts Excel and PowerPoint printed: a column chart of one series, its
// data range, the axis length between its lowest and highest label and
// the size of its Calibri labels in, the minimum, maximum and major unit
// the application printed out.
//
// # Corpus evidence
//
//   - probe, xlsx: 80 column charts of three literal values, frames 5 to
//     30 rows high, labels of 8, 10, 14 and 18 pt; Excel's labels.
//   - probe, pptx: 12 column charts in frames 70 to 200 pt high, labels
//     of 10 pt; PowerPoint's labels.
func TestOfficeIntervals_ProbeCharts(t *testing.T) {
	// calibriLine is Calibri's ascent, descent and line gap, in ems.
	const calibriLine = 1.2207
	tests := []struct {
		name            string
		lo, hi          float64
		length, size    float64
		min, max, major float64
	}{
		{"xlsx probe1 K01", 0.2333, 0.7, 145.96, 10, 0, 0.8, 0.1},
		{"xlsx probe1 K02", 0.3333, 1, 145.95, 10, 0, 1.2, 0.2},
		{"xlsx probe1 K03", 1.5, 4.5, 145.94, 10, 0, 5, 0.5},
		{"xlsx probe1 K04", 2.3333, 7, 145.96, 10, 0, 8, 1},
		{"xlsx probe1 K05", 3.1667, 9.5, 145.95, 10, 0, 10, 1},
		{"xlsx probe1 K06", 3.3333, 10, 145.94, 10, 0, 12, 2},
		{"xlsx probe1 K07", 3.6667, 11, 145.96, 10, 0, 12, 2},
		{"xlsx probe1 K08", 4.6667, 14, 145.95, 10, 0, 16, 2},
		{"xlsx probe1 K09", 6.3333, 19, 145.94, 10, 0, 20, 2},
		{"xlsx probe1 K10", 7.6667, 23, 145.96, 10, 0, 25, 5},
		{"xlsx probe1 K11", 15.6667, 47, 145.95, 10, 0, 50, 5},
		{"xlsx probe1 K12", 24.3333, 73, 145.94, 10, 0, 80, 10},
		{"xlsx probe1 K13", 31.6667, 95, 145.96, 10, 0, 100, 10},
		{"xlsx probe1 K14", 33, 99, 145.95, 10, 0, 120, 20},
		{"xlsx probe1 K15", 33.3333, 100, 145.94, 10, 0, 120, 20},
		{"xlsx probe1 K16", 33.6667, 101, 145.96, 10, 0, 120, 20},
		{"xlsx probe1 K17", 40, 120, 145.95, 10, 0, 140, 20},
		{"xlsx probe1 K18", 56.6667, 170, 145.94, 10, 0, 180, 20},
		{"xlsx probe1 K19", 316.667, 950, 145.96, 10, 0, 1000, 100},
		{"xlsx probe1 K20", 95, 99, 145.95, 10, 93, 100, 1},
		{"xlsx probe1 K21", 90, 100, 145.94, 10, 84, 102, 2},
		{"xlsx probe1 K22", 80, 100, 145.96, 10, 0, 120, 20},
		{"xlsx probe1 K23", 84, 100, 145.95, 10, 75, 105, 5},
		{"xlsx probe1 K24", 980, 1000, 145.94, 10, 970, 1005, 5},
		{"xlsx probe1 K25", 47, 49, 145.96, 10, 46, 49.5, 0.5},
		{"xlsx probe1 K26", -5, 10, 145.95, 10, -6, 12, 2},
		{"xlsx probe1 K27", -47, -3, 145.94, 10, -50, 0, 5},
		{"xlsx probe1 K28", -100, 100, 145.96, 10, -150, 150, 50},
		{"xlsx probe1 K29", 15.6667, 47, 58.80, 10, 0, 60, 20},
		{"xlsx probe1 K30", 15.6667, 47, 262.14, 10, 0, 50, 5},
		{"xlsx probe1 K31", 15.6667, 47, 378.33, 10, 0, 50, 5},
		{"xlsx probe1 K32", 56.6667, 170, 58.80, 10, 0, 200, 100},
		{"xlsx probe1 K33", 56.6667, 170, 262.14, 10, 0, 180, 20},
		{"xlsx probe1 K34", 56.6667, 170, 378.33, 10, 0, 180, 20},
		{"xlsx probe2 K01", 2.3333, 7, 15.28, 10, 0, 10, 10},
		{"xlsx probe2 K02", 2.3333, 7, 29.76, 10, 0, 10, 10},
		{"xlsx probe2 K03", 2.3333, 7, 44.32, 10, 0, 10, 5},
		{"xlsx probe2 K04", 2.3333, 7, 58.83, 10, 0, 10, 5},
		{"xlsx probe2 K05", 2.3333, 7, 73.32, 10, 0, 8, 2},
		{"xlsx probe2 K06", 2.3333, 7, 87.88, 10, 0, 8, 2},
		{"xlsx probe2 K07", 2.3333, 7, 102.38, 10, 0, 8, 2},
		{"xlsx probe2 K08", 2.3333, 7, 116.91, 10, 0, 8, 1},
		{"xlsx probe2 K09", 7.6667, 23, 15.22, 10, 0, 50, 50},
		{"xlsx probe2 K10", 7.6667, 23, 29.80, 10, 0, 50, 50},
		{"xlsx probe2 K11", 7.6667, 23, 44.28, 10, 0, 40, 20},
		{"xlsx probe2 K12", 7.6667, 23, 58.80, 10, 0, 30, 10},
		{"xlsx probe2 K13", 7.6667, 23, 73.35, 10, 0, 25, 5},
		{"xlsx probe2 K14", 7.6667, 23, 87.86, 10, 0, 25, 5},
		{"xlsx probe2 K15", 7.6667, 23, 102.40, 10, 0, 25, 5},
		{"xlsx probe2 K16", 7.6667, 23, 116.90, 10, 0, 25, 5},
		{"xlsx probe2 K17", 15.6667, 47, 15.29, 10, 0, 50, 50},
		{"xlsx probe2 K18", 15.6667, 47, 29.76, 10, 0, 50, 50},
		{"xlsx probe2 K19", 15.6667, 47, 44.28, 10, 0, 50, 50},
		{"xlsx probe2 K20", 15.6667, 47, 58.80, 10, 0, 60, 20},
		{"xlsx probe2 K21", 15.6667, 47, 73.34, 10, 0, 50, 10},
		{"xlsx probe2 K22", 15.6667, 47, 87.87, 10, 0, 50, 10},
		{"xlsx probe2 K23", 15.6667, 47, 102.38, 10, 0, 50, 10},
		{"xlsx probe2 K24", 15.6667, 47, 116.92, 10, 0, 50, 10},
		{"xlsx probe2 K25", 31.6667, 95, 15.28, 10, 0, 100, 100},
		{"xlsx probe2 K26", 31.6667, 95, 29.76, 10, 0, 100, 100},
		{"xlsx probe2 K27", 31.6667, 95, 44.28, 10, 0, 100, 50},
		{"xlsx probe2 K28", 31.6667, 95, 58.82, 10, 0, 100, 50},
		{"xlsx probe2 K29", 31.6667, 95, 73.36, 10, 0, 100, 20},
		{"xlsx probe2 K30", 31.6667, 95, 87.86, 10, 0, 100, 20},
		{"xlsx probe2 K31", 31.6667, 95, 102.39, 10, 0, 100, 20},
		{"xlsx probe2 K32", 31.6667, 95, 116.90, 10, 0, 100, 20},
		{"xlsx probe2 K33", 56.6667, 170, 15.24, 10, 0, 200, 200},
		{"xlsx probe2 K34", 56.6667, 170, 29.76, 10, 0, 200, 200},
		{"xlsx probe2 K35", 56.6667, 170, 44.28, 10, 0, 200, 100},
		{"xlsx probe2 K36", 56.6667, 170, 58.83, 10, 0, 200, 100},
		{"xlsx probe2 K37", 56.6667, 170, 73.32, 10, 0, 200, 50},
		{"xlsx probe2 K38", 56.6667, 170, 87.88, 10, 0, 200, 50},
		{"xlsx probe2 K39", 56.6667, 170, 102.38, 10, 0, 200, 50},
		{"xlsx probe2 K40", 56.6667, 170, 116.91, 10, 0, 200, 50},
		{"xlsx probe2 K41", 15.6667, 47, 87.94, 8, 0, 50, 10},
		{"xlsx probe2 K42", 15.6667, 47, 85.42, 14, 0, 60, 20},
		{"xlsx probe2 K43", 15.6667, 47, 82.97, 18, 0, 50, 50},
		{"xlsx probe2 K44", 56.6667, 170, 87.96, 8, 0, 200, 50},
		{"xlsx probe2 K45", 56.6667, 170, 85.42, 14, 0, 200, 100},
		{"xlsx probe2 K46", 56.6667, 170, 82.97, 18, 0, 200, 100},
		{"pptx K01", 15.6667, 47, 12.70, 10, 0, 50, 50},
		{"pptx K02", 15.6667, 47, 32.70, 10, 0, 50, 50},
		{"pptx K03", 15.6667, 47, 52.70, 10, 0, 60, 20},
		{"pptx K04", 15.6667, 47, 72.80, 10, 0, 50, 10},
		{"pptx K05", 15.6667, 47, 102.80, 10, 0, 50, 10},
		{"pptx K06", 15.6667, 47, 142.90, 10, 0, 50, 5},
		{"pptx K07", 56.6667, 170, 12.70, 10, 0, 200, 200},
		{"pptx K08", 56.6667, 170, 32.70, 10, 0, 200, 200},
		{"pptx K09", 56.6667, 170, 52.70, 10, 0, 200, 100},
		{"pptx K10", 56.6667, 170, 72.80, 10, 0, 200, 50},
		{"pptx K11", 56.6667, 170, 102.80, 10, 0, 200, 50},
		{"pptx K12", 56.6667, 170, 142.90, 10, 0, 180, 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := officeLabelLine(calibriLine * tt.size)
			if strings.HasPrefix(tt.name, "pptx") {
				h = powerPointLabelHeight(tt.size)
			}
			n := officeIntervals(tt.length, h)
			s := autoScale(nil, tt.lo, tt.hi, scaleOptions{zero: true, border: true, maxCount: n})
			if math.Abs(s.min-tt.min) > 1e-9 || math.Abs(s.max-tt.max) > 1e-9 || math.Abs(s.major-tt.major) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [%v, %v] by %v", s.min, s.max, s.major, tt.min, tt.max, tt.major)
			}
		})
	}
}

// TestPowerPointFlatLength holds PowerPoint's count of a value axis up a
// flat chart to its probes: the height of the automatic plot area before
// any axis label takes room, the line of the labels' face at their size,
// the scale PowerPoint printed. The category labels' size, the legend, the
// frame's width and the tick marks change the plot area, not the count.
//
// # Corpus evidence
//
//   - probe, pptx: test.pptx's columns made flat over data to 30, value
//     labels in 18 pt Calibri and Arial, frames 2.3 to 3.5 in high, under
//     category labels of 10, 18 and 24 pt.
//   - probe, pptx: column charts 3 in wide over 1.2, 4.4, 3.1 and 2.0,
//     value labels in Calibri 10, 11, 14 and 18, Arial 12 and Arial 18
//     bold, under 10 pt category labels.
func TestPowerPointFlatLength(t *testing.T) {
	// The lines of Carlito and Liberation Sans, in ems: Calibri's and
	// Arial's.
	const calibri, arial = 1.2207, 1.1499
	tests := []struct {
		name            string
		lo, hi          float64
		auto, line      float64
		min, max, major float64
	}{
		{"Calibri 18, 2.3 in", 6.8, 30, 154.10, calibri * 18, 0, 40, 10},
		{"Calibri 18, 3.0 in", 6.8, 30, 204.50, calibri * 18, 0, 40, 10},
		{"Calibri 18, 3.1 in", 6.8, 30, 211.70, calibri * 18, 0, 35, 5},
		{"Arial 18, 2.8 in", 6.8, 30, 190.10, arial * 18, 0, 40, 10},
		{"Arial 18, 2.9 in", 6.8, 30, 197.30, arial * 18, 0, 35, 5},
		{"Arial 12, 1.4 in", 1.2, 4.4, 89.30, arial * 12, 0, 6, 2},
		{"Arial 12, 2.6 in", 1.2, 4.4, 175.70, arial * 12, 0, 5, 1},
		{"Arial 12, 3.0 in", 1.2, 4.4, 204.50, arial * 12, 0, 5, 0.5},
		{"Arial 18 bold, 1.8 in", 1.2, 4.4, 118.10, arial * 18, 0, 6, 2},
		{"Arial 18 bold, 2.6 in", 1.2, 4.4, 175.70, arial * 18, 0, 5, 1},
		{"Calibri 18, 1.8 in", 1.2, 4.4, 118.10, calibri * 18, 0, 5, 5},
		{"Calibri 18, 2.2 in", 1.2, 4.4, 146.90, calibri * 18, 0, 6, 2},
		{"Calibri 18, 2.6 in", 1.2, 4.4, 175.70, calibri * 18, 0, 5, 1},
		{"Calibri 14, 3.12 in", 1.2, 4.4, 213.14, calibri * 14, 0, 5, 1},
		{"Calibri 14, 3.16 in", 1.2, 4.4, 216.02, calibri * 14, 0, 5, 0.5},
		{"Calibri 11, 2.52 in", 1.2, 4.4, 169.94, calibri * 11, 0, 5, 1},
		{"Calibri 11, 2.56 in", 1.2, 4.4, 172.82, calibri * 11, 0, 5, 0.5},
		{"Calibri 10, 2.2 in", 1.2, 4.4, 146.90, calibri * 10, 0, 5, 1},
		{"Calibri 10, 2.6 in", 1.2, 4.4, 175.70, calibri * 10, 0, 5, 0.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := officeLabelIntervals(powerPointFlatLength(tt.auto, tt.line), tt.line)
			s := autoScale(nil, tt.lo, tt.hi, scaleOptions{zero: true, border: true, maxCount: n, spanCap: officeSpanCap})
			if math.Abs(s.min-tt.min) > 1e-9 || math.Abs(s.max-tt.max) > 1e-9 || math.Abs(s.major-tt.major) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [%v, %v] by %v", s.min, s.max, s.major, tt.min, tt.max, tt.major)
			}
		})
	}
}

func TestOfficeIntervals_Bounds(t *testing.T) {
	tests := []struct {
		name          string
		length, lineH float64
		want          int
	}{
		{"too short for two labels keeps one interval", 5, 12.2, 1},
		{"long axis stops at the automatic cap", 1000, 12.2, maxAutoTicks},
		{"no line height leaves the cap", 100, 0, maxAutoTicks},
		{"NaN line height leaves the cap", 100, math.NaN(), maxAutoTicks},
		{"a 10 pt Calibri line takes 16 pixels", 72.8, 12.207, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := officeIntervals(tt.length, officeLabelLine(tt.lineH)); got != tt.want {
				t.Errorf("officeIntervals(%v, %v) = %d, want %d", tt.length, tt.lineH, got, tt.want)
			}
		})
	}
}

// TestRender_OfficeLayout holds a titled column chart under OfficeRules to
// Office's distances: Ahem's line is one em, so a 10 pt title and labels
// take 10 pt lines and a label 9.75 pt (13 pixels) of the count.
func TestRender_OfficeLayout(t *testing.T) {
	c := barChart(2.3333, 3.5, 7)
	c.Rules = OfficeRules
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
	c.Title = &Title{Text: "T", Style: TextStyle{Size: 10, Color: typeset.Black}}
	c.PlotArea = Frame{Fill: &Paint{Color: blue}}
	r := typeset.Rect{Width: 361.2, Height: 145.2}
	frags := Render(context.Background(), ahem(t), c, r)
	ps := paths(frags, blue)
	if len(ps) != 1 {
		t.Fatalf("%d plot area paths", len(ps))
	}
	// Top: the title's line, officeTitleTop above and officeTitleGap under
	// it, then half of officeMinLabelRoom. Bottom: the category labels'
	// line, officePad under and 0.634 em over it. Left: officePad, a
	// one-digit label, 0.928 em. Right: officePad and officeRightRoom.
	want := typeset.Rect{X: 6.5 + 10 + 9.28, Y: 7.5 + 10 + 6.5 + 6}
	want.Width = 361.2 - 11 - want.X
	want.Height = 145.2 - (6.5 + 10 + 6.34) - want.Y
	if b := bounds(ps[0]); math.Abs(b.X-want.X)+math.Abs(b.Y-want.Y)+math.Abs(b.Width-want.Width)+math.Abs(b.Height-want.Height) > 1e-6 {
		t.Errorf("plot area = %+v, want %+v", b, want)
	}
	// 92.36 pt hold nine labels of 9.75 pt: eight intervals of 1.
	got := strings.Join(texts(frags), " ")
	if !strings.Contains(got, "8 7 6 5 4 3 2 1 0") && !strings.Contains(got, "0 1 2 3 4 5 6 7 8") {
		t.Errorf("labels = %q, want 0 to 8 by 1", got)
	}
}

// TestOfficeSideGap holds the gap beside the plot area to the labels'
// face in PowerPoint: powerPointSideLabelGap of its ascent and descent,
// which a line gap does not widen; officeSideLabelGap ems in a workbook
// and for a family the fonts lack, and points for an Office 2016 chart.
// Ahem's ascent and descent are one em.
func TestOfficeSideGap(t *testing.T) {
	gap := func(fonts *text.Fonts, powerPoint, office2016 bool, families ...string) float64 {
		c := officeChart(1, 2)
		c.PowerPoint, c.Office2016 = powerPoint, office2016
		rd := &renderer{ctx: context.Background(), fonts: fonts, c: c}
		return rd.officeLabelGap(&dim{vertical: true}, TextStyle{Size: 18, Families: families})
	}
	if got, want := gap(ahem(t), true, false, "Ahem"), float64(powerPointSideLabelGap*18); math.Abs(got-want) > 1e-9 {
		t.Errorf("PowerPoint, Ahem named: gap %.3f pt, want %.3f", got, want)
	}
	if got, want := gap(ahem(t), true, false, "Aptos"), float64(officeSideLabelGap*18); math.Abs(got-want) > 1e-9 {
		t.Errorf("PowerPoint, a family the fonts lack: gap %.3f pt, want %.3f", got, want)
	}
	if got, want := gap(ahem(t), true, false), float64(powerPointSideLabelGap*18); math.Abs(got-want) > 1e-9 {
		t.Errorf("PowerPoint: gap %.3f pt, want %.3f", got, want)
	}
	if got, want := gap(gappedAhem(t), true, false), float64(powerPointSideLabelGap*18); math.Abs(got-want) > 1e-9 {
		t.Errorf("PowerPoint, Ahem with a line gap: gap %.3f pt, want %.3f", got, want)
	}
	if got, want := gap(ahem(t), false, false), float64(officeSideLabelGap*18); math.Abs(got-want) > 1e-9 {
		t.Errorf("Excel: gap %.3f pt, want %.3f", got, want)
	}
	if got := gap(ahem(t), true, true); got != office2016SideLabelGap {
		t.Errorf("Office 2016: gap %.3f pt, want %v", got, office2016SideLabelGap)
	}
}

// TestOfficeHorizontalIntervals_ProbeCharts holds Office's automatic scale
// across the chart to the charts Excel printed: a bar chart's value axis
// or a scatter chart's horizontal one, its data range, the axis length
// and the size of its Calibri labels in, the minimum, maximum and major
// unit Excel printed out. A chart cut by the page edge has its length
// from the distance between its labels.
//
// # Corpus evidence
//
//   - probe, xlsx: 34 bar charts of three literal values, frames 3 to 14
//     columns wide, labels of 8, 10 and 14 pt; 9 scatter charts of four
//     points, frames 4 to 10 columns wide, labels of 10 pt; Excel's
//     labels.
func TestOfficeHorizontalIntervals_ProbeCharts(t *testing.T) {
	const calibriLine = 1.2207
	tests := []struct {
		name            string
		lo, hi          float64
		zero            bool
		length, size    float64
		min, max, major float64
	}{
		{"bar K01", 2.3333, 7, true, 117.72, 10, 0, 10, 5},
		{"bar K02", 2.3333, 7, true, 171.87, 10, 0, 8, 2},
		{"bar K03", 2.3333, 7, true, 223.49, 10, 0, 8, 2},
		{"bar K04", 2.3333, 7, true, 326.72, 10, 0, 8, 1},
		{"bar K05", 2.3333, 7, true, 481.5, 10, 0, 8, 1},
		{"bar K06", 2.3333, 7, true, 688.0, 10, 0, 8, 1},
		{"bar K07", 15.6667, 47, true, 117.72, 10, 0, 60, 20},
		{"bar K08", 15.6667, 47, true, 169.32, 10, 0, 60, 20},
		{"bar K09", 15.6667, 47, true, 220.93, 10, 0, 50, 10},
		{"bar K10", 15.6667, 47, true, 324.15, 10, 0, 50, 10},
		{"bar K11", 15.6667, 47, true, 479.0, 10, 0, 50, 5},
		{"bar K12", 15.6667, 47, true, 685.4, 10, 0, 50, 5},
		{"bar K13", 56.6667, 170, true, 115.21, 10, 0, 200, 100},
		{"bar K14", 56.6667, 170, true, 166.83, 10, 0, 200, 50},
		{"bar K15", 56.6667, 170, true, 218.43, 10, 0, 200, 50},
		{"bar K16", 56.6667, 170, true, 321.65, 10, 0, 200, 50},
		{"bar K17", 56.6667, 170, true, 476.5, 10, 0, 180, 20},
		{"bar K18", 56.6667, 170, true, 682.9, 10, 0, 180, 20},
		{"bar K19", 316.667, 950, true, 112.67, 10, 0, 1000, 500},
		{"bar K20", 316.667, 950, true, 164.29, 10, 0, 1000, 500},
		{"bar K21", 316.667, 950, true, 215.90, 10, 0, 1000, 200},
		{"bar K22", 316.667, 950, true, 319.12, 10, 0, 1000, 200},
		{"bar K23", 316.667, 950, true, 474.0, 10, 0, 1000, 100},
		{"bar K24", 316.667, 950, true, 680.4, 10, 0, 1000, 100},
		{"bar K25", 4115, 12345, true, 110.13, 10, 0, 15000, 5000},
		{"bar K26", 4115, 12345, true, 161.73, 10, 0, 15000, 5000},
		{"bar K27", 4115, 12345, true, 213.35, 10, 0, 15000, 5000},
		{"bar K28", 4115, 12345, true, 316.55, 10, 0, 14000, 2000},
		{"bar K29", 4115, 12345, true, 471.4, 10, 0, 14000, 2000},
		{"bar K30", 4115, 12345, true, 677.9, 10, 0, 14000, 2000},
		{"bar K31", 15.6667, 47, true, 325.20, 8, 0, 50, 5},
		{"bar K32", 15.6667, 47, true, 322.14, 14, 0, 50, 10},
		{"bar K33", 56.6667, 170, true, 323.18, 8, 0, 180, 20},
		{"bar K34", 56.6667, 170, true, 318.57, 14, 0, 200, 50},
		{"scatter K01", 1.0556, 9.5, false, 164.42, 10, 0, 10, 5},
		{"scatter K02", 1.0556, 9.5, false, 319.25, 10, 0, 10, 2},
		{"scatter K03", 1.0556, 9.5, false, 474.0, 10, 0, 10, 1},
		{"scatter K06", 5.2222, 47, false, 164.42, 10, 0, 60, 20},
		{"scatter K07", 5.2222, 47, false, 319.25, 10, 0, 50, 10},
		{"scatter K08", 5.2222, 47, false, 474.0, 10, 0, 50, 5},
		{"scatter K11", 18.8889, 170, false, 156.87, 10, 0, 200, 50},
		{"scatter K12", 18.8889, 170, false, 311.69, 10, 0, 200, 50},
		{"scatter K13", 18.8889, 170, false, 466.4, 10, 0, 180, 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := officeHorizontalIntervals(tt.length, calibriLine*tt.size, false)
			s := autoScale(nil, tt.lo, tt.hi, scaleOptions{zero: tt.zero, border: true, maxCount: n})
			if math.Abs(s.min-tt.min) > 1e-9 || math.Abs(s.max-tt.max) > 1e-9 || math.Abs(s.major-tt.major) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [%v, %v] by %v", s.min, s.max, s.major, tt.min, tt.max, tt.major)
			}
		})
	}
}

func TestOfficeHorizontalIntervals_Bounds(t *testing.T) {
	tests := []struct {
		name          string
		length, lineH float64
		want          int
	}{
		{"short axis keeps one interval", 20, 12.2, 1},
		{"long axis stops at the automatic cap", 1000, 12.2, maxAutoTicks},
		{"no line height leaves the cap", 100, 0, maxAutoTicks},
		{"NaN line height leaves the cap", 100, math.NaN(), maxAutoTicks},
		{"three 10 pt Calibri lines take 36 points", 108, 12.207, 3},
		{"just short of three intervals", 107.99, 12.207, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := officeHorizontalIntervals(tt.length, tt.lineH, false); got != tt.want {
				t.Errorf("officeHorizontalIntervals(%v, %v) = %d, want %d", tt.length, tt.lineH, got, tt.want)
			}
		})
	}
}

// TestOfficeHorizontalIntervals_PowerPoint holds PowerPoint's count of the
// intervals of a value axis across the chart to its probe: the length
// over three rounded label lines, rounded to the nearest whole number,
// where Excel's count drops what is left.
//
// # Corpus evidence
//
//   - probe, pptx: bar charts over 2.1, 3.3 and 4.45 or 4.0, 7.5 and 9.5,
//     labels of Calibri, axes of the lengths below; PowerPoint's scales.
func TestOfficeHorizontalIntervals_PowerPoint(t *testing.T) {
	tests := []struct {
		name                       string
		hi, length, size           float64
		wantMin, wantMax, wantStep float64
	}{
		{"P01", 4.45, 130.35, 10, 0, 6, 2},
		{"P13", 4.45, 420.51, 10, 0, 5, 0.5},
		{"P17", 4.45, 125.90, 12, 0, 6, 2},
		{"P19", 9.5, 122.71, 12, 0, 10, 5},
		{"P21", 4.45, 205.94, 12, 0, 5, 1},
		{"P23", 9.5, 202.74, 12, 0, 10, 2},
		{"P29", 4.45, 416.06, 12, 0, 5, 1},
		{"P31", 9.5, 412.86, 12, 0, 10, 2},
		{"P33", 4.45, 121.46, 14, 0, 5, 5},
		{"P41", 4.45, 291.55, 14, 0, 5, 1},
		{"P51", 9.5, 108.11, 18, 0, 10, 5},
		{"P53", 4.45, 192.61, 18, 0, 6, 2},
		{"P57", 4.45, 282.64, 18, 0, 6, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := officeHorizontalIntervals(tt.length, 1.2207*tt.size, true)
			lo := 2.1
			if tt.hi > 5 {
				lo = 4
			}
			s := autoScale(nil, lo, tt.hi, scaleOptions{zero: true, border: true, maxCount: n})
			if s.min != tt.wantMin || s.max != tt.wantMax || math.Abs(s.major-tt.wantStep) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [%v, %v] by %v", s.min, s.max, s.major, tt.wantMin, tt.wantMax, tt.wantStep)
			}
		})
	}
}

// TestPowerPointHorizontalIntervals holds PowerPoint's count of a value
// axis across a two-dimensional chart to its probes: the automatic plot
// area's length over 8.85 widths of a digit, rounded.
//
// # Corpus evidence
//
//   - probe, pptx: bars over 3.16 to 4.45, the plot areas of frames 2.4 to
//     4.0 in wide without labels, digits of Calibri 10 (5.068 pt), Calibri
//     12 (6.082), Arial 10 (5.562), Arial 12 (6.674) and Times New Roman 12
//     (6.0); PowerPoint's scales.
func TestPowerPointHorizontalIntervals(t *testing.T) {
	tests := []struct {
		name          string
		length, digit float64
		wantMax       float64
		wantStep      float64
	}{
		{"Calibri 10, 2.8 in", 188.6, 5.068, 6, 2},
		{"Calibri 10, 3.2 in", 217.4, 5.068, 5, 1},
		{"Calibri 12, 3.2 in", 217.4, 6.082, 6, 2},
		{"Calibri 12, 3.6 in", 246.2, 6.082, 5, 1},
		{"Arial 10, 3.2 in", 217.4, 5.562, 6, 2},
		{"Arial 10, 3.6 in", 246.2, 5.562, 5, 1},
		{"Arial 12, 2.4 in", 159.8, 6.674, 6, 2},
		{"Arial 12, 3.6 in", 246.2, 6.674, 6, 2},
		{"Arial 12, 4.0 in", 275.0, 6.674, 5, 1},
		{"Times 12, 3.2 in", 217.4, 6.0, 6, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := powerPointHorizontalIntervals(tt.length, tt.digit)
			s := autoScale(nil, 3.16, 4.45, scaleOptions{zero: true, border: true, maxCount: n})
			if s.min != 0 || s.max != tt.wantMax || math.Abs(s.major-tt.wantStep) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [0, %v] by %v", s.min, s.max, s.major, tt.wantMax, tt.wantStep)
			}
		})
	}
}

// TestRender_PowerPointBarsCountTheAutomaticPlot holds a PowerPoint bar
// chart's value axis to the count of its automatic plot area: category
// labels that take room from the plot area and a plot area the file
// places by hand leave it as it is.
func TestRender_PowerPointBarsCountTheAutomaticPlot(t *testing.T) {
	bars := func() *Chart {
		c := officeChart(3.70, 4.04, 3.16, 4.45)
		c.PowerPoint = true
		c.Groups[0].Horizontal = true
		c.Axes[1].Style = TextStyle{Size: 10}
		return c
	}
	long := bars()
	long.Groups[0].Series[0].Categories = Data{Values: strs("Free offers or discounts", "Physical prizes", "Experience incentives", "Points or credits")}
	placed := bars()
	placed.PlotLayout = &ManualLayout{X: 0.6, Y: 0.1, Width: 0.2, Height: 0.7, Inner: true}
	for _, tt := range []struct {
		name string
		c    *Chart
	}{{"long categories", long}, {"placed plot", placed}} {
		t.Run(tt.name, func(t *testing.T) {
			frags := Render(context.Background(), ahem(t), tt.c, typeset.Rect{Width: 520, Height: 200})
			got := strings.Join(texts(frags), " ")
			if !strings.Contains(got, "0 1 2 3 4 5") || strings.Contains(got, "0.5") || strings.Contains(got, "6") {
				t.Errorf("labels = %q, want 0 to 5 by 1", got)
			}
		})
	}
}

// TestRender_PowerPointColumnsCountTheAutomaticPlot holds a PowerPoint
// column chart's value axis to the count of its automatic plot area: a
// plot area the file places a third as high keeps every label of it.
func TestRender_PowerPointColumnsCountTheAutomaticPlot(t *testing.T) {
	values := func(layout *ManualLayout) []string {
		c := officeChart(20, 27, 90, 20)
		c.PowerPoint = true
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: 18}, TextStyle{Size: 18}
		c.PlotLayout = layout
		var out []string
		for _, s := range texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 410, Height: 300})) {
			if strings.HasSuffix(s, "0") {
				out = append(out, s)
			}
		}
		return out
	}
	auto := values(nil)
	placed := values(&ManualLayout{X: 0.11, Y: 0.07, Width: 0.67, Height: 0.3, Inner: true})
	if len(auto) != 11 {
		t.Fatalf("automatic plot labelled %q, want 0 to 100 by 10", auto)
	}
	if strings.Join(placed, " ") != strings.Join(auto, " ") {
		t.Errorf("placed plot labelled %q, want the automatic plot's %q", placed, auto)
	}
}

// TestRender_PowerPointFlatCountIgnoresCategoryLabels holds a PowerPoint
// column chart's value axis to one count whatever the size of its category
// labels, which shorten the plot area (powerPointFlatLength): frames 150 to
// 260 pt high under 10 and 24 pt category labels.
func TestRender_PowerPointFlatCountIgnoresCategoryLabels(t *testing.T) {
	values := func(cat float64, height float64) string {
		c := officeChart(20, 27, 30, 6.8)
		c.PowerPoint = true
		c.Axes[0].Style, c.Axes[1].Style = TextStyle{Size: cat}, TextStyle{Size: 18}
		var out []string
		for _, s := range texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 410, Height: height})) {
			if _, err := strconv.ParseFloat(s, 64); err == nil {
				out = append(out, s)
			}
		}
		return strings.Join(out, " ")
	}
	for h := 150.0; h <= 260; h += 5 {
		if small, large := values(10, h), values(24, h); small != large {
			t.Errorf("frame %v pt high: labels %q under 10 pt categories, %q under 24 pt", h, small, large)
		}
	}
}

// officeChart returns barChart(values...) under OfficeRules with labelled
// axes, its plot area filled blue.
func officeChart(values ...float64) *Chart {
	c := barChart(values...)
	c.Rules = OfficeRules
	c.Axes[0].Labels, c.Axes[1].Labels = LabelNextTo, LabelNextTo
	c.PlotArea = Frame{Fill: &Paint{Color: blue}}
	return c
}

// plotBounds renders c into r and returns its plot area.
func plotBounds(t *testing.T, c *Chart, r typeset.Rect) (typeset.Rect, []typeset.Fragment) {
	t.Helper()
	frags := Render(context.Background(), ahem(t), c, r)
	ps := paths(frags, blue)
	if len(ps) != 1 {
		t.Fatalf("%d plot area paths", len(ps))
	}
	return bounds(ps[0]), frags
}

// TestRender_OfficeScaleOnEveryValueAxis holds the axes LibreOffice's
// rules count otherwise to Office's count: a percent-stacked axis, a
// horizontal bar chart's value axis and a secondary axis.
func TestRender_OfficeScaleOnEveryValueAxis(t *testing.T) {
	t.Run("percent-stacked", func(t *testing.T) {
		// 20.16 pt hold two labels of 9.75 pt: one interval, where
		// LibreOffice's count draws two.
		c := officeChart(1, 2)
		c.Groups[0].Grouping = PercentStacked
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 361.2, Height: 54})
		got := strings.Join(texts(frags), " ")
		if !strings.Contains(got, "100%") || strings.Contains(got, "50%") {
			t.Errorf("labels = %q, want 0%% and 100%% alone", got)
		}
	})
	t.Run("horizontal bar", func(t *testing.T) {
		// About 108 pt across hold three intervals of three 9.75 pt
		// lines: 0 to 10 by 5, where LibreOffice's count steps by 1.
		c := officeChart(2.3333, 3.5, 7)
		c.Groups[0].Horizontal = true
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 150, Height: 145.2})
		got := strings.Join(texts(frags), " ")
		if !strings.Contains(got, "10") || strings.Contains(got, "4") {
			t.Errorf("labels = %q, want 0 to 10 by 5", got)
		}
	})
	t.Run("secondary", func(t *testing.T) {
		// The secondary axis counts as the primary one: about 41 pt hold
		// four labels, three intervals: 0 to 200 by 100.
		c := officeChart(15.6667, 23.5, 47)
		nan := math.NaN()
		c.Axes = append(c.Axes,
			&Axis{Kind: CategoryAxis, Deleted: true, Labels: LabelNextTo, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan},
			&Axis{Kind: ValueAxis, Labels: LabelNextTo, Position: AxisRight, Crosses: CrossMax, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan})
		c.Groups = append(c.Groups, &Group{Kind: Line, XAxis: 2, YAxis: 3, Series: []*Series{
			{Name: "T", Values: Data{Values: nums(56.6667, 85, 170), Cached: true}, Border: &Stroke{Width: 1, Color: red}},
		}})
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 361.2, Height: 75})
		got := strings.Join(texts(frags), " ")
		if !strings.Contains(got, "200") || strings.Contains(got, "150") || strings.Contains(got, "50 ") {
			t.Errorf("labels = %q, want the secondary axis 0 to 200 by 100", got)
		}
	})
}

// TestRender_OfficeLayoutUntitled holds a chart without a title under
// OfficeRules to Office's distances: the room of the axis labels starts
// officeTopPad under the chart's top.
func TestRender_OfficeLayoutUntitled(t *testing.T) {
	b, _ := plotBounds(t, officeChart(2.3333, 3.5, 7), typeset.Rect{Width: 361.2, Height: 145.2})
	if want := officeTopPad + officeMinLabelRoom/2; math.Abs(b.Y-want) > 1e-6 {
		t.Errorf("plot area top = %v, want %v", b.Y, want)
	}
}

// TestRender_OfficeValueAxisTitle holds the title of a value axis beside
// the plot area to Office's room: its line and three officeAxisTitlePad,
// unturned titles 1.5 pt more on each side, centred on the plot area.
func TestRender_OfficeValueAxisTitle(t *testing.T) {
	r := typeset.Rect{Width: 361.2, Height: 145.2}
	base, _ := plotBounds(t, officeChart(2.3333, 3.5, 7), r)
	for _, tt := range []struct {
		name    string
		upright bool
		room    float64
	}{
		{"turned", false, 10 + 3*officeAxisTitlePad},
		{"upright", true, 20 + 2*officeUprightTitleInset + 3*officeAxisTitlePad},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := officeChart(2.3333, 3.5, 7)
			c.Axes[1].Title = &Title{Text: "UU", Style: TextStyle{Size: 10, Color: typeset.Black}, Upright: tt.upright}
			b, frags := plotBounds(t, c, r)
			if got := b.X - base.X; math.Abs(got-tt.room) > 1e-6 {
				t.Errorf("title room = %v, want %v", got, tt.room)
			}
			turned := false
			walk(frags, 0, func(fr typeset.Fragment, _ int) {
				if g, ok := fr.(*typeset.Group); ok && g.Transform.B != 0 {
					turned = true
				}
			})
			if turned == tt.upright {
				t.Errorf("title turned = %v, want %v", turned, !tt.upright)
			}
		})
	}
}

// TestRender_OfficeSideLegend holds a legend right of the plot area under
// OfficeRules to Office's distances: its text ends officePad and
// officeSideTextPad from the chart's edge, its key officeKeyGap before the
// text, and the plot area ends officeRightRoom, officeSideLegendGap and
// officeSideKeyPad left of the key.
func TestRender_OfficeSideLegend(t *testing.T) {
	c := officeChart(2.3333, 3.5, 7)
	c.Title = &Title{Text: "T", Style: TextStyle{Size: 10, Color: typeset.Black}}
	c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}}
	r := typeset.Rect{Width: 361.2, Height: 145.2}
	b, frags := plotBounds(t, c, r)
	keys := paths(frags, red)
	var key *typeset.Rect
	for _, p := range keys {
		if kb := bounds(p); kb.X > b.X+b.Width {
			key = &kb
		}
	}
	if key == nil {
		t.Fatal("no legend key right of the plot area")
	}
	if math.Abs(key.Width-ahemKey) > 1e-6 {
		t.Errorf("key width = %v, want %v", key.Width, ahemKey)
	}
	// The entry "S" is one 10 pt Ahem square.
	textEnd := key.X + key.Width + ahemKeyGap + 10
	if want := r.Width - officePad - officeSideTextPad; math.Abs(textEnd-want) > 1e-6 {
		t.Errorf("legend text ends at %v, want %v", textEnd, want)
	}
	if want := key.X - officeSideKeyPad - officeSideLegendGap - officeRightRoom; math.Abs(b.X+b.Width-want) > 1e-6 {
		t.Errorf("plot area ends at %v, want %v", b.X+b.Width, want)
	}
}

// TestRender_OfficePlacedLegendKeepsItsOwnRoom lays a plot area out beside
// a legend the file places at the right or the left, narrower than its
// entries: PowerPoint, and Excel at the right, end the plot area where they
// end it beside the legend their own layout draws there
// (placedLegendRoom), its key and gap in ems (officeSideLegendWidth), which
// Ahem's key narrows by drift; Excel at the left and Word keep
// LibreOffice's distance to the placed legend.
func TestRender_OfficePlacedLegendKeepsItsOwnRoom(t *testing.T) {
	const powerPoint, excel, word = 0, 1, 2
	for _, tc := range []struct {
		name string
		pos  LegendPosition
		x    float64
		own  [3]bool
	}{
		{"right", LegendRight, 0.9, [3]bool{true, true, false}},
		{"left", LegendLeft, 0.05, [3]bool{true, false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// edge returns the side of the plot area that faces the legend.
			edge := func(app int, placed *ManualLayout) float64 {
				c := officeChart(2.3333, 3.5, 7)
				c.PowerPoint, c.Word = app == powerPoint, app == word
				c.Legend = &Legend{Position: tc.pos, Style: TextStyle{Size: 10, Color: typeset.Black}, Layout: placed}
				b, _ := plotBounds(t, c, typeset.Rect{Width: 216, Height: 145.2})
				if tc.pos == LegendLeft {
					return b.X
				}
				return b.X + b.Width
			}
			narrow := &ManualLayout{X: tc.x, Y: 0.4, Width: 0.05, Height: 0.2}
			drift := 10*(officeKeySize+officeKeyGap) - ahemKey - ahemKeyGap
			if tc.pos == LegendLeft {
				drift = -drift
			}
			for app, name := range []string{"PowerPoint", "Excel", "Word"} {
				own, got := edge(app, nil), edge(app, narrow)
				if tc.own[app] {
					own -= drift
				}
				if tc.own[app] && math.Abs(got-own) > 1e-6 {
					t.Errorf("%s's plot area stands at %.2f beside the placed legend, want %.2f, as beside its own", name, got, own)
				}
				if !tc.own[app] && math.Abs(got-own) < 1 {
					t.Errorf("%s's plot area stands at %.2f beside the placed legend, want LibreOffice's distance, not %.2f", name, got, own)
				}
			}
		})
	}
}

// TestRender_OfficeSideLegendDropsEntries holds a legend right of the plot
// area of an untitled chart under OfficeRules to one column of the entries
// that fit between officeTopPad under the top and officePad over the
// bottom, centred there, the others dropped.
func TestRender_OfficeSideLegendDropsEntries(t *testing.T) {
	c := officeChart(1)
	names := "ABCDEFGHIJKL"
	c.Groups[0].Series = nil
	for i := range names {
		c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i, Name: names[i : i+1], Values: Data{Values: nums(float64(i + 1)), Cached: true}, Fill: &Paint{Color: red}})
	}
	c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}}
	// Ten 10 pt Ahem entries take 10*10 + 9*2*officeLegendPad + 2*
	// officeLegendPad = 158.8 pt of the 168.5 pt left; eleven do not fit.
	r := typeset.Rect{Width: 361.2, Height: 180}
	frags := Render(context.Background(), ahem(t), c, r)
	var got []string
	for _, s := range texts(frags) {
		if len(s) == 1 && s[0] >= 'A' && s[0] <= 'L' {
			got = append(got, s)
		}
	}
	if strings.Join(got, "") != names[:10] {
		t.Errorf("legend entries = %q, want %q", got, names[:10])
	}
	var keys []typeset.Rect
	for _, p := range paths(frags, red) {
		if b := bounds(p); math.Abs(b.Width-ahemKey) < 1e-6 {
			keys = append(keys, b)
		}
	}
	if len(keys) != 10 {
		t.Fatalf("%d legend keys, want 10", len(keys))
	}
	if x := keys[0].X; keys[9].X != x {
		t.Errorf("keys at x %v and %v, want one column", x, keys[9].X)
	}
	mid := (keys[0].Y + keys[9].Y + keys[9].Height) / 2
	if want := (officeTopPad + r.Height - officePad) / 2; math.Abs(mid-want) > 0.5 {
		t.Errorf("keys centred at %v, want about %v", mid, want)
	}
}

// TestRender_OfficeLongValueAxisTitle holds a value-axis title longer than
// the plot area is high to Office's place: its top officeSideTitleInset
// under the plot area's top, on one line while it is shorter than
// officeSideTitleWrap of the chart's height.
func TestRender_OfficeLongValueAxisTitle(t *testing.T) {
	r := typeset.Rect{Width: 361.2, Height: 145.2}
	c := officeChart(2.3333, 3.5, 7)
	// Eleven 10 pt Ahem squares: 110 pt, under 0.76 of 145.2 pt.
	c.Axes[1].Title = &Title{Text: "UUUUUUUUUUU", Style: TextStyle{Size: 10, Color: typeset.Black}}
	b, frags := plotBounds(t, c, r)
	var cy []float64
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if g, ok := fr.(*typeset.Group); ok && g.Transform.B != 0 {
			// The 90 degree turn about (cx, cy) has E = cx - cy and
			// F = cx + cy.
			cy = append(cy, (g.Transform.F-g.Transform.E)/2)
		}
	})
	if len(cy) != 1 {
		t.Fatalf("%d turned titles, want 1", len(cy))
	}
	if want := b.Y + officeSideTitleInset + 55; math.Abs(cy[0]-want) > 1e-6 {
		t.Errorf("title centre = %v, want %v", cy[0], want)
	}
}

// TestRender_OfficeCountBeforeLabelsWrap holds the value axis of a chart
// whose category labels wrap under OfficeRules to the count of the chart
// whose labels take one line: Office counts before they wrap.
func TestRender_OfficeCountBeforeLabelsWrap(t *testing.T) {
	r := typeset.Rect{Width: 150, Height: 104}
	labels := func(names ...string) (string, typeset.Rect) {
		c := officeChart(15.6667, 23.5, 47)
		c.Groups[0].Series[0].Categories = Data{Values: strs(names...)}
		b, frags := plotBounds(t, c, r)
		var vals []string
		for _, s := range texts(frags) {
			if s != "" && s[0] >= '0' && s[0] <= '9' {
				vals = append(vals, s)
			}
		}
		return strings.Join(vals, " "), b
	}
	one, b1 := labels("A", "B", "C")
	wrapped, b3 := labels("AA AA AA", "BB BB BB", "CC CC CC")
	if !(b3.Height < b1.Height-15) {
		t.Fatalf("plot heights %v and %v: the labels do not wrap", b1.Height, b3.Height)
	}
	if one != wrapped {
		t.Errorf("value labels = %q under wrapped category labels, want %q", wrapped, one)
	}
}

// TestRender_OfficeCategoryWrap holds category labels under OfficeRules to
// Office's break: a word as wide as the distance between ticks less 2.5%
// keeps its line, where LibreOffice's break 5% short of the distance
// would split it and turn the labels.
func TestRender_OfficeCategoryWrap(t *testing.T) {
	c := officeChart(1, 2, 3)
	c.Groups[0].Series[0].Categories = Data{Values: strs("AAA AAA", "BBB BBB", "CCC CCC")}
	// The plot area is 92.22 pt wide: ticks 30.74 pt apart, words 30 pt.
	b, frags := plotBounds(t, c, typeset.Rect{Width: 149, Height: 145.2})
	if slot := b.Width / 3; slot < 30 || slot > 30/0.95 {
		t.Fatalf("ticks %v pt apart, want between 30 and %v", slot, 30/0.95)
	}
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if g, ok := fr.(*typeset.Group); ok && g.Transform.B != 0 {
			t.Errorf("a turned label: the words did not wrap at the tick distance")
		}
	})
}

// TestRender_OfficeCategoryWholeWords holds the category labels of an
// unturned axis under OfficeRules to Office's words: a word wider than
// the distance between the ticks keeps every label on one line, and a
// word wider than the break of a placed plot area's labels, 5% short of
// that distance, but within it stands alone on its line, whole.
func TestRender_OfficeCategoryWholeWords(t *testing.T) {
	r := typeset.Rect{Width: 149, Height: 145.2}
	lines := func(c *Chart) []string {
		c.Axes[0].Overlap = true
		_, frags := plotBounds(t, c, r)
		var out []string
		for _, s := range texts(frags) {
			if s != "" && (s[0] < '0' || s[0] > '9') {
				out = append(out, s)
			}
		}
		return out
	}
	t.Run("a word wider than the ticks' distance", func(t *testing.T) {
		// Ticks 30.74 pt apart, "AAAA" 40 pt wide, every label stated.
		c := officeChart(1, 2, 3)
		c.Groups[0].Series[0].Categories = Data{Values: strs("AAAA B", "CC D", "EE F")}
		c.Axes[0].LabelSkip = 1
		got := lines(c)
		if len(got) == 0 {
			t.Fatal("no category label")
		}
		for _, s := range got {
			if s != "AAAA B" && s != "CC D" && s != "EE F" {
				t.Errorf("label line %q, want each label on one line", s)
			}
		}
	})
	t.Run("a word within it", func(t *testing.T) {
		// A placed plot area 93.0 pt wide: ticks 31 pt apart, labels
		// breaking at 29.45 pt, "AAA" 30 pt wide.
		c := officeChart(1, 2, 3)
		c.PlotLayout = &ManualLayout{X: 0.1, Y: 0.1, Width: 93.0 / 149, Height: 0.5, Inner: true}
		c.Groups[0].Series[0].Categories = Data{Values: strs("AAA B", "CC D", "EE F")}
		if got, want := strings.Join(lines(c), "|"), "AAA |B|CC |D|EE |F"; got != want {
			t.Errorf("labels = %q, want %q", got, want)
		}
	})
}

// TestRender_OfficeCategorySteps holds the unturned category labels of an
// axis under OfficeRules to Office's choice: every ceil(n/k)-th label from
// the first, k the times the widest word goes into the axis, each broken in
// the room of its interval; a stated skip breaks its labels in the room of
// the skip.
func TestRender_OfficeCategorySteps(t *testing.T) {
	lines := func(c *Chart, r typeset.Rect) (string, float64) {
		c.Axes[0].Overlap = true
		inner, frags := plotBounds(t, c, r)
		var out []string
		for _, s := range texts(frags) {
			if s != "" && (s[0] < '0' || s[0] > '9') {
				out = append(out, s)
			}
		}
		return strings.Join(out, "|"), inner.Width / float64(len(c.Groups[0].Series[0].Values.Values))
	}
	names := strs("AAA BBB", "CCC DDD", "EEE FFF", "GGG HHH")
	t.Run("every other label, broken in two categories", func(t *testing.T) {
		// Ticks about 18 pt apart: words of 30 pt break in the room of
		// two categories. Every third label, broken in the room of three,
		// would fit as well: Office takes every other.
		c := officeChart(1, 2, 3, 4)
		c.Groups[0].Series[0].Categories = Data{Values: names}
		got, slot := lines(c, typeset.Rect{Width: 130, Height: 145.2})
		if slot < 15 || slot > 20 {
			t.Fatalf("ticks %.2f pt apart, want 15 to 20", slot)
		}
		if want := "AAA |BBB|EEE |FFF"; got != want {
			t.Errorf("labels = %q, want %q", got, want)
		}
	})
	t.Run("seven names counted on the widest word", func(t *testing.T) {
		// Seven names of 50 pt under ticks 16.7 to 21 pt apart: the widest
		// word goes twice into the axis, so every fourth label prints,
		// though every third would not overlap.
		c := officeChart(1, 2, 3, 4, 5, 6, 7)
		c.Groups[0].Series[0].Categories = Data{Values: strs("AAAAA", "BBBBB", "CCCCC", "DDDDD", "EEEEE", "FFFFF", "GGGGG")}
		got, slot := lines(c, typeset.Rect{Width: 175, Height: 145.2})
		if slot < 16.7 || slot > 21 {
			t.Fatalf("ticks %.2f pt apart, want 16.7 to 21", slot)
		}
		if want := "AAAAA|EEEEE"; got != want {
			t.Errorf("labels = %q, want %q", got, want)
		}
	})
	t.Run("counted before the labels take room", func(t *testing.T) {
		// Three names of 50 pt: the last label printed reaches past the
		// plot area, which gives it room and ends with ticks under 33.3
		// pt apart, where two words no longer go into the axis. Office
		// counts on the plot area before that room: two labels.
		c := officeChart(1, 2, 3)
		c.Groups[0].Series[0].Categories = Data{Values: strs("AAAAA", "BBBBB", "CCCCC")}
		got, slot := lines(c, typeset.Rect{Width: 164, Height: 145.2})
		if slot*3 >= 100 {
			t.Fatalf("ticks %.2f pt apart, want them under 33.33", slot)
		}
		if want := "AAAAA|CCCCC"; got != want {
			t.Errorf("labels = %q, want %q", got, want)
		}
	})
	t.Run("a stated skip breaks in its room", func(t *testing.T) {
		c := officeChart(1, 2, 3, 4)
		c.Groups[0].Series[0].Categories = Data{Values: names}
		c.Axes[0].LabelSkip = 2
		if got, want := func() string { s, _ := lines(c, typeset.Rect{Width: 130, Height: 145.2}); return s }(), "AAA |BBB|EEE |FFF"; got != want {
			t.Errorf("labels = %q, want %q", got, want)
		}
	})
}

// TestRender_PowerPointUprightCategories holds the text category labels
// of an automatic plot area, free to turn, too close across the text at 45
// degrees to PowerPoint's turn: upright, where Excel keeps 45 degrees.
func TestRender_PowerPointUprightCategories(t *testing.T) {
	turns := func(powerPoint bool) ([]float64, float64) {
		c := officeChart(1, 2, 3, 4)
		c.PowerPoint = powerPoint
		c.Groups[0].Series[0].Categories = Data{Values: strs("AAAA BBBB", "CCCC DDDD", "EEEE FFFF", "GGGG HHHH")}
		inner, frags := plotBounds(t, c, typeset.Rect{Width: 110, Height: 200})
		var out []float64
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if g, ok := fr.(*typeset.Group); ok && g.Transform.B != 0 {
				out = append(out, math.Round(math.Atan2(-g.Transform.B, g.Transform.A)*180/math.Pi))
			}
		})
		return out, inner.Width / 4
	}
	got, slot := turns(true)
	// 10 pt Ahem: a line of 10 pt, 45 degrees leave labels slot*0.707
	// apart across the text.
	if slot*math.Sqrt2/2 >= 10 {
		t.Fatalf("ticks %.2f pt apart, want them closer than %.2f", slot, 10*math.Sqrt2)
	}
	if len(got) != 4 || got[0] != 90 {
		t.Errorf("PowerPoint turns = %v, want four labels upright", got)
	}
	if got, _ := turns(false); len(got) == 0 || got[0] != 45 {
		t.Errorf("Excel turns = %v, want 45 degrees", got)
	}
}

// TestRender_CategorySkips holds a category axis to its stated skips: a
// skip of 1 prints every label though neighbours overlap, where the
// application's choice thins them; a skip of 2 labels the first, third and
// fifth categories; a tick mark skip of 2 marks every other edge.
func TestRender_CategorySkips(t *testing.T) {
	// Five categories under a plot area about 100 pt wide: ticks 20 pt
	// apart, labels 40 pt wide on one line.
	r := typeset.Rect{Width: 140, Height: 145.2}
	chart := func(label, mark int) *Chart {
		c := officeChart(1, 2, 3, 4, 5)
		c.Groups[0].Series[0].Categories = Data{Values: strs("AAAA", "BBBB", "CCCC", "DDDD", "EEEE")}
		c.Axes[0].Overlap = true
		c.Axes[0].Line = &Stroke{Color: green, Width: 1}
		c.Axes[0].MajorTicks = TickOut
		c.Axes[0].LabelSkip, c.Axes[0].TickSkip = label, mark
		return c
	}
	labels := func(c *Chart) (string, int) {
		_, frags := plotBounds(t, c, r)
		var out []string
		for _, s := range texts(frags) {
			if s != "" && (s[0] < '0' || s[0] > '9') {
				out = append(out, s)
			}
		}
		ticks := 0
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, green) {
				if b := bounds(p); b.Width < 1e-6 && b.Height > 0 {
					ticks++
				}
			}
		})
		return strings.Join(out, "|"), ticks
	}
	auto, ticks := labels(chart(0, 0))
	if auto == "AAAA|BBBB|CCCC|DDDD|EEEE" {
		t.Fatalf("automatic labels = %q, want them thinned", auto)
	}
	if ticks != 6 {
		t.Errorf("automatic tick marks = %d, want 6", ticks)
	}
	if got, _ := labels(chart(1, 0)); got != "AAAA|BBBB|CCCC|DDDD|EEEE" {
		t.Errorf("skip 1: labels = %q, want all five", got)
	}
	if got, _ := labels(chart(2, 0)); got != "AAAA|CCCC|EEEE" {
		t.Errorf("skip 2: labels = %q, want the first, third and fifth", got)
	}
	if _, got := labels(chart(0, 2)); got != 3 {
		t.Errorf("tick mark skip 2: %d tick marks, want 3", got)
	}
}

// TestRender_PowerPointPlacedCategoryLabels holds the category labels under
// a flat plot area a presentation places to Office's gap and line, as under
// an automatic one, where a workbook keeps LibreOffice's: 18 pt Ahem
// labels, whose line is 1 em, ascent 0.8 em.
func TestRender_PowerPointPlacedCategoryLabels(t *testing.T) {
	r := typeset.Rect{Width: 300, Height: 200}
	baseline := func(powerPoint bool) float64 {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		c.PlotLayout = &ManualLayout{X: 0.15, Y: 0.1, Width: 0.7, Height: 0.6, Inner: true}
		c.Groups[0].Series[0].Categories = Data{Values: strs("A", "B", "C")}
		c.Axes[0].Style = TextStyle{Size: 18, Color: typeset.Black}
		b, frags := plotBounds(t, c, r)
		base := math.NaN()
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) > 0 && tx.GlyphText(0) == "A" {
				base = tx.Origin.Y
			}
		})
		return base - (b.Y + b.Height)
	}
	if got, want := baseline(true), float64(officeUnderLabelGap*18)+float64(0.8*18); math.Abs(got-want) > 0.01 {
		t.Errorf("PowerPoint: baseline %.3f pt under the axis, want %.3f", got, want)
	}
	if got, want := baseline(false), labelSpacing+float64((chartLineHeight-1)*18/2)+float64(0.8*18); math.Abs(got-want) > 0.01 {
		t.Errorf("Excel: baseline %.3f pt under the axis, want %.3f", got, want)
	}
}

// TestRender_PowerPointPlacedValueLabels holds the value labels beside a
// flat plot area a presentation places to Office's gap, as beside an
// automatic one, where a workbook keeps LibreOffice's: 18 pt Ahem labels,
// glyphs 1 em wide, ascent and descent 1 em.
func TestRender_PowerPointPlacedValueLabels(t *testing.T) {
	r := typeset.Rect{Width: 300, Height: 200}
	gap := func(powerPoint bool) float64 {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		c.PlotLayout = &ManualLayout{X: 0.25, Y: 0.1, Width: 0.6, Height: 0.6, Inner: true}
		c.Groups[0].Series[0].Categories = Data{Values: strs("A", "B", "C")}
		c.Axes[1].Style = TextStyle{Size: 18, Color: typeset.Black}
		b, frags := plotBounds(t, c, r)
		right := math.NaN()
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) == 1 && tx.GlyphText(0) == "0" {
				right = tx.Origin.X + 18
			}
		})
		return b.X - right
	}
	if got, want := gap(true), float64(powerPointSideLabelGap*18); math.Abs(got-want) > 0.01 {
		t.Errorf("PowerPoint: value labels end %.3f pt left of the axis, want %.3f", got, want)
	}
	if got := gap(false); math.Abs(got-labelSpacing) > 0.01 {
		t.Errorf("Excel: value labels end %.3f pt left of the axis, want %.3f", got, labelSpacing)
	}
}

// gappedAhem returns an index holding Ahem with a line gap of 0.2 em in
// its hhea table: lines of 1.2 em, ascent 0.8 em, descent 0.2 em.
func gappedAhem(t *testing.T) *text.Fonts {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "layout", "testdata", "Ahem.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	n := int(binary.BigEndian.Uint16(data[4:6]))
	for i := range n {
		rec := data[12+16*i:]
		if string(rec[:4]) == "hhea" {
			off := int(binary.BigEndian.Uint32(rec[8:12]))
			binary.BigEndian.PutUint16(data[off+8:], 200)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Ahem.ttf"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	fonts, err := text.NewFonts(context.Background(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

// TestRender_PowerPointLabelLine holds the last line of a presentation's
// axis labels to its face's ascent and descent, the line gap left out of
// the room under the axis, where a workbook keeps the gap: 10 pt labels
// of a face whose lines are 1.2 em, ascent 0.8 em.
func TestRender_PowerPointLabelLine(t *testing.T) {
	fonts := gappedAhem(t)
	r := typeset.Rect{Width: 300, Height: 200}
	room := func(powerPoint bool) (float64, float64) {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		c.Groups[0].Series[0].Categories = Data{Values: strs("A", "B", "C")}
		frags := Render(context.Background(), fonts, c, r)
		ps := paths(frags, blue)
		if len(ps) != 1 {
			t.Fatalf("%d plot area paths", len(ps))
		}
		b := bounds(ps[0])
		base := math.NaN()
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && len(tx.Glyphs) > 0 && tx.GlyphText(0) == "A" {
				base = tx.Origin.Y
			}
		})
		axis := b.Y + b.Height
		return r.Height - axis, base - axis
	}
	gap := float64(officeUnderLabelGap * 10)
	got, base := room(true)
	if want := gap + 10 + officePad; math.Abs(got-want) > 0.01 {
		t.Errorf("PowerPoint: room under the axis %.3f pt, want %.3f", got, want)
	}
	if want := gap + 8; math.Abs(base-want) > 0.01 {
		t.Errorf("PowerPoint: baseline %.3f pt under the axis, want %.3f", base, want)
	}
	if got, _ := room(false); math.Abs(got-(gap+12+officePad)) > 0.01 {
		t.Errorf("Excel: room under the axis %.3f pt, want %.3f", got, gap+12+officePad)
	}
}

// TestRender_OfficeCornerLegend holds a legend at the top right under
// OfficeRules to Office's place: beside the plot area as a right legend,
// the plot area under it when the legend is shorter than a third of the
// room under the title, beside it and officeLegendGap lower otherwise:
// three 10 pt entries, shorter than a third of the chart, stand beside
// it.
func TestRender_OfficeCornerLegend(t *testing.T) {
	r := typeset.Rect{Width: 361.2, Height: 145.2}
	chart := func(entries int) *Chart {
		c := officeChart(1)
		c.Title = &Title{Text: "T", Style: TextStyle{Size: 10, Color: typeset.Black}}
		if entries == 0 {
			return c
		}
		c.Groups[0].Series = nil
		for i := range entries {
			c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i, Name: "S", Values: Data{Values: nums(1), Cached: true}, Fill: &Paint{Color: red}})
		}
		c.Legend = &Legend{Position: LegendTopRight, Style: TextStyle{Size: 10, Color: typeset.Black}}
		return c
	}
	plain, _ := plotBounds(t, chart(0), r)
	// A 10 pt Ahem entry is 10 pt high and 2*officeLegendPad apart.
	pitch := 10 + 2*officeLegendPad
	for _, tc := range []struct {
		entries int
		under   bool
	}{{1, true}, {2, true}, {3, false}, {4, false}} {
		b, frags := plotBounds(t, chart(tc.entries), r)
		dy, dBottom := officeLegendGap, 0.0
		if tc.under {
			dy, dBottom = float64(tc.entries)*pitch, officeLegendGap
		}
		if math.Abs(b.Y-plain.Y-dy) > 1e-6 {
			t.Errorf("%d entries: plot top %v, want %v", tc.entries, b.Y, plain.Y+dy)
		}
		if got, want := b.Y+b.Height, plain.Y+plain.Height-dBottom; math.Abs(got-want) > 1e-6 {
			t.Errorf("%d entries: plot bottom %v, want %v", tc.entries, got, want)
		}
		var key *typeset.Rect
		for _, p := range paths(frags, red) {
			if kb := bounds(p); kb.X > b.X+b.Width && (key == nil || kb.Y < key.Y) {
				key = &kb
			}
		}
		if key == nil {
			t.Fatalf("%d entries: no legend key right of the plot area", tc.entries)
		}
		if want := key.X - officeSideKeyPad - officeSideLegendGap - officeRightRoom; math.Abs(b.X+b.Width-want) > 1e-6 {
			t.Errorf("%d entries: plot area ends at %v, want %v", tc.entries, b.X+b.Width, want)
		}
	}
}

// TestRender_OfficeTurnedLabels holds category labels Office turns by 45
// degrees to its rules: all cut after their first word, with an
// ellipsis, when one of them whole would leave the plot area less than a
// third of the chart's height, whole when they leave it more; every
// label printed;
// the value axis counted at its length under one line of labels.
func TestRender_OfficeTurnedLabels(t *testing.T) {
	render := func(h float64, names ...string) ([]string, []string, typeset.Rect) {
		c := officeChart(15.6667, 23.5, 47, 30, 20, 10)
		c.Title = &Title{Text: "T", Style: TextStyle{Size: 10, Color: typeset.Black}}
		c.Groups[0].Series[0].Categories = Data{Values: strs(names...)}
		r := typeset.Rect{Width: 154.8, Height: h}
		b, frags := plotBounds(t, c, r)
		var cats, vals []string
		for _, s := range texts(frags) {
			switch {
			case s == "":
			case s[0] >= '0' && s[0] <= '9':
				vals = append(vals, s)
			case s != "T":
				cats = append(cats, s)
			}
		}
		return cats, vals, b
	}
	long := []string{"AAA AAA", "BBB BBB", "CCC CCC", "DDD DDD", "EEE EEE", "FFF FFF"}
	cats, _, b := render(290.4, long...)
	if strings.Join(cats, " ") != strings.Join(long, " ") {
		t.Errorf("tall chart labels = %q, want them whole", cats)
	}
	if b.Height < 290.4/3 {
		t.Errorf("tall chart plot height %v, under a third", b.Height)
	}
	cats, vals, b := render(145.2, long...)
	want := []string{"AAA…", "BBB…", "CCC…", "DDD…", "EEE…", "FFF…"}
	if strings.Join(cats, " ") != strings.Join(want, " ") {
		t.Errorf("short chart labels = %q, want %q", cats, want)
	}
	if b.Height < 145.2/3 {
		t.Errorf("short chart plot height %v, under a third", b.Height)
	}
	// One label too long cuts every label to its first word, even those a
	// second word or their whole length would leave room for.
	mixed := []string{"AAA B", "BBB B", "CCC CCCCCC CCCCCC CCCCCC", "DDD D", "EEE E", "FFF F"}
	cats, _, _ = render(159.72, mixed...)
	if strings.Join(cats, " ") != strings.Join(want, " ") {
		t.Errorf("mixed labels = %q, want %q", cats, want)
	}
	_, one, _ := render(145.2, "A", "B", "C", "D", "E", "F")
	if strings.Join(vals, " ") != strings.Join(one, " ") {
		t.Errorf("value labels = %q under turned labels, want %q", vals, one)
	}
}

// TestRender_OfficeLineKey holds the keys of the line series in a legend
// under OfficeRules to Office's width, in Excel, PowerPoint and Word
// alike: every key officeDashedLineKey wide when one series' line is
// dashed, officeLineKey otherwise.
func TestRender_OfficeLineKey(t *testing.T) {
	for _, tc := range []struct {
		word, dashed bool
		want         float64
	}{{false, false, officeLineKey}, {true, false, officeLineKey}, {false, true, officeDashedLineKey}, {true, true, officeDashedLineKey}} {
		c := officeChart(1, 2, 3)
		c.Groups[0].Kind = Line
		c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: 1, Name: "B", Values: c.Groups[0].Series[0].Values})
		c.Groups[0].Series[0].Fill = nil
		c.Groups[0].Series[0].Border = &Stroke{Color: red, Width: 1}
		c.Groups[0].Series[1].Border = &Stroke{Color: green, Width: 1}
		if tc.dashed {
			c.Groups[0].Series[1].Border.Dash = []float64{3, 3}
		}
		c.Legend = &Legend{Position: LegendBottom, Style: TextStyle{Size: 10, Color: typeset.Black}}
		c.Word = tc.word
		b, frags := plotBounds(t, c, typeset.Rect{Width: 361.2, Height: 145.2})
		var keys []float64
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, red) {
				if kb := bounds(p); kb.Y > b.Y+b.Height && kb.Height == 0 {
					keys = append(keys, kb.Width)
				}
			}
		})
		if len(keys) != 1 || math.Abs(keys[0]-tc.want) > 1e-6 {
			t.Errorf("word %v, dashed %v: solid line keys %v pt wide, want one of %v", tc.word, tc.dashed, keys, tc.want)
		}
	}
}

// TestOfficeBubbleRoom holds the axes of Office's bubble charts to the
// scales Excel printed: the data, zero included, widened at each end by
// officeBubbleMargin of their extent, then the automatic scale without
// the border rule.
//
// # Corpus evidence
//
//   - probe, xlsx: eight bubble charts of one or two bubbles, frames 8
//     columns by 14 rows; Excel's x and y axes.
//   - libreoffice/xlsx: chart2/bubble_chart_simple.xlsx's y axis.
//   - litho/pptx: chart-scatter-bubble's y axis in PowerPoint.
func TestOfficeBubbleRoom(t *testing.T) {
	tests := []struct {
		name            string
		lo, hi          float64
		min, max, major float64
	}{
		{"one bubble at 1", 1, 1, 0, 1.2, 0.2},
		{"one bubble at 9", 9, 9, 0, 12, 2},
		{"one bubble at 0.2", 0.2, 0.2, 0, 0.25, 0.05},
		{"one bubble at 50", 50, 50, 0, 60, 10},
		{"one bubble at 100", 100, 100, 0, 120, 20},
		{"bubbles at 1 and 9", 1, 9, -2, 12, 2},
		{"bubbles at 2 and 8", 2, 8, 0, 10, 1},
		{"bubbles at 0.5 and 9.5", 0.5, 9.5, -2, 12, 2},
		{"bubbles at 0 to 4", 0, 4, -1, 5, 1},
		{"bubbles at 5 to 30", 5, 30, 0, 35, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &dim{lo: tt.lo, hi: tt.hi}
			officeBubbleRoom(d)
			s := autoScale(nil, d.lo, d.hi, scaleOptions{zero: true, maxCount: 10})
			if math.Abs(s.min-tt.min) > 1e-9 || math.Abs(s.max-tt.max) > 1e-9 || math.Abs(s.major-tt.major) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [%v, %v] by %v", s.min, s.max, s.major, tt.min, tt.max, tt.major)
			}
		})
	}
}

// TestPowerPointTruncate cuts a turned label to its longest start that
// fits the room with an ellipsis after it, keeps one that fits whole, and
// cuts a label far past maxLabelRunes within a dozen layouts.
func TestPowerPointTruncate(t *testing.T) {
	rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: &Chart{Rules: OfficeRules, PowerPoint: true}}
	st := TextStyle{Size: 10, Rotation: -90, Color: typeset.Black}
	layouts := 0
	measure := func(s string) *block {
		layouts++
		return rd.measure(s, st, 0)
	}
	tests := []struct {
		in, want string
		room     float64
	}{
		{"Aaaa", "Aaaa", 45},
		{"Bbbbbbb", "Bbb" + officeEllipsis, 45},
		{"Dd", "Dd", 45},
		{strings.Repeat("x", 30_000), strings.Repeat("x", 99) + officeEllipsis, 1000},
		{strings.Repeat("x", 30_000), strings.Repeat("x", maxLabelRunes-1) + officeEllipsis, 1e6},
	}
	for _, tt := range tests {
		layouts = 0
		got, c := rd.powerPointTruncate(tt.in, tt.room, measure)
		if got != tt.want || (c == nil) != (tt.in == tt.want) {
			t.Errorf("powerPointTruncate(%d runes) = %d runes, cut %v, want %d", len([]rune(tt.in)), len([]rune(got)), c != nil, len([]rune(tt.want)))
		}
		if layouts > 13 {
			t.Errorf("powerPointTruncate(%d runes) laid out %d texts, want at most 13", len([]rune(tt.in)), layouts)
		}
	}
}

// TestPowerPointDatesCrowded turns the labels of a date axis that
// PowerPoint turns: five dates 38.1 pt wide turn on an axis 185 pt long,
// 37.0 pt a date, and stay level on one 213.5 pt long, 42.7 pt a date,
// whether the dates stand on the ticks or between them.
func TestPowerPointDatesCrowded(t *testing.T) {
	for _, tt := range []struct {
		length float64
		want   bool
	}{{185, true}, {207.5, true}, {213.5, false}, {236.5, false}} {
		d := &dim{n: 5, inner: typeset.Rect{Width: tt.length}}
		for range 5 {
			d.labels = append(d.labels, tickLabel{b: &block{w: 38.1, h: 12.2}})
		}
		if got := powerPointDatesCrowded(d); got != tt.want {
			t.Errorf("axis %.1f pt: crowded %v, want %v", tt.length, got, tt.want)
		}
	}
}

// TestRender_BlankAxisTitleKeepsItsRoom holds a blank axis title to the
// room of a titled axis's line, drawing no text in it.
func TestRender_BlankAxisTitleKeepsItsRoom(t *testing.T) {
	plot := func(title *Title) (typeset.Rect, []string) {
		c := officeChart(1, 2)
		c.Axes[0].Title = title
		frags := Render(context.Background(), ahem(t), c, chartRect)
		ps := paths(frags, blue)
		if len(ps) != 1 {
			t.Fatalf("%d plot area paths", len(ps))
		}
		return bounds(ps[0]), texts(frags)
	}
	st := TextStyle{Size: 10, Color: typeset.Black}
	titled, _ := plot(&Title{Text: "X", Style: st})
	blank, words := plot(&Title{Blank: true, Style: st})
	bare, _ := plot(nil)
	if math.Abs(blank.Height-titled.Height) > 1e-6 || math.Abs(blank.Height-bare.Height) < 1 {
		t.Errorf("plot area %.2f high with a blank title, %.2f titled, %.2f untitled", blank.Height, titled.Height, bare.Height)
	}
	for _, w := range words {
		if w == "X" {
			t.Errorf("a blank title drew %q", w)
		}
	}
}

// TestRender_OfficeCrossesAtACategoryEdge runs a value axis that crosses
// its category axis at a stated category, the categories between the
// ticks, on that category's low edge, under Office's rules and Calc's.
func TestRender_OfficeCrossesAtACategoryEdge(t *testing.T) {
	for _, tc := range []struct {
		rules Rules
		at    float64
		share float64
	}{
		{OfficeRules, 1, 0},
		{OfficeRules, 3, 0.5},
		{LibreOfficeRules, 1, 0},
		{LibreOfficeRules, 3, 0.5},
	} {
		c := officeChart(4, 2, 3, 4)
		c.Rules = tc.rules
		c.Axes[1].Crosses, c.Axes[1].CrossAt = CrossValue, tc.at
		c.Axes[1].Line = &Stroke{Color: green, Width: 1}
		plot, frags := plotBounds(t, c, typeset.Rect{Width: 361.2, Height: 216})
		want := plot.X + tc.share*plot.Width
		var got []float64
		for _, p := range strokesOf(frags, green) {
			if b := bounds(p); b.Width < 1e-6 && b.Height > plot.Height/2 {
				got = append(got, b.X)
			}
		}
		if len(got) != 1 || math.Abs(got[0]-want) > 0.01 {
			t.Errorf("rules %v, crossing at %v: axis lines at %v, want one at %.2f", tc.rules, tc.at, got, want)
		}
	}
}

// TestOfficeCountLength_RightAngleGivesBackItsRoom counts the value axis
// of a right-angled box its height percentage sizes on the plot area the
// box fills, with the room of its category labels given back: in
// PowerPoint down to the last line's baseline, where Excel counts down to
// the lines' bottom. test.pptx's 18 pt values to 90, over categories in
// Arial's lines (ascent 16.29 pt, descent 3.82 pt) printed with their last
// baseline 48.5 pt under the axis on two lines and 27.7 pt on one, take 0
// to 90 by 10, nine intervals, at a plot area 176.4 pt high and 0 to 100 by
// 20 at 171.5 pt; on one line, 0 to 100 by 20 up to 191.1 pt and 0 to 90 by
// 10 at 196.0 pt.
func TestOfficeCountLength_RightAngleGivesBackItsRoom(t *testing.T) {
	const ascent, descent, pitch = 16.29, 3.82, 20.7
	h := powerPointLabelHeight(18)
	for _, tc := range []struct {
		powerPoint bool
		plot       float64
		lines      int
		byTen      bool
	}{
		{true, 176.43, 2, true},
		{true, 171.53, 2, false},
		{true, 187.36, 1, false},
		{true, 191.14, 1, false},
		{true, 196.04, 1, true},
		{false, 191.14, 1, true},
	} {
		rd := &renderer{ctx: context.Background(), c: &Chart{Rules: OfficeRules, PowerPoint: tc.powerPoint}}
		base := 27.7 + float64(tc.lines-1)*pitch
		x := &dim{category: true, n: 4, lineAt: 300}
		for i := range 4 {
			b := &block{gapBelow: true}
			for j := range tc.lines {
				b.lines = append(b.lines, text.Line{Ascent: ascent, Descent: descent})
				lh := pitch
				if j == tc.lines-1 {
					lh = ascent + descent
				}
				b.lineH = append(b.lineH, lh)
				b.h += lh
			}
			top := 300 + base - b.lastBaseline()
			x.labels = append(x.labels, tickLabel{b: b, cx: float64(i) * 50, cy: top + b.h/2})
		}
		y := &dim{vertical: true, other: x, roomBack: true, counted: typeset.Rect{Width: 200, Height: tc.plot}}
		if got := officeIntervals(rd.officeCountLength(y), h); got >= 9 != tc.byTen {
			t.Errorf("PowerPoint %v, plot area %.2f pt under %d lines: %d intervals, want nine or more %v", tc.powerPoint, tc.plot, tc.lines, got, tc.byTen)
		}
	}
}

// TestKeptRoom_GrowsByTheRoomGivenBack grows a placed plot area by the room
// its final labels give back on each side, the value labels narrower and
// the category labels a line shorter, and never shrinks it where they take
// more.
func TestKeptRoom_GrowsByTheRoomGivenBack(t *testing.T) {
	placed := typeset.Rect{X: 100, Y: 50, Width: 200, Height: 150}
	k := keptRoom{placed: placed, room: sides{30, 0, 10, 40}}
	for _, tc := range []struct {
		name string
		now  sides
		want typeset.Rect
	}{
		{"unchanged", sides{30, 0, 10, 40}, placed},
		{"narrower values", sides{20, 0, 10, 40}, typeset.Rect{X: 90, Y: 50, Width: 210, Height: 150}},
		{"one line fewer", sides{30, 0, 10, 20}, typeset.Rect{X: 100, Y: 50, Width: 200, Height: 170}},
		{"wider values", sides{40, 5, 10, 60}, placed},
	} {
		if got := k.grow(tc.now); got != tc.want {
			t.Errorf("%s: plot area %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestRender_OfficeCutsBarsOnTicks holds the bars of a flat Office plot
// whose categories stand on the ticks to Office's cut: the first and last
// bars reach past the plot area and are drawn inside a clip of it; bars
// between the ticks keep no clip.
func TestRender_OfficeCutsBarsOnTicks(t *testing.T) {
	clipped := func(between bool, rules Rules) (bool, typeset.Rect) {
		c := officeChart(1, 2, 3)
		c.Rules = rules
		c.Axes[0].BetweenCategories = between
		inner, frags := plotBounds(t, c, typeset.Rect{Width: 300, Height: 200})
		cut := false
		for _, fr := range frags {
			walk([]typeset.Fragment{fr}, 0, func(f typeset.Fragment, _ int) {
				g, ok := f.(*typeset.Group)
				if !ok || g.Clip == nil || len(paths(g.Content, red)) == 0 {
					return
				}
				if b := bounds(g.Clip); math.Abs(b.X-inner.X) < 1e-6 && math.Abs(b.Width-inner.Width) < 1e-6 {
					cut = true
				}
			})
		}
		return cut, inner
	}
	if cut, _ := clipped(false, OfficeRules); !cut {
		t.Error("bars on the ticks: no clip of the plot area, want one")
	}
	if cut, _ := clipped(true, OfficeRules); cut {
		t.Error("bars between the ticks: a clip of the plot area, want none")
	}
	if cut, _ := clipped(false, LibreOfficeRules); cut {
		t.Error("LibreOffice's rules: a clip of the plot area, want none")
	}
}

// TestRender_PowerPointSizedLegendCount holds a legend whose size the file
// states to the entries Office keeps: the most whose equal bands of the
// height each hold the lines of the tallest of them at their printed size,
// however little room is left between their lines; Excel keeps as many as
// PowerPoint.
func TestRender_PowerPointSizedLegendCount(t *testing.T) {
	kept := func(names []string, h float64, powerPoint bool) string {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		c.Groups[0].Series[0].Name = names[0]
		for i, n := range names[1:] {
			c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i + 1, Name: n, Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: green}})
		}
		c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}, Layout: &ManualLayout{X: 0.75, Y: 0.2, Width: 0.2, Height: h / 200}}
		_, frags := plotBounds(t, c, typeset.Rect{Width: 200, Height: 200})
		var lines []string
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && tx.Origin.X > 150 {
				s := ""
				for gi := range tx.Glyphs {
					s += tx.GlyphText(gi)
				}
				lines = append(lines, s)
			}
		})
		return strings.Join(lines, "|")
	}
	// 10 pt Ahem lines, 28.7 pt of text a line: "AAAA" breaks in two.
	if got, want := kept([]string{"AA", "BB", "CC"}, 31, true), "AA|BB|CC"; got != want {
		t.Errorf("one-line entries in 31 pt = %q, want %q", got, want)
	}
	if got, want := kept([]string{"AAAA", "BB", "CC"}, 56, true), "AA|AA|BB"; got != want {
		t.Errorf("a two-line entry first in 56 pt = %q, want %q", got, want)
	}
	if got, want := kept([]string{"AA", "BB", "CC"}, 31, false), "AA|BB|CC"; got != want {
		t.Errorf("Excel's one-line entries in 31 pt = %q, want %q", got, want)
	}
}

// TestRender_OfficeSizedLegendCentredOnTallest holds the entries a sized
// Office legend keeps to their place: each centred in its band as the
// tallest entry, kept or not, rising above the band's top when the band is
// shorter.
func TestRender_OfficeSizedLegendCentredOnTallest(t *testing.T) {
	c := officeChart(1, 2, 3)
	c.PowerPoint = true
	c.Groups[0].Series[0].Name = "AA"
	for i, n := range []string{"BB", "CC", "AAAA"} {
		c.Groups[0].Series = append(c.Groups[0].Series, &Series{Index: i + 1, Name: n, Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: green}})
	}
	c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}, Layout: &ManualLayout{X: 0.75, Y: 0.2, Width: 0.2, Height: 0.305}}
	r := typeset.Rect{Width: 200, Height: 200}
	_, frags := plotBounds(t, c, r)
	var lines []string
	var ys []float64
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if tx, ok := fr.(*typeset.Text); ok && tx.Origin.X > 150 {
			s := ""
			for gi := range tx.Glyphs {
				s += tx.GlyphText(gi)
			}
			lines = append(lines, s)
			ys = append(ys, tx.Origin.Y)
		}
	})
	// 61 pt hold three bands of two 10 pt Ahem lines: three one-line
	// entries kept; the fourth, on two lines, is dropped and still sets the
	// bands and the room each entry is centred on.
	if got, want := strings.Join(lines, "|"), "AA|BB|CC"; got != want {
		t.Fatalf("legend lines = %q, want %q", got, want)
	}
	box := c.Legend.Layout.rect(r)
	band := box.Height / 3
	for i, y := range ys {
		// Ahem's ascent is 0.8 em: the ink starts 8 pt over the baseline.
		if top, want := y-8-box.Y, float64(i)*band+(band-20)/2; math.Abs(top-want) > 1e-6 {
			t.Errorf("entry %d's ink %.3f pt under the legend's top, want %.3f", i, top, want)
		}
	}
}

// TestOfficeSizedRows_PrintedLines locks the entries Office keeps in a
// legend whose height the file states: bands of the height each hold the
// tallest entry's lines at the size PowerPoint prints them, not the face's
// line height.
//
// # Corpus evidence
//
//   - probe, pptx: nine 10 pt Arial entries, 11.5 pt a line, keep seven in
//     71.6 pt and three keep three in 30.28 pt.
//   - probe, pptx: the nine with the first on three lines keep two in 82.6
//     pt and three in 93.6 pt.
//   - probe, pptx: nine 14 pt Arial entries, 16.1 pt a line, the fourth,
//     seventh and eighth on two lines, keep six in 165.2 pt and eight in
//     220.3 pt.
func TestOfficeSizedRows_PrintedLines(t *testing.T) {
	entries := func(lineH float64, lines ...int) []legendEntry {
		out := make([]legendEntry, len(lines))
		for i, n := range lines {
			out[i] = legendEntry{label: &block{h: float64(n) * lineH, lines: make([]text.Line, n)}}
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		lines []int
		lineH float64
		size  float64
		h     float64
		want  int
	}{
		{"nine one-line 10 pt entries in 71.6 pt", []int{1, 1, 1, 1, 1, 1, 1, 1, 1}, 11.5, 10, 71.6, 7},
		{"three one-line 10 pt entries in 30.28 pt", []int{1, 1, 1}, 11.5, 10, 30.28, 3},
		{"three one-line 10 pt entries in 28.9 pt", []int{1, 1, 1}, 11.5, 10, 28.9, 2},
		{"a three-line first entry in 82.6 pt", []int{3, 1, 1, 1, 1, 1, 1, 1, 1}, 11.5, 10, 82.6, 2},
		{"a three-line first entry in 93.6 pt", []int{3, 1, 1, 1, 1, 1, 1, 1, 1}, 11.5, 10, 93.6, 3},
		{"nine 14 pt entries in 165.2 pt", []int{1, 1, 1, 2, 1, 1, 2, 2, 1}, 16.1, 14, 165.2, 6},
		{"nine 14 pt entries in 220.3 pt", []int{1, 1, 1, 2, 1, 1, 2, 2, 1}, 16.1, 14, 220.3, 8},
		{"nine 14 pt entries in 132.2 pt", []int{1, 1, 1, 2, 1, 1, 2, 2, 1}, 16.1, 14, 132.2, 4},
	} {
		if got := officeSizedRows(entries(tc.lineH, tc.lines...), tc.h, tc.size); got != tc.want {
			t.Errorf("%s: kept %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestRender_OfficeSizedLegend holds a legend beside the plot area whose
// size the file states to Office's layout of it: each entry breaks at the
// stated width less officeSizedInset, inside the word; the entries share
// the stated height in equal bands, lowered by half what the band leaves
// past the tallest; the text stands centred across the width, moved right
// by officeSizedShift.
func TestRender_OfficeSizedLegend(t *testing.T) {
	layout := func(powerPoint bool) ([]string, []float64, []float64, typeset.Rect, float64) {
		c := officeChart(1, 2, 3)
		c.PowerPoint = powerPoint
		c.Groups[0].Series[0].Name = "AAAA"
		c.Groups[0].Series = append(c.Groups[0].Series,
			&Series{Index: 1, Name: "BBBB", Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: green}},
			&Series{Index: 2, Name: "CCCC", Values: Data{Values: nums(1, 2, 3), Cached: true}, Fill: &Paint{Color: green}})
		c.Legend = &Legend{Position: LegendRight, Style: TextStyle{Size: 10, Color: typeset.Black}, Layout: &ManualLayout{X: 0.75, Y: 0.2, Width: 0.2, Height: 0.5}}
		r := typeset.Rect{Width: 200, Height: 200}
		_, frags := plotBounds(t, c, r)
		var lines []string
		var xs, ys []float64
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if tx, ok := fr.(*typeset.Text); ok && tx.Origin.X > 150 {
				s := ""
				for gi := range tx.Glyphs {
					s += tx.GlyphText(gi)
				}
				lines = append(lines, s)
				xs = append(xs, tx.Origin.X)
				ys = append(ys, tx.Origin.Y)
			}
		})
		key := math.Inf(1)
		for _, p := range paths(frags, red) {
			if b := bounds(p); b.X > 150 {
				key = b.X
			}
		}
		return lines, xs, ys, c.Legend.Layout.rect(r), key
	}
	for _, powerPoint := range []bool{false, true} {
		lines, xs, ys, box, key := layout(powerPoint)
		// 40 pt wide: 28.7 pt of text, two 10 pt Ahem squares a line.
		if got, want := strings.Join(lines, "|"), "AA|AA|BB|BB|CC|CC"; got != want {
			t.Fatalf("legend lines = %q, want %q", got, want)
		}
		band, pitch := box.Height/3, ys[1]-ys[0]
		for i := 0; i < 3; i++ {
			if d := ys[2*i] - ys[0]; math.Abs(d-float64(i)*band) > 1e-6 {
				t.Errorf("entry %d's first line %.3f pt under the first, want %.3f", i, d, float64(i)*band)
			}
		}
		// Ahem's ascent is 0.8 em: the first line's top lies half of what
		// the band leaves past two lines under the legend's top.
		if top, want := ys[0]-8-box.Y, (band-2*pitch)/2; math.Abs(top-want) > 1e-6 {
			t.Errorf("first line %.3f pt under the legend's top, want %.3f", top, want)
		}
		// The text stands centred across the width, officeSizedShift ems
		// right, its key before it.
		if right, want := box.X+box.Width-(xs[0]+20), (box.Width-20)/2-10*officeSizedShift; math.Abs(right-want) > 1e-6 {
			t.Errorf("text %.3f pt from the legend's right edge, want %.3f", right, want)
		}
		if key >= xs[0] {
			t.Errorf("key at %.3f, not before its text at %.3f", key, xs[0])
		}
	}
}

// TestOfficeSizedRows_Excel locks Excel's sized legends to the rule
// PowerPoint's prints set (officeSizedRows).
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/xl8galry.xlsx's first chart,
//     Excel: ten 11 pt Arial entries, the fourth and sixth on two lines, in
//     a legend 126.17 pt high: five printed. Its thirteenth page: ten 9.4 pt
//     entries, the fifth and seventh on two lines, in 115.6 pt: six printed.
//     Its second page: four two-line 9.4 pt entries in 46.55 pt, two printed.
//   - openxmlsdk/xlsx: DonutChart_TP10214150.xltx, Excel: nine one-line 14
//     pt entries, all printed in a legend 199 pt high.
func TestOfficeSizedRows_Excel(t *testing.T) {
	entries := func(lineH float64, lines ...int) []legendEntry {
		out := make([]legendEntry, len(lines))
		for i, n := range lines {
			out[i] = legendEntry{label: &block{h: float64(n) * lineH, lines: make([]text.Line, n)}}
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		lines []int
		lineH float64
		size  float64
		h     float64
		want  int
	}{
		{"ten 11 pt entries in 126.17 pt", []int{1, 1, 1, 2, 1, 2, 1, 1, 1, 1}, 12.65, 11, 126.17, 5},
		{"six 9.4 pt entries in 115.6 pt", []int{1, 1, 1, 1, 2, 1, 2}, 10.8, 9.4, 115.6, 6},
		{"four two-line 9.4 pt entries in 46.55 pt", []int{2, 2, 2, 2}, 10.8, 9.4, 46.55, 2},
		{"nine 14 pt entries in 199 pt", []int{1, 1, 1, 1, 1, 1, 1, 1, 1}, 15.68, 14, 199, 9},
	} {
		if got := officeSizedRows(entries(tc.lineH, tc.lines...), tc.h, tc.size); got != tc.want {
			t.Errorf("%s: kept %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestRender_OfficeMarginEnd ends an Office value axis over columns of -5
// and 33 at 35, the margin of a twentieth of the extent short of it
// (officeMargin), where LibreOffice's border rule adds the interval to 40.
func TestRender_OfficeMarginEnd(t *testing.T) {
	c := officeChart(-5, 33)
	got := texts(Render(context.Background(), ahem(t), c, typeset.Rect{Width: 361.2, Height: 203.28}))
	if !slices.Contains(got, "35") || slices.Contains(got, "40") {
		t.Errorf("labels = %q, want the axis to end at 35", got)
	}
}

// TestTitleBlock_UnturnedSideTitleWrapsAtItsReach breaks the unturned
// title of a value axis, and of a turned view's series axis, at
// officeTitleReach of the chart's width, whatever its height: Excel keeps
// "Fill & Inner Shadow" on one line beside a chart 464.4 pt wide and
// breaks it beside one 361.2 pt wide. A turned title still wraps along the
// chart's height.
func TestTitleBlock_UnturnedSideTitleWrapsAtItsReach(t *testing.T) {
	// In Ahem, 9 letters of 10 pt: 90 pt, past 0.18 of 400 pt and within
	// 0.18 of 600 pt.
	for _, tc := range []struct {
		width   float64
		upright bool
		lines   int
	}{
		{400, true, 2},
		{600, true, 1},
		{400, false, 1},
	} {
		c := officeChart(1, 2, 3)
		c.Axes[1].Title = &Title{Text: "AAAA BBBB", Style: TextStyle{Size: 10}, Upright: tc.upright}
		rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: c, page: typeset.Rect{Width: tc.width, Height: 300}}
		b := rd.titleBlock(&dim{vertical: true, ax: c.Axes[1]})
		if b == nil || len(b.lines) != tc.lines {
			t.Errorf("width %.0f, upright %v: title %+v, want %d lines", tc.width, tc.upright, b, tc.lines)
		}
		tv := turned3D()
		tv.Axes = append(tv.Axes, &Axis{Kind: SeriesAxis, Title: &Title{Text: "AAAA BBBB", Style: TextStyle{Size: 10}}})
		if !tc.upright {
			tv.Axes[2].Title.Style.Rotation = 90
		}
		rd = &renderer{ctx: context.Background(), fonts: ahem(t), c: tv, page: typeset.Rect{Width: tc.width, Height: 300}}
		if b := rd.rowTitle(&projection{turned: true}, tv.Axes[2]); b == nil || len(b.lines) != tc.lines {
			t.Errorf("width %.0f, upright %v: series title %+v, want %d lines", tc.width, tc.upright, b, tc.lines)
		}
	}
}

// TestTitleBlock_StackedUnderThePlot stacks the title of an axis across
// the page in columns as tall as officeTitleReach of the chart's height
// allows, as Excel stacks "Text Direction" under its plot area in columns
// of one, two and four letters in charts 145.2, 203.3 and 348.5 pt high,
// and keeps officeStackedTitleLead more room for it than its columns take.
func TestTitleBlock_StackedUnderThePlot(t *testing.T) {
	for _, tc := range []struct {
		height      float64
		cells, cols int
	}{
		{145.2, 1, 8},
		{203.3, 2, 4},
		{348.5, 4, 2},
	} {
		c := officeChart(1, 2, 3)
		c.Axes[0].Title = &Title{Text: "ABCD EFGH", Style: TextStyle{Size: 10}, Stacked: true}
		rd := &renderer{ctx: context.Background(), fonts: ahem(t), c: c, page: typeset.Rect{Width: 400, Height: tc.height}}
		d := &dim{ax: c.Axes[0]}
		b := rd.titleBlock(d)
		if b == nil || len(b.cols) != tc.cols || len(b.cols[0]) != tc.cells {
			t.Fatalf("chart %.1f pt high: title %+v, want %d columns of %d letters", tc.height, b, tc.cols, tc.cells)
		}
		if got, want := officeTitleRoom(d, b), b.h+officeStackedTitleLead; got != want {
			t.Errorf("chart %.1f pt high: room %.2f, want %.2f", tc.height, got, want)
		}
	}
}
