package css

import (
	"slices"
	"testing"
)

// A system font of the font shorthand sets the standard sans-serif face
// at the medium size, upright and of normal weight, and resets the other
// longhands, as Chromium prints it (systemFonts); a longhand after it
// applies.
func TestFont_SystemFonts(t *testing.T) {
	t.Parallel()
	for k := range systemFonts {
		st := styleOf(t, "font: italic bold 30px/3 serif; font: "+k)
		if !slices.Equal(st.FontFamilies, []string{"sans-serif"}) || st.FontSize != 12 || st.FontWeight != 400 || st.FontStyle != FontNormal || st.LineHeight.Kind != Normal {
			t.Errorf("%s: families %v, size %v, weight %v, style %v, line height %+v", k, st.FontFamilies, st.FontSize, st.FontWeight, st.FontStyle, st.LineHeight)
		}
	}
	if st := styleOf(t, "font: caption; font-weight: bold"); st.FontWeight != 700 {
		t.Errorf("weight %v after font: caption, want 700", st.FontWeight)
	}
}
