package numfmt

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// TestApply_Calc locks the strings Calc shows for each code and value.
//
// # Corpus evidence
//
//   - probe, xlsx: a workbook of these codes and values (one row each, a column
//     60 characters wide), converted by Gotenberg 9.0.0's LibreOffice
//     route (LibreOffice 26.8.2.2) and read with litho text; the strings
//     below are the PDF's, U+2007 where Calc draws a figure space.
//   - libreoffice/ods: sc/tdf102370_ExponentWithoutSign.ods, 42 in a scientific
//     format without a forced exponent sign, prints "4.20E1".
//   - libreoffice/ods: sc/tdf129410.ods, 0.03 in an engineering format
//     without decimals, prints "30E-03".
//   - libreoffice/ods: sc/tdf136551.ods, 43661 under a condition on
//     1.79769313486232E+308, past the largest double, prints "15/7/19".
func TestApply_Calc(t *testing.T) {
	num := func(v float64) Value { return Value{Kind: Number, Number: v} }
	txt := func(s string) Value { return Value{Kind: Text, Text: s} }
	tests := []struct {
		code string
		v    Value
		want string
	}{
		{"General", num(1234.5678), "1234.5678"},
		{"hh:mm:ss", num(0.141666666662789), "03:23:59"},
		{"[hh]:mm:ss", num(0.141666666662789), "03:23:59"},
		{"hh:mm", num(0.474999999996124), "11:23"},
		{"hh:mm", num(43573.474999999996124), "11:24"},
		{"[hh]:mm", num(0.474999999996124), "11:24"},
		{"MM/DD/YY HH:MM AM/PM", num(45252.68402777772), "11/22/23 04:25 PM"},
		{"MM/DD/YY HH:MM AM/PM", num(45252.68749999994), "11/22/23 04:29 PM"},
		{`[$-F800]dddd\,\ mmmm\ dd\,\ yyyy`, num(1522), "Tuesday, March 1, 1904"},
		{"[$-F400]h:mm:ss\\ AM/PM", num(0.5625), "1:30:00 PM"},
		{"[$-en-US-x-sysdate]dddd", num(1522), "Tuesday, March 1, 1904"},
		{"General", num(0.1), "0.1"},
		{"General", num(1e20), "1E+020"},
		{"General", num(123456789012), "123456789012"},
		{"General", num(-0.000012345), "-0.000012345"},
		{"General", num(1.0 / 3), "0.333333333333333"},
		{"General", num(12345678901234567), "1.23456789012346E+016"},
		{"General", num(0.000001), "0.000001"},
		{"General", num(1e-10), "1E-10"},
		{"General", num(99999999999), "99999999999"},
		{"General", num(999999999999999), "999999999999999"},
		{"General", num(1234567890123456), "1234567890123456"},
		{"General", num(-1e100), "-1E+100"},
		{"General", num(0.1 + 0.2), "0.3"},
		{"General", num(123456789.123456789), "123456789.123457"},
		{"General", num(9007199254740992), "9.00719925474099E+015"},
		{"General", num(1e15 + 0.5), "1E+015"},
		{"General", num(1.5e-7), "0.00000015"},
		{"General", num(2.0 / 3), "0.666666666666667"},
		{"0", num(1234.5), "1235"},
		{"0.00", num(-3.14159), "-3.14"},
		{"#,##0", num(1234567.891), "1,234,568"},
		{"#,##0.00", num(-1234.5), "-1,234.50"},
		{"0%", num(0.256), "26%"},
		{"0.0%", num(-0.0123), "-1.2%"},
		{"0.00E+00", num(12345.678), "1.23E+04"},
		{"##0.0E+0", num(12345.678), "12.3E+3"},
		{"0E+00", num(0.03), "3E-02"},
		{"##0E+00", num(0.03), "30E-03"},
		{"##0E+00", num(1234), "1E+03"},
		{"0.00E-00", num(0.00012), "1.20E-04"},
		{"0.00E0", num(42), "4.20E1"},
		{"0.00E0", num(0.042), "4.20E-2"},
		{"# ?/?", num(3.25), "3 1/4"},
		{"# ??/??", num(1.3333), "1  1/3 "},
		{"0/8", num(0.4), "3/8"},
		{"# #/16", num(5.3), "5 5/16"},
		{"?/?", num(0.75), "3/4"},
		{"?/?", num(1e20), "100000000000000000000/1"},
		{"?/100", num(1e20), "10000000000000000000000/100"},
		{`# ?/16" in"`, num(2.5), "2 8/16 in"},
		{"# ?/?", num(4), "4    "},
		{"#,##0,", num(1234567), "1,235"},
		{"0.0,,", num(1234567), "1.2"},
		{`"$"#,##0.00;[Red]-"$"#,##0.00`, num(-42.5), "-$42.50"},
		{`[$€-407] #,##0.00`, num(1234.5), "€ 1,234.50"},
		{`#,##0.00 [$€-407]`, num(1234.5), "1,234.50 €"},
		{`[>=100][Red]0;[Blue]0`, num(150), "150"},
		{`[>=100][Red]0;[Blue]0`, num(50), "50"},
		{`[<=1.79769313486232E+308]d/m/yy;@`, num(43661), "15/7/19"},
		{`[<=1.79769313486232E+308]d/m/yy;@`, txt("abc"), "abc"},
		{`0;-0;"zero";"text:"@`, num(0), "zero"},
		{`0;-0;"zero";"text:"@`, txt("abc"), "text:abc"},
		{`0;(0)`, num(-5), "(5)"},
		{`_(* #,##0_);_(* (#,##0);_(* "-"_);_(@_)`, num(1234), " 1,234 "},
		{`_(* #,##0_);_(* (#,##0);_(* "-"_);_(@_)`, num(0), " - "},
		{`_(* #,##0_);_(* (#,##0);_(* "-"_);_(@_)`, num(-1234), " (1,234)"},
		{`0.00\ "kg"`, num(2.5), "2.50 kg"},
		{`\#0`, num(7), "#7"},
		{"00000", num(42), "00042"},
		{"000-00-0000", num(123456789), "123-45-6789"},
		{"#.##", num(3), "3"},
		{"#.##", num(0.5), ".5"},
		{"0.#", num(3), "3"},
		{"??.??", num(3.5), " 3.5 "},
		{"?0.0?", num(1.25), " 1.25"},
		{"yyyy-mm-dd", num(45000.75), "2023-03-15"},
		{"d/m/yy", num(45000), "15/3/23"},
		{"dddd, mmmm d, yyyy", num(45000), "Wednesday, March 15, 2023"},
		{"ddd mmm dd", num(45000), "Wed Mar 15"},
		{"mmmmm", num(45000), "M"},
		{"hh:mm:ss", num(0.5432), "13:02:12"},
		{"h:mm AM/PM", num(0.75), "6:00 PM"},
		{"h:mm A/P", num(0.25), "6:00 a"},
		{"[h]:mm:ss", num(1.5), "36:00:00"},
		{"[mm]:ss", num(0.05), "72:00"},
		{"[ss]", num(0.01), "864"},
		{"mm:ss.000", num(0.0123456), "17:46.660"},
		{"m/d/yyyy h:mm", num(45000.5), "3/15/2023 12:00"},
		{"yy m", num(45000), "23 3"},
		{"h m", num(0.3), "7 12"},
		{"yyyy-mm-dd hh:mm", num(1), "1899-12-31 00:00"},
		{"d-mmm-yy", num(60), "28-Feb-00"},
		{"d-mmm-yy", num(61), "1-Mar-00"},
		{"d-mmm-yy", num(1), "31-Dec-99"},
		{"d-mmm-yy", num(0), "30-Dec-99"},
		{"@", num(12.5), "12.5"},
		{`"Value: "@`, num(1234.5), "1234.5"},
		{`"Value: "@`, txt("text"), "Value: text"},
		{"@*.", num(-1234.5), "-1234.5"},
		{`"x"@"y"`, txt("mid"), "xmidy"},
		{"General", Value{Kind: Bool, Number: 1}, "TRUE"},
		{"General", Value{Kind: Bool}, "FALSE"},
		{"0.00", Value{Kind: Bool, Number: 1}, "1.00"},
		{"General", Value{Kind: Error, Text: "#DIV/0!"}, "#DIV/0!"},
		{"[Color 10]0", num(5), "5"},
		{"[Green]0.0", num(2), "2.0"},
		{"0.0_);(0.0)", num(3), "3.0 "},
		{"[$-409]mmmm", num(45000), "March"},
		{"[$-F800]", num(45000), "45000"},
		{"[$-F400]", num(0.5), "0.5"},
		{`0 "items"`, num(1), "1 items"},
		{"#,##0.00;-#,##0.00;-", num(0), "-"},
		{"0.0", num(0.05), "0.1"},
		{"0.0", num(0.15), "0.2"},
		{"0.0", num(0.25), "0.3"},
		{"0.0", num(-0.05), "-0.1"},
		{"0", num(2.5), "3"},
		{"0", num(-2.5), "-3"},
		{"0", num(-0.4), "0"},
	}
	for _, tt := range tests {
		f, err := Parse(tt.code)
		if err != nil {
			t.Errorf("Parse(%q): %v", tt.code, err)
			continue
		}
		if got := f.Apply(tt.v).Text; got != tt.want {
			t.Errorf("Parse(%q).Apply(%+v) = %q, want %q", tt.code, tt.v, got, tt.want)
		}
	}
}

