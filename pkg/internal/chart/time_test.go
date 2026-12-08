package chart

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestOfficeTimeUnit_Bounds holds Office's automatic unit of a date axis
// to the slot widths that bound each step: the unit is a function of the
// points a day takes.
func TestOfficeTimeUnit_Bounds(t *testing.T) {
	for _, tc := range []struct {
		slot         float64
		days, months int
	}{
		{14.74, 1, 0}, {10.79, 2, 0},
		{7.70, 2, 0}, {7.05, 7, 0},
		{3.82, 7, 0}, {3.68, 0, 1},
		{0.62, 0, 1}, {0.41, 0, 2},
		{0.40, 0, 2}, {0.29, 0, 12},
	} {
		if d, m := officeTimeUnit(tc.slot); d != tc.days || m != tc.months {
			t.Errorf("officeTimeUnit(%v) = %d days, %d months, want %d, %d", tc.slot, d, m, tc.days, tc.months)
		}
	}
}

// timeChart returns a line chart under OfficeRules over the serial days
// dates on a date axis counted in days, its line blue.
func timeChart(dates ...float64) *Chart {
	nan := math.NaN()
	vals := make([]float64, len(dates))
	for i := range vals {
		vals[i] = float64(i + 1)
	}
	return &Chart{
		Rules: OfficeRules,
		Axes: []*Axis{
			{Kind: DateAxis, BaseTimeUnit: TimeDays, BetweenCategories: true, Labels: LabelNextTo, NoBreak: true, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan, Style: TextStyle{Size: 10, Color: typeset.Black}},
			{Kind: ValueAxis, Position: AxisLeft, Labels: LabelNextTo, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan},
		},
		Groups: []*Group{{Kind: Line, XAxis: 0, YAxis: 1, Series: []*Series{{
			Name:       "S",
			Values:     Data{Values: nums(vals...), Cached: true},
			Categories: Data{Values: nums(dates...), Format: "m/d/yyyy", Cached: true},
			Border:     &Stroke{Color: blue, Width: 1},
		}}}},
	}
}

// TestRender_OfficeTimeAxis holds a date axis under OfficeRules to a time
// axis: one slot a day from the first date to the last, each point at
// its date's slot centre, a label every major unit from the first date,
// the unit officeTimeUnit's for the slot.
func TestRender_OfficeTimeAxis(t *testing.T) {
	for _, tc := range []struct {
		width float64
		want  []string
	}{
		{600, []string{"1/1/2024", "1/2/2024", "1/3/2024"}},
		{290, []string{"1/1/2024", "1/3/2024", "1/5/2024"}},
		{200, []string{"1/1/2024", "1/8/2024", "1/15/2024"}},
	} {
		// 1/1/2024, 1/3/2024 and 1/21/2024: 21 slots.
		c := timeChart(45292, 45294, 45312)
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: tc.width, Height: 200})
		var line *typeset.Path
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, blue) && line == nil {
				line = p
			}
		})
		if line == nil || len(line.Ops) < 3 {
			t.Fatalf("width %v: no series line", tc.width)
		}
		x0, x1, x2 := line.Ops[0].P[0].X, line.Ops[1].P[0].X, line.Ops[2].P[0].X
		slot := (x2 - x0) / 20
		if math.Abs((x1-x0)-2*slot) > 1e-6 {
			t.Errorf("width %v: second point %v pt after the first, want two slots of %v", tc.width, x1-x0, slot)
		}
		var labels []string
		for _, s := range texts(frags) {
			if strings.Count(s, "/") == 2 {
				labels = append(labels, s)
			}
		}
		if len(labels) < 3 || strings.Join(labels[:3], " ") != strings.Join(tc.want, " ") {
			t.Errorf("width %v (slots of %.2f pt): labels %q, want them to start %q", tc.width, slot, labels, tc.want)
		}
	}
}

// TestRender_OfficeTimeAxisInMonths holds a date axis counted in months
// or years under OfficeRules to one slot a calendar month or year from
// the first date's to the last's, each point at the centre of its date's
// slot, a label on the first day of each major slot.
func TestRender_OfficeTimeAxisInMonths(t *testing.T) {
	for _, tc := range []struct {
		base  TimeUnit
		dates []float64
		slots float64
		at    [3]float64
		want  []string
	}{
		// 1/3/2021, 4/5/2021 and 12/11/2021: months 0, 3 and 11 of twelve.
		{TimeMonths, []float64{44199, 44291, 44541}, 12, [3]float64{0, 3, 11}, []string{"1/1/2021", "2/1/2021", "3/1/2021"}},
		// 6/30/2020, 1/1/2021 and 3/15/2023: years 0, 1 and 3 of four.
		{TimeYears, []float64{44012, 44197, 44999}, 4, [3]float64{0, 1, 3}, []string{"1/1/2020", "1/1/2021", "1/1/2022"}},
	} {
		c := timeChart(tc.dates...)
		c.Axes[0].BaseTimeUnit = tc.base
		frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: 600, Height: 200})
		var line *typeset.Path
		walk(frags, 0, func(fr typeset.Fragment, _ int) {
			if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, blue) && line == nil {
				line = p
			}
		})
		if line == nil || len(line.Ops) < 3 {
			t.Fatalf("base %v: no series line", tc.base)
		}
		x0, x1, x2 := line.Ops[0].P[0].X, line.Ops[1].P[0].X, line.Ops[2].P[0].X
		slot := (x2 - x0) / (tc.at[2] - tc.at[0])
		if math.Abs((x1-x0)-float64((tc.at[1]-tc.at[0])*slot)) > 1e-6 {
			t.Errorf("base %v: second point %v pt after the first, want %v slots of %v", tc.base, x1-x0, tc.at[1]-tc.at[0], slot)
		}
		var labels []string
		for _, s := range texts(frags) {
			if strings.Count(s, "/") == 2 {
				labels = append(labels, s)
			}
		}
		if len(labels) != int(tc.slots) || strings.Join(labels[:3], " ") != strings.Join(tc.want, " ") {
			t.Errorf("base %v: labels %q, want %v starting %q", tc.base, labels, tc.slots, tc.want)
		}
	}
}

