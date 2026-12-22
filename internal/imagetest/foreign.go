package imagetest

import (
	"encoding/base64"
	"image"
	"image/color"
)

// ForeignFile is a small picture another program wrote, and what it shows.
type ForeignFile struct {
	Name string
	Data []byte
	// Want is the picture, within Tolerance levels a channel.
	Want      image.Image
	Tolerance int
}

// ForeignFiles returns files libwebp and libtiff wrote, which hold what
// this package's own encoders do not write: the planes of a lossy WebP file
// in the studio range of ITU-R BT.601 (RFC 9649, 2.5), a CCITT T.6 page of
// either photometric interpretation (TIFF 6.0, section 10), a bilevel page
// of FillOrder 2 (section 8), and a 32-bit BMP whose header has no alpha
// mask and whose pixels leave the fourth byte 0.
func ForeignFiles() []ForeignFile {
	black, white := color.NRGBA{A: 255}, color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	thirds := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	bilevel := image.NewNRGBA(image.Rect(0, 0, 16, 4))
	for y := range 64 {
		for x := range 64 {
			switch {
			case x < 22:
				thirds.SetNRGBA(x, y, black)
			case x < 42:
				thirds.SetNRGBA(x, y, white)
			default:
				thirds.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
			}
		}
	}
	for y := range 4 {
		for x := range 16 {
			c := white
			if x < 8 || y == 3 && x < 12 {
				c = black
			}
			bilevel.SetNRGBA(x, y, c)
		}
	}
	shades := image.NewNRGBA(image.Rect(0, 0, 9, 7))
	clear := image.NewNRGBA(shades.Rect)
	for y := range 7 {
		for x := range 9 {
			c := color.NRGBA{R: uint8(x * 28), G: uint8(y * 36), B: 90, A: 255} //nolint:gosec // G115: below 256
			shades.SetNRGBA(x, y, c)
			c.A = 0
			clear.SetNRGBA(x, y, c)
		}
	}
	unmasked := BMP(clear, 32, 96)
	// BI_RGB, whose header gives no mask.
	copy(unmasked[14+16:], make([]byte, 4))
	copy(unmasked[14+40:], make([]byte, 16))
	file := func(s string) []byte {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			panic(err)
		}
		return b
	}
	return []ForeignFile{
		{"lossy WebP", file("UklGRoAAAABXRUJQVlA4IHQAAABQBQCdASpAAEAAPgkCgUCBQAAAEJZQBIgPwArQD+AZQB+gARD6i4AzKYZqZgwO3AupJxAA/v/b" +
			"0fBP/+MWR//AE0jF//B//+yRH/+QyTf//7ddj765Mf/9uux99cmP///KDOK/PkW8f//KDOK/PkVcAAAAAA=="), thirds, 2},
		{"CCITT T.6, WhiteIsZero", file("SUkqABAAAAAmov+Q9gAgAgsAAAEDAAEAAAAQAAAAAQEDAAEAAAAEAAAAAgEDAAEAAAABAAAAAwEDAAEAAAAEAAAABgEDAAEAAAAA" +
			"AAAAEQEEAAEAAAAIAAAAEgEDAAEAAAABAAAAFQEDAAEAAAABAAAAFgEDAAEAAAAEAAAAFwEEAAEAAAAIAAAAHAEDAAEAAAABAAAA" +
			"AAAAAA=="), bilevel, 0},
		{"CCITT T.6, BlackIsZero", file("SUkqABAAAAAzF8kMAEAEAAsAAAEDAAEAAAAQAAAAAQEDAAEAAAAEAAAAAgEDAAEAAAABAAAAAwEDAAEAAAAEAAAABgEDAAEAAAAB" +
			"AAAAEQEEAAEAAAAIAAAAEgEDAAEAAAABAAAAFQEDAAEAAAABAAAAFgEDAAEAAAAEAAAAFwEEAAEAAAAHAAAAHAEDAAEAAAABAAAA" +
			"AAAAAA=="), bilevel, 0},
		{"FillOrder 2", file("SUkqABAAAAAA/wD/AP8A8AsAAAEEAAEAAAAQAAAAAQEEAAEAAAAEAAAAAgEDAAEAAAABAAAAAwEDAAEAAAABAAAABgEDAAEAAAAB" +
			"AAAACgEDAAEAAAACAAAAEQEEAAEAAAAIAAAAFQEDAAEAAAABAAAAFgEEAAEAAAAEAAAAFwEEAAEAAAAIAAAAHAEDAAEAAAABAAAA" +
			"AAAAAA=="), bilevel, 0},
		{"32-bit BMP without an alpha mask", unmasked, shades, 0},
	}
}
