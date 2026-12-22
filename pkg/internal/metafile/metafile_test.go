package metafile

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestParse_FrameSizesThePicture checks the natural size and the mapping
// of an EMF's frame ([MS-EMF] 2.2.9): a frame of 20 by 10 millimetres is
// 56.69 by 28.35 points, and the device box it covers fills the rectangle
// a layout draws it in.
func TestParse_FrameSizesThePicture(t *testing.T) {
	e := newEMF(200, 100)
	e.add(emrRectangle, int32(0), int32(0), int32(200), int32(100))
	pic := parseOK(t, e.bytes())
	if !near(pic.Width, 20*72/25.4) || !near(pic.Height, 10*72/25.4) {
		t.Fatalf("size = %v by %v, want 56.69 by 28.35", pic.Width, pic.Height)
	}
	frags := pic.Draw(context.Background(), typeset.Rect{X: 10, Y: 20, Width: 400, Height: 50})
	g, ok := frags[0].(*typeset.Group)
	if !ok || g.Clip == nil {
		t.Fatalf("Draw = %#v, want one clipped group", frags)
	}
	if got := apply(g.Transform, pt{X: 200, Y: 100}); !near(got.X, 410) || !near(got.Y, 70) {
		t.Errorf("the frame's far corner lands at %v, want (410, 70)", got)
	}
}

// TestParse_PensAndBrushes checks that a rectangle fills with the selected
// brush and strokes with the selected pen ([MS-EMF] 2.3.7.7, 2.3.7.1), and
// that a null pen draws no stroke.
func TestParse_PensAndBrushes(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrCreatePen, uint32(1), uint32(psSolid), int32(4), int32(0), uint32(0x0000FF))
	e.add(emrCreateBrushIndirect, uint32(2), uint32(bsSolid), uint32(0xFF0000), uint32(0))
	e.add(emrSelectObject, uint32(1)).add(emrSelectObject, uint32(2))
	e.add(emrRectangle, int32(10), int32(10), int32(50), int32(50))
	e.add(emrSelectObject, uint32(0x80000008))
	e.add(emrEllipse, int32(60), int32(60), int32(90), int32(90))
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 2 {
		t.Fatalf("got %d paths, want 2", len(ps))
	}
	r := ps[0]
	if r.Fill == nil || r.Fill.Color != (typeset.Color{B: 1, A: 1}) {
		t.Errorf("rectangle fill = %+v, want blue", r.Fill)
	}
	if r.Stroke == nil || r.Stroke.Color != (typeset.Color{R: 1, A: 1}) || r.Stroke.Width != 4 {
		t.Errorf("rectangle stroke = %+v, want red, 4 wide", r.Stroke)
	}
	if !nearBox(bounds(r), box{10, 10, 50, 50}) {
		t.Errorf("rectangle bounds = %+v", bounds(r))
	}
	if ps[1].Stroke != nil || ps[1].Fill == nil {
		t.Errorf("ellipse under the null pen = %+v, want a fill alone", ps[1])
	}
	if b := bounds(ps[1]); !near(b.x0, 60) || !near(b.x1, 90) {
		t.Errorf("ellipse bounds = %+v", b)
	}
}

// TestParse_MappingModes checks that the window maps onto the viewport
// under MM_ANISOTROPIC and that MM_HIMETRIC turns the y axis up ([MS-EMF]
// 3.1.1.1.1).
func TestParse_MappingModes(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrSetMapMode, uint32(mmAnisotropic))
	e.add(emrSetWindowExtEx, int32(1000), int32(1000)).add(emrSetViewportExtEx, int32(100), int32(100))
	e.add(emrRectangle, int32(100), int32(200), int32(500), int32(600))
	e.add(emrSetMapMode, uint32(mmHiMetric))
	e.add(emrSetViewportOrgEx, int32(0), int32(100))
	e.add(emrRectangle, int32(0), int32(0), int32(100), int32(100))
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 2 {
		t.Fatalf("got %d paths, want 2", len(ps))
	}
	if b := bounds(ps[0]); !nearBox(b, box{10, 20, 50, 60}) {
		t.Errorf("anisotropic rectangle = %+v, want (10, 20, 50, 60)", b)
	}
	// One millimetre is 10 device pixels; y runs up from the viewport
	// origin at 100.
	if b := bounds(ps[1]); !nearBox(b, box{0, 90, 10, 100}) {
		t.Errorf("himetric rectangle = %+v, want (0, 90, 10, 100)", b)
	}
}

