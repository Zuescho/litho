package imagefile

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// bombTIFF returns a 100 by 100 gray TIFF whose one Deflate strip declares
// rows rows a strip and inflates to n zero bytes.
func bombTIFF(t *testing.T, rows uint32, n int) []byte {
	t.Helper()
	var z bytes.Buffer
	zw, err := zlib.NewWriterLevel(&z, zlib.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	zero := make([]byte, 1<<16)
	for written := 0; written < n; written += len(zero) {
		if _, err := zw.Write(zero); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	entries := [][3]uint32{{256, 4, 100}, {257, 4, 100}, {258, 3, 8}, {259, 3, 8}, {262, 3, 1}, {273, 4, 0}, {277, 3, 1}, {278, 4, rows}, {279, 4, uint32(z.Len())}}
	ifd := 8
	data := le.AppendUint32([]byte("II*\x00"), uint32(ifd))
	data = le.AppendUint16(data, uint16(len(entries)))
	strip := ifd + 2 + 12*len(entries) + 4
	for _, e := range entries {
		v := e[2]
		if e[0] == 273 {
			v = uint32(strip)
		}
		data = le.AppendUint16(data, uint16(e[0]))
		data = le.AppendUint16(data, uint16(e[1]))
		data = le.AppendUint32(data, 1)
		if e[1] == 3 {
			data = le.AppendUint32(data, v&0xFFFF)
		} else {
			data = le.AppendUint32(data, v)
		}
	}
	data = append(data, 0, 0, 0, 0)
	return append(data, z.Bytes()...)
}

// TestDecode_BoundsATIFFStripByItsPage checks that a strip whose
// RowsPerStrip passes the page's rows inflates no further than the page:
// golang.org/x/image/tiff bounds a strip's inflated bytes by RowsPerStrip,
// so a strip of 2^31 rows over a page of 100 would inflate its 64 MiB.
func TestDecode_BoundsATIFFStripByItsPage(t *testing.T) {
	data := bombTIFF(t, 1<<31-1, 64<<20)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	img, err := Decode(context.Background(), data)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b != image.Rect(0, 0, 100, 100) {
		t.Fatalf("decoded %v", b)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 8<<20 {
		t.Errorf("decoding allocated %d bytes", grew)
	}
}

// TestDecode_ChargesThePictureItReturns locks that a decoded picture stays
// charged at the layout of its own colour model, the bytes ReleaseImage
// gives back, and that a picture that does not decode leaves nothing
// charged.
func TestDecode_ChargesThePictureItReturns(t *testing.T) {
	t.Parallel()
	var rgba, frame bytes.Buffer
	if err := png.Encode(&rgba, image.NewNRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	// A GIF without a global colour table: its header names no colour
	// model, its frame a palette of one byte a pixel.
	p := image.NewPaletted(image.Rect(0, 0, 40, 30), color.Palette{color.Black, color.White})
	if err := gif.EncodeAll(&frame, &gif.GIF{Image: []*image.Paletted{p}, Delay: []int{0}}); err != nil {
		t.Fatal(err)
	}
	noTable := frame.Bytes()
	if noTable[10]&0x80 != 0 {
		t.Fatal("the GIF has a global colour table")
	}
	for _, tc := range []struct {
		name string
		data []byte
		held int64
	}{
		{"NRGBA PNG", rgba.Bytes(), 40 * 30 * 4},
		{"GIF frame", noTable, 40 * 30},
		{"truncated PNG", rgba.Bytes()[:60], 0},
	} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		img, err := Decode(ctx, tc.data)
		if (err != nil) != (tc.held == 0) {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := mem.Held(); got != tc.held {
			t.Errorf("%s: %d bytes held, want %d", tc.name, got, tc.held)
		}
		typeset.ReleaseImage(ctx, img)
		if got := mem.Held(); got != 0 {
			t.Errorf("%s: %d bytes held once released", tc.name, got)
		}
		done()
	}
}
