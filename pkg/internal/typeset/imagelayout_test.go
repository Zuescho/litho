package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// rowsOf hands out the rows of samples, each n bytes.
func rowsOf(samples []byte, n int) func(int, func([]byte) error) error {
	return func(y int, put func([]byte) error) error { return put(samples[y*n : (y+1)*n]) }
}

// TestEncodeLayout_WritesTheImageDictionaryOfTheLayout checks the image
// dictionary each layout writes (ISO 32000-1, 8.9.5.1, Table 89): its
// depth, its colour space, its soft mask's depth or its colour key mask,
// its profile, written once for two images.
func TestEncodeLayout_WritesTheImageDictionaryOfTheLayout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	icc := imagetest.ICCProfile("RGB ", 2)
	indexed, err := typeset.EncodeLayout(ctx, 9, 2, typeset.ImageLayout{BitsPerComponent: 2, Components: 1, Palette: []byte{255, 0, 0, 0, 255, 0, 0, 0, 255}, ICC: icc, AlphaBits: 8, Transparent: []int{1, 2}},
		rowsOf(make([]byte, 6), 3), rowsOf(make([]byte, 18), 9))
	if err != nil {
		t.Fatal(err)
	}
	deep, err := typeset.EncodeLayout(ctx, 2, 2, typeset.ImageLayout{BitsPerComponent: 16, Components: 3, ICC: icc, AlphaBits: 16},
		rowsOf(make([]byte, 24), 12), rowsOf(make([]byte, 8), 4))
	if err != nil {
		t.Fatal(err)
	}
	doc := &typeset.Document{Pages: []*typeset.Page{{Width: 100, Height: 100, Content: []typeset.Fragment{
		&typeset.Image{Rect: typeset.Rect{Width: 50, Height: 50}, Source: indexed},
		&typeset.Image{Rect: typeset.Rect{X: 50, Width: 50, Height: 50}, Source: deep},
	}}}}
	out := write(t, doc)
	for _, want := range []string{"/Indexed", "/ICCBased", "/BitsPerComponent 2", "/BitsPerComponent 16", "/SMask", "/Mask [1 2]"} {
		if !bytes.Contains(objects(t, out), []byte(want)) {
			t.Errorf("the PDF lacks %s", want)
		}
	}
	if n := bytes.Count(objects(t, out), []byte("/N 3")); n != 1 {
		t.Errorf("%d profile streams, want one for both images", n)
	}
}

// TestEncodeLayout_RefusesALayoutNoDictionaryDescribes checks the layouts
// refused: a depth Table 89 does not list, a palette over colours, a row
// of the wrong length, a JPEG 2000 layout over samples, transparent
// indices with no palette or past it.
func TestEncodeLayout_RefusesALayoutNoDictionaryDescribes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		l    typeset.ImageLayout
		row  int
	}{
		{"3 bits", typeset.ImageLayout{BitsPerComponent: 3, Components: 1}, 1},
		{"palette over rgb", typeset.ImageLayout{BitsPerComponent: 8, Components: 3, Palette: []byte{1, 2, 3}}, 6},
		{"short row", typeset.ImageLayout{BitsPerComponent: 8, Components: 3}, 5},
		{"jpx over samples", typeset.ImageLayout{BitsPerComponent: 8, Components: 1, JPX: true}, 2},
		{"transparent without a palette", typeset.ImageLayout{BitsPerComponent: 8, Components: 1, AlphaBits: 8, Transparent: []int{0, 0}}, 2},
		{"transparent past the palette", typeset.ImageLayout{BitsPerComponent: 8, Components: 1, Palette: []byte{1, 2, 3}, AlphaBits: 8, Transparent: []int{0, 1}}, 2},
		{"transparent without an alpha", typeset.ImageLayout{BitsPerComponent: 8, Components: 1, Palette: []byte{1, 2, 3}, Transparent: []int{0, 0}}, 2},
	} {
		_, err := typeset.EncodeLayout(ctx, 2, 1, tc.l, rowsOf(make([]byte, tc.row), tc.row), nil)
		if !errors.Is(err, typeset.ErrInvalidImage) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// TestJPXImage_WritesTheFileAsItIs checks a JP2 file is written by
// JPXDecode without a colour space, the file's own applying (Table 89).
func TestJPXImage_WritesTheFileAsItIs(t *testing.T) {
	t.Parallel()
	data := imagetest.JPX(image.NewGray(image.Rect(0, 0, 5, 3)), imagetest.JPXOptions{})
	src, err := typeset.JPXImage(context.Background(), data, 5, 3, typeset.ImageLayout{Components: 1})
	if err != nil {
		t.Fatal(err)
	}
	out := write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 10, Height: 10, Content: []typeset.Fragment{&typeset.Image{Rect: typeset.Rect{Width: 5, Height: 3}, Source: src}}}}})
	if !bytes.Contains(objects(t, out), []byte("/JPXDecode")) || !bytes.Contains(out, data) {
		t.Error("the JP2 file is not written as it is")
	}
	if _, err := typeset.JPXImage(context.Background(), data, 6, 3, typeset.ImageLayout{Components: 1}); !errors.Is(err, typeset.ErrInvalidImage) {
		t.Errorf("a size the file does not have: %v", err)
	}
}

// TestJPEGImage_InvertsAdobeCMYK checks which four-component JPEGs are read
// inverted: those with an Adobe marker, whose samples are stored inverted
// whether their transform says CMYK or YCCK, and no other. The file is written
// as it is, and a marked one decodes to its colours, as a picture with an
// effect needs.
func TestJPEGImage_InvertsAdobeCMYK(t *testing.T) {
	t.Parallel()
	ink := color.CMYK{C: 200, M: 40, Y: 90, K: 20}
	img := image.NewCMYK(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = [4]byte{ink.C, ink.M, ink.Y, ink.K}[i%4]
	}
	cmyk := imagetest.JPEG(img, imagetest.JPEGOptions{Components: 4})
	at := bytes.Index(cmyk, []byte("\xFF\xEE\x00\x0EAdobe"))
	if at < 0 {
		t.Fatal("the fixture has no Adobe segment")
	}
	ycck := bytes.Clone(cmyk)
	ycck[at+15] = 2
	unmarked := append(bytes.Clone(cmyk[:at]), cmyk[at+16:]...)
	for _, tc := range []struct {
		name     string
		data     []byte
		inverted bool
	}{
		{"Adobe CMYK", cmyk, true},
		{"Adobe YCCK", ycck, true},
		{"unmarked CMYK", unmarked, false},
		{"RGB", imagetest.JPEG(img, imagetest.JPEGOptions{Components: 3}), false},
	} {
		src := jpegSource(t, tc.data)
		out := write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 10, Height: 10, Content: []typeset.Fragment{
			&typeset.Image{Rect: typeset.Rect{Width: 10, Height: 10}, Source: src},
		}}}})
		if got := bytes.Contains(objects(t, out), []byte("/Decode [1 0 1 0 1 0 1 0]")); got != tc.inverted {
			t.Errorf("%s: inverted %t, want %t", tc.name, got, tc.inverted)
		}
		if !bytes.Contains(out, tc.data) {
			t.Errorf("%s: the PDF does not hold the file as it is", tc.name)
		}
	}

	decoded, err := jpegSource(t, cmyk).Decode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got, ok := decoded.At(4, 4).(color.CMYK)
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 3 }
	if !ok || !near(got.C, ink.C) || !near(got.M, ink.M) || !near(got.Y, ink.Y) || !near(got.K, ink.K) {
		t.Errorf("decoded to %v, want about %v", decoded.At(4, 4), ink)
	}
}
