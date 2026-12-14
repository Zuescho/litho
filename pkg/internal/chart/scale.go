package chart

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// maxIntervals caps the intervals between the major ticks of an axis, so
// an axis draws at most maxIntervals + 1 major ticks, both ends included.
// Anti-DoS guard, not spec-mandated: LibreOffice allows 500 for a fixed
// interval, and a tick costs a label and a gridline.
const maxIntervals = 500

// maxMinorTicks caps the minor intervals of an axis. Anti-DoS guard, not
// spec-mandated: five minor intervals per major one at the major cap.
const maxMinorTicks = maxIntervals * 5

// maxMinorSteps caps the additions that walk the minor ticks. Anti-DoS
// guard, not spec-mandated: a rounded addition that moves a tick moves it
// by at least half a step, so a walk over at most maxMinorTicks steps
// ends within twice as many; the cap allows four times.
const maxMinorSteps = 4 * maxMinorTicks

// maxLogBase bounds the base of a logarithmic axis: an axis whose base is
// not between 1 and maxLogBase draws linear. Not spec-mandated: ECMA-376's
// ST_LogBase allows 2 to 1000, and the bound refuses only absurd bases.
const maxLogBase = 1e6

// maxIntervalSteps caps the search for a major interval whose ticks fit.
// Anti-DoS guard, not spec-mandated: each step widens the interval to the
// next of 1, 2 and 5 times a power of ten, so 64 steps widen it by over
// twenty decades, and the major tick cap bounds what is left.
const maxIntervalSteps = 64

// maxAutoTicks is the most major intervals the automatic scale chooses,
// LibreOffice's for a value axis.
const maxAutoTicks = 10

// scale is a resolved value axis scale.
type scale struct {
	min, max     float64
	major, minor float64
	// log is the logarithm base of a logarithmic scale, 0 for linear.
	log     float64
	reverse bool
	// origin is the value the ticks of a linear scale count from: they
	// fall on its multiples of major and minor.
	origin float64
}

// scaleOptions are the automatic scaling rules of a dimension, as
// LibreOffice's ScaleAutomatism applies them.
type scaleOptions struct {
	// zero extends a range of positive (or negative) values to zero when
	// its minimum is under 5/6 of its maximum, and else by half its span
	// toward zero.
	zero bool
	// border adds an interval when a value lies within 1/21 of the range
	// of the axis end.
	border bool
	// maxCount is the most major intervals, from 1 to 10, or to
	// maxIntervals when spanCap is set.
	maxCount int
	// spanCap, when above 0, is the most units the data's extent takes,
	// a twentieth of it added at each end the border rule may extend:
	// Office's cap (officeSpanCap), where maxCount counts the whole axis
	// against its labels alone.
	spanCap int
	// trimmed counts an axis against maxCount without the interval at an
	// automatic end that no value reaches (trimScale), the axis Office
	// draws in three dimensions.
	trimmed bool
	// twentieth replaces the border rule's test and the zero rule's half
	// span with Office's margin (officeMargin): an automatic end stands
	// past the data by a twentieth of their extent, rounded out to the
	// unit.
	twentieth bool
}