// TestTimeAxis_MonthsStep labels an axis of months every fewest months
// that officeTimePitch points take, whatever their number, and an axis
// of years by officeTimeUnit.
func TestTimeAxis_MonthsStep(t *testing.T) {
	for _, tc := range []struct {
		base        TimeUnit
		slots       int
		slot        float64
		fixed, want int
	}{
		{TimeMonths, 22, 16, 0, 1},
		{TimeMonths, 34, 14, 0, 2},
		{TimeMonths, 34, 6.5, 0, 3},
		{TimeMonths, 70, 3.16, 0, 5},
		{TimeMonths, 190, 2.52, 0, 6},
		{TimeMonths, 190, 1.163, 0, 13},
		{TimeMonths, 70, 3.16, 4, 4},
		{TimeYears, 40, 4.5, 0, 4},
		{TimeYears, 5, 40, 0, 1},
	} {
		ta := &timeAxis{base: tc.base, slots: tc.slots, fixedMonths: tc.fixed}
		ta.fit(float64(tc.slots) * tc.slot)
		if ta.step != tc.want {
			t.Errorf("base %v, %d slots of %v pt: step %d, want %d", tc.base, tc.slots, tc.slot, ta.step, tc.want)
		}
	}
}

// TestOfficeTimeFormat holds a date axis linked to its source to its
// cells' code, whatever its categories' cache states, and to the cache's
// for cells of General or cells it cannot read.
func TestOfficeTimeFormat(t *testing.T) {
	for _, tc := range []struct {
		own, cache, cells string
		linked            bool
		want              string
	}{
		{"", "mm/dd/yyyy", "m/d/yyyy", true, "m/d/yyyy"},
		{"", "m/d/yyyy", "m/d/yyyy", true, "m/d/yyyy"},
		{"", "General", "mm/dd/yyyy", true, "mm/dd/yyyy"},
		{"", "", "mm/dd/yyyy", true, "mm/dd/yyyy"},
		{"", "m/d/yyyy", "", true, "m/d/yyyy"},
		{"", "m/d/yyyy", "General", true, "m/d/yyyy"},
		{"", "m/d/yyyy", "mm/dd/yyyy", false, "m/d/yyyy"},
		{"d-mmm", "m/d/yyyy", "mm/dd/yyyy", true, "d-mmm"},
	} {
		cells := func(string) (string, bool) { return tc.cells, true }
		ax := &Axis{Kind: DateAxis, SourceLinked: tc.linked}
		if got := officeTimeFormat(tc.own, ax, Data{Format: tc.cache, Ref: "S!$A$1:$A$3"}, cells); got != tc.want {
			t.Errorf("own %q, cache %q, cells %q, linked %v: %q, want %q", tc.own, tc.cache, tc.cells, tc.linked, got, tc.want)
		}
	}
}

// TestRender_OfficeTimeReserve holds a date axis whose labels Office turns
// by 45 degrees to the room it keeps right of its last slot: a turned
// line's width before officeRightRoom and officePad.
func TestRender_OfficeTimeReserve(t *testing.T) {
	// 1/1/2024 to 4/30/2024 on a chart 600 pt wide: one-day slots of
	// about 4.5 pt, half of which is less than the room kept, and 10 pt
	// Ahem labels 80 pt wide a week apart that turn by 45 degrees.
	c := timeChart(45292, 45294, 45412)
	const width = 600.0
	frags := Render(context.Background(), ahem(t), c, typeset.Rect{Width: width, Height: 300})
	var line *typeset.Path
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if p, ok := fr.(*typeset.Path); ok && p.Stroke != nil && near(p.Stroke.Color, blue) && line == nil {
			line = p
		}
	})
	if line == nil || len(line.Ops) < 3 {
		t.Fatal("no series line")
	}
	turned := false
	walk(frags, 0, func(fr typeset.Fragment, _ int) {
		if g, ok := fr.(*typeset.Group); ok && g.Transform.B != 0 {
			turned = true
		}
	})
	if !turned {
		t.Fatal("the labels are not turned")
	}
	last := line.Ops[2].P[0].X
	if want := width - officePad - officeRightRoom - 10*math.Sin(math.Pi/4); math.Abs(last-want) > 0.01 {
		t.Errorf("last point at %v, want %v", last, want)
	}
}

// TestCalcPeriodNames labels monthly dates of a Calc date axis with their
// months' first days and yearly ones with their years', in the language's
// full-year date or the axis's own format, and keeps the labels of dates on
// different days.
func TestCalcPeriodNames(t *testing.T) {
	tests := []struct {
		name  string
		cats  []float64
		code  string
		want  []string
		other bool
	}{
		{"months", []float64{44576, 44607, 44635}, "", []string{"01/01/2022", "02/01/2022", "03/01/2022"}, false},
		{"own format", []float64{44576, 44607}, "MMM, YY", []string{"Jan, 22", "Feb, 22"}, false},
		{"years", []float64{44576, 44941}, "", []string{"01/01/2022", "01/01/2023"}, false},
		{"days", []float64{44576, 44577}, "", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calcPeriodNames(Data{Values: nums(tt.cats...), Cached: true}, tt.code, "en-US")
			if tt.other && got != nil || !tt.other && !slices.Equal(got, tt.want) {
				t.Errorf("names = %q, want %q", got, tt.want)
			}
		})
	}
}
