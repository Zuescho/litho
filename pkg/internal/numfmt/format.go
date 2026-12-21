package numfmt

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// Kind is the kind of a [Value].
type Kind uint8

// The value kinds.
const (
	// Number is a number, a date or a time as its serial number.
	Number Kind = iota
	// Text is a string.
	Text
	// Bool is a boolean, Number 0 or 1.
	Bool
	// Error is an error value, its code in Text.
	Error
)

// Value is a cell value to format.
type Value struct {
	// Kind says which field holds the value.
	Kind Kind
	// Number holds a Number, or a Bool as 0 or 1.
	Number float64
	// Text holds a Text, or an Error's code.
	Text string
}

// Result is a formatted value.
type Result struct {
	// Text is what the cell shows, the fill aside. A "?" placeholder with
	// no digit shows U+2007 FIGURE SPACE, as Calc draws it.
	Text string
	// Fill, when not 0, is the character "*x" repeats: the caller inserts
	// as many copies at the byte offset FillAt of Text as fill the cell,
	// as Calc does.
	Fill   rune
	FillAt int
	// Color is the colour the section names, HasColor reporting one.
	Color    css.Color
	HasColor bool
	// Numeric reports a value a number section showed: Calc aligns it
	// right under the general alignment, as it does a number. A text
	// value, or a number in a text-only section, is not numeric.
	Numeric bool
	// Hash reports a value [Format.Fit] replaced by "###".
	Hash bool
	// Blanks are, under [Format.Excel], the spaces of Text a "_x" of the
	// code wrote, which Excel sets as wide as the character x.
	Blanks []Blank
}

// Blank is a run of spaces Text holds for a "_x" of the code: Excel leaves
// a blank as wide as the character Of there (ECMA-376 Part 1, 18.8.31
// numFmts: "_" skips the width of the next character), where Calc writes
// the spaces.
type Blank struct {
	// Start and End are the run's bytes in Text, End exclusive.
	Start, End int
	Of         rune
}

// Measured returns Text with each of its blanks written as the character
// whose width it takes: the text a measure of the cell's width reads.
func (r Result) Measured() string {
	if len(r.Blanks) == 0 {
		return r.Text
	}
	var b strings.Builder
	at := 0
	for _, bl := range r.Blanks {
		if bl.Start < at || bl.End > len(r.Text) || bl.Start > bl.End {
			return r.Text
		}
		b.WriteString(r.Text[at:bl.Start])
		b.WriteRune(bl.Of)
		at = bl.End
	}
	b.WriteString(r.Text[at:])
	return b.String()
}

// writeLit writes the literal t, recording a "_x" blank under Excel's
// rules.
func (r *Result) writeLit(b *strings.Builder, t token, excel bool) {
	if excel && t.blank != 0 {
		r.Blanks = append(r.Blanks, Blank{Start: b.Len(), End: b.Len() + len(t.text), Of: t.blank})
	}
	b.WriteString(t.text)
}

// Format is a parsed number format code. A Format is immutable and safe
// for concurrent use.
type Format struct {
	sections []*section
	// standard reports Calc's standard format, General alone: [Format.Fit]
	// narrows it to a column.
	standard bool
	// excel reports a format that shows values as Excel does
	// ([Format.Excel]).
	excel bool
	// hanging measures a value without its ending spaces and blanks
	// ([Format.HangingBlanks]).
	hanging bool
	// boolean reports a code that writes TRUE and FALSE in quotes, which
	// stands for the boolean format (svl zforscan.cxx,
	// sBooleanEquivalent1 and sBooleanEquivalent2): [Format.WithLocale]
	// writes the locale's words.
	boolean bool
}

// General is the General format.
var General = &Format{sections: []*section{{kind: secGeneral, toks: []token{{kind: tGeneral}}}}, standard: true}

// Parse reads a format code. "" and "General" (in any case) give
// [General]. It returns [ErrSyntax] for a code Calc refuses.
func Parse(code string) (*Format, error) {
	if len(code) > maxCodeBytes {
		return nil, fmt.Errorf("%w: %d bytes, at most %d", ErrSyntax, len(code), maxCodeBytes)
	}
	if code == "" || strings.EqualFold(code, "General") {
		return General, nil
	}
	parts, err := splitSections(code)
	if err != nil {
		return nil, err
	}
	f := &Format{boolean: code == `"TRUE";"TRUE";"FALSE"` || code == `[>0]"TRUE";[<0]"TRUE";"FALSE"`}
	for i, p := range parts {
		p, sys := systemFormat(p)
		parts[i] = p
		s, err := scanSection(p)
		if err != nil {
			return nil, err
		}
		s.system = sys
		f.sections = append(f.sections, s)
	}
	f.defaultConditions()
	// A code of a locale tag alone formats as General.
	if len(f.sections) == 1 && len(f.sections[0].toks) == 0 && !f.sections[0].empty {
		f.sections[0].kind = secGeneral
		f.sections[0].toks = []token{{kind: tGeneral}}
		f.standard = f.sections[0].color == nil && !f.sections[0].explicitCond
	}
	return f, nil
}