// autoScale returns the scale of an axis over the values [lo, hi], with
// the axis's fixed bounds and intervals, as LibreOffice's ScaleAutomatism
// computes it (calculateExplicitIncrementAndScaleForLinear).
func autoScale(ax *Axis, lo, hi float64, opt scaleOptions) scale {
	if !numeric.Finite(lo) || !numeric.Finite(hi) {
		lo, hi = 0, 1
	}
	fixMin, fixMax, fixMajor := math.NaN(), math.NaN(), math.NaN()
	sc := scale{minor: math.NaN()}
	if ax != nil {
		fixMin, fixMax, fixMajor = finite(ax.Min), finite(ax.Max), finite(ax.MajorUnit)
		sc.minor = finite(ax.MinorUnit)
		sc.reverse = ax.Reverse
		if ax.Log > 1 && ax.Log < maxLogBase {
			sc.log = ax.Log
		}
	}
	if fixMajor <= 0 {
		fixMajor = math.NaN()
	}
	if sc.log > 0 {
		return logScale(sc, lo, hi, fixMin, fixMax, fixMajor)
	}
	autoMin, autoMax := math.IsNaN(fixMin), math.IsNaN(fixMax)
	dataLo, dataHi := lo, hi
	if !autoMin {
		lo = fixMin
	}
	if !autoMax {
		hi = fixMax
	}
	if !numeric.Finite(hi - lo) {
		// A span past the float range places every value at an infinite
		// distance: fixed bounds that make one give way to the values',
		// and values that make one to a span of their halves.
		lo, hi, autoMin, autoMax = dataLo, dataHi, true, true
		if !numeric.Finite(hi - lo) {
			lo, hi = lo/2, hi/2
		}
	}
	if opt.maxCount < 1 {
		opt.maxCount = 1
	}
	limit := maxAutoTicks
	if opt.spanCap > 0 {
		limit = maxIntervals
	}
	opt.maxCount = min(opt.maxCount, limit)
	if lo > hi {
		if autoMax || !autoMin {
			hi = lo
		} else {
			lo = hi
		}
	}
	srcMin, srcMax := lo, hi
	if autoMin && autoMax && srcMin < 0 && srcMax > 0 {
		// An automatic axis across zero ends on a tick each side of it:
		// one interval cannot hold it, and a cap of one would only widen
		// the unit until the search gives up.
		opt.maxCount = max(opt.maxCount, 2)
	}
	swap := srcMin < 0 && srcMax <= 0
	if swap {
		srcMin, srcMax = -srcMax, -srcMin
		autoMin, autoMax = autoMax, autoMin
	}
	tMin, tMax := srcMin, srcMax
	if autoMin && tMin > 0 {
		if tMin == tMax || tMin/tMax < 5.0/6.0 {
			if opt.zero {
				tMin = 0
			}
		} else if opt.zero && !opt.twentieth {
			tMin -= float64((tMax - tMin) / 2)
		}
	}
	if tMin == tMax {
		switch {
		case autoMax || !autoMin:
			if tMax == 0 {
				tMax = 1
			} else {
				tMax *= 2
			}
		case tMin == 0:
			tMin = -1
		default:
			tMin /= 2
		}
	}
	base := 0.0
	switch {
	case !autoMin:
		base = tMin
	case !autoMax:
		base = tMax
	}
	autoDist := math.IsNaN(fixMajor)
	maxCount := opt.maxCount
	if !autoDist {
		maxCount = maxIntervals
	}
	dist := fixMajor
	norm, mag := 0.0, 0.0
	haveNorm := false
	var aMin, aMax float64
	for range maxIntervalSteps {
		if autoDist {
			if !haveNorm {
				d := (tMax - tMin) / float64(maxCount)
				switch {
				case d <= 1e-307:
					norm, mag = 1, 1e-307
				case math.IsInf(d, 0):
					norm, mag = 1, math.MaxFloat64
				default:
					e := math.Floor(detmath.Log10(d) + 1e-12)
					mag = detmath.Pow(10, e)
					norm = d / mag
					switch {
					case norm <= 1:
						norm = 1
					case norm <= 2:
						norm = 2
					case norm <= 5:
						norm = 5
					default:
						norm, mag = 1, mag*10
					}
				}
				haveNorm = true
			} else {
				switch norm {
				case 1:
					norm = 2
				case 2:
					norm = 5
				default:
					norm, mag = 1, mag*10
				}
			}
			dist = norm * mag
		}
		aMin, aMax = tMin, tMax
		// span is the data's extent, a twentieth of it added at each end
		// the border rule may extend, in units (scaleOptions.spanCap).
		ext := tMax - tMin
		if opt.border && autoMax && tMax != 0 {
			ext += float64((tMax - tMin) / 20)
		}
		if opt.border && autoMin && tMin != 0 {
			ext += float64((tMax - tMin) / 20)
		}
		span := ext / dist
		if opt.twentieth && opt.border {
			// Office's ends stand a margin past the values (officeMargin).
			m := officeMargin(tMin, tMax)
			if autoMin && tMin != 0 {
				aMin = floorAt(aMin-m, dist, base)
				if tMin > 0 && aMin < 0 {
					aMin = 0
				}
			} else if autoMin {
				aMin = floorAt(aMin, dist, base)
			}
			if autoMax && tMax != 0 {
				aMax = ceilAt(aMax+m, dist, base)
			} else if autoMax {
				aMax = ceilAt(aMax, dist, base)
			}
		} else {
			if autoMin {
				aMin = floorAt(aMin, dist, base)
				if opt.border && aMin != 0 && (aMax-srcMin)/(aMax-aMin) > 20.0/21.0 {
					aMin -= dist
				}
			}
			if autoMax {
				aMax = ceilAt(aMax, dist, base)
				if opt.border && aMax != 0 && (srcMax-aMin)/(aMax-aMin) > 20.0/21.0 {
					aMax += dist
				}
			}
		}
		count := math.Floor((aMax-aMin)/dist + 1e-9)
		if opt.trimmed {
			count -= trimmedEnds(aMin, aMax, dist, srcMin, srcMax, autoMin, autoMax)
		}
		if count <= float64(maxCount) && (opt.spanCap <= 0 || !autoDist || span <= float64(opt.spanCap)+1e-9) {
			break
		}
		autoDist = true
		maxCount = opt.maxCount
	}
	if swap {
		aMin, aMax = -aMax, -aMin
	}
	sc.min, sc.max, sc.major = aMin, aMax, dist
	if !numeric.Finite(sc.max - sc.min) {
		// Rounded out to a unit near the float range, an end passes it:
		// the axis keeps the values' span, which is finite.
		sc.min, sc.max = lo, hi
	}
	if !above(sc.max, sc.min) {
		sc.max = sc.min + 1
	}
	if !numeric.PositiveFinite(sc.major) || (sc.max-sc.min)/sc.major > maxIntervals {
		sc.major = (sc.max - sc.min) / maxAutoTicks
	}
	return sc
}