// TestParse_WorldTransform checks that SETWORLDTRANSFORM and
// MODIFYWORLDTRANSFORM's multiplications compose as GDI's row vectors do
// ([MS-EMF] 2.3.12.1, 2.3.12.2).
func TestParse_WorldTransform(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrSetWorldTransform, float32(2), float32(0), float32(0), float32(2), float32(0), float32(0))
	e.add(emrModifyWorldTransform, float32(1), float32(0), float32(0), float32(1), float32(5), float32(0), uint32(2))
	e.add(emrRectangle, int32(0), int32(0), int32(10), int32(10))
	ps := paths(parseOK(t, e.bytes()).frags)
	// Left multiplication translates first, then scales: x from 10 to 30.
	if len(ps) != 1 || !nearBox(bounds(ps[0]), box{10, 0, 30, 20}) {
		t.Fatalf("paths = %v, want one at (10, 0, 30, 20)", ps)
	}
}

// TestParse_SaveRestore checks that RESTOREDC brings back the pen SAVEDC
// saved ([MS-EMF] 2.3.11).
func TestParse_SaveRestore(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrSaveDC)
	e.add(emrSelectObject, uint32(0x80000008))
	e.add(emrRestoreDC, int32(-1))
	e.add(emrMoveToEx, int32(0), int32(0)).add(emrLineTo, int32(50), int32(50))
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 1 || ps[0].Stroke == nil {
		t.Fatalf("paths = %v, want the line stroked by the restored black pen", ps)
	}
}

// TestParse_ClipRect checks that INTERSECTCLIPRECT clips what follows and
// that a restore lifts it.
func TestParse_ClipRect(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrSaveDC)
	e.add(emrIntersectClipRect, int32(10), int32(10), int32(20), int32(20))
	e.add(emrRectangle, int32(0), int32(0), int32(50), int32(50))
	e.add(emrRestoreDC, int32(-1))
	e.add(emrRectangle, int32(0), int32(0), int32(50), int32(50))
	frags := parseOK(t, e.bytes()).frags
	if len(frags) != 2 {
		t.Fatalf("got %d fragments, want a clipped group and a path", len(frags))
	}
	g, ok := frags[0].(*typeset.Group)
	if !ok || g.Clip == nil || !nearBox(bounds(g.Clip), box{10, 10, 20, 20}) {
		t.Errorf("first = %#v, want a group clipped to (10, 10, 20, 20)", frags[0])
	}
	if _, ok := frags[1].(*typeset.Path); !ok {
		t.Errorf("second = %#v, want an unclipped path", frags[1])
	}
}

// TestParse_PathBracket checks that a path built between BEGINPATH and
// ENDPATH paints once, filled and stroked, by STROKEANDFILLPATH ([MS-EMF]
// 2.3.10).
func TestParse_PathBracket(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrBeginPath)
	e.add(emrMoveToEx, int32(0), int32(0))
	e.add(emrPolylineTo16, int32(0), int32(0), int32(0), int32(0), uint32(2), int16(50), int16(0), int16(50), int16(50))
	e.add(emrCloseFigure)
	e.add(emrEndPath)
	e.add(emrStrokeAndFillPath, int32(0), int32(0), int32(0), int32(0))
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 1 || ps[0].Fill == nil || ps[0].Stroke == nil {
		t.Fatalf("paths = %v, want one filled and stroked", ps)
	}
	ops := ps[0].Ops
	if len(ops) != 4 || ops[0].Kind != typeset.MoveTo || ops[3].Kind != typeset.ClosePath {
		t.Errorf("ops = %v, want move, two lines, close", ops)
	}
}

