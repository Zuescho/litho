package numeric

import "math"

// Finite reports whether v is a number: neither NaN nor an infinity.
func Finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Positive reports whether v is greater than zero. It is false for NaN, so
// a caller that refuses what is not positive refuses NaN with it. It is
// true for the positive infinity: see [PositiveFinite].
func Positive(v float64) bool { return v > 0 }

// PositiveFinite reports whether v is greater than zero and finite: a
// length, a size or a scale a layout can use.
func PositiveFinite(v float64) bool { return v > 0 && !math.IsInf(v, 1) }

// NonNegative reports whether v is zero or greater. It is false for NaN.
func NonNegative(v float64) bool { return v >= 0 }

// ClampInt returns v truncated toward zero as an int held to [lo, hi]: lo
// for a v below lo, the negative infinity and NaN among them, hi for one
// past hi, the positive infinity among them. It bounds the float before it
// narrows it, since Go leaves the conversion of a NaN, an infinity or a
// float past the int range to the platform: amd64 turns +Inf into the
// most negative int, which a min taken after the conversion keeps. lo is
// at most hi.
func ClampInt(v float64, lo, hi int) int {
	switch {
	case !(v >= float64(lo)):
		return lo
	case v >= float64(hi):
		return hi
	}
	return int(v) // fits int: within [lo, hi], checked above
}