// officeMargin returns how far past the values [lo, hi] Office's
// automatic scale puts the ends of a two-dimensional value axis before it
// rounds them out to the unit (scaleOptions.twentieth): a twentieth of
// their extent, counted from zero where the zero rule takes the axis to
// zero. A minimum at zero stays there, and a minimum above zero that the
// zero rule leaves stands the margin below the lowest value, where
// LibreOffice sets it half the values' span below.
//
// # Corpus evidence
//
//   - probe, xlsx: columns of -5 and 33, and of -5, 30 and 33, run from
//     -10 to 35 by 5 in Excel, 33 standing within the margin, 1.9, of 35,
//     where LibreOffice's rule (a value within 1/21 of the axis of its
//     end) adds the interval to 40.
//   - probe, xlsx: scatter points of 8.4 to 10 on both axes run from 8.2
//     to 10.2 by 0.2 up the chart and from 8 to 10.5 by 0.5 across, of 9
//     to 10 from 8.8 to 10.2 by 0.2 both ways, of -10 to -8.4 from -10.2
//     to -8.2 by 0.2 and from -10.5 to -8 by 0.5: the ends 0.08 and 0.05
//     past the values, where the half span would start the axes at 7.5
//     and 8.5.
func officeMargin(lo, hi float64) float64 {
	return float64((hi - lo) / 20)
}

// trimmedEnds returns how many intervals trimScale drops from the axis
// from aMin to aMax by dist over the values [lo, hi]: one at the
// automatic end the border rule extends, the maximum above zero or the
// minimum below it, past the first multiple of dist the values reach. Office counts a three-dimensional value axis up the chart
// without them, against its labels and against the automatic scale's cap
// of ten; a value axis across the chart is counted whole
// (officeHorizontalIntervals).
//
// # Corpus evidence
//
//   - litho/pptx: chart-3d's 3-D line over data up to 5, its value axis
//     208 pt long in 12 pt labels: PowerPoint labels 0 to 5 by 0.5, ten
//     intervals once the one to 5.5 the border rule adds is dropped, where
//     the axis before the drop takes eleven, past the cap.
//   - probe, pptx: 3-D columns over 12 to 87, 18 pt bold Arial values,
//     frames 5.4 in wide: PowerPoint labels 0 to 90 by 10 in a frame 3.8
//     in high, nine intervals once the one to 100 is dropped, and 0 to 100
//     by 20 in frames 2.6 to 3.4 in high; the same columns turned at
//     perspective 30 over 12 to 30 in Calibri 10, frames 3.0 in wide and
//     1.4 to 3.3 in high, take 0 to 40 by 20, then 0 to 30 by 10, then by
//     5, the counts of the trimmed axis on the drawn one.
//   - probe, xlsx: Excel's 3-D columns over 12 to 30 at perspective 30
//     in sheet frames: one labelled 0 to 30 by 5, six intervals, where
//     the whole axis to 35 has room for 0 to 30 by 10 alone.
//   - probe, pptx: right-angled 3-D bars over 12 to 30 in Calibri 10,
//     frames 2.4 in high and 2.0 to 4.0 in wide, are labelled across 0 to
//     40 by 20, then 0 to 30 by 10, then by 5 at 4.0 in, the counts of the
//     whole axis.
func trimmedEnds(aMin, aMax, dist, lo, hi float64, autoMin, autoMax bool) float64 {
	eps := float64(1e-9 * dist)
	n := 0.0
	if autoMax && aMax != 0 && aMax-dist > aMin && aMax-dist >= hi-eps {
		aMax -= dist
		n++
	}
	if autoMin && aMin < 0 && aMin+dist < aMax && aMin+dist <= lo+eps {
		n++
	}
	return n
}