// Excel returns f showing values as Excel shows them where Excel and Calc
// differ: a date or time section shows a negative value as a cell filled
// with "#", counts the 1900 date system's days from January 0, 1900 with
// its February 29 (ECMA-376 Part 1, 18.17.4.1), and rounds whole seconds
// to the nearest; a number keeps its decimal point where no decimal
// shows; a value [Format.Fit] cannot fit fills the cell with "#" rather
// than writing "###". f is left unchanged.
//
// # Corpus evidence
//
//   - litho/xlsx: numfmt_builtin prints -1234.567 as a cell of "#" in
//     every date and time format, 0 as 01/00/1900 and 00-Jan-00,
//     1234.567 as 1:36:29 PM (1:36:28.8); cell_values and print_errors
//     fill narrow number cells with "#".
func (f *Format) Excel() *Format {
	if f == nil || f.excel {
		return f
	}
	g := *f
	g.excel = true
	g.sections = make([]*section, len(f.sections))
	for i, s := range f.sections {
		c := *s
		if c.system != 0 {
			code := excelSystemLongDate
			if c.system == sysTime {
				code = excelSystemLongTime
			}
			if ns, err := scanSection(code); err == nil {
				ns.color, ns.op, ns.limit, ns.explicitCond = c.color, c.op, c.limit, c.explicitCond
				ns.system = c.system
				c = *ns
			}
		}
		if !c.empty && len(c.toks) == 0 {
			// A section of a colour or a condition alone shows the number
			// as General. One the code left blank shows nothing.
			//
			// # Corpus evidence
			//
			//   - litho/xlsx numfmt_custom: Excel prints 1234.5, -1234.5
			//     and 0 in [Red][<=100];[Blue][>100] as 1234.5, -1234.5
			//     and 0, and nothing for 0 in 0;-0;;@.
			c.kind = secGeneral
			c.toks = []token{{kind: tGeneral}}
		}
		c.excel = true
		g.sections[i] = &c
	}
	return &g
}

// The system date and time formats Excel for the web prints a section
// tagged [$-F800] or [$-F400] in ([Format.Excel]), whatever else it says,
// in the default locale: the long date and the long time of the invariant
// culture, the day of the month in two digits and the hours of a 24-hour
// clock, where Calc prints the en-US ones ([systemLongDate],
// [systemLongTime]). Another locale's system formats replace them
// ([Format.WithLocale]).
//
// # Corpus evidence
//
//   - poi/xlsx: 49273.xlsx prints "[$-F800]dddd\,\ mmmm\ dd\,\ yyyy" of
//     March 21, 2010 as "Sunday, 21 March 2010".
//   - libreoffice/xlsx: sc/tdf165180_date1904.xlsx prints the same code of
//     March 1, 1904 as "Tuesday, 01 March 1904".
//   - litho/xlsx: numfmt_custom prints "[$-x-systime]h:mm:ss AM/PM" of
//     1234.5 and 0 as "12:00:00" and "00:00:00".
const (
	excelSystemLongDate = "dddd, dd mmmm yyyy"
	excelSystemLongTime = "hh:mm:ss"
)

// HangingBlanks returns f, a format of [Format.Excel], measuring a value
// as Excel does in a cell that wraps its text: the spaces and "_x" blanks
// that end it hang past the cell and take no room ([Format.Fit]), the
// blanks before it count as Calc's spaces. f is left unchanged.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf147955.xlsx ends its values of
//     #,##0.00\ _€ in cells that wrap 1.52 points from the cell's
//     right edge, its inset, leaving no room for the space and the blank
//     of the euro sign.
func (f *Format) HangingBlanks() *Format {
	if f == nil || !f.excel || f.hanging {
		return f
	}
	g := *f
	g.hanging = true
	return &g
}

