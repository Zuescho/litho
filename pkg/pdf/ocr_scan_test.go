package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// picturePagePDF builds a page of attrs, its boxes and rotation, running draw.
// Its resources name the layer /Off, which is off, and those of these XObjects
// that draw mentions, in a comment even: /Gray, a grey image of 20 by 20
// pixels, /Strip, one of 40 by 2, /Mask, a stencil mask of 16 by 16, and /Fm, a
// form drawing /Gray over 200 by 200 points.
func picturePagePDF(attrs, draw string) []byte {
	stream := func(dict, data string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
	}
	var listed strings.Builder
	for i, name := range []string{"/Gray", "/Mask", "/Fm", "/Off", "/Strip"} {
		if name != "/Off" && strings.Contains(draw, name) {
			fmt.Fprintf(&listed, "%s %d 0 R ", name, 5+i)
		}
	}
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [8 0 R] /D << /OFF [8 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R " + attrs + " /Contents 4 0 R /Resources << /XObject << " + listed.String() + ">> /Properties << /Off 8 0 R >> >> >>",
		stream("", draw),
		stream("/Type /XObject /Subtype /Image /Width 20 /Height 20 /ColorSpace /DeviceGray /BitsPerComponent 8", strings.Repeat("(", 400)),
		stream("/Type /XObject /Subtype /Image /Width 16 /Height 16 /ImageMask true /BitsPerComponent 1", strings.Repeat("(", 32)),
		stream("/Type /XObject /Subtype /Form /BBox [0 0 200 200] /Resources << /XObject << /Gray 5 0 R >> >>", "q 200 0 0 200 0 0 cm /Gray Do Q"),
		"<< /Type /OCG /Name (Off) >>",
		stream("/Type /XObject /Subtype /Image /Width 40 /Height 2 /ColorSpace /DeviceGray /BitsPerComponent 8", strings.Repeat("(", 80)),
	})
}

// TestOCR_AScanIsWhatItsPicturesCover pins which pages without text go to the
// OCR engine, from ExtractText and ExtractMarkdown alike: those the pictures
// they draw cover, however many hold the scan, and not those that only list a
// picture of the page's proportions or draw it small, hidden or off the page.
// With no engine ExtractText asks for OCR on the same pages.
func TestOCR_AScanIsWhatItsPicturesCover(t *testing.T) {
	t.Parallel()
	const square = "/MediaBox [0 0 200 200]"
	repeat := func(n int, cell func(i int) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(cell(i))
		}
		return b.String()
	}
	const inline = "BI /W 4 /H 1 /CS /G /BPC 8 ID (((( EI Q\n"
	// pageDrawn is the 200 by 200 points page at 300 dpi.
	const pageDrawn = "834x834"
	for _, tc := range []struct {
		name, attrs, draw string
		// want is the size of the image the engine is handed, empty when the
		// page is no scan.
		want string
	}{
		{"one image", square, "q 200 0 0 200 0 0 cm /Gray Do Q", "20x20"},
		{"strips", square, repeat(20, func(i int) string {
			return fmt.Sprintf("q 200 0 0 10 0 %d cm /Strip Do Q\n", 10*i)
		}), pageDrawn},
		{"tiles", square, repeat(16, func(i int) string {
			return fmt.Sprintf("q 50 0 0 50 %d %d cm /Strip Do Q\n", 50*(i%4), 50*(i/4))
		}), pageDrawn},
		{"strips on a rotated page", "/MediaBox [0 0 400 100] /Rotate 90", repeat(20, func(i int) string {
			return fmt.Sprintf("q 0 100 -20 0 %d 0 cm /Strip Do Q\n", 20*(i+1))
		}), "417x1667"},
		{"a stencil mask", square, "0 g q 200 0 0 200 0 0 cm /Mask Do Q", "16x16"},
		{"an inline image", square, "q 200 0 0 200 0 0 cm " + inline, pageDrawn},
		{"inline strips", square, repeat(20, func(i int) string {
			return fmt.Sprintf("q 200 0 0 10 0 %d cm ", 10*i) + inline
		}), pageDrawn},
		{"an image in a form", square, "/Fm Do", pageDrawn},
		{"one image, another off the page", square, "q 200 0 0 200 0 0 cm /Gray Do Q q 50 0 0 50 500 0 cm /Mask Do Q", "20x20"},
		{"a scan with its margins trimmed, 60 %", square, "q 155 0 0 155 22 22 cm /Gray Do Q", "20x20"},
		{"an image over just 40 % of the page", square, "q 200 0 0 82 0 0 cm /Gray Do Q", "20x20"},
		{"an image over just less than 40 %", square, "q 200 0 0 78 0 0 cm /Gray Do Q", ""},
		{"a small logo of the page's proportions", square, "q 20 0 0 20 90 90 cm /Gray Do Q", ""},
		{"a logo over vector art", square, "0.5 g 0 0 200 200 re f q 20 0 0 20 90 90 cm /Gray Do Q", ""},
		{"an image outside the crop box", "/MediaBox [0 0 500 500] /CropBox [0 0 200 200]", "q 200 0 0 200 300 0 cm /Gray Do Q", ""},
		{"an image over the crop box alone", "/MediaBox [0 0 900 900] /CropBox [100 100 300 300]", "q 200 0 0 200 100 100 cm /Gray Do Q", "20x20"},
		{"images never drawn", square, "0 0 10 10 re f % /Gray", ""},
		{"an image in a layer that is off", square, "/OC /Off BDC q 200 0 0 200 0 0 cm /Gray Do Q EMC", ""},
		{"an image clipped to a corner", square, "q 0 0 20 20 re W n 200 0 0 200 0 0 cm /Gray Do Q", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := picturePagePDF(tc.attrs, tc.draw)
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithOCREngine(&sizeOCR{}))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			if text, err := r.ExtractText(ctx, 1); err != nil || text != tc.want {
				t.Errorf("ExtractText = %q, %v; want %q", text, err, tc.want)
			}
			if md, err := r.ExtractMarkdown(ctx, nil); err != nil || strings.TrimSpace(md) != tc.want {
				t.Errorf("ExtractMarkdown = %q, %v; want %q", md, err, tc.want)
			}

			bare, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer bare.Close()
			if _, err := bare.ExtractText(ctx, 1); errors.Is(err, ErrRequiresOCR) != (tc.want != "") || (err != nil && tc.want == "") {
				t.Errorf("ExtractText with no engine: %v, want a request for OCR: %v", err, tc.want != "")
			}
		})
	}
}

