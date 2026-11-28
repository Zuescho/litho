package metafile

import (
	"context"
	"encoding/binary"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"unicode/utf16"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

var (
	ahemOnce  sync.Once
	ahemFonts *text.Fonts
	errAhem   error
)

// ahem returns an index holding the Ahem font alone, whose glyphs are full
// em squares, ascent 0.8 em.
func ahem(t testing.TB) *text.Fonts {
	t.Helper()
	ahemOnce.Do(func() {
		ahemFonts, errAhem = text.NewFonts(context.Background(), nil, []string{filepath.Join("..", "layout", "testdata")})
	})
	if errAhem != nil {
		t.Fatalf("indexing Ahem: %v", errAhem)
	}
	return ahemFonts
}

// emfBuilder writes an EMF record by record: a header whose frame is
// frame (in device units at 1 unit a millimetre's hundredth... see
// header), then the records added, then EOF.
type emfBuilder struct {
	recs [][]byte
	// device and mm are the reference device's pixels and millimetres.
	device, mm [2]int32
	// bounds and frame are the header's rectangles.
	bounds, frame [4]int32
}

// newEMF returns a builder whose reference device is 100 pixels to 10
// millimetres (10 a millimetre) and whose frame covers device pixels 0 to
// w by 0 to h.
func newEMF(w, h int32) *emfBuilder {
	return &emfBuilder{
		device: [2]int32{100, 100},
		mm:     [2]int32{10, 10},
		bounds: [4]int32{0, 0, w - 1, h - 1},
		frame:  [4]int32{0, 0, w * 10, h * 10},
	}
}

// le appends little-endian values: int32, uint32, int16, uint16, float32
// and byte slices.
func le(vals ...any) []byte {
	var b []byte
	for _, v := range vals {
		switch x := v.(type) {
		case int:
			b = binary.LittleEndian.AppendUint32(b, uint32(int32(x)))
		case int32:
			b = binary.LittleEndian.AppendUint32(b, uint32(x))
		case uint32:
			b = binary.LittleEndian.AppendUint32(b, x)
		case int16:
			b = binary.LittleEndian.AppendUint16(b, uint16(x))
		case uint16:
			b = binary.LittleEndian.AppendUint16(b, x)
		case float32:
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
		case []byte:
			b = append(b, x...)
		default:
			panic("le: unsupported value")
		}
	}
	return b
}

// add appends a record of type typ with the body body, padded to four
// bytes.
func (e *emfBuilder) add(typ uint32, body ...any) *emfBuilder {
	b := le(body...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	e.recs = append(e.recs, append(le(typ, uint32(8+len(b))), b...))
	return e
}

// bytes returns the file.
func (e *emfBuilder) bytes() []byte {
	head := le(uint32(emrHeader), uint32(88),
		e.bounds[0], e.bounds[1], e.bounds[2], e.bounds[3],
		e.frame[0], e.frame[1], e.frame[2], e.frame[3],
		uint32(0x464D4520), uint32(0x10000), uint32(0), uint32(0), uint16(16), uint16(0),
		uint32(0), uint32(0), uint32(0),
		e.device[0], e.device[1], e.mm[0], e.mm[1])
	out := append([]byte(nil), head...)
	for _, r := range e.recs {
		out = append(out, r...)
	}
	return append(out, le(uint32(emrEOF), uint32(20), uint32(0), uint32(16), uint32(20))...)
}

// utf16le returns s in UTF-16LE.
func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// logFont returns a LogFontW of height h, weight w, face name face.
func logFont(h int32, w int32, face string) []byte {
	b := le(h, int32(0), int32(0), int32(0), w, []byte{0, 0, 0, 0, 0, 0, 0, 0})
	name := utf16le(face)
	name = append(name, make([]byte, 64-len(name))...)
	return append(b, name...)
}

// extTextOutW returns the body of an EMR_EXTTEXTOUTW record drawing s at
// (x, y) with the spacing dx, none when dx is nil.
func extTextOutW(x, y int32, s string, dx []int32) []any {
	str := utf16le(s)
	n := len([]rune(s))
	offStr := 8 + 16 + 12 + 40
	offDx := 0
	pad := (4 - len(str)%4) % 4
	if dx != nil {
		offDx = offStr + len(str) + pad
	}
	body := []any{int32(0), int32(0), int32(0), int32(0), uint32(1), float32(1), float32(1),
		x, y, uint32(n), uint32(offStr), uint32(0), int32(0), int32(0), int32(0), int32(0), uint32(offDx), str, make([]byte, pad)}
	for _, d := range dx {
		body = append(body, d)
	}
	return body
}

// parseOK parses data with Ahem, failing the test on an error.
func parseOK(t *testing.T, data []byte) *Picture {
	t.Helper()
	pic, err := Parse(context.Background(), data, Options{Fonts: ahem(t)})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return pic
}

// leaves returns the fragments of frags that are not groups, depth first,
// with the groups that hold each.
func leaves(frags []typeset.Fragment) []typeset.Fragment {
	var out []typeset.Fragment
	for _, f := range frags {
		if g, ok := f.(*typeset.Group); ok {
			out = append(out, leaves(g.Content)...)
			continue
		}
		out = append(out, f)
	}
	return out
}

// paths returns the paths among frags.
func paths(frags []typeset.Fragment) []*typeset.Path {
	var out []*typeset.Path
	for _, f := range leaves(frags) {
		if p, ok := f.(*typeset.Path); ok {
			out = append(out, p)
		}
	}
	return out
}

// texts returns the text runs among frags.
func texts(frags []typeset.Fragment) []*typeset.Text {
	var out []*typeset.Text
	for _, f := range leaves(frags) {
		if p, ok := f.(*typeset.Text); ok {
			out = append(out, p)
		}
	}
	return out
}

// bounds returns the bounding box of the points of p.
func bounds(p *typeset.Path) box {
	b := box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, op := range p.Ops {
		if op.Kind == typeset.ClosePath {
			continue
		}
		n := 1
		if op.Kind == typeset.CurveTo {
			n = 3
		}
		for _, q := range op.P[:n] {
			b = box{min(b.x0, q.X), min(b.y0, q.Y), max(b.x1, q.X), max(b.y1, q.Y)}
		}
	}
	return b
}

// near reports whether a and b differ by less than 1e-6.
func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// nearBox reports whether two boxes are near.
func nearBox(a, b box) bool {
	return near(a.x0, b.x0) && near(a.y0, b.y0) && near(a.x1, b.x1) && near(a.y1, b.y1)
}

// wmfBuilder writes a placeable WMF.
type wmfBuilder struct {
	recs [][]byte
	bbox [4]int16
	inch uint16
}

// add appends a record of function fn with 16-bit parameters.
func (w *wmfBuilder) add(fn uint16, params ...any) *wmfBuilder {
	b := le(params...)
	if len(b)%2 != 0 {
		b = append(b, 0)
	}
	w.recs = append(w.recs, append(le(uint32(3+len(b)/2), fn), b...))
	return w
}

// bytes returns the file.
func (w *wmfBuilder) bytes() []byte {
	out := le(uint32(placeableKey), uint16(0), w.bbox[0], w.bbox[1], w.bbox[2], w.bbox[3], w.inch, uint32(0), uint16(0))
	out = append(out, le(uint16(1), uint16(9), uint16(0x300), uint32(0), uint16(8), uint32(0), uint16(0))...)
	for _, r := range w.recs {
		out = append(out, r...)
	}
	return append(out, le(uint32(3), uint16(0))...)
}
