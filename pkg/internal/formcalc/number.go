package formcalc

import (
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/dop251/goja/ftoa"
)

// numberToString formats f as ECMA-262, 6.1.6.1.20 (Number::toString) does.
func numberToString(f float64) string {
	if f == 0 {
		return "0"
	}
	var buf [128]byte
	return string(ftoa.FToStr(f, ftoa.ModeStandard, 0, buf[:0]))
}

// numberToFixed formats f as ECMA-262, 21.1.3.3 (Number.prototype.toFixed)
// does, digits being in 0 to 100.
func numberToFixed(f float64, digits int) string {
	if math.IsNaN(f) {
		return "NaN"
	}
	if f == 0 {
		// -0 is not below zero, so it prints without a sign.
		f = 0
	}
	var buf [160]byte
	return string(ftoa.FToStr(f, ftoa.ModeFixed, digits, buf[:0]))
}

// isSpace reports whether r is white space or a line terminator (ECMA-262,
// 12.2 and 12.3), which the numeric conversions of a string trim.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0xFEFF, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

// stringToNumber converts s as ECMA-262, 7.1.4.1.1 (StringToNumber) does.
func stringToNumber(s string) float64 {
	s = strings.TrimFunc(s, isSpace)
	if s == "" {
		return 0
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			return parseDigits(s[2:], base, true)
		}
	}
	body := s
	if body[0] == '+' || body[0] == '-' {
		body = body[1:]
	}
	if body == "Infinity" {
		if s[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	if n := decimalPrefix(body); n == 0 || n != len(body) {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !isRangeError(err) {
		return math.NaN()
	}
	return f
}

// isRangeError reports whether err is strconv's out-of-range error, whose
// value is still the correctly rounded infinity or zero.
func isRangeError(err error) bool {
	ne, ok := err.(*strconv.NumError) //nolint:errorlint // strconv returns *NumError itself, never wrapped.
	return ok && ne.Err == strconv.ErrRange
}

// decimalPrefix returns the length of the longest prefix of s that is a
// StrUnsignedDecimalLiteral without Infinity (ECMA-262, 7.1.4.1): digits, an
// optional fraction, an optional exponent, at least one digit before the
// exponent.
func decimalPrefix(s string) int {
	i, digits := 0, 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	return i
}

// digitValue returns the value of c as a digit, or 36 when it is none.
func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return 36
}

// parseDigits reads s as digits in base. With whole, every byte must be a
// digit; otherwise the digits before the first other byte count. It returns
// NaN when no digit counts.
func parseDigits(s string, base int, whole bool) float64 {
	n := 0
	for n < len(s) && digitValue(s[n]) < base {
		n++
	}
	if n == 0 || whole && n != len(s) {
		return math.NaN()
	}
	if base == 10 {
		f, err := strconv.ParseFloat(s[:n], 64)
		if err != nil && !isRangeError(err) {
			return math.NaN()
		}
		return f
	}
	f := 0.0
	for i := range n {
		f = float64(f*float64(base)) + float64(digitValue(s[i]))
	}
	return f
}

// parseInt converts s as ECMA-262, 19.2.5 (parseInt) does, radix being the
// radix argument already converted to an integer, 0 when absent.
func parseInt(s string, radix int) float64 {
	s = strings.TrimLeftFunc(s, isSpace)
	sign := 1.0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	strip := true
	if radix != 0 {
		if radix < 2 || radix > 36 {
			return math.NaN()
		}
		if radix != 16 {
			strip = false
		}
	} else {
		radix = 10
	}
	if strip && len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		s = s[2:]
		radix = 16
	}
	return sign * parseDigits(s, radix, false)
}

// parseFloat converts s as ECMA-262, 19.2.4 (parseFloat) does.
func parseFloat(s string) float64 {
	s = strings.TrimLeftFunc(s, isSpace)
	body, neg := s, false
	if body != "" && (body[0] == '+' || body[0] == '-') {
		neg = body[0] == '-'
		body = body[1:]
	}
	if strings.HasPrefix(body, "Infinity") {
		if neg {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	n := decimalPrefix(body)
	if n == 0 {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(body[:n], 64)
	if err != nil && !isRangeError(err) {
		return math.NaN()
	}
	if neg {
		return -f
	}
	return f
}

// toInteger converts f as ECMA-262, 7.1.5 (ToIntegerOrInfinity) does.
func toInteger(f float64) float64 {
	if math.IsNaN(f) {
		return 0
	}
	return math.Trunc(f)
}

// toInt32 converts f as ECMA-262, 7.1.6 (ToInt32) does.
func toInt32(f float64) int32 {
	return int32(toUint32(f)) //nolint:gosec // Two's complement wrap is the conversion ECMA-262, 7.1.6 defines.
}

// toUint32 converts f as ECMA-262, 7.1.7 (ToUint32) does.
func toUint32(f float64) uint32 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	m := math.Mod(math.Trunc(f), 1<<32)
	if m < 0 {
		m += 1 << 32
	}
	return uint32(m) // fits uint32: m is in [0, 2^32) after the modulo.
}

// clampIndex turns a relative index argument into an offset in [0, size], as
// the string and array methods that take a start or an end do.
func clampIndex(f float64, size int) int {
	f = toInteger(f)
	if f < 0 {
		f += float64(size)
		if f < 0 {
			return 0
		}
	}
	if f > float64(size) {
		return size
	}
	return int(f) // fits int: in [0, size] here.
}
