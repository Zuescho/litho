package writer

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/hex"
	"reflect"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/models"
)

// recompressOne recompresses one image under cfg and returns the stats and
// the image as it serializes.
func recompressOne(t *testing.T, dict ast.PdfDict, data []byte, cfg ImageRecompression) (RecompressStats, []byte) {
	t.Helper()
	ctx := context.Background()
	alloc := NewObjAllocator(0)
	ref := alloc.Alloc(ast.NewStream(dict, data))
	stats, err := RecompressImages(ctx, alloc, cfg)
	if err != nil {
		t.Fatalf("RecompressImages: %v", err)
	}
	var out bytes.Buffer
	if _, err := Serialize(ctx, &out, streamAt(t, alloc, ref.ObjectNum)); err != nil {
		t.Fatal(err)
	}
	return stats, out.Bytes()
}

// TestRecompressImagesByRowsWritesTheWholeBytes is the proof of the
// recompression by rows: on images under the image budget, the pass forced
// by rows by a budget just below each image writes the bytes the whole pass
// writes, its choice of predictor and its savings alike, and so does its
// re-encoding redone at write time. The images cover unfiltered samples,
// a streamed Flate, a chain decoded whole, a predicted source, 1-bit
// samples, and images of few colours, the colour-keyed one written in its
// Indexed form.
func TestRecompressImagesByRowsWritesTheWholeBytes(t *testing.T) {
	t.Parallel()
	const w, h = 61, 47
	rgb := gradientRGB(w, h)
	predicted, err := filter.EncodePNGPredictor(rgb, 3, 8, w)
	if err != nil {
		t.Fatal(err)
	}
	bits := make([]byte, (w+7)/8*h)
	for i := range bits {
		bits[i] = byte(i * 37 % 251)
	}
	gray := ast.PdfDict{"ColorSpace": ast.PdfName("DeviceGray"), "BitsPerComponent": ast.PdfInt(1)}
	few := make([]byte, 0, w*h*3)
	seed := uint32(1)
	for range w * h {
		seed = seed*1664525 + 1013904223
		c := byte(seed >> 24 % 5 * 50)
		few = append(few, c, 255-c, c/2)
	}
	keyed := ast.PdfDict{"Mask": ast.PdfArray{
		ast.PdfInt(0), ast.PdfInt(60), ast.PdfInt(150), ast.PdfInt(255), ast.PdfInt(0), ast.PdfInt(255),
	}}
	for name, c := range map[string]struct {
		extra ast.PdfDict
		data  []byte
	}{
		"unfiltered":     {nil, rgb},
		"fast flate":     {ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}, zlibAt(t, zlib.BestSpeed, rgb)},
		"hex over flate": {ast.PdfDict{"Filter": ast.PdfArray{ast.PdfName("ASCIIHexDecode"), ast.PdfName("FlateDecode")}}, []byte(hex.EncodeToString(zlibAt(t, zlib.BestSpeed, rgb)) + ">")},
		"predicted": {ast.PdfDict{"Filter": ast.PdfName("FlateDecode"), "DecodeParms": ast.PdfDict{
			"Predictor": ast.PdfInt(12), "Colors": ast.PdfInt(3), "Columns": ast.PdfInt(w),
		}}, zlibAt(t, zlib.NoCompression, predicted)},
		"1 bit":             {gray, bits},
		"few colours":       {nil, zlibAt(t, zlib.NoCompression, few)},
		"few colours keyed": {keyed, few},
	} {
		dict := imageDict(w, h, c.extra)
		wantStats, want := recompressOne(t, dict, c.data, ImageRecompression{})
		gotStats, got := recompressOne(t, dict, c.data, ImageRecompression{Limits: models.Limits{MaxImagePixels: w*h - 1}})
		_, lazy := recompressOne(t, dict, c.data, ImageRecompression{Limits: models.Limits{MaxImagePixels: w*h - 1, MaxStreamBytes: 1}})
		if wantStats.Images != 1 || (name == "few colours keyed") != bytes.Contains(want, []byte("/Indexed")) || !reflect.DeepEqual(gotStats, wantStats) || !bytes.Equal(got, want) || !bytes.Equal(lazy, want) {
			t.Errorf("%s: by rows %+v, %d bytes, lazily %d; whole %+v, %d bytes", name, gotStats, len(got), len(lazy), wantStats, len(want))
		}
	}
}

// TestRecompressImagesByRowsNeverHoldsTheImage pins that an image past the
// image budget recompresses allocating less than half its samples, which
// the whole pass holds two and three times over: what it allocates is the
// compressors' state, as large for any image.
func TestRecompressImagesByRowsNeverHoldsTheImage(t *testing.T) {
	const w, h = 2000, 1500
	data := zlibAt(t, zlib.BestSpeed, gradientRGB(w, h))
	measure := func(lim models.Limits) uint64 {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		stats, _ := recompressOne(t, imageDict(w, h, ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}), data, ImageRecompression{Limits: lim})
		runtime.ReadMemStats(&after)
		if stats.Images != 1 {
			t.Fatalf("stats %+v, want one image recompressed", stats)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	whole, rows := measure(models.Limits{}), measure(models.Limits{MaxImagePixels: w*h - 1})
	t.Logf("allocated %d bytes whole, %d by rows", whole, rows)
	if rows > w*h*3/2 || rows > whole/4 {
		t.Errorf("by rows allocated %d bytes, want under half the %d bytes of samples and a quarter of the whole pass's", rows, w*h*3)
	}
}
