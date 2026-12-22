package recolor

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestReadRawSamplesJPXChannels reads a JPEG 2000 image of three colour
// channels in a space of one component: each pixel keeps its first channel
// (ISO 32000-1, 7.4.9).
func TestReadRawSamplesJPXChannels(t *testing.T) {
	data, err := os.ReadFile("../filter/testdata/rgba.jp2")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := open(t, buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 7] >>",
		fmt.Sprintf("<< /Subtype /Image /Width 9 /Height 7 /ColorSpace /DeviceGray /Filter /JPXDecode /Length %d >>\nstream\n%s\nendstream", len(data), data),
	}))
	obj, err := doc.Resolve(t.Context(), ast.PdfIndirectRef{ObjectNum: 4})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := readRawSamples(t.Context(), doc, obj.(ast.PdfStream), 9, 7, 1, 8)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for range 7 {
		for x := range 9 {
			want = append(want, byte(28*x))
		}
	}
	if !bytes.Equal(raw.data, want) || raw.rows != 7 {
		t.Errorf("%d rows of %v, want 7 of %v", raw.rows, raw.data, want)
	}
}