// TestFit_General locks how Calc narrows a General number to its column
// and when it shows "###", with Liberation Sans 10 point widths: digits
// 5.56, point 2.78, minus 3.33, E 6.67 and plus 5.84 points.
//
// # Corpus evidence
//
//   - probe, ods: a flat ODS of these values in columns 20, 30, 40, 50 and 60
//     points wide, Liberation Sans 10, converted by Gotenberg 9.0.0; a
//     cell's text is its width less one point of padding a side.
//   - probe, ods: the same values in columns 36 to 43.5 points wide by half
//     points: 1234.5678 shows 1234.57 from 38.5 points and 1.5e-7 shows
//     1.5E-07 from 40, as the widths here give; Calc rounds a column to
//     its device's pixels, so a column within a pixel of a threshold may
//     fall either side.
func TestFit_General(t *testing.T) {
	w := map[rune]float64{'.': 2.78, '-': 3.33, 'E': 6.67, '+': 5.84}
	measure := func(s string) float64 {
		sum := 0.0
		for _, c := range s {
			if v, ok := w[c]; ok {
				sum += v
			} else {
				sum += 5.56
			}
		}
		return sum
	}
	tests := []struct {
		v     float64
		width float64
		want  string
	}{
		{123456789, 18, "###"},
		{123456789, 28, "###"},
		{123456789, 38, "1E+08"},
		{123456789, 48, "1.23E+08"},
		{123456789, 58, "123456789"},
		{1234.5678, 18, "###"},
		{1234.5678, 28, "1235"},
		{1234.5678, 38, "1234.57"},
		{0.000123456, 18, "0"},
		{0.000123456, 38, "0.00012"},
		{0.000123456, 48, "0.0001235"},
		{0.000123456, 58, "0.00012346"},
		{-98765.4321, 38, "-98765"},
		{-98765.4321, 48, "-98765.43"},
		{1e20, 28, "###"},
		{1e20, 38, "1E+020"},
		{1.5e20, 38, "2E+20"},
		{9007199254740992, 38, "9E+15"},
		{9007199254740992, 48, "9.01E+15"},
		{9007199254740992, 58, "9.0072E+15"},
		{9007199254740992, 78, "9.00719925E+15"},
		{1e-5, 28, "1E-05"},
		{1.5e-7, 48, "1.5E-07"},
		{1.5e-7, 36, "2E-07"},
		{1.5e-7, 38, "1.5E-07"},
		{1234.5678, 36.5, "1234.57"},
		{1234.5678, 35.5, "1234.6"},
		{2.0 / 3, 18, "0.7"},
		{2.0 / 3, 28, "0.667"},
		{2.0 / 3, 38, "0.66667"},
		{12345, 18, "###"},
		{100, 18, "100"},
	}
	for _, tt := range tests {
		got := General.Fit(Value{Kind: Number, Number: tt.v}, tt.width, measure).Text
		if got != tt.want {
			t.Errorf("Fit(%v, %v) = %q, want %q", tt.v, tt.width, got, tt.want)
		}
	}
}