// TestOCR_ALoneScanReachesTheEngineAsTheReaderSeesIt pins when a page of one
// image hands over the image itself: only when the page's /Rotate and the
// image's placement together show it as it is stored. Turned or mirrored, the
// page is drawn instead.
func TestOCR_ALoneScanReachesTheEngineAsTheReaderSeesIt(t *testing.T) {
	t.Parallel()
	const image, drawn = "20x20", "834x834"
	for _, tc := range []struct {
		name   string
		rotate int
		place  string
		want   string
	}{
		{"upright", 0, "200 0 0 200 0 0 cm", image},
		{"upright, wider than high", 0, "200 0 0 120 0 0 cm", image},
		{"a degree askew", 0, "200 3.5 -3.5 200 0 0 cm", image},
		{"/Rotate 90", 90, "200 0 0 200 0 0 cm", drawn},
		{"/Rotate 180", 180, "200 0 0 200 0 0 cm", drawn},
		{"/Rotate 270", 270, "200 0 0 200 0 0 cm", drawn},
		{"/Rotate 360", 360, "200 0 0 200 0 0 cm", image},
		{"turned by its matrix", 0, "0 200 -200 0 200 0 cm", drawn},
		{"/Rotate 90 cancelled by the matrix", 90, "0 200 -200 0 200 0 cm", image},
		{"/Rotate -90 cancelled by the matrix", -90, "0 -200 200 0 0 200 cm", image},
		{"/Rotate 180 cancelled by the matrix", 180, "-200 0 0 -200 200 200 cm", image},
		{"/Rotate 90 doubled by the matrix", 90, "0 -200 200 0 0 200 cm", drawn},
		{"mirrored left to right", 0, "-200 0 0 200 200 0 cm", drawn},
		{"a negative height alone, upside down", 0, "200 0 0 -200 0 200 cm", drawn},
		{"a negative height on a page that runs top down", 0, "1 0 0 -1 0 200 cm 200 0 0 -200 0 200 cm", image},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := picturePagePDF(fmt.Sprintf("/MediaBox [0 0 200 200] /Rotate %d", tc.rotate), "q "+tc.place+" /Gray Do Q")
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)), WithOCREngine(&sizeOCR{}))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			if text, err := r.ExtractText(ctx, 1); err != nil || text != tc.want {
				t.Errorf("ExtractText = %q, %v; want %q", text, err, tc.want)
			}
		})
	}
}
