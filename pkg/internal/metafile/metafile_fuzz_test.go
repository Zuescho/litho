package metafile

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// corpusPictures are the metafiles of the litho corpora's parts, seeds of
// the fuzz targets.
var corpusPictures = []string{
	"images-formats/word/media/image7.emf",
	"images-formats/word/media/image8.wmf",
	"ole-objects/word/media/image1.emf",
}

// seeds adds the corpus metafiles of the kind isKind accepts, the
// pictures built by the tests, and each cut in half.
func seeds(f *testing.F, isKind func([]byte) bool, built ...[]byte) {
	f.Helper()
	all := built
	for _, name := range corpusPictures {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "test", "integration", "corpus", "litho", "docx", "parts", name))
		if err != nil {
			f.Fatalf("reading a seed: %v", err)
		}
		all = append(all, data)
	}
	for _, d := range all {
		if !isKind(d) {
			continue
		}
		f.Add(d)
		f.Add(d[:len(d)/2])
	}
}

// fuzzParse parses data under a small budget and draws it, which must not
// panic whatever the bytes.
func fuzzParse(t *testing.T, data []byte) {
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: 1 << 16, MaxConvertMemoryBytes: 64 << 20})
	defer done()
	pic, err := Parse(ctx, data, Options{Fonts: ahem(t)})
	if err != nil {
		return
	}
	pic.Draw(ctx, typeset.Rect{Width: 100, Height: 100})
	pic.Warnings()
}

func FuzzParseEMF(f *testing.F) {
	e := newEMF(200, 100)
	e.add(emrExtCreateFontIndirectW, uint32(1), logFont(-20, 400, "Ahem")).add(emrSelectObject, uint32(1))
	e.add(emrExtTextOutW, extTextOutW(10, 30, "AB", []int32{30, 20})...)
	e.add(emrBeginPath).add(emrMoveToEx, int32(0), int32(0))
	e.add(emrPolylineTo16, int32(0), int32(0), int32(0), int32(0), uint32(2), int16(50), int16(0), int16(50), int16(50))
	e.add(emrEndPath).add(emrSelectClipPath, uint32(5))
	e.add(emrArc, int32(0), int32(0), int32(50), int32(50), int32(50), int32(25), int32(0), int32(25))
	bmi := le(uint32(40), int32(2), int32(2), uint16(1), uint16(24), uint32(0), uint32(0), int32(0), int32(0), uint32(0), uint32(0))
	bits := make([]byte, 16)
	e.add(emrStretchDIBits, int32(0), int32(0), int32(0), int32(0), int32(10), int32(20), int32(0), int32(0), int32(2), int32(2),
		uint32(80), uint32(len(bmi)), uint32(80+len(bmi)), uint32(len(bits)), uint32(0), uint32(ropSrcCopy), int32(40), int32(30), bmi, bits)
	// Objects freed and made again, set pixels and excluding clips.
	o := newEMF(200, 100)
	o.add(emrCreateBrushIndirect, uint32(1), uint32(0), uint32(0x0000FF), uint32(0)).add(emrDeleteObject, uint32(1))
	o.add(emrCreateBrushIndirect, uint32(1), uint32(0), uint32(0x00FF00), uint32(0)).add(emrSelectObject, uint32(1))
	o.add(emrSetPixelV, int32(5), int32(5), uint32(0xFF0000)).add(emrExcludeClipRect, int32(1), int32(1), int32(9), int32(9))
	o.add(emrRectangle, int32(0), int32(0), int32(50), int32(50))
	seeds(f, isEMF, e.bytes(), o.bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzParse(t, data)
	})
}

func FuzzParseWMF(f *testing.F) {
	w := &wmfBuilder{bbox: [4]int16{0, 0, 1440, 720}, inch: 1440}
	w.add(metaCreateBrushIndirect, uint16(bsHatched), uint32(0x00FF00), uint16(5)).add(metaSelectObject, uint16(0))
	w.add(metaRoundRect, int16(50), int16(50), int16(600), int16(800), int16(100), int16(200))
	w.add(metaCreateFontIndirect, int16(-200), int16(0), int16(0), int16(0), int16(700), []byte{0, 0, 0, 0, 0, 0, 0, 0}, []byte("Ahem\x00\x00"))
	w.add(metaSelectObject, uint16(1))
	w.add(metaExtTextOut, int16(400), int16(100), int16(2), uint16(0), []byte("AB"), int16(100), int16(100))
	w.add(metaPolyPolygon, uint16(2), uint16(3), uint16(3), int16(0), int16(0), int16(10), int16(0), int16(10), int16(10), int16(20), int16(20), int16(30), int16(20), int16(30), int16(30))
	// Objects freed and made again, set pixels and excluding clips.
	o := &wmfBuilder{bbox: [4]int16{0, 0, 1440, 720}, inch: 1440}
	o.add(metaCreateBrushIndirect, uint16(bsSolid), uint32(0x0000FF), uint16(0)).add(metaCreatePalette, uint16(0x300), uint16(0))
	o.add(metaDeleteObject, uint16(0)).add(metaCreateBrushIndirect, uint16(bsSolid), uint32(0x00FF00), uint16(0)).add(metaSelectObject, uint16(0))
	o.add(metaSetPixel, uint32(0xFF0000), int16(5), int16(5)).add(metaExcludeClipRect, int16(9), int16(9), int16(1), int16(1))
	o.add(metaRectangle, int16(600), int16(800), int16(100), int16(200))
	seeds(f, isWMF, w.bytes(), o.bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzParse(t, data)
	})
}
