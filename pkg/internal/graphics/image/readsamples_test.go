package image

import (
	"bytes"
	"compress/zlib"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestDecodeImage_ReadsTheSamplesOnce pins that the decoded samples of an
// image are read into one allocation of their size, whether the stream is
// decoded whole (unfiltered here) or streamed (FlateDecode): a 512 x 512
// DeviceRGB image allocates its 786,432 samples once, the 1 MiB of its RGBA
// pixels, and little else. Read by doubling a buffer, the samples cost about
// twice their size again, and the copy.
//
// Not parallel, so no other test allocates while the heap is measured.
//
// # Corpus evidence
//
//   - pdfjs issue17061.pdf: reading the samples of 840 images allocated
//     2.5 GB of the 11.6 GB its images take to decode.
func TestDecodeImage_ReadsTheSamplesOnce(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes what a decode allocates")
	}
	const side = 512
	samples := bytes.Repeat([]byte{10, 200, 30}, side*side)
	var deflated bytes.Buffer
	zw := zlib.NewWriter(&deflated)
	if _, err := zw.Write(samples); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, extra string
		data        []byte
	}{
		{"unfiltered", "", samples},
		{"FlateDecode", "/Filter /FlateDecode ", deflated.Bytes()},
	} {
		ctx, doc, page := imagePDF(t, packedImagePDF(side, side, 8, "/DeviceRGB", tc.extra, tc.data))
		const decodes = 4
		var total uint64
		for range decodes {
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if _, err := DecodeImage(ctx, doc, page, ast.PdfName("Im0")); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			runtime.ReadMemStats(&after)
			total += after.TotalAlloc - before.TotalAlloc
		}
		t.Logf("%s: %d bytes a decode", tc.name, total/decodes)
		// The samples, the pixels and 512 KiB for the stream's own reading.
		if limit := uint64(len(samples) + 4*side*side + 1<<19); total/decodes > limit {
			t.Errorf("%s: a decode allocates %d bytes, want at most %d: the samples are read more than once", tc.name, total/decodes, limit)
		}
	}
}