// ZeroSection reports a format that writes zero by a section of its own:
// a third section of a code whose sections state no condition (ECMA-376
// Part 1, 18.8.31: positive;negative;zero;text).
func (f *Format) ZeroSection() bool {
	if len(f.sections) < 3 {
		return false
	}
	for _, s := range f.sections[:3] {
		if s.explicitCond {
			return false
		}
	}
	return true
}

// SignedDates returns f, a format of [Format.Excel], writing a negative
// date or time as Excel does in a book of the 1904 date system (ECMA-376
// Part 1, 18.2.28 date1904): a minus sign before the value of its
// magnitude, where the 1900 system fills the cell with "#". f is left
// unchanged.
//
// # Corpus evidence
//
//   - litho/xlsx: dates_1904, a book of the 1904 system, prints -1 in
//     yyyy-mm-dd hh:mm as -1904-01-02 00:00 and -0.25 in [h]:mm as -6:00.
func (f *Format) SignedDates() *Format {
	if f == nil || !f.excel {
		return f
	}
	g := *f
	g.sections = make([]*section, len(f.sections))
	for i, s := range f.sections {
		c := *s
		c.signed = true
		g.sections[i] = &c
	}
	return &g
}

// defaultConditions gives the sections the conditions LibreOffice
// implies (svl/source/numbers/zformat.cxx, the SvNumberformat
// constructor): the first section > 0 and the second < 0 when a later
// one follows, the first >= 0 when two sections without conditions are
// all; a missing third section after two with conditions is General.
func (f *Format) defaultConditions() {
	n := f.numberSections()
	if n >= 2 && f.sections[0].op == opNone {
		f.sections[0].op = opGT
	}
	if n >= 3 && f.sections[1].op == opNone {
		f.sections[1].op = opLT
	}
	if n == 2 && f.sections[1].op != opNone {
		f.sections = append(f.sections[:2], append([]*section{{kind: secGeneral, toks: []token{{kind: tGeneral}}}}, f.sections[2:]...)...)
	}
	if n == 2 && f.sections[0].op == opGT && f.sections[0].limit == 0 && f.sections[1].op == opNone {
		f.sections[0].op = opGE
	}
}

// numberSections returns how many sections format numbers: all but a
// fourth, and but a last text section after the first.
func (f *Format) numberSections() int {
	n := len(f.sections)
	if n == 4 {
		return 3
	}
	if n > 1 && f.sections[n-1].kind == secText {
		return n - 1
	}
	return n
}

// check evaluates a section condition, -1 for none.
func check(v float64, op condOp, limit float64) int {
	b := false
	switch op {
	case opNone:
		return -1
	case opEQ:
		b = v == limit
	case opNE:
		b = v != limit
	case opLT:
		b = v < limit
	case opLE:
		b = v <= limit
	case opGT:
		b = v > limit
	case opGE:
		b = v >= limit
	}
	if b {
		return 1
	}
	return 0
}

// pick returns the index of the section that formats the number v
// (GetSubformatIndex).
func (f *Format) pick(v float64) int {
	n := f.numberSections()
	if c := check(v, f.sections[0].op, f.sections[0].limit); c != 0 || n == 1 {
		return 0
	}
	if c := check(v, f.sections[1].op, f.sections[1].limit); c != 0 || n == 2 {
		return 1
	}
	return 2
}

// The en-US system date and time formats a section tagged [$-F800] or
// [$-F400] stands for in Calc, whatever else it says (ECMA-376 Part 1,
// 18.8.31; LibreOffice's SvNumberFormatter maps the tags to
// NF_DATE_SYSTEM_LONG, "NNNNMMMM D, YYYY", and NF_TIME_HHMMSSAMPM).
// Excel's are [excelSystemLongDate] and [excelSystemLongTime].
const (
	systemLongDate = "dddd, mmmm d, yyyy"
	systemLongTime = "h:mm:ss AM/PM"
)

// systemFormat returns the section p, or the system format its tag names
// when it holds more than the tag, and which, sysDate or sysTime; a tag
// alone formats as General.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/tdf165180_date1904.xlsx holds "[$-F800]dddd\,\
//     mmmm\ dd\,\ yyyy", which Calc's mapping prints "Tuesday, March 1,
//     1904", the day unpadded, and Excel otherwise ([excelSystemLongDate]);
//     the tag alone prints 45000 as 45000 (TestApply_Calc).
func systemFormat(p string) (string, byte) {
	u := strings.ToUpper(p)
	if strings.HasPrefix(u, "[") && strings.Index(u, "]") == len(u)-1 {
		return p, 0
	}
	switch {
	case strings.Contains(u, "[$-F800]"), strings.Contains(u, "X-SYSDATE]"):
		return systemLongDate, sysDate
	case strings.Contains(u, "[$-F400]"), strings.Contains(u, "X-SYSTIME]"):
		return systemLongTime, sysTime
	}
	return p, 0
}

