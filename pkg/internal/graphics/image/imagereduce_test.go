package image

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestReduceImageAt_AveragesBoxesInTheColourSpace pins the reduced reading
// of an image past the image budget: each pixel the rounded mean of its box,
// samples stretched to 8 bits as the decoder stretches them, the first
// sample of each box for an Indexed image with its /Decode stretched alike,
// and missing data read as zero samples.
func TestReduceImageAt_AveragesBoxesInTheColourSpace(t *testing.T) {
	t.Parallel()
	const img = "/Type /XObject /Subtype /Image /Width 4 /Height 2 "
	cases := []struct {
		name   string
		dict   string
		data   []byte
		want   []byte
		decode ast.PdfObject
	}{
		{"rgb", img + "/ColorSpace /DeviceRGB /BitsPerComponent 8",
			[]byte{0, 0, 0, 10, 20, 30, 100, 0, 0, 200, 0, 0, 2, 4, 6, 0, 0, 0, 0, 0, 0, 0, 1, 0},
			[]byte{3, 6, 9, 75, 0, 0}, nil},
		{"16-bit grey", img + "/ColorSpace /DeviceGray /BitsPerComponent 16",
			[]byte{0, 9, 1, 9, 2, 9, 3, 9, 4, 9, 5, 9, 6, 9, 7, 9},
			[]byte{3, 5}, nil}, // high bytes 0 1 4 5 and 2 3 6 7, rounded half up
		{"2-bit grey", img + "/ColorSpace /DeviceGray /BitsPerComponent 2",
			[]byte{0b00_11_01_10, 0b11_11_00_00},
			[]byte{191, 64}, nil}, // (0+255+255+255)/4 and (85+170+0+0)/4
		{"indexed", img + "/ColorSpace [/Indexed /DeviceRGB 3 <000000FF000000FF000000FF>] /BitsPerComponent 2 /Decode [0 3]",
			[]byte{0b10_00_01_11, 0},
			[]byte{2, 1}, ast.PdfArray{ast.PdfReal(0), ast.PdfReal(255)}},
		{"short", img + "/ColorSpace /DeviceGray /BitsPerComponent 8",
			[]byte{100, 100, 40, 40},
			[]byte{50, 20}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, doc, stream := maskDoc(t, tc.dict, tc.data, 4)
			got, ok, err := ReduceImageAt(ctx, doc, "I", stream, 2, 1, doc.Limits().MaxImagePixels)
			if err != nil || !ok {
				t.Fatalf("ReduceImageAt: %v, %v", ok, err)
			}
			d := got.Dict
			if d["Width"] != ast.PdfInt(2) || d["Height"] != ast.PdfInt(1) || d["BitsPerComponent"] != ast.PdfInt(8) || d["Filter"] != nil {
				t.Fatalf("dict %v", d)
			}
			data, err := got.Bytes(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, tc.want) {
				t.Errorf("samples %v, want %v", data, tc.want)
			}
			if tc.decode != nil && !equalReals(d["Decode"], tc.decode) {
				t.Errorf("Decode %v, want %v", d["Decode"], tc.decode)
			}
		})
	}
}

// TestAccumulateImageRow_LastBoxIsNarrower pins the box each sample of a row
// adds to where the columns of a box do not divide the row: columns 0 to 2
// and 3 to 4, at each depth.
func TestAccumulateImageRow_LastBoxIsNarrower(t *testing.T) {
	t.Parallel()
	for bpc, row := range map[int][]byte{
		4:  {0x12, 0x34, 0x56, 0x78, 0x9a},
		8:  {17, 34, 51, 68, 85, 102, 119, 136, 153, 170},
		16: {17, 1, 34, 1, 51, 1, 68, 1, 85, 1, 102, 1, 119, 1, 136, 1, 153, 1, 170, 1},
	} {
		sums := []uint64{1, 0, 0, 0}
		accumulateImageRow(sums, row, 5, 2, bpc, 3)
		if want := []uint64{1 + 17 + 51 + 85, 34 + 68 + 102, 119 + 153, 136 + 170}; !slices.Equal(sums, want) {
			t.Errorf("%d bits: sums %v, want %v", bpc, sums, want)
		}
	}
}

func equalReals(a, b ast.PdfObject) bool {
	x, ok1 := a.(ast.PdfArray)
	y, ok2 := b.(ast.PdfArray)
	if !ok1 || !ok2 || len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// TestReduceImageAt_KeepsOrRefuses: an image within the budget comes back
// as it is; one past it that the reading cannot reduce is refused with
// ErrImageTooLarge, as the decoder refuses it.
func TestReduceImageAt_KeepsOrRefuses(t *testing.T) {
	t.Parallel()
	const img = "/Type /XObject /Subtype /Image /Width 4 /Height 2 /BitsPerComponent 8 "
	ctx, doc, stream := maskDoc(t, img+"/ColorSpace /DeviceGray", make([]byte, 8), 8)
	if got, ok, err := ReduceImageAt(ctx, doc, "I", stream, 1, 1, doc.Limits().MaxImagePixels); err != nil || ok || got.Dict == nil {
		t.Errorf("within the budget: %v, %v", ok, err)
	}
	for _, dict := range []string{
		img + "/ColorSpace /DeviceGray /Filter /DCTDecode",
		img + "/ColorSpace /DeviceGray /Mask [0 10]",
		img + "/ColorSpace /Pattern",
	} {
		ctx, doc, stream := maskDoc(t, dict, make([]byte, 8), 4)
		if _, ok, err := ReduceImageAt(ctx, doc, "I", stream, 2, 1, doc.Limits().MaxImagePixels); ok || !errors.Is(err, ErrImageTooLarge) {
			t.Errorf("%s: %v, %v", dict, ok, err)
		}
	}
}
