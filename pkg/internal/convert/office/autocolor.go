package office

import (
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/detmath"
)

// LibreOfficeDark reports a background LibreOffice prints text of the
// automatic colour on in white: tools' Color::IsDark, its WCAG 2.1
// relative luminance scaled to 255 at most 87, but for the default shape
// fill, 0x729fcf, dark when its luma, (76 R + 151 G + 29 B) / 256, is at
// most 62. A transparent colour is not dark.
func LibreOfficeDark(c css.Color) bool {
	if c.A == 0 {
		return false
	}
	r8, g8, b8 := uint8(float64(c.R*255)+0.5), uint8(float64(c.G*255)+0.5), uint8(float64(c.B*255)+0.5)
	if r8 == 0x72 && g8 == 0x9f && b8 == 0xcf {
		return (uint(b8)*29+uint(g8)*151+uint(r8)*76)>>8 <= 62
	}
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return detmath.Pow((v+0.055)/1.055, 2.4)
	}
	l := float64(lin(c.R)*0.2126) + float64(lin(c.G)*0.7152) + float64(lin(c.B)*0.0722)
	return uint8(l*255) <= 87
}