// The system formats a section can stand for.
const (
	sysDate = 'D'
	sysTime = 'T'
)

// realNegative reports whether the section i formats negative numbers
// without their sign (IsFirstSubformatRealNegative,
// IsSecondSubformatRealNegative).
func (f *Format) realNegative(i int) bool {
	s0, s1 := f.sections[0], (*section)(nil)
	if len(f.sections) > 1 {
		s1 = f.sections[1]
	}
	op2, l2 := opNone, 0.0
	if s1 != nil {
		op2, l2 = s1.op, s1.limit
	}
	if s0.limit != 0 || l2 != 0 {
		return false
	}
	switch i {
	case 0:
		return (s0.op == opLT && (op2 == opGT || op2 == opEQ || op2 == opGE || op2 == opNone)) ||
			(s0.op == opLE && (op2 == opNone || op2 == opGT))
	case 1:
		return (s0.op == opGE && op2 == opNone) || (s0.op == opGT && op2 == opLT) || (s0.op == opNone && op2 == opNone)
	}
	return false
}

// textSection returns the section that formats text, nil for none: the
// fourth, or a last text section.
func (f *Format) textSection() *section {
	n := len(f.sections)
	if n == 4 {
		return f.sections[3]
	}
	if s := f.sections[n-1]; s.kind == secText {
		return s
	}
	return nil
}

// Apply formats v.
func (f *Format) Apply(v Value) Result {
	switch v.Kind {
	case Text:
		s := f.textSection()
		if s == nil {
			return Result{Text: v.Text}
		}
		return s.text(v.Text)
	case Error:
		return Result{Text: v.Text}
	case Bool:
		// Excel prints a boolean as TRUE or FALSE whatever its format
		// (ECMA-376 Part 1, 18.18.11 ST_CellType b); Calc formats it as
		// the number 0 or 1 unless the format is General.
		if f.standard || f.excel || (len(f.sections) == 1 && f.sections[0].kind == secGeneral) {
			t := "FALSE"
			if v.Number != 0 {
				t = "TRUE"
			}
			if loc := f.sections[0].loc; loc != nil {
				// Calc writes the locale's word in upper case.
				t = strings.ToUpper(loc.falseWord)
				if v.Number != 0 {
					t = strings.ToUpper(loc.trueWord)
				}
			}
			r := Result{Text: t}
			if c := f.sections[0].color; c != nil {
				r.Color, r.HasColor = *c, true
			}
			return r
		}
	case Number:
	}
	x := v.Number
	if !numeric.Finite(x) {
		return Result{Text: "#NUM!"}
	}
	i := f.pick(x)
	s := f.sections[i]
	if x < 0 && f.realNegative(i) {
		x = -x
	}
	r := s.number(x, i == 0)
	if s.excel {
		r.nativeDigits(s.native)
	} else if s.natnum != 0 && s.loc != nil {
		r.nativeDigits(calcNatNumZero(s.natnum, s.loc.lcid))
	}
	if s.color != nil {
		r.Color, r.HasColor = *s.color, true
	}
	return r
}

// text formats the text t by the text section s.
func (s *section) text(t string) Result {
	var b strings.Builder
	r := Result{}
	for _, tk := range s.toks {
		switch tk.kind {
		case tAt, tGeneral:
			b.WriteString(t)
		case tFill:
			r.setFill(tk, b.Len())
		case tLit:
			r.writeLit(&b, tk, s.excel)
		case tPercent:
			b.WriteByte('%')
		case tDigit, tDot, tComma, tExp, tSlash, tDate, tAMPM, tAP, tSecFrac:
		}
	}
	r.Text = b.String()
	if s.color != nil {
		r.Color, r.HasColor = *s.color, true
	}
	return r
}

// setFill records the first fill of a section.
func (r *Result) setFill(tk token, at int) {
	if r.Fill != 0 {
		return
	}
	if c, size := utf8.DecodeRuneInString(tk.text); size > 0 {
		r.Fill, r.FillAt = c, at
	}
}