// TestFit_ExcelGeneral checks that under Excel's rules a General number
// is narrowed to as many characters as digits fit, a point or an exponent
// counted as a digit and a minus sign at its own width.
func TestFit_ExcelGeneral(t *testing.T) {
	w := map[rune]float64{'.': 2.78, '-': 3.33, 'E': 6.67, '+': 5.84}
	measure := func(s string) float64 {
		sum := 0.0
		for _, c := range s {
			if v, ok := w[c]; ok {
				sum += v
			} else {
				sum += 5.56
			}
		}
		return sum
	}
	tests := []struct {
		v     float64
		width float64
		want  string
	}{
		{1161014163, 45, "1.16E+09"},
		{123456789, 48, "1.23E+08"},
		{1234.5678, 38, "1234.6"},
		{-98765.4321, 48, "-98765.43"},
		{-1234567.891, 44, "-1234568"},
		{12345678901, 44, "1.2E+10"},
		{0.000123456789, 44, "0.00012"},
		{0.00001, 44, "0.00001"},
		// Below 1, fixed point while it keeps as many digits as
		// scientific notation in the characters that fit.
		{0.00001234, 44, "1.2E-05"},
		{0.000015, 44, "1.5E-05"},
		{0.00000999999, 44, "1E-05"},
		{0.000001, 44, "1E-06"},
		{0.0001, 44, "0.0001"},
		{-0.0000123456, 44, "-1.2E-05"},
		// The sign's room comes first.
		{2.684713, 46, "2.684713"},
		{-6.105228, 46, "-6.10523"},
		// Excel fills a cell it cannot fit with "#" (Result.Fill).
		{123456789, 28, ""},
	}
	for _, tt := range tests {
		got := General.Excel().Fit(Value{Kind: Number, Number: tt.v}, tt.width, measure).Text
		if got != tt.want {
			t.Errorf("Fit(%v, %v) = %q, want %q", tt.v, tt.width, got, tt.want)
		}
	}
}

// TestApply_ExcelGeneral checks that Excel's General format shows a
// number in at most 11 characters, a minus sign aside, a magnitude below
// 1 in fixed point while that keeps as many of its digits as scientific
// notation does.
func TestApply_ExcelGeneral(t *testing.T) {
	tests := []struct {
		v    float64
		want string
	}{
		{0, "0"},
		{1, "1"},
		{12345678901, "12345678901"},
		{-12345678901, "-12345678901"},
		{123456789012, "1.23457E+11"},
		{123456789012345, "1.23457E+14"},
		{1e15, "1E+15"},
		{1e16, "1E+16"},
		{1e308, "1E+308"},
		{100000000000, "1E+11"},
		{99999999999.5, "1E+11"},
		{0.000123456789, "0.000123457"},
		{0.00001, "0.00001"},
		{0.0000012345, "1.2345E-06"},
		{0.00001234, "0.00001234"},
		{0.000001, "0.000001"},
		{0.0000015, "0.0000015"},
		{0.000015, "0.000015"},
		{1e-9, "0.000000001"},
		{1.5e-9, "1.5E-09"},
		{1e-10, "1E-10"},
		{1.23456789e-7, "1.23457E-07"},
		{-0.0000123456, "-1.23456E-05"},
		{0.00000999999, "9.99999E-06"},
		{2.2250738585072014e-308, "2.2251E-308"},
		{-1234567.891, "-1234567.891"},
		{0.30000000000000004, "0.3"},
		{1.0 / 3, "0.333333333"},
		{-2.0 / 3, "-0.666666667"},
	}
	for _, tt := range tests {
		if got := General.Excel().Apply(Value{Kind: Number, Number: tt.v}).Text; got != tt.want {
			t.Errorf("Apply(%v) = %q, want %q", tt.v, got, tt.want)
		}
	}
	// Calc's standard format keeps 15 digits.
	if got := General.Apply(Value{Kind: Number, Number: 123456789012345}).Text; got != "123456789012345" {
		t.Errorf("Calc's General = %q", got)
	}
}

