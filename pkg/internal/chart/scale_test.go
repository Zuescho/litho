package chart

import (
	"math"
	"slices"
	"testing"
	"time"
)

func TestAutoScale_LibreOfficeRanges(t *testing.T) {
	nan := math.NaN()
	tests := []struct {
		name            string
		lo, hi          float64
		zero, border    bool
		count           int
		ax              *Axis
		min, max, major float64
	}{
		{"negative and positive", -2, 3, true, true, 10, nil, -3, 4, 1},
		{"wide positive goes to zero", 1, 4, true, true, 10, nil, 0, 4.5, 0.5},
		{"narrow positive halves toward zero", 100, 110, true, true, 10, nil, 94, 112, 2},
		{"all negative mirrors", -4, -1, true, true, 10, nil, -4.5, 0, 0.5},
		{"empty range", 0, 0, true, true, 10, nil, 0, 1, 0.1},
		{"no zero rule", 0.5, 3.5, false, true, 10, nil, 0, 4, 0.5},
		{"fewer intervals", 0, 100, true, true, 4, nil, 0, 150, 50},
		{"fixed bounds", 1, 4, true, true, 10, &Axis{Min: 0, Max: 10, MajorUnit: nan, MinorUnit: nan}, 0, 10, 1},
		{"fixed unit", 1, 4, true, true, 10, &Axis{Min: nan, Max: nan, MajorUnit: 2, MinorUnit: nan}, 0, 6, 2},
		{"percent", 0, 1, true, false, 10, nil, 0, 1, 0.1},
		{"across zero on a short axis", -4, 5, true, true, 1, nil, -10, 10, 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := autoScale(tt.ax, tt.lo, tt.hi, scaleOptions{zero: tt.zero, border: tt.border, maxCount: tt.count})
			if math.Abs(s.min-tt.min) > 1e-9 || math.Abs(s.max-tt.max) > 1e-9 || math.Abs(s.major-tt.major) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [%v, %v] by %v", s.min, s.max, s.major, tt.min, tt.max, tt.major)
			}
		})
	}
}

// TestAutoScale_OfficeMargin holds Office's flat value axis to end a
// twentieth of the values' extent past them (officeMargin), where
// LibreOffice's border rule adds an interval for a value within 1/21 of
// the axis of its end and its zero rule starts a narrow range half its
// span lower.
func TestAutoScale_OfficeMargin(t *testing.T) {
	for _, tt := range []struct {
		name            string
		lo, hi          float64
		twentieth       bool
		min, max, major float64
	}{
		{"near the end, Office", -5, 33, true, -10, 35, 5},
		{"near the end, LibreOffice", -5, 33, false, -10, 40, 5},
		{"narrow positive, Office", 8.4, 10, true, 8.2, 10.2, 0.2},
		{"narrow positive, LibreOffice", 8.4, 10, false, 7.5, 10.5, 0.5},
		{"narrow negative, Office", -10, -8.4, true, -10.2, -8.2, 0.2},
		{"from zero, Office", 0, 44, true, 0, 50, 5},
		{"wide positive to zero, Office", 1, 5, true, 0, 6, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := autoScale(nil, tt.lo, tt.hi, scaleOptions{zero: true, border: true, maxCount: 10, twentieth: tt.twentieth})
			if math.Abs(s.min-tt.min) > 1e-9 || math.Abs(s.max-tt.max) > 1e-9 || math.Abs(s.major-tt.major) > 1e-9 {
				t.Errorf("scale = [%v, %v] by %v, want [%v, %v] by %v", s.min, s.max, s.major, tt.min, tt.max, tt.major)
			}
		})
	}
}

// TestAutoScale_SpanPastTheFloatRange holds an axis whose fixed bounds or
// values span more than a float holds: fixed bounds give way to the
// values' automatic ones, values to a span of their halves, and the scale
// stays finite, where an infinite span placed every point at NaN and
// failed the conversion.
func TestAutoScale_SpanPastTheFloatRange(t *testing.T) {
	nan := math.NaN()
	wide := &Axis{Min: -1e308, Max: 1e308, MajorUnit: nan, MinorUnit: nan}
	s := autoScale(wide, 1, 4, scaleOptions{zero: true, border: true, maxCount: 10})
	if s.min != 0 || s.max != 4.5 || s.major != 0.5 {
		t.Errorf("fixed bounds past the range: [%v, %v] by %v, want the automatic [0, 4.5] by 0.5", s.min, s.max, s.major)
	}
	s = autoScale(nil, -1e308, 1e308, scaleOptions{zero: true, border: true, maxCount: 10})
	if span := s.max - s.min; !(span > 0) || math.IsInf(span, 0) || !(s.major > 0) || math.IsInf(s.major, 0) {
		t.Errorf("values past the range: [%v, %v] by %v, want a finite scale", s.min, s.max, s.major)
	}
}