// TestParse_TextStaysText checks that EMR_EXTTEXTOUTW draws a text run of
// the string's glyphs, the font matched by name, at the spacing array's
// positions, the reference point on the top of the cell by default
// ([MS-EMF] 2.3.5.8, 2.1.32).
func TestParse_TextStaysText(t *testing.T) {
	e := newEMF(200, 100)
	e.add(emrExtCreateFontIndirectW, uint32(1), logFont(-20, 400, "Ahem"))
	e.add(emrSelectObject, uint32(1))
	e.add(emrSetBkMode, uint32(bkTransparent))
	e.add(emrSetTextColor, uint32(0x00FF00))
	e.add(emrExtTextOutW, extTextOutW(10, 30, "AB", []int32{30, 20})...)
	ts := texts(parseOK(t, e.bytes()).frags)
	if len(ts) != 1 {
		t.Fatalf("got %d text runs, want 1", len(ts))
	}
	r := ts[0]
	var s strings.Builder
	for gi := range r.Glyphs {
		s.WriteString(r.GlyphText(gi))
	}
	if s.String() != "AB" || r.Color != (typeset.Color{G: 1, A: 1}) || !near(r.Size, 20) {
		t.Errorf("run %q, colour %+v, size %v; want AB, green, 20", s.String(), r.Color, r.Size)
	}
	// The baseline sits 0.8 em, Ahem's ascent, under the reference point.
	if !near(r.Origin.X+r.Glyphs[0].X, 10) || !near(r.Origin.X+r.Glyphs[1].X, 40) || !near(r.Origin.Y, 30+16) {
		t.Errorf("glyphs at x %v, %v, baseline %v; want 10, 40 and 46", r.Origin.X+r.Glyphs[0].X, r.Origin.X+r.Glyphs[1].X, r.Origin.Y)
	}
}

// TestParse_TextOpaqueBackground checks that the opaque background mode,
// GDI's default, fills the text's cell with the background colour
// ([MS-EMF] 2.1.4).
func TestParse_TextOpaqueBackground(t *testing.T) {
	e := newEMF(200, 100)
	e.add(emrExtCreateFontIndirectW, uint32(1), logFont(-20, 400, "Ahem"))
	e.add(emrSelectObject, uint32(1))
	e.add(emrSetBkColor, uint32(0x0000FF))
	e.add(emrExtTextOutW, extTextOutW(10, 30, "A", nil)...)
	ps := paths(parseOK(t, e.bytes()).frags)
	if len(ps) != 1 || ps[0].Fill == nil || ps[0].Fill.Color != (typeset.Color{R: 1, A: 1}) {
		t.Fatalf("paths = %v, want the red cell behind the text", ps)
	}
	if b := bounds(ps[0]); !nearBox(b, box{10, 30, 30, 50}) {
		t.Errorf("cell = %+v, want (10, 30, 30, 50)", b)
	}
}

// TestParse_EscapementTurnsText checks that a font's escapement turns its
// text counterclockwise about the reference point ([MS-WMF] 2.2.1.2).
func TestParse_EscapementTurnsText(t *testing.T) {
	e := newEMF(200, 200)
	lf := logFont(-20, 400, "Ahem")
	lf[8] = 0x84 // escapement 900: a quarter turn
	lf[9] = 0x03
	e.add(emrExtCreateFontIndirectW, uint32(1), lf)
	e.add(emrSelectObject, uint32(1)).add(emrSetBkMode, uint32(bkTransparent))
	e.add(emrSetTextAlign, uint32(taBaseline))
	e.add(emrExtTextOutW, extTextOutW(100, 100, "A", nil)...)
	frags := parseOK(t, e.bytes()).frags
	g, ok := frags[0].(*typeset.Group)
	if !ok {
		t.Fatalf("got %#v, want a turned group", frags[0])
	}
	// The baseline runs up the page: x along -y.
	if d := vec(g.Transform, pt{X: 1}); !near(d.X, 0) || !near(d.Y, -1) {
		t.Errorf("baseline direction = %v, want (0, -1)", d)
	}
}