func TestFormat_WithLocale(t *testing.T) {
	tests := []struct {
		lang, code string
		v          float64
		want       string
	}{
		{"de-DE", "#,##0.00", 1234567.5, "1.234.567,50"},
		{"fr-FR", "#,##0.00", 1234567.5, "1 234 567,50"},
		{"pt-PT", "#,##0.00", 1234.5, "1 234,50"},
		{"pt-BR", "#,##0.00", 1234.5, "1.234,50"},
		{"de-CH", "#,##0.00", 1234.5, "1'234.50"},
		{"en-US", "#,##0.00", 1234.5, "1,234.50"},
		{"es_ES", "0.00%", 0.2143, "21,43%"},
		{"hu", "General", 2.5, "2,5"},
		{"", "0.0", 2.5, "2.5"},
	}
	for _, tt := range tests {
		f, err := Parse(tt.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.WithLocale(LocaleOf(tt.lang)).Apply(Value{Kind: Number, Number: tt.v}).Text; got != tt.want {
			t.Errorf("%s %s: %q, want %q", tt.lang, tt.code, got, tt.want)
		}
	}
	if General.WithLocale("") != General || General.WithLocale(models.LocaleEnUS) != General {
		t.Error("the en-US locale copies the format")
	}
}

func TestParse_LocaleTag(t *testing.T) {
	tests := []struct {
		code string
		want string
	}{
		{"[$-407]#,##0.00", "1.234,50"},
		{"[$-40C]#,##0.00", "1 234,50"},
		{"[$€-407]#,##0.00", "€1,234.50"},
		{"[$-409]#,##0.00", "1,234.50"},
		{"[$-x]0.0", "1234.5"},
	}
	for _, tt := range tests {
		f, err := Parse(tt.code)
		if err != nil {
			t.Fatalf("%s: %v", tt.code, err)
		}
		if got := f.Apply(Value{Kind: Number, Number: 1234.5}).Text; got != tt.want {
			t.Errorf("%s: %q, want %q", tt.code, got, tt.want)
		}
	}
	if id, ok := LCIDOf("hu-HU"); !ok || id != 0x40E {
		t.Errorf("LCIDOf(hu-HU) = %x %v", id, ok)
	}
	if id, ok := LCIDOf("de"); !ok || localeOfLCID(id).tag != LocaleOf("de") {
		t.Errorf("LCIDOf(de) = %x %v", id, ok)
	}
	if _, ok := LCIDOf("en-US"); ok {
		t.Error("an en-US tag")
	}
}

// TestLCIDOf_RoundTrips checks that the identifier a tag is written with
// names that tag back, and that both identifiers of es-ES (0x40A,
// traditional sort, and 0xC0A, modern sort) name es-ES.
func TestLCIDOf_RoundTrips(t *testing.T) {
	id, ok := LCIDOf("es-ES")
	if !ok || localeOfLCID(id) == nil || localeOfLCID(id).tag != models.LocaleEsES {
		t.Fatalf("LCIDOf(es-ES) = %x %v", id, ok)
	}
	for _, id := range []uint64{0x40A, 0xC0A} {
		if d := localeOfLCID(id); d == nil || d.tag != models.LocaleEsES {
			t.Errorf("localeOfLCID(%x) = %v", id, d)
		}
	}
}

// TestFormat_Excel locks the values Excel shows apart from Calc: negative
// dates and times fill the cell with "#", the 1900 date system's day 0
// and February 29, whole seconds rounded, a decimal point kept where no
// decimal shows, and a value too wide filling the cell with "#".
func TestFormat_Excel(t *testing.T) {
	for _, tc := range []struct {
		code string
		v    float64
		calc string
		want string
	}{
		{"mm/dd/yyyy", 0, "12/30/1899", "01/00/1900"},
		{"mm/dd/yyyy", 60, "02/28/1900", "02/29/1900"},
		{"mm/dd/yyyy", 61, "03/01/1900", "03/01/1900"},
		{"ddd mm/dd/yyyy", 1, "Sun 12/31/1899", "Sun 01/01/1900"},
		{"h:mm:ss", 1234.567, "13:36:28", "13:36:29"},
		{"mm/dd/yyyy", -1, "", ""},
		{"#0.#", 1000, "1000", "1000."},
		{"#0.#", 0, "0", "0."},
		{"#0.#", 2.5, "2.5", "2.5"},
		{"#.##", 3, "3", "3."},
		// Excel shows the last convergent, Calc the closest fraction.
		{"# ?/?", 0.4567, " 4/9", " 1/2"},
		{"# ??/??", 0.4567, " 37/81", " 37/81"},
		{"# ??/??", 1234.567, "1234 55/97", "1234 55/97"},
		// The system long date and time ([excelSystemLongDate]).
		{`[$-F800]dddd\,\ mmmm\ dd\,\ yyyy`, 40258, "Sunday, March 21, 2010", "Sunday, 21 March 2010"},
		{"[$-x-sysdate]dddd, mmmm dd, yyyy", 40258, "Sunday, March 21, 2010", "Sunday, 21 March 2010"},
		{"[$-F400]h:mm:ss AM/PM", 1234.5, "12:00:00 PM", "12:00:00"},
		{"[$-x-systime]h:mm:ss AM/PM", 0.25, "6:00:00 AM", "06:00:00"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		r := f.Excel().Apply(Value{Kind: Number, Number: tc.v})
		if r.Text != tc.want {
			t.Errorf("%s of %v: %q, want %q", tc.code, tc.v, r.Text, tc.want)
		}
		if tc.v < 0 && (r.Fill != '#' || !r.Hash) {
			t.Errorf("%s of %v: fill %q, want a cell of #", tc.code, tc.v, r.Fill)
		}
		if tc.calc != "" && tc.v != 1 {
			if c := f.Apply(Value{Kind: Number, Number: tc.v}); c.Text != tc.calc {
				t.Errorf("%s of %v by Calc: %q, want %q", tc.code, tc.v, c.Text, tc.calc)
			}
		}
	}
	r := General.Excel().Fit(Value{Kind: Number, Number: 1e300}, 1, func(s string) float64 { return float64(len(s)) * 5 })
	if r.Text != "" || r.Fill != '#' || !r.Hash {
		t.Errorf("a value too wide: %+v, want a cell of #", r)
	}
	if General.Excel() == General || General.excel {
		t.Error("Excel changed General")
	}
}

// TestApply_ExcelBooleans locks a boolean under Excel's rules: TRUE or
// FALSE whatever its format, where Calc formats the number.
//
// # Corpus evidence
//
//   - libreoffice/xlsx: sc/ceiling-floor.xlsx prints TRUE for booleans
//     under the format 0; sc/tdf122191.xlsx prints TRUE under
//     "IGAZ";"IGAZ";"HAMIS".
func TestApply_ExcelBooleans(t *testing.T) {
	for _, tc := range []struct {
		code string
		v    float64
		want string
	}{{"0", 1, "TRUE"}, {"0.00", 0, "FALSE"}, {`"IGAZ";"IGAZ";"HAMIS"`, 1, "TRUE"}} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Bool, Number: tc.v}).Text; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.code, got, tc.want)
		}
		if got := f.Apply(Value{Kind: Bool, Number: tc.v}).Text; got == tc.want {
			t.Errorf("%s under Calc's rules: %q", tc.code, got)
		}
	}
}

