package css

import (
	"fmt"
	"strings"
	"testing"
)

// TestFontFamily_ListBounded keeps the first maxFontFamilies families of
// a font-family list of a hundred thousand names, the list valid.
func TestFontFamily_ListBounded(t *testing.T) {
	t.Parallel()
	names := make([]string, 100_000)
	for i := range names {
		names[i] = fmt.Sprintf("f%d", i)
	}
	c := compute(t, `<p id="p">x</p>`, "#p { font-family: "+strings.Join(names, ", ")+", serif }")
	got := c.of("p").FontFamilies
	if len(got) != maxFontFamilies || got[0] != "f0" || got[maxFontFamilies-1] != names[maxFontFamilies-1] {
		t.Errorf("%d families from %q to %q, want the first %d", len(got), got[0], got[len(got)-1], maxFontFamilies)
	}
	if got := compute(t, `<p id="p">x</p>`, `#p { font-family: "Helvetica Neue", Arial, sans-serif }`).of("p").FontFamilies; len(got) != 3 {
		t.Errorf("a stack of three families keeps %q", got)
	}
}