// TestParse_Bitmap checks that EMR_STRETCHDIBITS draws its bitmap, bottom
// row first, into its destination rectangle ([MS-EMF] 2.3.1.7).
func TestParse_Bitmap(t *testing.T) {
	e := newEMF(100, 100)
	bmi := le(uint32(40), int32(2), int32(2), uint16(1), uint16(24), uint32(0), uint32(0), int32(0), int32(0), uint32(0), uint32(0))
	// Bottom row blue, red; top row green, white; rows padded to 8 bytes.
	bits := []byte{255, 0, 0, 0, 0, 255, 0, 0, 0, 255, 0, 255, 255, 255, 0, 0}
	off := 8 + 72
	e.add(emrStretchDIBits, int32(0), int32(0), int32(0), int32(0), int32(10), int32(20), int32(0), int32(0), int32(2), int32(2),
		uint32(off), uint32(len(bmi)), uint32(off+len(bmi)), uint32(len(bits)), uint32(0), uint32(ropSrcCopy), int32(40), int32(30), bmi, bits)
	var img *typeset.Image
	for _, f := range leaves(parseOK(t, e.bytes()).frags) {
		if v, ok := f.(*typeset.Image); ok {
			img = v
		}
	}
	if img == nil {
		t.Fatal("no image drawn")
	}
	if img.Rect != (typeset.Rect{X: 10, Y: 20, Width: 40, Height: 30}) || img.Source.Width != 2 || img.Source.Height != 2 {
		t.Fatalf("image %+v of %d by %d", img.Rect, img.Source.Width, img.Source.Height)
	}
	px, err := img.Source.Decode(context.Background())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if r, g, b, _ := px.At(0, 0).RGBA(); r>>8 != 0 || g>>8 != 255 || b>>8 != 0 {
		t.Errorf("top left = %v, want green", px.At(0, 0))
	}
	if r, g, b, _ := px.At(1, 1).RGBA(); r>>8 != 255 || g>>8 != 0 || b>>8 != 0 {
		t.Errorf("bottom right = %v, want red", px.At(1, 1))
	}
}

// TestParse_BitmapPastPictureCap checks that a bitmap past the
// conversion's MaxImagePixels is left out with a warning, and what was
// drawn before it is kept.
func TestParse_BitmapPastPictureCap(t *testing.T) {
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: 100})
	defer done()
	e := newEMF(100, 100)
	e.add(emrRectangle, int32(0), int32(0), int32(10), int32(10))
	bmi := le(uint32(40), int32(20), int32(20), uint16(1), uint16(24), uint32(0), uint32(0), int32(0), int32(0), uint32(0), uint32(0))
	bits := make([]byte, 60*20)
	off := 8 + 72
	e.add(emrStretchDIBits, int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(0), int32(20), int32(20),
		uint32(off), uint32(len(bmi)), uint32(off+len(bmi)), uint32(len(bits)), uint32(0), uint32(ropSrcCopy), int32(40), int32(30), bmi, bits)
	pic, err := Parse(ctx, e.bytes(), Options{Fonts: ahem(t)})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(paths(pic.frags)) != 1 || len(pic.Warnings()) != 1 || !strings.Contains(pic.Warnings()[0].Message, "bitmap is left out") {
		t.Errorf("frags %v, warnings %v; want the rectangle and one warning", pic.frags, pic.Warnings())
	}
}

// TestParse_MalformedRecordKeepsWhatCameBefore checks that a record that
// does not fit its bytes ends the picture with a warning and keeps what
// the records before it drew.
func TestParse_MalformedRecordKeepsWhatCameBefore(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrRectangle, int32(0), int32(0), int32(10), int32(10))
	e.add(emrPolygon16, int32(0), int32(0), int32(0), int32(0), uint32(1000), int16(1), int16(1))
	e.add(emrRectangle, int32(20), int32(20), int32(30), int32(30))
	pic := parseOK(t, e.bytes())
	if len(paths(pic.frags)) != 1 || len(pic.Warnings()) != 1 {
		t.Errorf("frags %v, warnings %v; want the first rectangle and one warning", pic.frags, pic.Warnings())
	}
}

// TestParse_EMFPlusOnly checks that an EMF whose drawing is in EMF+
// records alone draws nothing and says so.
func TestParse_EMFPlusOnly(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrComment, uint32(16), uint32(emfPlusSignature), uint16(0x4001), uint16(0), uint32(12), uint32(0))
	pic := parseOK(t, e.bytes())
	if len(pic.frags) != 0 || len(pic.Warnings()) != 1 || !strings.Contains(pic.Warnings()[0].Message, "EMF+") {
		t.Errorf("frags %v, warnings %v", pic.frags, pic.Warnings())
	}
}

// TestParse_Refuses checks the errors of data that is no metafile or
// whose header does not read.
func TestParse_Refuses(t *testing.T) {
	if _, err := Parse(context.Background(), []byte("GIF89a"), Options{}); !errors.Is(err, ErrUnknownFormat) {
		t.Errorf("GIF: %v, want ErrUnknownFormat", err)
	}
	head := newEMF(10, 10).bytes()[:60]
	if _, err := Parse(context.Background(), head, Options{}); !errors.Is(err, ErrMalformed) {
		t.Errorf("a cut header: %v, want ErrMalformed", err)
	}
}