// number formats the number x by s; first reports the first section, the
// only one that writes a negative number's sign (ImpGetNumberOutput).
func (s *section) number(x float64, first bool) Result {
	if s.empty {
		return Result{Numeric: true}
	}
	switch s.kind {
	case secGeneral:
		return s.general(x, first)
	case secNumber:
		return s.fixed(x, first)
	case secFraction:
		return s.fraction(x, first)
	case secDate:
		return s.date(x, first)
	case secText:
		// A number in a text section shows in the standard format, with
		// the decimal separator of the section's locale, without the
		// section's literals and fill.
		//
		// # Corpus evidence
		//
		//   - litho/xlsx numfmt_custom: Excel prints 1234.5, -1234.5 and 0
		//     in "@*." and in "Value: "@ as 1234.5, -1234.5 and 0, at the
		//     cell's left, and the text "text" as "text...." and
		//     "Value: text".
		//   - probe, ods: LibreOffice prints 1234.5 in the text styles
		//     "Value: "@ and @ with a fill of "." as 1234.5 at the cell's
		//     left.
		g := generalString(x)
		if s.loc != nil {
			g = strings.Replace(g, ".", s.loc.decimal, 1)
		}
		return Result{Text: g}
	case secLiteral:
	}
	r := s.text("")
	if s.excel && first && x < 0 {
		// Excel writes the sign of a negative number the first section
		// shows before its literals.
		//
		// # Corpus evidence
		//
		//   - litho/xlsx numfmt_custom: Excel prints -1234.5 in
		//     [<0.5]"low";[>100]"high";0.00 as -low.
		r.Text = "-" + r.Text
		r.FillAt += len("-")
	}
	r.Numeric = true
	return r
}

// general formats x as the General keyword, with the section's literals,
// x scaled by 100 for each percent sign.
//
// # Corpus evidence
//
//   - probe, ods: 0.125 in a percentage style of no decimal places, read
//     as General%, prints 12.5% in LibreOffice 26.8.2.2 under 37 system
//     locales.
func (s *section) general(x float64, first bool) Result {
	neg := x < 0
	if neg {
		x = -x
	}
	percents := 0
	for _, t := range s.toks {
		if t.kind == tPercent && percents < maxPercentSigns {
			x *= 100
			percents++
		}
	}
	var g string
	if s.excel {
		g = s.dbnumGeneral(excelNarrow(x, excelGeneralChars))
	} else {
		g = generalString(x)
	}
	if s.loc != nil {
		g = strings.Replace(g, ".", s.loc.decimal, 1)
	}
	if neg && first {
		g = "-" + g
	}
	r := s.text(g)
	r.Numeric = true
	return r
}

// generalString returns x in Calc's standard format at unlimited
// precision (SvNumberformat::GetOutputString, the UNLIMITED_PRECISION
// branch): fixed point for magnitudes in [1e-4, 1e15), scientific beyond,
// at most 15 significant digits, an integer below 2^53 whole.
func generalString(x float64) string {
	if x == 0 {
		return "0"
	}
	if x > -1 && x < 1 {
		fix := x < -expLowerBound || expLowerBound < x
		if !fix {
			// LibreOffice writes small values in fixed point down to
			// 1e-9 when they have few significant digits.
			e := int(math.Ceil(-detmath.Log10(math.Abs(x))))
			if e <= 9 && approxEqual(roundTo(x, 16), roundTo(x, e+16)) {
				fix = true
			}
		}
		if fix {
			return formatFloat(x, fmtF, maxDecimals, true)
		}
		return formatFloat(x, fmtE2, maxDecimals, true)
	}
	return formatFloat(x, fmtAuto, maxDecimals, true)
}

// expLowerBound is the magnitude below which Calc prefers scientific
// notation (zformat.cxx, EXP_LOWER_BOUND).
const expLowerBound = 1e-4

// roundTo rounds x half away from zero at dec decimals, through its
// shortest decimal representation.
func roundTo(x float64, dec int) float64 {
	if x == 0 || !numeric.Finite(x) {
		return x
	}
	if dec >= 0 && (math.Abs(x) >= 0x1p52 || x == math.Trunc(x)) {
		return x
	}
	p := detmath.Pow(10, float64(dec))
	if math.IsInf(p, 0) || p == 0 {
		return x
	}
	return math.Copysign(math.Floor(float64(math.Abs(x)*p)+0.5)/p, x)
}

// approxEqual reports a and b equal to about 15 significant digits
// (rtl::math::approxEqual).
func approxEqual(a, b float64) bool {
	if a == b {
		return true
	}
	if a == 0 || b == 0 {
		return false
	}
	d := math.Abs(a - b)
	return d < math.Abs(a)*(1.0/(1<<48)) && d < math.Abs(b)*(1.0/(1<<48))
}
