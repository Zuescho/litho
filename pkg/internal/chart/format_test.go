package chart

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

func TestFormatLabel_Codes(t *testing.T) {
	tests := []struct {
		code string
		v    float64
		want string
	}{
		{"", 0.5, "0.5"},
		{"General", 1234567, "1234567"},
		{"General", -2, "-2"},
		{"General", 1e12, "1000000000000"},
		{"0", 2.5, "3"},
		{"0.00", 1.005, "1.01"},
		{"#,##0", 1234567.8, "1,234,568"},
		{"#,##0.00", -1234.5, "-1,234.50"},
		{"0%", 0.256, "26%"},
		{"0.0%", 1, "100.0%"},
		{`"$"#,##0`, 123, "$123"},
		{`[$€-407] #,##0.00`, 3, "€ 3.00"},
		{"0.00E+00", 12345, "1.23E+04"},
		{"0;(0)", -5, "(5)"},
		{"0;-0;\"zero\"", 0, "zero"},
		{"#,##0,\"K\"", 25000, "25K"},
		{"yyyy-mm-dd", 45000, "2023-03-15"},
		{"d-mmm", 45000, "15-Mar"},
		{"mmm yy", 45000, "Mar 23"},
		{"h:mm AM/PM", 0.75, "6:00 PM"},
		{"0.0##", 2.5, "2.5"},
		{"#", 0, ""},
	}
	for _, tt := range tests {
		if got := formatLabel(tt.code, tt.v, ""); got != tt.want {
			t.Errorf("formatLabel(%q, %v) = %q, want %q", tt.code, tt.v, got, tt.want)
		}
	}
}

func TestFormatLabel_Locale(t *testing.T) {
	hu := numfmt.LocaleOf("hu-HU")
	tests := []struct {
		code string
		v    float64
		loc  models.Locale
		want string
	}{
		{"0.00%", 0.2143, hu, "21,43%"},
		{"", 0.5, numfmt.LocaleOf("de-DE"), "0,5"},
		{"#,##0.0", 1234.5, numfmt.LocaleOf("de-DE"), "1.234,5"},
		// A code naming its own locale keeps it.
		{"[$-409]0.0", 0.5, hu, "0.5"},
		{"0.0", 0.5, "", "0.5"},
	}
	for _, tt := range tests {
		if got := formatLabel(tt.code, tt.v, tt.loc); got != tt.want {
			t.Errorf("formatLabel(%q, %v, %+v) = %q, want %q", tt.code, tt.v, tt.loc, got, tt.want)
		}
	}
}

func TestData_LabelAsAxisFormat(t *testing.T) {
	d := Data{Values: []Value{Num(43831), Str("x")}, Format: "0.0"}
	tests := []struct {
		i          int
		code, want string
	}{
		{0, "", "43831.0"},
		{0, "yyyy-mm-dd", "2020-01-01"},
		{1, "yyyy-mm-dd", "x"},
	}
	for _, tt := range tests {
		if got := d.labelAs(tt.i, tt.code, ""); got != tt.want {
			t.Errorf("labelAs(%d, %q) = %q, want %q", tt.i, tt.code, got, tt.want)
		}
	}
}

func TestTruncateLabel(t *testing.T) {
	tests := []struct {
		s         string
		w, excess float64
		want      string
	}{
		{"Dddddd dddddd", 130, 55, "Dddd..."},
		{"Bbbbbbb", 70, 5, "Bbb"},
		{"Ab", 20, 30, "Ab"},
		// Within a character of fitting, a label still loses one.
		{"Bbbbbbb", 72.07, -3.39, "Bbb"},
		{"Eeiieeee", 70.06, -5.4, "Eeii..."},
		{"Aaaa", 42.04, -33.4, "Aaaa"},
		{"", 0, 10, ""},
	}
	for _, tt := range tests {
		if got := truncateLabel(tt.s, tt.w, tt.excess); got != tt.want {
			t.Errorf("truncateLabel(%q, %v, %v) = %q, want %q", tt.s, tt.w, tt.excess, got, tt.want)
		}
	}
}

// TestRender_OfficeTickInk prints a value axis's labels in the colour
// their format's section names under Office's rules, the others in the
// axis's own, and every label in the axis's colour under LibreOffice's.
func TestRender_OfficeTickInk(t *testing.T) {
	grey := typeset.Color{R: 0.35, G: 0.35, B: 0.35, A: 1}
	red := typeset.Color{R: 1, A: 1}
	for _, office := range []bool{true, false} {
		c := officeChart(-2, 1, 3)
		if !office {
			c.Rules = LibreOfficeRules
		}
		c.Axes[1].Format = "0;[Red]-0"
		c.Axes[1].Style = TextStyle{Size: 10, Color: grey}
		frags := Render(context.Background(), ahem(t), c, chartRect)
		got := map[string]typeset.Color{}
		walk(frags, 0, func(f typeset.Fragment, _ int) {
			if tx, ok := f.(*typeset.Text); ok {
				got[textOf(tx)] = tx.Color
			}
		})
		neg, pos := got["-2"], got["2"]
		if office && (!near(neg, red) || !near(pos, grey)) {
			t.Errorf("Office: -2 in %+v, 2 in %+v; want red and grey", neg, pos)
		}
		if !office && (!near(neg, grey) || !near(pos, grey)) {
			t.Errorf("LibreOffice: -2 in %+v, 2 in %+v; want grey", neg, pos)
		}
	}
}

// TestRender_OfficeValueLabelInk prints a value label alone in the colour
// its format's section names under Office's rules, and in its own colour
// under LibreOffice's.
func TestRender_OfficeValueLabelInk(t *testing.T) {
	red := typeset.Color{R: 1, A: 1}
	ink := typeset.Color{B: 0.5, A: 1}
	for _, office := range []bool{true, false} {
		c := officeChart(-2, 1, 3)
		if !office {
			c.Rules = LibreOfficeRules
		}
		c.Groups[0].Series[0].Labels = Labels{ShowValue: true, Format: "0;[Red]-0", Style: TextStyle{Size: 10, Color: ink}}
		got := map[string]typeset.Color{}
		walk(Render(context.Background(), ahem(t), c, chartRect), 0, func(f typeset.Fragment, _ int) {
			if tx, ok := f.(*typeset.Text); ok && (near(tx.Color, red) || near(tx.Color, ink)) {
				got[textOf(tx)] = tx.Color
			}
		})
		if office && (!near(got["-2"], red) || !near(got["1"], ink)) {
			t.Errorf("Office: -2 in %+v, 1 in %+v; want red and the label's colour", got["-2"], got["1"])
		}
		if !office && (!near(got["-2"], ink) || !near(got["1"], ink)) {
			t.Errorf("LibreOffice: -2 in %+v, 1 in %+v; want the label's colour", got["-2"], got["1"])
		}
	}
}