// TestParse_SaveDepthCap checks that saves past maxSaveDepth are not kept
// and say so once.
func TestParse_SaveDepthCap(t *testing.T) {
	e := newEMF(10, 10)
	for range maxSaveDepth + 5 {
		e.add(emrSaveDC)
	}
	pic := parseOK(t, e.bytes())
	if len(pic.Warnings()) != 1 || !strings.Contains(pic.Warnings()[0].Message, "saved past") {
		t.Errorf("warnings = %v", pic.Warnings())
	}
}

// TestParse_WMF checks a placeable WMF: its box and units an inch size it,
// its records draw in its logical units with the 16-bit parameters in
// their reversed order ([MS-WMF] 2.3.2.3, 2.3.3.17).
func TestParse_WMF(t *testing.T) {
	w := &wmfBuilder{bbox: [4]int16{0, 0, 1440, 720}, inch: 1440}
	w.add(metaCreateBrushIndirect, uint16(bsSolid), uint32(0x00FF00), uint16(0))
	w.add(metaSelectObject, uint16(0))
	w.add(metaRectangle, int16(600), int16(800), int16(100), int16(200))
	w.add(metaCreateFontIndirect, int16(-200), int16(0), int16(0), int16(0), int16(700), []byte{0, 0, 0, 0, 0, 0, 0, 0}, []byte("Ahem\x00\x00"))
	w.add(metaSelectObject, uint16(1))
	w.add(metaSetBkMode, uint16(bkTransparent))
	w.add(metaTextOut, int16(2), []byte("AB"), int16(400), int16(100))
	pic := parseOK(t, w.bytes())
	if !near(pic.Width, 72) || !near(pic.Height, 36) {
		t.Errorf("size = %v by %v, want 72 by 36", pic.Width, pic.Height)
	}
	ps := paths(pic.frags)
	if len(ps) != 1 || !nearBox(bounds(ps[0]), box{200, 100, 800, 600}) || ps[0].Fill.Color != (typeset.Color{G: 1, A: 1}) {
		t.Errorf("paths = %v, want a green rectangle at (200, 100, 800, 600)", ps)
	}
	ts := texts(pic.frags)
	if len(ts) != 1 || !near(ts[0].Size, 200) || !near(ts[0].Origin.X, 100) || !near(ts[0].Origin.Y, 400+160) {
		t.Errorf("texts = %+v, want one run of 200 with its baseline at (100, 560)", ts)
	}
}

// TestParse_WMFCarriesEMF checks that a WMF whose comment records carry an
// EMF draws that EMF ([MS-WMF] 2.3.6.2).
func TestParse_WMFCarriesEMF(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrRectangle, int32(5), int32(5), int32(25), int32(25))
	emf := e.bytes()
	head := le(uint32(wmfcComment), uint32(1), uint32(0x10000), uint16(0), uint32(0), uint32(1), uint32(len(emf)), uint32(0), uint32(len(emf)))
	w := &wmfBuilder{bbox: [4]int16{0, 0, 10, 10}, inch: 1440}
	w.add(metaEscape, uint16(15), uint16(len(head)+len(emf)), head, emf)
	w.add(metaEllipse, int16(10), int16(10), int16(0), int16(0))
	pic := parseOK(t, w.bytes())
	ps := paths(pic.frags)
	if len(ps) != 1 || !nearBox(bounds(ps[0]), box{5, 5, 25, 25}) {
		t.Errorf("paths = %v, want the EMF's rectangle alone", ps)
	}
}

// TestParse_WMFObjectTable fills the lowest free slot of the object table
// ([MS-WMF] 3.1.4.1), a freed one first, and plays a full table's records
// at a constant cost each: a table of [maxObjects] filled, then many more
// objects, ends quickly.
func TestParse_WMFObjectTable(t *testing.T) {
	w := &wmfBuilder{bbox: [4]int16{0, 0, 1440, 720}, inch: 1440}
	for _, c := range []uint32{0x0000FF, 0x0000FF, 0x0000FF} {
		w.add(metaCreateBrushIndirect, uint16(bsSolid), c, uint16(0))
	}
	w.add(metaDeleteObject, uint16(1))
	w.add(metaCreateBrushIndirect, uint16(bsSolid), uint32(0x00FF00), uint16(0))
	w.add(metaSelectObject, uint16(1))
	w.add(metaRectangle, int16(600), int16(800), int16(100), int16(200))
	pic := parseOK(t, w.bytes())
	if ps := paths(pic.frags); len(ps) != 1 || ps[0].Fill.Color != (typeset.Color{G: 1, A: 1}) {
		t.Errorf("paths = %v, want one green rectangle in the freed slot", ps)
	}

	full := &wmfBuilder{bbox: [4]int16{0, 0, 1440, 720}, inch: 1440}
	for range maxRecords - 10 {
		full.add(metaCreatePalette, uint16(0x300), uint16(0))
	}
	data := full.bytes()
	start := time.Now()
	parseOK(t, data)
	if d := time.Since(start); d > testlimit.Duration(10*time.Second) {
		t.Errorf("a full table's records played in %v", d)
	}
}

