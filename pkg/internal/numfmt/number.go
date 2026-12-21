package numfmt

import (
	"math"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// figureSpace is what a "?" placeholder without a digit shows.
const figureSpace = " "

// maxExponentDigits caps the exponent placeholders honoured. Anti-DoS
// guard, not spec-mandated: a double's exponent has three digits.
const maxExponentDigits = 8

// maxDecimalPlaces caps the decimal placeholders honoured. Anti-DoS
// guard, not spec-mandated: a double carries 17 significant digits, and
// LibreOffice writes zeros past the fifteenth.
const maxDecimalPlaces = 64

// maxPercentSigns caps the percent signs that each scale a number by 100,
// and maxScalingCommas the commas that each divide it by 1,000.
// Anti-DoS guard, not spec-mandated: a code writes one or two, and more
// only drive the number to infinity or zero.
const (
	maxPercentSigns  = 4
	maxScalingCommas = 8
)

// maxDenominatorDigits caps the placeholders of a fraction's denominator
// honoured: denominators up to 9,999,999. Anti-DoS guard, not
// spec-mandated: a code writes one to three, and a double cannot tell
// finer fractions apart.
const maxDenominatorDigits = 7

// maxConvergents caps the continued fraction terms [approximate] reads.
// Anti-DoS guard, not spec-mandated: a double's continued fraction ends
// within about 40 terms.
const maxConvergents = 64

// mantissa locates the parts of a number section.
type mantissa struct {
	// dot is the index of the decimal point, exp of the exponent, both
	// len(toks) when absent.
	dot, exp int
	// intDigits and decDigits count the placeholders before and after the
	// point.
	intDigits, decDigits int
	// group reports a thousands separator between integer placeholders;
	// scale counts the scaling commas.
	group bool
	scale int
	// role marks each comma: 0 literal, 1 grouping, 2 scaling.
	role    []uint8
	percent int
	// intHash reports a '#' among the integer placeholders.
	intHash bool
}

// maxDecimalExponent bounds the decimal exponent of a number a format
// writes in scientific notation: 400, past the ±324 of every finite
// float64. Not a DoS guard: it keeps the exponent of a value the format's
// percent scaling made infinite within an int.
const maxDecimalExponent = 400

// analyse returns the layout of the number section's tokens.
func (s *section) analyse() mantissa {
	m := mantissa{dot: len(s.toks), exp: len(s.toks), role: make([]uint8, len(s.toks))}
	for i, t := range s.toks {
		if t.kind == tExp && m.exp == len(s.toks) {
			m.exp = i
		}
	}
	for i := 0; i < m.exp; i++ {
		if s.toks[i].kind == tDot {
			m.dot = i
			break
		}
	}
	for i, t := range s.toks {
		switch {
		case t.kind == tDigit && i < min(m.dot, m.exp):
			m.intDigits++
			if t.text == "#" {
				m.intHash = true
			}
		case t.kind == tDigit && i > m.dot && i < m.exp:
			m.decDigits++
		case t.kind == tPercent:
			m.percent++
		}
	}
	for i := 0; i < m.exp; i++ {
		if s.toks[i].kind != tComma {
			continue
		}
		before, after := false, false
		for j := 0; j < i; j++ {
			before = before || s.toks[j].kind == tDigit
		}
		for j := i + 1; j < m.exp; j++ {
			after = after || s.toks[j].kind == tDigit
		}
		switch {
		case before && after && i < m.dot:
			m.role[i] = 1
			m.group = true
		case before && !after:
			m.role[i] = 2
			m.scale++
		}
	}
	return m
}

// fixed formats x by a section of digit placeholders, in scientific
// notation when it has an exponent.
func (s *section) fixed(x float64, first bool) Result {
	neg := x < 0 && first
	x = math.Abs(x)
	m := s.analyse()
	for range min(m.percent, maxPercentSigns) {
		x *= 100
	}
	for range min(m.scale, maxScalingCommas) {
		x /= 1000
	}
	if m.exp == len(s.toks) || s.excel {
		x = significant15(x)
	}
	dec := min(m.decDigits, maxDecimalPlaces)
	e := 0
	if m.exp < len(s.toks) && x != 0 {
		n := max(m.intDigits, 1)
		step := 1
		// A finite x has a decimal exponent within ±324. One the % scaling
		// made infinite saturates at the bound alike on every platform,
		// where int(+Inf) is the platform's to choose and an engineering
		// exponent formed from it wraps.
		e0 := numeric.ClampInt(math.Floor(detmath.Log10(x)), -maxDecimalExponent, maxDecimalExponent)
		if m.intDigits > 1 && m.intHash {
			// Engineering notation: the exponent is a multiple of the
			// integer placeholders.
			step = m.intDigits
			e = floorDiv(e0, step) * step // fits int: |e0| <= maxDecimalExponent, step a placeholder count
		} else {
			e = e0 - (n - 1)
		}
		limit := detmath.Pow(10, float64(n))
		if step > 1 {
			limit = detmath.Pow(10, float64(step))
		}
		if roundTo(x/detmath.Pow(10, float64(e)), dec) >= limit {
			e += step
		}
		x /= detmath.Pow(10, float64(e))
	}
	str := formatFloat(x, fmtF, dec, false)
	ip, dp, _ := strings.Cut(str, ".")
	ip = strings.TrimLeft(ip, "0")
	if s.excel && m.exp < len(s.toks) && x == 0 {
		// Excel shows a zero in scientific notation with a 0 at every
		// integer placeholder, a "#" as well.
		//
		// # Corpus evidence
		//
		//   - litho/xlsx numfmt_custom: Excel prints 0 in ##0.0E+0 as
		//     000.0E+0, and 1234.5 as 1.2E+3.
		ip = strings.Repeat("0", m.intDigits)
	}
	if neg && strings.Trim(ip+dp, "0") == "" {
		neg = false
	}
	var b strings.Builder
	r := Result{Numeric: true}
	if neg {
		b.WriteByte('-')
	}
	// Without a decimal point, the integer part ends at the exponent.
	s.writeInt(&b, &r, ip, 0, min(m.dot, m.exp), m.role, m.group)
	if m.dot < len(s.toks) {
		s.writeDecimals(&b, &r, dp, m)
	}
	if m.exp < len(s.toks) {
		t := s.toks[m.exp]
		b.WriteByte('E')
		if e < 0 {
			b.WriteByte('-')
		} else if t.text == "+" {
			b.WriteByte('+')
		}
		nd := 0
		for i := m.exp + 1; i < len(s.toks); i++ {
			if s.toks[i].kind == tDigit {
				nd++
			}
		}
		es := strconv.Itoa(absInt(e))
		for len(es) < min(nd, maxExponentDigits) {
			es = "0" + es
		}
		b.WriteString(es)
		for i := m.exp + 1; i < len(s.toks); i++ {
			s.writeOther(&b, &r, s.toks[i])
		}
	}
	r.Text = b.String()
	return r
}

// writeInt writes the tokens [from, to) of the section, the integer
// part, with the digits ip spread over the placeholders from the right,
// the excess with the first, grouped by three when group is set.
func (s *section) writeInt(b *strings.Builder, r *Result, ip string, from, to int, role []uint8, group bool) {
	n := 0
	for i := from; i < to; i++ {
		if s.toks[i].kind == tDigit {
			n++
		}
	}
	var out strings.Builder
	k := 0
	for i := from; i < to; i++ {
		t := s.toks[i]
		switch {
		case t.kind == tDigit:
			// The k-th placeholder from the left shows the digit at
			// len(ip) - (n - k), the first one every digit before it too.
			pos := len(ip) - (n - k)
			switch {
			case k == 0 && pos >= 0:
				out.WriteString(ip[:pos+1])
			case pos >= 0:
				out.WriteByte(ip[pos])
			case t.text == "0":
				out.WriteByte('0')
			case t.text == "?":
				out.WriteString(figureSpace)
			}
			k++
		case t.kind == tComma && role != nil && role[i] != 0:
		default:
			if out.Len() > 0 {
				s.writeGrouped(b, out.String(), group)
				out.Reset()
			}
			s.writeOther(b, r, t)
		}
	}
	if out.Len() > 0 {
		s.writeGrouped(b, out.String(), group)
	}
}

// writeGrouped writes the digits run d, with the thousands separator
// between each group of three digits from the right when group is set, or
// in a locale that groups by three then two, between the first group of
// three and each group of two after it (LibreOffice's digit grouping,
// utl::DigitGroupingIterator). Excel groups by three in every locale.
//
// # Corpus evidence
//
//   - litho/xlsx: intl_scripts prints 1234567.89 in
//     [$-4000439]#,##,##0.00, a hi-IN section, as १,२३४,५६७.८९.
func (s *section) writeGrouped(b *strings.Builder, d string, group bool) {
	if !group {
		b.WriteString(d)
		return
	}
	sep := s.group()
	indian := s.loc != nil && s.loc.indian && !s.excel
	digits := 0
	for _, c := range d {
		if c >= '0' && c <= '9' {
			digits++
		}
	}
	seen := 0
	for _, c := range d {
		if c >= '0' && c <= '9' {
			rest := digits - seen
			if seen > 0 && (!indian && rest%3 == 0 || indian && rest >= 3 && (rest-3)%2 == 0) {
				b.WriteString(sep)
			}
			seen++
		}
		b.WriteRune(c)
	}
}

// writeDecimals writes the decimal point and the tokens after it up to
// the exponent, the decimal digits dp over the placeholders: trailing
// zeros of '#' placeholders dropped, of '?' ones shown as figure spaces.
// The point is dropped too when no decimal shows (LibreOffice writes 3
// for 3 in #.##), but under Excel's rules ([Format.Excel]), where Excel
// writes 3.
//
// # Corpus evidence
//
//   - poi/xlsx spreadsheet/52348.xlsx: Excel prints 0 and 1000 in the
//     format #0.# as "0." and "1000.".
func (s *section) writeDecimals(b *strings.Builder, r *Result, dp string, m mantissa) {
	type place struct {
		tok   int
		digit byte
		show  string
	}
	var places []place
	k := 0
	for i := m.dot + 1; i < m.exp; i++ {
		if s.toks[i].kind == tDigit {
			d := byte('0')
			if k < len(dp) {
				d = dp[k]
			}
			places = append(places, place{tok: i, digit: d, show: string(d)})
			k++
		}
	}
	trailing := true
	shown := false
	for j := len(places) - 1; j >= 0; j-- {
		p := &places[j]
		ph := s.toks[p.tok].text
		if trailing && p.digit == '0' && ph != "0" {
			if ph == "#" {
				p.show = ""
			} else {
				p.show = figureSpace
				shown = true
			}
			continue
		}
		trailing = false
		shown = true
	}
	if shown || m.decDigits == 0 || s.excel {
		b.WriteString(s.decimal())
	}
	pi := 0
	for i := m.dot + 1; i < m.exp; i++ {
		t := s.toks[i]
		if t.kind == tDigit {
			b.WriteString(places[pi].show)
			pi++
			continue
		}
		if t.kind == tComma && m.role[i] != 0 {
			continue
		}
		s.writeOther(b, r, t)
	}
}

// writeOther writes a token that is not a placeholder.
func (s *section) writeOther(b *strings.Builder, r *Result, t token) {
	switch t.kind {
	case tLit:
		r.writeLit(b, t, s.excel)
	case tPercent:
		b.WriteByte('%')
	case tComma:
		b.WriteString(s.group())
	case tFill:
		r.setFill(t, b.Len())
	case tSlash:
		b.WriteByte('/')
	case tDot:
		b.WriteString(s.decimal())
	case tAt:
	case tGeneral:
		b.WriteString("General")
	case tDigit, tExp, tDate, tAMPM, tAP, tSecFrac:
	}
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// fraction formats x by a fraction section: an optional integer part,
// the numerator's placeholders, the bar and the denominator's
// placeholders or fixed digits.
func (s *section) fraction(x float64, first bool) Result {
	neg := x < 0 && first
	x = math.Abs(x)
	slash := -1
	for i, t := range s.toks {
		if t.kind == tSlash {
			slash = i
			break
		}
	}
	// The numerator is the run of placeholders right before the bar.
	numFrom := slash
	for numFrom > 0 && s.toks[numFrom-1].kind == tDigit {
		numFrom--
	}
	// The denominator is the run of placeholders or digits after it.
	denTo := slash + 1
	fixedDen := ""
	denPlaces := ""
	rest := ""
scan:
	for ; denTo < len(s.toks); denTo++ {
		t := s.toks[denTo]
		switch {
		case t.kind == tDigit:
			denPlaces += t.text
		case t.kind == tLit && t.text != "" && t.text[0] >= '0' && t.text[0] <= '9' && denPlaces == "":
			n := 0
			for n < len(t.text) && t.text[n] >= '0' && t.text[n] <= '9' {
				n++
			}
			fixedDen += t.text[:n]
			if n < len(t.text) {
				rest = t.text[n:]
				denTo++
				break scan
			}
		default:
			break scan
		}
	}
	if fixedDen != "" {
		fixedDen += strings.Map(func(r rune) rune {
			if r == '0' {
				return r
			}
			return -1
		}, denPlaces)
		denPlaces = ""
	}
	hasInt := false
	for i := 0; i < numFrom; i++ {
		hasInt = hasInt || s.toks[i].kind == tDigit
	}
	ip, fr := 0.0, x
	if hasInt {
		ip = math.Floor(x)
		fr = x - ip
	}
	var num, den int64
	// big holds the digits of a numerator past the integers a float holds
	// exactly, written as the float's: a value of no integer part and no
	// fraction it can show, which an int64 may not hold.
	var big string
	switch {
	case fixedDen != "":
		d, err := strconv.ParseInt(fixedDen, 10, 64)
		if err != nil || d <= 0 {
			d = 1
		}
		den = d
		if n := math.Floor(float64(fr*float64(d)) + 0.5); n < maxExactInteger {
			num = int64(n) // fits int64: under 2^53, checked above
		} else {
			num, big = 1, strconv.FormatFloat(n, 'f', 0, 64)
		}
	case fr >= maxExactInteger:
		num, den, big = 1, 1, strconv.FormatFloat(fr, 'f', 0, 64)
	default:
		maxDen := int64(1)
		for range min(len(denPlaces), maxDenominatorDigits) {
			maxDen *= 10
		}
		num, den = approximate(fr, maxDen-1, s.excel)
	}
	if hasInt && num == den && den > 0 {
		ip++
		num = 0
	}
	if neg && ip == 0 && num == 0 {
		neg = false
	}
	r := Result{Numeric: true}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	ipStr := strconv.FormatFloat(ip, 'f', 0, 64)
	if ip == 0 {
		ipStr = ""
		if num == 0 {
			ipStr = "0"
		}
	}
	if hasInt {
		s.writeInt(&b, &r, ipStr, 0, numFrom, nil, false)
	}
	if hasInt && num == 0 {
		// A whole number leaves the fraction blank.
		width := 0
		for i := numFrom; i < denTo; i++ {
			switch s.toks[i].kind {
			case tDigit, tSlash:
				width++
			case tLit:
				width += len(s.toks[i].text)
			case tDot, tComma, tPercent, tExp, tDate, tAMPM, tAP, tSecFrac, tAt, tFill, tGeneral:
			}
		}
		b.WriteString(strings.Repeat(" ", width))
	} else {
		ns := strconv.FormatInt(num, 10)
		if big != "" {
			ns = big
		}
		var nb strings.Builder
		from := len(r.Blanks)
		s.writeInt(&nb, &r, ns, numFrom, slash, nil, false)
		// The numerator's blanks sit after what b already holds.
		for i := from; i < len(r.Blanks); i++ {
			r.Blanks[i].Start += b.Len()
			r.Blanks[i].End += b.Len()
		}
		b.WriteString(nb.String())
		b.WriteByte('/')
		ds := strconv.FormatInt(den, 10)
		b.WriteString(ds)
		for i := len(ds); i < len(denPlaces); i++ {
			switch denPlaces[i] {
			case '?':
				b.WriteString(figureSpace)
			case '0':
				b.WriteByte('0')
			}
		}
	}
	b.WriteString(rest)
	for i := denTo; i < len(s.toks); i++ {
		s.writeOther(&b, &r, s.toks[i])
	}
	r.Text = b.String()
	return r
}

// maxExactInteger is 2^53, past which a float holds no fraction and not
// every integer: a fraction's numerator from there is the float's digits.
const maxExactInteger = 1 << 53

// approximate returns the fraction closest to x in [0, 1] whose
// denominator is at most maxDen, by the convergents and semiconvergents
// of its continued fraction; under Excel's rules, when excel is set, the
// last convergent within the bound, which Excel shows where a
// semiconvergent lies closer.
//
// # Corpus evidence
//
//   - litho/xlsx: numfmt_builtin shows 0.4567 as "1/2" under "# ?/?",
//     where 4/9, a semiconvergent, lies closer, and as "37/81" under
//     "# ??/??", the last convergent of a denominator under 100;
//     1234.567 as "1234 4/7" and "1234 55/97".
func approximate(x float64, maxDen int64, excel bool) (int64, int64) {
	if maxDen < 1 {
		maxDen = 1
	}
	if x <= 0 {
		return 0, 1
	}
	p0, q0, p1, q1 := int64(0), int64(1), int64(1), int64(0)
	v := x
	bestP, bestQ := int64(math.Floor(x+0.5)), int64(1)
	bestErr := math.Abs(x - float64(bestP))
	for range maxConvergents {
		a := math.Floor(v)
		if a > 1e12 {
			break
		}
		ai := int64(a)
		p2, q2 := ai*p1+p0, ai*q1+q0
		if q2 > maxDen {
			// The largest semiconvergent within the bound.
			k := (maxDen - q0) / q1
			if k > 0 && !excel {
				ps, qs := k*p1+p0, k*q1+q0
				if math.Abs(x-float64(ps)/float64(qs)) < bestErr {
					bestP, bestQ = ps, qs
				}
			}
			break
		}
		if e := math.Abs(x - float64(p2)/float64(q2)); e < bestErr {
			bestP, bestQ, bestErr = p2, q2, e
		}
		p0, q0, p1, q1 = p1, q1, p2, q2
		f := v - a
		if f < 1e-12 {
			break
		}
		v = 1 / f
	}
	return bestP, bestQ
}
