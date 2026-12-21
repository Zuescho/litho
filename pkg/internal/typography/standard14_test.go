package typography

import "testing"

func TestStandard14Width(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		font, glyph string
		want        float64
		ok          bool
	}{
		{"Helvetica", "A", 667, true},
		{"ABCDEF+Helvetica,Bold", "A", 722, true},
		{"Arial,Bold", "A", 722, true},
		{"TimesNewRoman", "a", 444, true},
		{"CourierNew,Italic", "a", 600, true},
		{"Courier", ".notdef", 600, false},
		{"Helvetica", "nosuchglyph", 0, false},
		{"ArialMT", "A", 0, false},
		{"Calibri", "A", 0, false},
	} {
		got, ok := Standard14Width(tc.font, tc.glyph)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Standard14Width(%q, %q) = %v, %v, want %v, %v", tc.font, tc.glyph, got, ok, tc.want, tc.ok)
		}
	}
	if !IsStandard14("TimesNewRoman,BoldItalic") || IsStandard14("Verdana") {
		t.Errorf("IsStandard14 misreads the alternative names")
	}
}

// TestStandard14LineMetrics pins the line a form field's value is laid out
// in: the FontBBox height and the AFM Descender, or the FontBBox bottom for
// the two fonts whose AFM states no Descender.
func TestStandard14LineMetrics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		font            string
		height, descent float64
		ok              bool
	}{
		{"Helvetica", 1156, 207, true},
		{"Arial", 1156, 207, true},
		{"Times-Roman", 1116, 217, true},
		{"ZapfDingbats", 963, 143, true},
		{"Verdana", 0, 0, false},
	} {
		height, descent, ok := Standard14LineMetrics(tc.font)
		if height != tc.height || descent != tc.descent || ok != tc.ok {
			t.Errorf("Standard14LineMetrics(%q) = %v, %v, %v, want %v, %v, %v", tc.font, height, descent, ok, tc.height, tc.descent, tc.ok)
		}
	}
}
