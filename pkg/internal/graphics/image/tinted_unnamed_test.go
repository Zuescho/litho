package image

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/icc"
)

// TestTintAlternateNamesNoSpace reads a Separation space whose alternate is
// a name that is no colour space, as an image's and as a fill's, through the
// device space of the tint transform's outputs. An alternate that ISO
// 32000-1, 8.6.6.4 forbids or that lacks its parameters stays refused.
func TestTintAlternateNamesNoSpace(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		scenario   string
		alternate  string
		c0, c1     string
		wantRefuse bool
		want       [3]uint8
	}{
		{"one output reads as DeviceGray", "/Spot", "[1]", "[0.2]", false, [3]uint8{51, 51, 51}},
		{"three outputs read as DeviceRGB", "/Spot", "[1 1 1]", "[1 0.4 0]", false, [3]uint8{255, 102, 0}},
		{"four outputs read as DeviceCMYK", "/Black", "[0 0 0 0]", "[0 0 0 1]", false, [3]uint8{35, 31, 32}},
		{"two outputs are no device space", "/Spot", "[1 1]", "[0 0]", true, [3]uint8{}},
		{"a Pattern alternate", "/Pattern", "[1 1 1]", "[0 0 0]", true, [3]uint8{}},
		{"a Lab alternate without parameters", "/Lab", "[1 1 1]", "[0 0 0]", true, [3]uint8{}},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()

			cs := "[/Separation /Spot " + tc.alternate + " 5 0 R]"
			objs := append(tintedImagePDF(cs, []byte{255, 255, 255, 255}),
				"<< /FunctionType 2 /Domain [0 1] /C0 "+tc.c0+" /C1 "+tc.c1+" /N 1 >>")
			ctx, doc, page := imagePDF(t, objs)

			img, err := DecodeImage(ctx, doc, page, ast.PdfName("Im0"))
			if refused := err != nil; refused != tc.wantRefuse {
				t.Fatalf("DecodeImage: %v, want refused %v", err, tc.wantRefuse)
			}
			arr := ast.PdfArray{ast.PdfName("Separation"), ast.PdfName("Spot"), ast.PdfName(tc.alternate[1:]), ast.PdfIndirectRef{ObjectNum: 5}}
			sc, errSC := NewSampleColor(ctx, doc, arr, nil, nil, icc.RelativeColorimetric)
			if refused := errSC != nil; refused != tc.wantRefuse {
				t.Fatalf("NewSampleColor: %v, want refused %v", errSC, tc.wantRefuse)
			}
			if tc.wantRefuse {
				return
			}
			r, g, b, _ := img.At(0, 0).RGBA()
			if got := [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}; got != tc.want {
				t.Errorf("image pixel %v, want %v", got, tc.want)
			}
			px, err := sc.Convert([]byte{255})
			if err != nil {
				t.Fatalf("Convert: %v", err)
			}
			if got := [3]uint8{px.R, px.G, px.B}; got != tc.want {
				t.Errorf("fill colour %v, want %v", got, tc.want)
			}
		})
	}
}