// TestApply_ClockSeconds checks that a date and time shows the second its
// serial number stands for when the binary error of the serial falls
// just short of it, as tools::Time::GetClock reads it, and that a time
// short of the next second by more than that error keeps its second.
//
// # Corpus evidence
//
//   - probe, ods: 2025-12-09T13:30:45, stored as the serial
//     46000.56302083333, prints 09.12.2025 13:30:45 in DD.MM.YYYY
//     HH:MM:SS in LibreOffice 26.8.2.2 of the pinned image.
func TestApply_ClockSeconds(t *testing.T) {
	for _, tt := range []struct {
		code string
		v    float64
		want string
	}{
		{"dd.mm.yyyy hh:mm:ss", 46000.56302083333, "09.12.2025 13:30:45"},
		{"hh:mm:ss", 0.56302083333333, "13:30:45"},
		{"hh:mm:ss", 0.5630208, "13:30:44"},
		{"dd.mm.yyyy hh:mm:ss", 46000.5630207, "09.12.2025 13:30:44"},
	} {
		f, err := Parse(tt.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Apply(Value{Kind: Number, Number: tt.v}).Text; got != tt.want {
			t.Errorf("%s %v: %q, want %q", tt.code, tt.v, got, tt.want)
		}
	}
}

// TestApply_GeneralPercent checks that a percent sign beside General
// scales the number by 100, as LibreOffice prints a percentage style of
// no decimal places.
//
// # Corpus evidence
//
//   - probe, ods: 0.125 in such a style prints 12.5% in LibreOffice
//     26.8.2.2 under en-US and 12,5% under de-DE.
func TestApply_GeneralPercent(t *testing.T) {
	for _, tt := range []struct {
		loc  models.Locale
		v    float64
		want string
	}{
		{"", 0.125, "12.5%"},
		{"", -0.125, "-12.5%"},
		{models.LocaleDeDE, 0.125, "12,5%"},
	} {
		f, err := Parse("General%")
		if err != nil {
			t.Fatal(err)
		}
		if got := f.WithLocale(tt.loc).Apply(Value{Kind: Number, Number: tt.v}).Text; got != tt.want {
			t.Errorf("%q %v: %q, want %q", tt.loc, tt.v, got, tt.want)
		}
	}
}

// TestApply_ExcelBlanks locks the "_x" blanks of a code under Excel's
// rules: the spaces Calc writes, recorded with the character whose width
// Excel leaves, in every kind of section; Calc records none. Fit measures
// a blank at that character's width.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: O14ISOStrict/Excel/filter_type.xlsx ends
//     $2,838,512.36 under [$$-409]#,##0.00_);\([$$-409]#,##0.00\) 3.36
//     points, the width of ")", left of where Excel ends the negative
//     values' ")", and fills a 72.72 point room with "#" for
//     $19,561,960.04, 73.68 points with the ")".
func TestApply_ExcelBlanks(t *testing.T) {
	for _, tc := range []struct {
		code     string
		v        Value
		text     string
		measured string
	}{
		{"#,##0.00_);(#,##0.00)", Value{Kind: Number, Number: 1234.5}, "1,234.50 ", "1,234.50)"},
		{"#,##0.00_);(#,##0.00)", Value{Kind: Number, Number: -1234.5}, "(1,234.50)", "(1,234.50)"},
		{`_("$"* #,##0_)`, Value{Kind: Number, Number: 12}, ` $12 `, `($12)`},
		{"0_W0", Value{Kind: Number, Number: 7}, "0   7", "0W7"},
		{"0 ?_)/?", Value{Kind: Number, Number: 1.5}, "0 1 /2", "0 1)/2"},
		{"yyyy_-mm", Value{Kind: Number, Number: 45000}, "2023 03", "2023-03"},
		{"@_)", Value{Kind: Text, Text: "a"}, "a ", "a)"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		r := f.Excel().Apply(tc.v)
		if r.Text != tc.text || r.Measured() != tc.measured {
			t.Errorf("%s of %v: %q measured as %q, want %q and %q", tc.code, tc.v, r.Text, r.Measured(), tc.text, tc.measured)
		}
		if c := f.Apply(tc.v); len(c.Blanks) != 0 {
			t.Errorf("%s of %v by Calc: blanks %v, want none", tc.code, tc.v, c.Blanks)
		}
	}
	f, err := Parse("0_)")
	if err != nil {
		t.Fatal(err)
	}
	width := func(s string) float64 { return float64(len(s) + 2*strings.Count(s, ")")) }
	if r := f.Excel().Fit(Value{Kind: Number, Number: 12}, 4, width); !r.Hash {
		t.Errorf("12 with a blank of ) in 4: %q, want a cell of #", r.Text)
	}
	if r := f.Fit(Value{Kind: Number, Number: 12}, 4, width); r.Hash {
		t.Error("12 with a blank of one space in 4 by Calc: a cell of #, want it shown")
	}
	if r := f.Excel().HangingBlanks().Fit(Value{Kind: Number, Number: 12}, 2, width); r.Hash {
		t.Error("12 with a hanging blank in 2: a cell of #, want it shown")
	}
}

// TestFormat_SignedDates locks a negative date or time of a book of the
// 1904 date system under Excel's rules: a date before the system's day 0,
// a serial a reader counts from Calc's null date, is the minus sign and
// the date of its magnitude; a negative time is signed; the 1900 system
// fills the cell with "#".
func TestFormat_SignedDates(t *testing.T) {
	for _, tc := range []struct {
		code string
		v    float64
		want string
	}{
		{"yyyy-mm-dd hh:mm", 1461, "-1904-01-02 00:00"},
		{"yyyy-mm-dd hh:mm", 1461.75, "-1904-01-01 06:00"},
		{"yyyy-mm-dd hh:mm", 1462, "1904-01-01 00:00"},
		{"[h]:mm", -0.25, "-6:00"},
		{"h:mm", -0.25, "-6:00"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		v := Value{Kind: Number, Number: tc.v}
		if r := f.Excel().SignedDates().Apply(v); r.Text != tc.want || r.Hash {
			t.Errorf("%s of %v: %q, want %q", tc.code, tc.v, r.Text, tc.want)
		}
		if tc.v < 0 {
			if r := f.Excel().Apply(v); !r.Hash {
				t.Errorf("%s of %v in the 1900 system: %q, want a cell of #", tc.code, tc.v, r.Text)
			}
		}
	}
	if f, _ := Parse("0"); f.SignedDates() != f {
		t.Error("SignedDates changed a format not under Excel's rules")
	}
}

// TestFormat_ExcelLastDay locks the end of Excel's dates: December 31,
// 9999 prints, the day after fills the cell with "#" under Excel's rules,
// where Calc goes on counting.
func TestFormat_ExcelLastDay(t *testing.T) {
	f, err := Parse("mm/dd/yyyy")
	if err != nil {
		t.Fatal(err)
	}
	if r := f.Excel().Apply(Value{Kind: Number, Number: 2958465.5}); r.Text != "12/31/9999" {
		t.Errorf("the last day: %q, want 12/31/9999", r.Text)
	}
	if r := f.Excel().Apply(Value{Kind: Number, Number: 2958466}); !r.Hash || r.Fill != '#' {
		t.Errorf("the day after: %q, want a cell of #", r.Text)
	}
	if r := f.Apply(Value{Kind: Number, Number: 2958466}); r.Hash {
		t.Error("the day after by Calc: a cell of #, want the date")
	}
}

// TestFormat_ZeroSection reports a code whose third section writes zero.
func TestFormat_ZeroSection(t *testing.T) {
	for code, want := range map[string]bool{
		`0;-0;"zero"`: true, `_(* #,##0_);_(* \(#,##0\);_(* "-"_);_(@_)`: true, "0;-0": false, "General": false,
		"yyyy-mm-dd": false, `[>100]0;[<0]-0;0.0`: false,
	} {
		f, err := Parse(code)
		if err != nil {
			t.Fatalf("%s: %v", code, err)
		}
		if got := f.ZeroSection(); got != want {
			t.Errorf("%s: zero section %v, want %v", code, got, want)
		}
	}
}

func TestFormat_ExcelDBNum(t *testing.T) {
	for _, tc := range []struct {
		code string
		v    float64
		want string
	}{
		{"[DBNum1][$-804]General", 1234.5, "一千二百三十四.五"},
		{"[DBNum1][$-804]General", -1234.5, "-一千二百三十四.五"},
		{"[DBNum1][$-804]General", 0, "○"},
		{"[DBNum1][$-804]General", 12323, "一万二千三百二十三"},
		{"[DBNum2][$-804]General", 1234.5, "壹仟贰佰叁拾肆.伍"},
		{"[DBNum2][$-804]General", 0, "零"},
		{"[DBNum2][$-804]General", 10, "壹拾"},
		{"[DBNum2][$-804]General", 101, "壹佰零壹"},
		{"[DBNum2][$-804]General", 12345, "壹万贰仟叁佰肆拾伍"},
		{"[DBNum2][$-404]General", 0, "零"},
		{"[DBNum2][$-404]General", 10, "壹拾"},
		{"[DBNum2][$-404]General", 101, "壹佰零壹"},
		{"[DBNum2][$-404]General", 12345, "壹萬貳仟參佰肆拾伍"},
		{"[DBNum2][$-404]General", 1234.56, "壹仟貳佰參拾肆.伍陸"},
		{"[DBNum2][$-411]General", 0, "〇"},
		{"[DBNum2][$-411]General", 10, "壱拾"},
		{"[DBNum2][$-411]General", 101, "壱百壱"},
		{"[DBNum2][$-411]General", 12345, "壱萬弐阡参百四拾伍"},
		{"[DBNum2][$-411]General", 1234.56, "壱阡弐百参拾四.伍六"},
		{"[DBNum2][$-412]General", 0, "\uf9b2"},
		{"[DBNum2][$-412]General", 10, "壹\uf973"},
		{"[DBNum2][$-412]General", 101, "壹百壹"},
		{"[DBNum2][$-412]General", 12345, "壹萬貳阡\uf96b百四\uf973伍"},
		{"[DBNum2][$-412]General", 1234.56, "壹阡貳百\uf96b\uf973四.伍\uf9d1"},
		{"[DBNum3][$-411]General", 1234.5, "千２百３十４.５"},
		{"[DBNum3][$-411]General", 0, "０"},
		{"[DBNum3][$-804]General", 10, "１十"},
		{"[DBNum3][$-804]General", 101, "１百０１"},
		{"[DBNum3][$-804]General", 10000, "１万"},
		{"[DBNum3][$-804]General", 0.5, "０.５"},
		{"[DBNum3][$-404]General", 10, "１十"},
		{"[DBNum3][$-404]General", 101, "１百０１"},
		{"[DBNum3][$-404]General", 10000, "１萬"},
		{"[DBNum3][$-411]General", 101, "百１"},
		{"[DBNum3][$-411]General", 10000, "１万"},
		{"[DBNum3][$-412]General", 0, "０"},
		{"[DBNum3][$-412]General", 10, "十"},
		{"[DBNum3][$-412]General", 101, "百１"},
		{"[DBNum3][$-412]General", 1000, "千"},
		{"[DBNum3][$-412]General", 10000, "１万"},
		{"[DBNum3][$-412]General", 0.5, "０.５"},
		{"[DBNum1][$-411]General", 12345, "一万二千三百四十五"},
		{"[DBNum1][$-804]General", 10, "一十"},
		{"[DBNum1][$-804]General", 11, "一十一"},
		{"[DBNum1][$-804]General", 101, "一百○一"},
		{"[DBNum1][$-804]General", 10000, "一万"},
		{"[DBNum1][$-804]General", 0.5, "○.五"},
		{"[DBNum1][$-804]General", 1234.56, "一千二百三十四.五六"},
		{"[DBNum1][$-404]General", 0, "○"},
		{"[DBNum1][$-404]General", 10, "一十"},
		{"[DBNum1][$-404]General", 101, "一百○一"},
		{"[DBNum1][$-404]General", 12345, "一萬二千三百四十五"},
		{"[DBNum1][$-404]General", 0.5, "○.五"},
		{"[DBNum1][$-411]General", 0, "〇"},
		{"[DBNum1][$-411]General", 10, "十"},
		{"[DBNum1][$-411]General", 101, "百一"},
		{"[DBNum1][$-411]General", 1000, "千"},
		{"[DBNum1][$-411]General", 0.5, "〇.五"},
		{"[DBNum1][$-411]General", 1234.56, "千二百三十四.五六"},
		{"[DBNum1][$-412]General", 0, "０"},
		{"[DBNum1][$-412]General", 10, "一十"},
		{"[DBNum1][$-412]General", 101, "一百一"},
		{"[DBNum1][$-412]General", 10000, "一万"},
		{"[DBNum1][$-412]General", 0.5, "０.五"},
		{"[DBNum1][$-412]General", 1234.56, "一千二百三十四.五\uf9d1"},
		// No reference prints these: they keep their digits.
		{"[DBNum4][$-412]General", 12, "12"},
		{"[DBNum1]General", 12, "12"},
		{"[DBNum4][$-804]General", 12, "12"},
		{"[DBNum1][$-804]General", 100000000, "一亿"},
		{"[DBNum2][$-804]General", 100000000, "壹亿"},
		{"[DBNum3][$-804]General", 100000000, "１亿"},
		{"[DBNum1][$-404]General", 100000000, "一億"},
		{"[DBNum2][$-411]General", 100000000, "壱億"},
		{"[DBNum3][$-412]General", 100000000, "１億"},
		{"[DBNum1][$-804]General", 1e20, "1E+20"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: tc.v}).Text; got != tc.want {
			t.Errorf("%s of %v: %q, want %q", tc.code, tc.v, got, tc.want)
		}
		if c := f.Apply(Value{Kind: Number, Number: 12}).Text; c != "12" {
			t.Errorf("%s of 12 by Calc: %q, want 12", tc.code, c)
		}
	}
}

func TestFormat_ExcelDBNumDates(t *testing.T) {
	const ymd = `yyyy"年"m"月"d"日"`
	for _, tc := range []struct {
		tag  string
		v    float64
		want string
	}{
		{"[DBNum1][$-804]", 0, "一九○○年一月○日"},
		{"[DBNum1][$-804]", 10, "一九○○年一月十日"},
		{"[DBNum1][$-804]", 20, "一九○○年一月二十日"},
		{"[DBNum1][$-804]", 46335, "二○二六年十一月九日"},
		{"[DBNum1][$-404]", 11, "一九○○年一月十一日"},
		{"[DBNum1][$-411]", 36526, "二〇〇〇年一月一日"},
		{"[DBNum1][$-412]", 0, "一九００年一月０日"},
		{"[DBNum1][$-412]", 10, "一九００年一月十日"},
		{"[DBNum1][$-412]", 46335, "二０二\uf9d1年十一月九日"},
		{"[DBNum2][$-804]", 0, "壹玖零零年壹月零日"},
		{"[DBNum2][$-804]", 10, "壹玖零零年壹月壹拾日"},
		{"[DBNum2][$-804]", 20, "壹玖零零年壹月贰拾日"},
		{"[DBNum2][$-404]", 20, "壹玖零零年壹月貳拾日"},
		{"[DBNum2][$-411]", 10, "壱九〇〇年壱月壱拾日"},
		{"[DBNum2][$-411]", 36526, "弐〇〇〇年壱月壱日"},
		{"[DBNum2][$-412]", 43586, "貳\uf9b2壹九年伍月壹日"},
		{"[DBNum3][$-804]", 10, "１９００年１月１０日"},
		{"[DBNum3][$-411]", 0, "１９００年１月０日"},
		{"[DBNum3][$-412]", 46335, "２０２６年１１月９日"},
		{"[DBNum1]", 10, "1900年1月10日"},
		{"[DBNum4][$-804]", 10, "1900年1月10日"},
	} {
		f, err := Parse(tc.tag + ymd)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: tc.v}).Text; got != tc.want {
			t.Errorf("%s of %v: %q, want %q", tc.tag+ymd, tc.v, got, tc.want)
		}
	}
}