func TestAutoScale_Logarithmic(t *testing.T) {
	nan := math.NaN()
	s := autoScale(&Axis{Log: 10, Min: nan, Max: nan, MajorUnit: nan, MinorUnit: nan}, 3, 4500, scaleOptions{zero: true, border: true, maxCount: 10})
	if s.min != 1 || s.max != 10000 {
		t.Fatalf("log scale = [%v, %v], want [1, 10000]", s.min, s.max)
	}
	if got := s.ticks(); len(got) != 5 || got[2] != 100 {
		t.Errorf("ticks = %v", got)
	}
	if f := s.frac(100); math.Abs(f-0.5) > 1e-9 {
		t.Errorf("frac(100) = %v, want 0.5", f)
	}
}

func TestScale_TicksAndReverse(t *testing.T) {
	s := scale{min: -1, max: 1, major: 0.5, reverse: true}
	got := s.ticks()
	want := []float64{-1, -0.5, 0, 0.5, 1}
	if len(got) != len(want) {
		t.Fatalf("ticks = %v", got)
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-12 {
			t.Fatalf("ticks = %v, want %v", got, want)
		}
	}
	if f := s.frac(1); f != 0 {
		t.Errorf("reversed frac(max) = %v, want 0", f)
	}
	if n := len(s.minorTicks()); n != 16 {
		t.Errorf("minor ticks = %d, want 16", n)
	}
}

func TestSplineSlopes_LinearDataStaysStraight(t *testing.T) {
	d := splineSlopes([]float64{1, 3, 5, 7})
	for i, v := range d {
		if math.Abs(v-2) > 1e-9 {
			t.Fatalf("slope %d = %v, want 2", i, v)
		}
	}
}

func TestScale_MinorTicksStopWhenTheStepVanishes(t *testing.T) {
	// 8 is under half the spacing of the floats near 1e20 (16384), so
	// adding the step leaves the tick where it is.
	s := scale{min: 1e20, max: 1e20 + 16384, major: 16384, minor: 8}
	done := make(chan int, 1)
	go func() { done <- len(s.minorTicks()) }()
	select {
	case n := <-done:
		if n > maxMinorTicks {
			t.Errorf("got %d minor ticks, want at most %d", n, maxMinorTicks)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("minorTicks does not return")
	}
}

func TestScale_MinorTicksAccumulateTheStep(t *testing.T) {
	// Ten additions of 0.1 sum to 0.9999999999999999, not 1: the ticks
	// keep the accumulated values.
	s := scale{min: 0, max: 2, major: 2, minor: 0.1}
	got := s.minorTicks()
	want := []float64{}
	for v := 0.0; v <= 2+1e-10; v += 0.1 {
		if math.Abs(math.Remainder(v, 2)) > 2e-9 {
			want = append(want, v)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestScale_TicksStopAtTheIntervalCap checks that an axis draws at most
// maxIntervals + 1 major ticks, linear or logarithmic, both ends included.
func TestScale_TicksStopAtTheIntervalCap(t *testing.T) {
	if n := len(scale{min: 0, max: maxIntervals, major: 1}.ticks()); n != maxIntervals+1 {
		t.Errorf("%d intervals: %d ticks, want %d", maxIntervals, n, maxIntervals+1)
	}
	if n := len(scale{min: 0, max: 2 * maxIntervals, major: 1}.ticks()); n != maxIntervals+1 {
		t.Errorf("%d intervals: %d ticks, want %d", 2*maxIntervals, n, maxIntervals+1)
	}
	if n := len(scale{min: 1, max: math.Pow(10, 2*maxIntervals/10), major: 0.1, log: 10}.ticks()); n != maxIntervals+1 {
		t.Errorf("logarithmic: %d ticks, want %d", n, maxIntervals+1)
	}
}

// TestAutoScale_FiniteNearTheFloatRange checks that an automatic scale
// over values near the float range keeps finite ends and a finite unit,
// whatever count of intervals it may take: rounded out to a unit near
// the range, the ends and the unit pass it, and every value would fall at
// NaN on the page.
func TestAutoScale_FiniteNearTheFloatRange(t *testing.T) {
	ranges := [][2]float64{{-5e307, 4.9e307}, {-1.7e308, 1.7e308}, {1e308, 1.79e308}, {-1.79e308, -1e308}, {0, 1.79e308}, {-1.79e308, 0}}
	for _, r := range ranges {
		for maxCount := 1; maxCount <= 3; maxCount++ {
			for mask := range 8 {
				opt := scaleOptions{maxCount: maxCount, zero: mask&1 != 0, border: mask&2 != 0, twentieth: mask&4 != 0}
				sc := autoScale(nil, r[0], r[1], opt)
				if !finiteAll(sc.min, sc.max, sc.major, sc.max-sc.min) || sc.major <= 0 {
					t.Errorf("%v, %+v: scale %+v", r, opt, sc)
					continue
				}
				for _, v := range sc.ticks() {
					if f := sc.frac(v); !finiteAll(v, f) {
						t.Errorf("%v, %+v: tick %v at %v", r, opt, v, f)
						break
					}
				}
			}
		}
	}
}

// finiteAll reports whether every one of vs is finite.
func finiteAll(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