// TestParse_SetPixelsCountAgainstThePoints counts the squares set pixels
// fill and the rectangles of excluding clips against [maxPoints], as
// every other path's points: a picture of a million of either keeps what
// the cap allows, with a warning.
func TestParse_SetPixelsCountAgainstThePoints(t *testing.T) {
	pixels := &wmfBuilder{bbox: [4]int16{0, 0, 1440, 720}, inch: 1440}
	clips := &wmfBuilder{bbox: [4]int16{0, 0, 1440, 720}, inch: 1440}
	for i := range maxRecords - 10 {
		pixels.add(metaSetPixel, uint32(0x0000FF), int16(i%700), int16(i%1400))
		clips.add(metaExcludeClipRect, int16(i%700), int16(i%1400), int16(i%700+1), int16(i%1400+1))
	}
	for name, w := range map[string]*wmfBuilder{"pixels": pixels, "clips": clips} {
		pic, err := Parse(context.Background(), w.bytes(), Options{Fonts: ahem(t)})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n := len(paths(pic.frags)); n > maxPoints/pixelPoints {
			t.Errorf("%s: %d paths, want at most %d", name, n, maxPoints/pixelPoints)
		}
		found := false
		for _, w := range pic.Warnings() {
			found = found || strings.Contains(w.Message, "points were left out")
		}
		if !found {
			t.Errorf("%s: warnings %+v, want the point cap's", name, pic.Warnings())
		}
	}
}

// TestParse_WorldTransformsThatScaleWithoutBound checks that a world
// transform multiplied by itself record after record draws finite paths:
// its entries pass any float's range on the way to infinity, and a point
// mapped by one near the top of that range overflows.
func TestParse_WorldTransformsThatScaleWithoutBound(t *testing.T) {
	e := newEMF(100, 100)
	e.add(emrCreatePen, uint32(1), uint32(0), int32(3), int32(0), uint32(0))
	e.add(emrSelectObject, uint32(1))
	e.add(emrSetWorldTransform, float32(3e38), float32(0), float32(0), float32(3e38), float32(1), float32(1))
	for range 40 {
		e.add(emrModifyWorldTransform, float32(1e10), float32(0), float32(0), float32(1e10), float32(0), float32(0), uint32(2))
		e.add(emrRectangle, int32(-2147483648), int32(0), int32(2147483647), int32(5))
		e.add(emrEllipse, int32(0), int32(0), int32(50), int32(50))
	}
	pic := parseOK(t, e.bytes())
	for _, pa := range paths(pic.Draw(context.Background(), typeset.Rect{Width: 720, Height: 720})) {
		if s := pa.Stroke; s != nil && !numeric.Finite(s.Width) {
			t.Fatalf("a stroke %v wide", s.Width)
		}
		for _, op := range pa.Ops {
			for _, q := range op.P {
				if !numeric.Finite(q.X) || !numeric.Finite(q.Y) {
					t.Fatalf("a path through %v", q)
				}
			}
		}
	}
}