func TestFormat_ExcelNativeDigits(t *testing.T) {
	for _, tc := range []struct {
		code string
		v    float64
		want string
	}{
		{"[$-2000000]0", 1234.5, "١٢٣٥"},
		{"[$-2000000]0", -1234.5, "-١٢٣٥"},
		{"[$-2000000]0", 0, "٠"},
		{"[$-4000409]#,##0.00", 1234567.891, "१,२३४,५६७.८९"},
		{"[$-D000409]d mmmm yyyy", 46335, "๙ November ๒๐๒๖"},
		// A system no reference prints keeps the Western digits.
		{"[$-3000000]0", 12, "12"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: tc.v}).Text; got != tc.want {
			t.Errorf("%s of %v: %q, want %q", tc.code, tc.v, got, tc.want)
		}
	}
	// The fill and the blanks move with the bytes the digits gain.
	f, err := Parse(`[$-2000000]0_)* "x"`)
	if err != nil {
		t.Fatal(err)
	}
	r := f.Excel().Apply(Value{Kind: Number, Number: 12})
	if r.Text != "١٢ x" || r.FillAt != len("١٢ ") || len(r.Blanks) != 1 || r.Blanks[0].Start != len("١٢") || r.Blanks[0].End != len("١٢ ") {
		t.Errorf("fill and blanks: %q at %d, %+v", r.Text, r.FillAt, r.Blanks)
	}
}

