package office

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// TestLibreOfficeDark locks the backgrounds LibreOffice prints automatic
// text on in white.
func TestLibreOfficeDark(t *testing.T) {
	rgb := func(r, g, b uint8) css.Color {
		return css.Color{R: float64(r) / 255, G: float64(g) / 255, B: float64(b) / 255, A: 1}
	}
	for _, tc := range []struct {
		name string
		c    css.Color
		dark bool
	}{
		{"black", rgb(0, 0, 0), true},
		{"white", rgb(255, 255, 255), false},
		{"#bf819e", rgb(0xbf, 0x81, 0x9e), true},
		{"#ffff99", rgb(0xff, 0xff, 0x99), false},
		{"default shape fill #729fcf", rgb(0x72, 0x9f, 0xcf), false},
		{"transparent", css.Color{}, false},
	} {
		if got := LibreOfficeDark(tc.c); got != tc.dark {
			t.Errorf("%s: dark %v, want %v", tc.name, got, tc.dark)
		}
	}
}
