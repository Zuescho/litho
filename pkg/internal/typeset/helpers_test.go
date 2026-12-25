package typeset_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image"
	"image/color"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/embed"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/pdf"
)

// buildFace builds a TrueType face covering printable ASCII, each glyph a
// filled rectangle from the baseline up to 500 units (fontbuild), the
// space empty. Advances vary by character, scaled by scale percent, so two
// faces tell apart by width.
func buildFace(name string, scale int) *typeset.Face {
	glyphs := make([]fontbuild.Glyph, 0, 95)
	for r := rune(0x20); r <= 0x7E; r++ {
		adv := (400 + int(r%7)*50) * scale / 100
		glyphs = append(glyphs, fontbuild.Glyph{
			Name:    "g" + string('A'+r%26) + string('a'+r/26),
			Unicode: r,
			Advance: uint16(adv), //nolint:gosec // test advances stay under 2000
			Empty:   r == ' ',
		})
	}
	prog := fontbuild.TrueType{PostScriptName: name, Family: name, Subfamily: "Regular", Glyphs: glyphs, NotdefAdvance: 500}.Build()
	return &typeset.Face{Program: prog, Key: name}
}

var (
	sans  = buildFace("TypesetSans", 100)
	serif = buildFace("TypesetSerif", 130)
)

// run lays text out on one baseline from origin at its natural advances.
func run(t *testing.T, face *typeset.Face, size float64, origin typeset.Point, text string) *typeset.Text {
	t.Helper()
	f, err := embed.Load(t.Context(), face.Program)
	if err != nil {
		t.Fatalf("embed.Load: %v", err)
	}
	upem := float64(f.UnitsPerEm())
	x := 0.0
	out := &typeset.Text{Face: face, Size: size, Color: typeset.Black, Origin: origin, Glyphs: make([]typeset.Glyph, 0, len(text))}
	for _, r := range text {
		gid, ok := f.GID(r)
		if !ok {
			t.Fatalf("face %s lacks %q", face.Key, r)
		}
		w, _ := f.Width(gid)
		out.AddGlyph(gid, x, 0, string(r))
		x += float64(w) * size / upem
	}
	return out
}

func letter(content ...typeset.Fragment) *typeset.Page {
	return &typeset.Page{Width: 612, Height: 792, Content: content}
}

func write(t *testing.T, doc *typeset.Document) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := typeset.Write(context.Background(), doc, &buf, typeset.Options{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return buf.Bytes()
}

func open(t *testing.T, data []byte) *pdf.Reader {
	t.Helper()
	r, err := pdf.Open(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("pdf.Open: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// render draws page n at 72 dpi, one pixel per point, so pixel (x, y) is
// model point (x, y).
func render(t *testing.T, r *pdf.Reader, n int) image.Image {
	t.Helper()
	var img image.Image
	if err := r.RenderPage(context.Background(), n, func(drawn image.Image) error {
		img = drawn
		return nil
	}, pdf.WithRenderDPI(72)); err != nil {
		t.Fatalf("RenderPage: %v", err)
	}
	return img
}

func dark(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r < 0x4000 && g < 0x4000 && b < 0x4000
}

// inkIn counts the dark pixels of img in [x0, x1) by [y0, y1).
func inkIn(img image.Image, x0, y0, x1, y1 int) int {
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if dark(img.At(x, y)) {
				n++
			}
		}
	}
	return n
}

// near reports whether the pixel at (x, y) is within tol of want on every
// channel, in 8-bit units.
func near(img image.Image, x, y int, want color.NRGBA, tol int) bool {
	got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	d := func(a, b uint8) bool { return int(a)-int(b) <= tol && int(b)-int(a) <= tol }
	return d(got.R, want.R) && d(got.G, want.G) && d(got.B, want.B)
}

func rect(x, y, w, h float64) []typeset.PathOp {
	return []typeset.PathOp{
		{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + w, Y: y + h}}},
		{Kind: typeset.LineTo, P: [3]typeset.Point{{X: x, Y: y + h}}},
		{Kind: typeset.ClosePath},
	}
}

// pdfStream is one stream of a written file: its dictionary as the file
// spells it, and its bytes, decoded when they are Flate.
type pdfStream struct {
	dict string
	data []byte
}

// streamsOf returns the streams of out in file order.
func streamsOf(out []byte) []pdfStream {
	var all []pdfStream
	rest := out
	for {
		i := bytes.Index(rest, []byte("stream\r\n"))
		if i < 0 {
			return all
		}
		s := pdfStream{dict: string(rest[bytes.LastIndex(rest[:i], []byte(" obj\n"))+1 : i])}
		rest = rest[i+len("stream\r\n"):]
		j := bytes.Index(rest, []byte("\r\nendstream"))
		if j < 0 {
			return all
		}
		s.data = rest[:j]
		if zr, err := zlib.NewReader(bytes.NewReader(rest[:j])); err == nil {
			s.data, _ = io.ReadAll(zr)
		}
		all = append(all, s)
		rest = rest[j:]
	}
}

// inflated returns the decoded bytes of every stream of out the document
// draws from, one after the other, so a test can search content streams: the
// object streams and the cross-reference stream are left out.
func inflated(t *testing.T, out []byte) []byte {
	t.Helper()
	var all bytes.Buffer
	for _, s := range streamsOf(out) {
		if strings.Contains(s.dict, "/Type /ObjStm") || strings.Contains(s.dict, "/Type /XRef") || !strings.Contains(s.dict, "/FlateDecode") {
			continue
		}
		all.Write(s.data)
		all.WriteByte('\n')
	}
	return all.Bytes()
}

// objects returns out with the objects its object streams hold spelled as
// objects of their own after it, and the dictionaries of those streams taken
// out, so a test can search every dictionary of the file for what it holds and
// for what it lacks.
func objects(t *testing.T, out []byte) []byte {
	t.Helper()
	all := bytes.Clone(out)
	for _, s := range streamsOf(out) {
		if !strings.Contains(s.dict, "/Type /ObjStm") {
			continue
		}
		m := regexp.MustCompile(`/First (\d+) .*/N (\d+) `).FindStringSubmatch(s.dict)
		if m == nil {
			t.Fatalf("an object stream without /First or /N: %s", s.dict)
		}
		all = bytes.Replace(all, []byte(s.dict), nil, 1)
		first, _ := strconv.Atoi(m[1])
		header := strings.Fields(string(s.data[:first]))
		if want, _ := strconv.Atoi(m[2]); len(header) != 2*want {
			t.Fatalf("%d header fields in an object stream of %d objects", len(header), want)
		}
		for i := 0; i < len(header); i += 2 {
			start, _ := strconv.Atoi(header[i+1])
			end := len(s.data) - first
			if i+3 < len(header) {
				end, _ = strconv.Atoi(header[i+3])
			}
			all = fmt.Appendf(all, "%s 0 obj\n%s\nendobj\n", header[i], bytes.TrimSpace(s.data[first+start:first+end]))
		}
	}
	return all
}

// encode returns img as an image source, failing t when it does not
// encode.
func encode(t testing.TB, img image.Image) *typeset.ImageSource {
	t.Helper()
	src, err := typeset.EncodeImage(context.Background(), img)
	if err != nil {
		t.Fatalf("EncodeImage: %v", err)
	}
	return src
}

// jpegSource returns the JPEG file data as an image source, failing t
// when its header does not read.
func jpegSource(t testing.TB, data []byte) *typeset.ImageSource {
	t.Helper()
	src, err := typeset.JPEGImage(context.Background(), data)
	if err != nil {
		t.Fatalf("JPEGImage: %v", err)
	}
	return src
}
