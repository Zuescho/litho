package numfmt

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// floatFormat is a notation of [formatFloat], after rtl_math_StringFormat
// (LibreOffice sal/rtl/strtmpl.hxx, doubleToString).
type floatFormat uint8

const (
	// fmtF is fixed point.
	fmtF floatFormat = iota
	// fmtE2 is scientific with an exponent of at least two digits.
	fmtE2
	// fmtE is scientific with an exponent of at least three digits.
	fmtE
	// fmtAuto is fixed point for exponents in (-15, 15), else fmtE.
	fmtAuto
)

// maxDecimals stands for rtl_math_DecimalPlaces_Max: as many decimals as
// the notation's significance gives.
const maxDecimals = math.MaxInt32

// decimalParts returns the shortest decimal digits that read back as v,
// v positive and finite, and the power of ten of the last one: v is
// digits times 10^exp.
func decimalParts(v float64) (digits []byte, exp int) {
	s := strconv.FormatFloat(v, 'e', -1, 64)
	mant, e, _ := strings.Cut(s, "e")
	ex, _ := intconv.Atoi(e)
	for i := 0; i < len(mant); i++ {
		if c := mant[i]; c >= '0' && c <= '9' {
			digits = append(digits, c)
		}
	}
	return digits, ex - (len(digits) - 1)
}

// formatFloat writes v in the notation f with dec decimals (maxDecimals
// for the notation's own), trailing decimal zeros erased when erase is set,
// as LibreOffice's doubleToString does: the shortest representation of v,
// rounded half up to at most 15 significant digits, an integer below 2^53
// written whole in fixed and automatic notation.
func formatFloat(v float64, f floatFormat, dec int, erase bool) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	neg := math.Signbit(v)
	if math.IsInf(v, 0) {
		if neg {
			return "-INF"
		}
		return "INF"
	}
	if neg {
		v = -v
	}
	var digits []byte
	pexp := 0
	if v != 0 {
		digits, pexp = decimalParts(v)
	} else {
		digits = []byte{'0'}
	}
	origDigits := len(digits)
	nExp := origDigits + pexp - 1
	roundDigits := 15
	if (f == fmtAuto || f == fmtF) && pexp >= 0 && v < 0x1p53 {
		f = fmtF
		if dec == maxDecimals {
			dec = 0
		} else {
			dec = max(-15, min(dec, 15))
		}
		if erase && dec > 0 {
			dec = 0
		}
		roundDigits = origDigits
	}
	if f == fmtAuto {
		if nExp <= -15 || nExp >= 15 {
			if dec == maxDecimals {
				dec = 14
			}
			f = fmtE
		} else {
			if dec == maxDecimals {
				if nExp < 14 {
					dec = 15 - nExp - 1
				} else {
					dec = 15
				}
			}
			f = fmtF
		}
	}
	dec = max(-309, min(dec, 309))
	nDigits := dec + 1
	if f == fmtF {
		nDigits += nExp
	}
	roundDigits = min(nDigits, roundDigits)
	if nDigits >= 0 && origDigits > roundDigits {
		// Round half up at roundDigits significant digits.
		up := digits[roundDigits] >= '5'
		for i := roundDigits; i < origDigits; i++ {
			digits[i] = '0'
		}
		if up {
			i := roundDigits - 1
			for ; i >= 0; i-- {
				if digits[i] == '9' {
					digits[i] = '0'
					continue
				}
				digits[i]++
				break
			}
			if i < 0 {
				digits = append([]byte{'1'}, digits...)
				digits = digits[:origDigits]
				nExp++
				if f == fmtF {
					nDigits++
				}
			}
		}
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	hasDec := false
	decPos := 1
	if f == fmtF {
		if nExp < 0 {
			b.WriteByte('0')
			if dec > 0 {
				b.WriteByte('.')
				hasDec = true
			}
			n := -nExp - 1
			if nDigits <= 0 {
				n = dec
			}
			for ; n > 0; n-- {
				b.WriteByte('0')
			}
			decPos = 0
		} else {
			decPos = nExp + 1
		}
	}
	if nDigits > 0 {
		for i := 0; ; i++ {
			c := byte('0')
			if i < len(digits) {
				c = digits[i]
			}
			b.WriteByte(c)
			nDigits--
			if nDigits == 0 {
				break
			}
			if decPos > 0 {
				decPos--
				if decPos == 0 {
					b.WriteByte('.')
					hasDec = true
				}
			}
		}
	}
	if !hasDec && f == fmtF {
		for decPos--; decPos > 0; decPos-- {
			b.WriteByte('0')
		}
	}
	s := b.String()
	if erase && hasDec {
		s = strings.TrimRight(s, "0")
		s = strings.TrimSuffix(s, ".")
	}
	if f == fmtE || f == fmtE2 {
		if s == "" || s == "-" {
			s += "1"
		}
		var e strings.Builder
		e.WriteString(s)
		e.WriteByte('E')
		if nExp < 0 {
			nExp = -nExp
			e.WriteByte('-')
		} else {
			e.WriteByte('+')
		}
		if f == fmtE || nExp >= 100 {
			e.WriteByte(byte('0' + nExp/100%10))
		}
		nExp %= 100
		if f == fmtE || f == fmtE2 || nExp >= 10 {
			e.WriteByte(byte('0' + nExp/10))
		}
		e.WriteByte(byte('0' + nExp%10))
		s = e.String()
	}
	return s
}