// logScale returns the logarithmic scale of [lo, hi]: the decades the
// values span, ticks at the powers of the base.
func logScale(sc scale, lo, hi, fixMin, fixMax, fixMajor float64) scale {
	b := sc.log
	lg := func(v float64) float64 { return detmath.Log(v) / detmath.Log(b) }
	if lo <= 0 {
		lo = 1
	}
	if hi <= lo {
		hi = lo * b
	}
	lmin, lmax := math.Floor(lg(lo)+1e-9), math.Ceil(lg(hi)-1e-9)
	if lmax <= lmin {
		lmax = lmin + 1
	}
	if fixMin > 0 {
		lmin = lg(fixMin)
	}
	if fixMax > 0 {
		lmax = lg(fixMax)
	}
	if lmax <= lmin {
		lmax = lmin + 1
	}
	step := math.Max(1, math.Ceil((lmax-lmin)/maxAutoTicks))
	if fixMajor > 1 {
		step = math.Max(lg(fixMajor), 1e-3)
	}
	sc.min, sc.max, sc.major = detmath.Pow(b, lmin), detmath.Pow(b, lmax), step
	return sc
}

// finite returns v, NaN for an infinite v.
func finite(v float64) float64 {
	if math.IsInf(v, 0) {
		return math.NaN()
	}
	return v
}

// above reports whether v is greater than lim; NaN on either side is not.
func above(v, lim float64) bool { return v > lim }

// atLeast reports whether v is at least lim; NaN on either side is not.
func atLeast(v, lim float64) bool { return v >= lim }

// floorAt rounds v down to a multiple of dist from base.
func floorAt(v, dist, base float64) float64 {
	q := (v - base) / dist
	f := math.Floor(q)
	if q-f > 1-1e-9 {
		f++
	}
	return base + float64(f*dist)
}

// ceilAt rounds v up to a multiple of dist from base.
func ceilAt(v, dist, base float64) float64 {
	q := (v - base) / dist
	c := math.Ceil(q)
	if c-q > 1-1e-9 {
		c--
	}
	return base + float64(c*dist)
}

// frac returns where v lies along the scale, 0 at its start and 1 at its
// end, reversed when the axis runs backwards.
func (s scale) frac(v float64) float64 {
	var f float64
	if s.log > 0 {
		if v <= 0 {
			f = 0
		} else {
			l := detmath.Log(s.log)
			f = (detmath.Log(v)/l - detmath.Log(s.min)/l) / (detmath.Log(s.max)/l - detmath.Log(s.min)/l)
		}
	} else {
		f = (v - s.min) / (s.max - s.min)
	}
	if s.reverse {
		f = 1 - f
	}
	return f
}

// ticks returns the major tick values from the minimum to the maximum.
func (s scale) ticks() []float64 {
	var out []float64
	if s.log > 0 {
		lmin := detmath.Log(s.min) / detmath.Log(s.log)
		lmax := detmath.Log(s.max) / detmath.Log(s.log)
		for e := lmin; e <= lmax+1e-9 && len(out) <= maxIntervals; e += s.major {
			out = append(out, detmath.Pow(s.log, e))
		}
		return out
	}
	start := ceilAt(s.min, s.major, s.origin)
	if math.Abs(start-s.min) > 1e-9*math.Max(1, math.Abs(s.major)) && start-s.major >= s.min-float64(1e-9*s.major) {
		start -= s.major
	}
	for i := 0; i <= maxIntervals; i++ {
		v := start + float64(float64(i)*s.major)
		if v > s.max+float64(1e-9*s.major) {
			break
		}
		if math.Abs(v) < 1e-12*s.major {
			v = 0
		}
		out = append(out, v)
	}
	return out
}

// minorTicks returns the minor tick values, those between the major ones.
func (s scale) minorTicks() []float64 {
	if s.log > 0 {
		return nil
	}
	step := s.minor
	if !numeric.Positive(step) {
		step = s.major / 5
	}
	if (s.max-s.min)/step > maxMinorTicks {
		return nil
	}
	var out []float64
	// The ticks accumulate the step, which rounds differently from
	// start + i*step. A step under half the spacing of the floats near v
	// leaves v where it is, and the walk stops there.
	v := ceilAt(s.min, step, s.origin)
	for i := 0; i < maxMinorSteps && v <= s.max+float64(1e-9*step); i++ {
		r := math.Abs(math.Remainder(v-s.origin, s.major))
		if r > 1e-9*s.major {
			out = append(out, v)
		}
		next := v + step
		if next == v {
			break
		}
		v = next
	}
	return out
}

// clamp returns v within the scale's range.
func (s scale) clamp(v float64) float64 {
	return math.Max(s.min, math.Min(s.max, v))
}