// TestParse_ChargesWhatItDraws holds [fragmentCost], [clipGroupCost] and
// the points' cost to what a picture holds on the heap: a picture of many
// small shapes of each kind weighs no more than the conversion's budget
// accounts for it.
func TestParse_ChargesWhatItDraws(t *testing.T) {
	const n = 50_000
	for name, add := range map[string]func(e *emfBuilder, i int){
		"rectangles": func(e *emfBuilder, i int) { e.add(emrRectangle, int32(i%90), int32(0), int32(i%90+5), int32(5)) },
		"clipped rectangles": func(e *emfBuilder, i int) {
			e.add(emrIntersectClipRect, int32(i%40), int32(i%40), int32(100-i%40), int32(100-i%40))
			e.add(emrRectangle, int32(0), int32(0), int32(100), int32(100))
		},
		"saved clips": func(e *emfBuilder, i int) {
			e.add(emrSaveDC)
			e.add(emrIntersectClipRect, int32(i%40), int32(i%40), int32(100-i%40), int32(100-i%40))
			e.add(emrRectangle, int32(0), int32(0), int32(100), int32(100))
			e.add(emrRestoreDC, int32(-1))
		},
		"excluded clips": func(e *emfBuilder, i int) {
			e.add(emrExcludeClipRect, int32(i%40), int32(i%40), int32(i%40+2), int32(i%40+2))
			e.add(emrRectangle, int32(0), int32(0), int32(100), int32(100))
		},
		"lines": func(e *emfBuilder, i int) {
			e.add(emrMoveToEx, int32(i%90), int32(0))
			e.add(emrLineTo, int32(0), int32(i%90))
		},
		"pixels": func(e *emfBuilder, i int) { e.add(emrSetPixelV, int32(i%90), int32(i%70), uint32(0xff)) },
		"words": func(e *emfBuilder, i int) {
			e.add(emrExtTextOutW, extTextOutW(int32(i%90), int32(i%70), "w"+strconv.Itoa(i), nil)...)
		},
		"words in fonts of their own": func(e *emfBuilder, i int) {
			e.add(emrExtCreateFontIndirectW, uint32(1+i%1000), logFont(int32(-8-i%50), int32(400+i%5*100), "Face"+strconv.Itoa(i)))
			e.add(emrSelectObject, uint32(1+i%1000))
			e.add(emrExtTextOutW, extTextOutW(int32(i%90), int32(i%70), "w"+strconv.Itoa(i), nil)...)
		},
	} {
		e := newEMF(100, 100)
		for i := range n {
			add(e, i)
		}
		data := e.bytes()
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		before := liveHeap()
		pic, err := Parse(ctx, data, Options{Fonts: ahem(t)})
		if err != nil {
			t.Fatal(err)
		}
		if held := liveHeap() - before; held > mem.Held() {
			t.Errorf("%s: the picture holds %d bytes, %d a record, past the %d charged", name, held, held/n, mem.Held())
		}
		runtime.KeepAlive(pic)
		done()
	}
}

func liveHeap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// TestParse_GivesBackTheItemsOfShapedText checks that a picture's text,
// shaped into a paragraph whose script changes at every character, keeps
// no charge for the paragraph's items once its line is read: 800
// characters in 600 items charge 384 items past those their characters
// pay for, 196,608 bytes, which the picture gives back. What it keeps
// past the same length of Latin is its 600 runs, each a fragment and a
// glyph run, at most [fragmentCost] and 256 bytes.
func TestParse_GivesBackTheItemsOfShapedText(t *testing.T) {
	held := func(s string) int64 {
		e := newEMF(100, 100)
		e.add(emrExtTextOutW, extTextOutW(0, 50, s, nil)...)
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		pic, err := Parse(ctx, e.bytes(), Options{Fonts: ahem(t)})
		if err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(pic)
		return mem.Held()
	}
	latin, mixed := held(strings.Repeat("abcd", 200)), held(strings.Repeat("a中1あ", 200))
	if runs := int64(600 * (fragmentCost + 256)); mixed-latin > runs {
		t.Errorf("the picture of mixed scripts holds %d bytes, %d past the same length of Latin, more than its runs' %d", mixed, mixed-latin, runs)
	}
}

// TestPicture_HoldsWhatParseCharged checks that a picture holds what
// Parse charged for its fragments, for the holder that takes it over.
func TestPicture_HoldsWhatParseCharged(t *testing.T) {
	e := newEMF(100, 100)
	for i := range 1000 {
		e.add(emrRectangle, int32(i%90), int32(i/90), int32(i%90+5), int32(i/90+5))
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	pic, err := Parse(ctx, e.bytes(), Options{Fonts: ahem(t)})
	if err != nil {
		t.Fatal(err)
	}
	if got, held := pic.Held.Load(), mem.Held(); got <= 0 || got > held {
		t.Errorf("the picture holds %d bytes of the %d Parse charged", got, held)
	}
}
