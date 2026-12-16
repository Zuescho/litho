package html

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// exifSegment returns an APP1 segment whose IFD0 holds the orientation o,
// in the byte order bo.
func exifSegment(bo binary.ByteOrder, o uint16) []byte {
	var tiff bytes.Buffer
	if bo == binary.BigEndian {
		tiff.WriteString("MM\x00*")
	} else {
		tiff.WriteString("II*\x00")
	}
	_ = binary.Write(&tiff, bo, uint32(8))
	_ = binary.Write(&tiff, bo, uint16(2))
	// An unrelated tag first, ImageDescription, then the orientation.
	for _, e := range [][4]uint32{{0x010E, 2, 1, 0}, {0x0112, 3, 1, uint32(o)}} {
		_ = binary.Write(&tiff, bo, uint16(e[0]))
		_ = binary.Write(&tiff, bo, uint16(e[1]))
		_ = binary.Write(&tiff, bo, e[2])
		_ = binary.Write(&tiff, bo, uint16(e[3]))
		_ = binary.Write(&tiff, bo, uint16(0))
	}
	_ = binary.Write(&tiff, bo, uint32(0))
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

// withEXIF inserts seg right after the SOI marker of the JPEG data.
func withEXIF(data, seg []byte) []byte {
	return append(append(append([]byte{}, data[:2]...), seg...), data[2:]...)
}

func TestPrepare_AppliesEXIFOrientation(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewYCbCr(image.Rect(0, 0, 4, 2), image.YCbCrSubsampleRatio420), nil); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"turned.jpg":  {Data: withEXIF(buf.Bytes(), exifSegment(binary.BigEndian, 6))},
		"flipped.jpg": {Data: withEXIF(buf.Bytes(), exifSegment(binary.LittleEndian, 3))},
		"plain.jpg":   {Data: withEXIF(buf.Bytes(), exifSegment(binary.LittleEndian, 1))},
	}
	p := prep(t, `<img id=t src=turned.jpg><img id=f src=flipped.jpg><img id=p src=plain.jpg>`, Options{Resources: fsys})
	for id, want := range map[string]struct {
		w, h float64
		jpeg bool
	}{"t": {2, 4, false}, "f": {4, 2, false}, "p": {4, 2, true}} {
		pic := byID(t, p.root, id).Picture
		if pic == nil {
			t.Fatalf("%s: no picture: %+v", id, p.warnings)
		}
		if pic.Width != want.w*css.Pt || pic.Height != want.h*css.Pt {
			t.Errorf("%s: size %v by %v", id, pic.Width, pic.Height)
		}
		if (pic.Source.JPEG != nil) != want.jpeg {
			t.Errorf("%s: kept as JPEG %v", id, pic.Source.JPEG != nil)
		}
		if !want.jpeg {
			checkSize(t, id, pic.Source, int(want.w), int(want.h))
		}
	}
}

// checkSize fails the test when the decoded picture of s is not w by h.
func checkSize(t *testing.T, id string, s *typeset.ImageSource, w, h int) {
	t.Helper()
	if len(s.JPEG) > 0 || s.Width != w || s.Height != h {
		t.Errorf("%s: picture of %d by %d, JPEG %v", id, s.Width, s.Height, len(s.JPEG) > 0)
	}
}

func FuzzUnsupportedFormat(f *testing.F) {
	f.Add([]byte("\x00\x00\x00\x18ftypavif"), "")
	f.Add([]byte{0, 0, 1, 0, 1, 0}, "image/x-icon")
	f.Add([]byte{}, "")
	f.Fuzz(func(_ *testing.T, data []byte, mediaType string) {
		_ = unsupportedFormat(data, mediaType)
	})
}

// TestPrepare_DrawsTheLargestIcon checks that an ICO picture draws its
// largest image at its pixel size, as Chromium draws it whatever size the
// page gives it, and that an icon past the pixel cap or whose image lies
// outside it is left out with the warning of its fault.
func TestPrepare_DrawsTheLargestIcon(t *testing.T) {
	t.Parallel()
	ico := imagetest.ICO(imagetest.ICOImage{Width: 16, Height: 16, Bits: 32, Data: pngBytes(t, 16, 16)}, imagetest.ICOImage{Width: 48, Height: 48, Bits: 32, Data: pngBytes(t, 48, 48)})
	fsys := fstest.MapFS{"a.ico": {Data: ico}, "bomb.ico": {Data: imagetest.ICOBomb()}, "outside.ico": {Data: imagetest.ICOOutside()}}
	p := prep(t, `<img id=a src=a.ico><img id=s src=a.ico style="width:16px;height:16px"><img src=bomb.ico alt=b><img src=outside.ico alt=o>`, Options{Resources: fsys})
	for _, id := range []string{"a", "s"} {
		pic := byID(t, p.root, id).Picture
		if pic == nil {
			t.Fatalf("%s: no picture: %+v", id, p.warnings)
		}
		if pic.Width != 48*css.Pt || pic.Height != 48*css.Pt {
			t.Errorf("%s: size %v by %v", id, pic.Width, pic.Height)
		}
		checkSize(t, id, pic.Source, 48, 48)
	}
	if !hasWarning(p.warnings, warn.LimitReached, "bomb.ico") || !hasWarning(p.warnings, warn.PictureUnreadable, "outside.ico") {
		t.Errorf("warnings %+v, want the bomb at the cap and the other unreadable", p.warnings)
	}
}

// TestDecodePicture_ChargesATurnedPictureBesideItsCopy locks that a
// picture turned by its EXIF orientation is charged while it decodes and
// while its turned copy is drawn, both pictures live at once.
func TestDecodePicture_ChargesATurnedPictureBesideItsCopy(t *testing.T) {
	t.Parallel()
	const w, h = 256, 128
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio444), nil); err != nil {
		t.Fatal(err)
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	r := newResources(fstest.MapFS{"t.jpg": {Data: withEXIF(buf.Bytes(), exifSegment(binary.BigEndian, 6))}})
	if _, err := r.decodePicture(ctx, rootPrefix+"t.jpg"); err != nil {
		t.Fatal(err)
	}
	// Y'CbCr decodes at three bytes a pixel and the RGBA copy takes four.
	if peak := mem.Peak(); peak < 7*w*h {
		t.Errorf("a turned picture of %d pixels peaks at %d bytes charged", w*h, peak)
	}
}