func TestFormat_ExcelBuddhistYears(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{"[$-7041E]d/m/yyyy", "9/11/2569"},
		{"[$-7041E]d/m/yy", "9/11/69"},
		{"[$-D07041E]yyyy", "๒๕๖๙"},
		{"[$-41E]yyyy", "2026"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: 46335}).Text; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.code, got, tc.want)
		}
	}
}

func TestFormat_ExcelGroupsByThree(t *testing.T) {
	f, err := Parse("[$-439]#,##,##0.00")
	if err != nil {
		t.Fatal(err)
	}
	v := Value{Kind: Number, Number: 1234567.891}
	if got := f.Excel().Apply(v).Text; got != "1,234,567.89" {
		t.Errorf("Excel: %q, want 1,234,567.89", got)
	}
	if got := f.Apply(v).Text; got != "12,34,567.89" {
		t.Errorf("Calc: %q, want 12,34,567.89", got)
	}
}

func TestParse_LanguageTag(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{"[$-th-TH]d mmmm yyyy", "9 พฤศจิกายน 2026"},
		{"[$-fr-FR]dddd d mmmm yyyy", "lundi 9 novembre 2026"},
		{"[$-zz-ZZ]d mmmm yyyy", "9 November 2026"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: 46335}).Text; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.code, got, tc.want)
		}
	}
}

func TestFormat_JapaneseEra(t *testing.T) {
	for _, tc := range []struct {
		code string
		v    float64
		want string
	}{
		{`[$-ja-JP]ggge"年"m"月"d"日"`, 46335, "令和8年11月9日"},
		{"[$-411]gge", 46335, "令8"},
		{"[$-411]gee", 46335, "R08"},
		{"[$-411]ggg ee/m/d", 43585, "平成 31/4/30"},
		{"[$-411]ggg ee/m/d", 43586, "令和 01/5/1"},
		{"[$-411]ggge", 1, "明治33"},
		{"[$-411]ggge", 4594, "明治45"},
		{"[$-411]ggge", 4595, "大正1"},
		{`[$]ggge"年"m"月"d"日"`, 45440, "令和6年5月28日"},
		{`[$-ja-JP-x-gannen]ggge"年"`, 4595, "大正元年"},
		{`[$-ja-JP-x-gannen]ggge"年"`, 43586, "令和元年"},
		{`[$-ja-JP-x-gannen]ggge"年"`, 43831, "令和2年"},
		// In another locale, g writes nothing and e the year.
		{"[$-404]e", 1, "1900"},
		{"[$-412]e", 1, "1900"},
		{"ge", 1, "1900"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: tc.v}).Text; got != tc.want {
			t.Errorf("%s of %v: %q, want %q", tc.code, tc.v, got, tc.want)
		}
	}
	// Calc writes the letters.
	f, err := Parse("[$-411]Gge yyyy")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Apply(Value{Kind: Number, Number: 46335}).Text; got != "Gge 2026" {
		t.Errorf("Calc: %q, want Gge 2026", got)
	}
}

func TestFormat_JapaneseEraBoundaries(t *testing.T) {
	for _, tc := range []struct {
		v    float64
		want string
	}{
		{1, "M 明 明治 33 33"},
		{4594, "M 明 明治 45 45"},
		{4595, "T 大 大正 1 01"},
		{9855, "T 大 大正 15 15"},
		{9856, "S 昭 昭和 1 01"},
		{32515, "S 昭 昭和 64 64"},
		{32516, "H 平 平成 1 01"},
		{43585, "H 平 平成 31 31"},
		{43586, "R 令 令和 1 01"},
		{43831, "R 令 令和 2 02"},
	} {
		f, err := Parse("[$-411]g gg ggg e ee")
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: tc.v}).Text; got != tc.want {
			t.Errorf("%v: %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestFormat_CalcNatNum(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{"[NatNum1][$-41E]0.00", "๑.๐๐"},
		{"[NatNum1][$-411]0.00", "1.00"},
		{"[NatNum1]0.00", "1.00"},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Apply(Value{Kind: Number, Number: 1}).Text; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.code, got, tc.want)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: 1}).Text; got != "1.00" {
			t.Errorf("%s by Excel: %q, want 1.00", tc.code, got)
		}
	}
}

