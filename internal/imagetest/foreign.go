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

// ForeignFiles returns files libwebp wrote, which hold what this package's
// own encoder does not write: the planes of a lossy WebP file in the studio
// range of ITU-R BT.601 (RFC 9649, 2.5).
func ForeignFiles() []ForeignFile {
	black, white := color.NRGBA{A: 255}, color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	thirds := image.NewNRGBA(image.Rect(0, 0, 64, 64))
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
	}
}
