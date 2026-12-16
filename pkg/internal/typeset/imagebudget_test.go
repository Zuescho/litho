package typeset_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// progressiveJPEG is a 1,024 by 1,024 Y'CbCr 4:4:4 progressive JPEG cut
// after the header of its first scan.
var progressiveJPEG = mustHex("ffd8ffe000104a46494600010100000100010000ffdb004300100b0c0e0c0a100e0d0e1211101318281a181616183123251d283a333d3c3933383740485c4e404457453738506d51575f626768673e4d71797064785c656763ffdb0043011112121815182f1a1a2f634238426363636363636363636363636363636363636363636363636363636363636363636363636363636363636363636363636363ffc20011080400040003011100021101031101ffc4001500010100000000000000000000000000000005ffc400160101010100000000000000000000000000000102ffda000c030100021003100000018772000000000000ffd9")

// mustHex decodes the hexadecimal s.
func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// TestDecoderScratch_SizesWhatTheDecoderHoldsBesideThePicture locks the
// bytes an interlaced PNG's largest pass and a progressive JPEG's
// coefficients take, and that other files take none.
func TestDecoderScratch_SizesWhatTheDecoderHoldsBesideThePicture(t *testing.T) {
	t.Parallel()
	var flat, base bytes.Buffer
	if err := png.Encode(&flat, image.NewNRGBA(image.Rect(0, 0, 10, 7))); err != nil {
		t.Fatal(err)
	}
	interlaced := bytes.Clone(flat.Bytes())
	interlaced[28] = 1 // IHDR's interlace method; DecoderScratch reads the header alone
	if err := jpeg.Encode(&base, image.NewGray(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		w, h int
		m    color.Model
		want int64
	}{
		{"interlaced PNG", interlaced, 10, 7, color.NRGBAModel, 10 * 4 * 4},
		{"PNG", flat.Bytes(), 10, 7, color.NRGBAModel, 0},
		// 128 by 128 blocks of each of three components, 256 bytes each.
		{"progressive JPEG", progressiveJPEG, 1024, 1024, color.YCbCrModel, 3 * 128 * 128 * 256},
		{"baseline JPEG", base.Bytes(), 64, 64, color.GrayModel, 0},
		{"JPEG cut before its frame", progressiveJPEG[:bytes.Index(progressiveJPEG, []byte{0xFF, 0xC2})+4], 1024, 1024, color.YCbCrModel, 0},
	} {
		if got := typeset.DecoderScratch(tc.data, tc.w, tc.h, tc.m); got != tc.want {
			t.Errorf("%s: %d bytes, want %d", tc.name, got, tc.want)
		}
	}
}

// TestImageSourceDecode_ChargesAProgressiveJPEGsCoefficients locks that
// decoding a progressive JPEG source charges its coefficients before
// image/jpeg allocates them: under a budget that holds the picture alone
// the decode is refused, having allocated neither.
func TestImageSourceDecode_ChargesAProgressiveJPEGsCoefficients(t *testing.T) {
	src, err := typeset.JPEGImage(context.Background(), progressiveJPEG)
	if err != nil {
		t.Fatal(err)
	}
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 8 << 20})
	defer done()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err = src.Decode(ctx)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("decoding: %v, want the budget's refusal", err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 2<<20 {
		t.Errorf("decoding allocated %d bytes", grew)
	}
}