// significant15 returns x rounded half up to 15 significant digits, from
// the shortest decimal that reads back as x: the value Excel and Calc
// show in a section of digit placeholders without an exponent, the float
// noise past the 15th digit gone before the format rounds to its own
// decimals, so 1197858.2014999967 shows .202 in a format of three
// decimals. Excel rounds a scientific mantissa from the rounded value
// too, Calc from the value as it is. Calc narrows a General number to
// its column from the value as it is; Excel narrows General from the
// rounded value ([excelNarrow]).
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx v2FxTestFiles/spreadsheet/Connection.xlsx: Excel
//     prints 1197858.2014999967 and 1186494.8504999997 in General, in a
//     column of 15 characters, as 1197858.202 and 1186494.851.
//   - poi/xlsx spreadsheet/AverageTaxRates.xlsx: Excel prints
//     0.17849999999999999 and 0.34449999999999997 in 0.0% as 17.9% and
//     34.5%, from the hundredfold values 17.849999999999998 and
//     34.449999999999996.
//   - libreoffice/ods sc/tdf129410.ods: LibreOffice prints a formula's
//     2026.5, which litho computes as 2026.5 less float noise, in a
//     format of no decimals as 2027.
//   - probe, ods: LibreOffice prints 1197858.2014999967 and its negative
//     in 0.000 as 1197858.202 and -1197858.202,
//     0.000014999999999999998 in 0.00000 as 0.00002, 0.0595 in 0.0% as
//     6.0%, 2026.4999999999998 in 0 as 2027, and 123499.99999999999 in
//     0.00E+00 as 1.23E+05; in General, in a column of 11 characters,
//     1197858.2014999967 as 1197858.201, and in one of 10,
//     1186494.8504999997 as 1186494.85.
//   - probe, xlsx: Excel prints 123499.99999999999 in 0.00E+00 as
//     1.24E+05, 0.49999999999999994 in 0 as 1, and 1e15+0.5 in General
//     as 1E+15.
func significant15(x float64) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	neg := x < 0
	digits, exp := decimalParts(math.Abs(x))
	if len(digits) <= 15 {
		return x
	}
	up := digits[15] >= '5'
	exp += len(digits) - 15
	digits = digits[:15]
	if up {
		i := 14
		for ; i >= 0 && digits[i] == '9'; i-- {
			digits[i] = '0'
		}
		if i < 0 {
			digits = append(digits[:0], '1')
			exp += 15
		} else {
			digits[i]++
		}
	}
	r, err := strconv.ParseFloat(string(digits)+"e"+strconv.Itoa(exp), 64)
	if err != nil {
		// Out of range past the largest double: the value stands.
		return x
	}
	if neg {
		r = -r
	}
	return r
}