// TestApply_FifteenDigits rounds the value of a section of digit
// placeholders without an exponent to 15 significant digits before the
// section's own decimals, as Excel and Calc show it, and leaves General
// and, in Calc, scientific sections as they are. excel is Excel's text
// where it differs.
func TestApply_FifteenDigits(t *testing.T) {
	for _, tc := range []struct {
		code        string
		v           float64
		want, excel string
	}{
		{"0.000", 1197858.2014999967, "1197858.202", ""},
		{"#,##0.000", 1186494.8504999997, "1,186,494.851", ""},
		{"0.000", -1197858.2014999967, "-1197858.202", ""},
		{"0.00000", 1.4999999999999998e-05, "0.00002", ""},
		{"0.0%", 0.0595, "6.0%", ""},
		{"0", 2026.4999999999998, "2027", ""},
		{"0.000", 9.999499999999999, "10.000", ""},
		{"0.00E+00", 123499.99999999999, "1.23E+05", "1.24E+05"},
		{"0.00E+00", -123499.99999999999, "-1.23E+05", "-1.24E+05"},
		{"0", 0.49999999999999994, "1", ""},
		{"General", 1e15 + 0.5, "1E+015", ""},
		{"0.00", 0.1 + 0.2, "0.30", ""},
	} {
		f, err := Parse(tc.code)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Apply(Value{Kind: Number, Number: tc.v}).Text; got != tc.want {
			t.Errorf("Parse(%q).Apply(%v) = %q, want %q", tc.code, tc.v, got, tc.want)
		}
		if tc.code == "General" {
			continue
		}
		want := tc.want
		if tc.excel != "" {
			want = tc.excel
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: tc.v}).Text; got != want {
			t.Errorf("Excel %q of %v = %q, want %q", tc.code, tc.v, got, want)
		}
	}
	// General narrowed to a column: Excel from the rounded value, Calc
	// from the value as it is.
	for _, tc := range []struct {
		v            float64
		n            int
		excel, calcs string
	}{
		{1197858.2014999967, 11, "1197858.202", "1197858.201"},
		{1186494.8504999997, 11, "1186494.851", "1186494.85"},
	} {
		if got := excelNarrow(tc.v, tc.n); got != tc.excel {
			t.Errorf("excelNarrow(%v, %d) = %q, want %q", tc.v, tc.n, got, tc.excel)
		}
		if got := narrowGeneral(tc.v, tc.n); got != tc.calcs {
			t.Errorf("narrowGeneral(%v, %d) = %q, want %q", tc.v, tc.n, got, tc.calcs)
		}
	}
}

// TestApply_NumberInATextSectionHasNoFill shows a number in a format of a
// text section alone without the section's fill, and text with it.
func TestApply_NumberInATextSectionHasNoFill(t *testing.T) {
	f, err := Parse("@*.")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []*Format{f, f.Excel()} {
		if r := e.Apply(Value{Kind: Number, Number: 1234.5}); r.Fill != 0 || r.Text != "1234.5" {
			t.Errorf("number: %q fill %q, want 1234.5 and no fill", r.Text, r.Fill)
		}
		if r := e.Apply(Value{Kind: Text, Text: "text"}); r.Fill != '.' {
			t.Errorf("text: fill %q, want '.'", r.Fill)
		}
	}
}

// applyExcel checks each case of tests under f.Excel().
func applyExcel(t *testing.T, tests []struct {
	code string
	v    float64
	want string
}) {
	t.Helper()
	for _, tt := range tests {
		f, err := Parse(tt.code)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tt.code, err)
		}
		if got := f.Excel().Apply(Value{Kind: Number, Number: tt.v}).Text; got != tt.want {
			t.Errorf("%s: Apply(%v) = %q, want %q", tt.code, tt.v, got, tt.want)
		}
	}
}

// TestApply_ExcelZeroInEngineering checks that Excel shows a zero in
// scientific notation with a 0 at every integer placeholder.
//
// # Corpus evidence
//
//   - litho/xlsx numfmt_custom: Excel prints 0 in ##0.0E+0 as 000.0E+0.
func TestApply_ExcelZeroInEngineering(t *testing.T) {
	t.Parallel()
	applyExcel(t, []struct {
		code string
		v    float64
		want string
	}{
		{"##0.0E+0", 0, "000.0E+0"},
		{"##0.0E+0", 1234.5, "1.2E+3"},
		{"##0.0E+0", -1234.5, "-1.2E+3"},
		{"0.00E+00", 0, "0.00E+00"},
	})
}

// TestApply_ExcelSignBeforeLiterals checks that Excel writes the sign of a
// negative number the first section shows in literals alone.
//
// # Corpus evidence
//
//   - litho/xlsx numfmt_custom: Excel prints -1234.5 in
//     [<0.5]"low";[>100]"high";0.00 as -low.
func TestApply_ExcelSignBeforeLiterals(t *testing.T) {
	t.Parallel()
	applyExcel(t, []struct {
		code string
		v    float64
		want string
	}{
		{`[<0.5]"low";[>100]"high";0.00`, -1234.5, "-low"},
		{`[<0.5]"low";[>100]"high";0.00`, 0, "low"},
		{`[<0.5]"low";[>100]"high";0.00`, 1234.5, "high"},
		{`"pos";"neg";"zero";"txt"`, -1234.5, "neg"},
	})
}

// TestApply_ExcelColourAloneIsGeneral checks that Excel shows a number in a
// section of a colour and a condition alone as General, and nothing in a
// section the code left blank.
//
// # Corpus evidence
//
//   - litho/xlsx numfmt_custom: Excel prints 1234.5, -1234.5 and 0 in
//     [Red][<=100];[Blue][>100] as 1234.5, -1234.5 and 0, and nothing for 0
//     in 0;-0;;@.
func TestApply_ExcelColourAloneIsGeneral(t *testing.T) {
	t.Parallel()
	applyExcel(t, []struct {
		code string
		v    float64
		want string
	}{
		{"[Red][<=100];[Blue][>100]", 1234.5, "1234.5"},
		{"[Red][<=100];[Blue][>100]", -1234.5, "-1234.5"},
		{"[Red][<=100];[Blue][>100]", 0, "0"},
		{"0;-0;;@", 0, ""},
		{";;;", 1234.5, ""},
	})
}
