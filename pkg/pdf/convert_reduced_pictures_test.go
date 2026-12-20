package pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/models"
)

// reducedPictureConversions returns a conversion of a document holding the
// picture file data, for each converter that reads a picture's file, under
// lim.
func reducedPictureConversions(t *testing.T, data []byte, lim models.Limits) map[string]func() *Conversion {
	t.Helper()
	fonts := WithConvertFontDirs(convertFontDir(t))
	limit := WithConvertLimits(lim)
	embedded := base64.StdEncoding.EncodeToString(data)
	img := `<draw:image><office:binary-data>` + embedded + `</office:binary-data></draw:image>`
	frame := `<draw:frame svg:x="1cm" svg:y="1cm" svg:width="2cm" svg:height="1cm">` + img + `</draw:frame>`
	return map[string]func() *Conversion{
		"html": func() *Conversion {
			return FromHTML(strings.NewReader(`<img src="a.png" alt="" style="width: 2cm">`), fonts, limit, WithResources(fstest.MapFS{"a.png": {Data: data}}))
		},
		"docx": func() *Conversion { return FromDOCX(bytes.NewReader(pngPictureDOCX(t, data)), fonts, limit) },
		"odt": func() *Conversion {
			return FromODT(strings.NewReader(wordODT("", `<text:p><draw:frame text:anchor-type="as-char" svg:width="2cm" svg:height="1cm">`+img+`</draw:frame></text:p>`)), fonts, limit)
		},
		"ods": func() *Conversion {
			return FromODS(strings.NewReader(flatODF("spreadsheet", "", "", `<office:spreadsheet><table:table table:name="S"><table:shapes>`+frame+`</table:shapes>`+
				`<table:table-row><table:table-cell office:value-type="float" office:value="1"><text:p>1</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet>`)), fonts, limit)
		},
		"odp": func() *Conversion {
			return FromODP(strings.NewReader(flatODF("presentation", pageLayout("PM1", "28cm", "21cm", ""),
				`<style:master-page style:name="Default" style:page-layout-name="PM1"/>`,
				`<office:presentation><draw:page draw:name="S1" draw:master-page-name="Default">`+frame+`</draw:page></office:presentation>`)), fonts, limit)
		},
		"image": func() *Conversion { return FromImage(bytes.NewReader(data), fonts, limit) },
	}
}

// checkReducedPicture converts each document of [reducedPictureConversions]
// and checks that the picture is drawn at w by h pixels with a warning of
// code limit-reached and effect approximated whose message holds about.
func checkReducedPicture(t *testing.T, data []byte, lim models.Limits, w, h int, about string) {
	t.Helper()
	for name, conv := range reducedPictureConversions(t, data, lim) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			rep, err := conv().WriteTo(context.Background(), &out)
			if err != nil {
				t.Fatal(err)
			}
			warned := false
			for _, w := range rep.Warnings {
				if w.Code == models.WarningLimitReached && w.Effect == models.EffectApproximated && strings.Contains(w.Message, about) {
					warned = true
				}
				if w.Effect == models.EffectOmitted {
					t.Errorf("content left out: %+v", w)
				}
			}
			if !warned {
				t.Errorf("no approximated limit-reached warning about %q in %+v", about, rep.Warnings)
			}
			r, err := Open(context.Background(), bytes.NewReader(out.Bytes()), int64(out.Len()))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			images, err := r.ExtractImages(context.Background(), 1)
			if err != nil || len(images) != 1 {
				t.Fatalf("%d images, %v", len(images), err)
			}
			if images[0].Width != w || images[0].Height != h {
				t.Errorf("the picture is drawn at %dx%d, want %dx%d", images[0].Width, images[0].Height, w, h)
			}
		})
	}
}

// TestConvert_PicturePastThePixelCapIsDrawnReduced converts a PNG and a
// JPEG past a lowered MaxImagePixels in every converter that reads a
// picture's file: each is drawn averaged over boxes of 3 by 3 pixels, the
// smallest that fit the cap, where it was left out.
func TestConvert_PicturePastThePixelCapIsDrawnReduced(t *testing.T) {
	t.Parallel()
	pic := image.NewNRGBA(image.Rect(0, 0, 301, 203))
	for y := range 203 {
		for x := range 301 {
			pic.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 90, A: uint8(128 + x%128)}) //nolint:gosec // G115: each value is below 256
		}
	}
	var file bytes.Buffer
	if err := png.Encode(&file, pic); err != nil {
		t.Fatal(err)
	}
	// ceil(301/3) x ceil(203/3) = 101 x 68 = 6,868 pixels; boxes of 2
	// give 151 x 102, past 10,000.
	checkReducedPicture(t, file.Bytes(), models.Limits{MaxImagePixels: 10_000}, 101, 68, "past the limit of 10000 pixels")

	gray := image.NewGray(image.Rect(0, 0, 400, 200))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(40 + i%400/3) //nolint:gosec // G115: the value is below 256
	}
	var j bytes.Buffer
	if err := jpeg.Encode(&j, gray, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	// An eighth of 400 x 200 is 50 x 25, 1,250 pixels; boxes of two more
	// give 25 x 13.
	t.Run("jpeg", func(t *testing.T) {
		t.Parallel()
		checkReducedPicture(t, j.Bytes(), models.Limits{MaxImagePixels: 1000}, 25, 13, "past the limit of 1000 pixels")
	})
}

// TestConvert_PictureTheBudgetCannotHoldIsDrawnReduced converts a PNG
// whose decoded pixels pass a lowered MaxConvertMemoryBytes by themselves:
// it is read reduced to the half of the budget a reduced picture may take,
// where the conversion failed.
func TestConvert_PictureTheBudgetCannotHoldIsDrawnReduced(t *testing.T) {
	t.Parallel()
	const w, h = 2000, 1500
	pic := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			pic.SetNRGBA(x, y, color.NRGBA{R: uint8(x / 8), G: uint8(y / 6), B: 90, A: 200}) //nolint:gosec // G115: each value is below 256
		}
	}
	var file bytes.Buffer
	if err := png.Encode(&file, pic); err != nil {
		t.Fatal(err)
	}
	// 2000 x 1500 at 4 bytes a pixel is 12,000,000 bytes, past a budget
	// of 8 MiB; half of it at 4 bytes a pixel holds 1,048,576 pixels, which
	// boxes of 2 fit: 1000 x 750.
	checkReducedPicture(t, file.Bytes(), models.Limits{MaxConvertMemoryBytes: 8 << 20}, 1000, 750, "memory budget of 8388608 bytes")
}

// TestConvert_InterlacedPNGPastThePixelCapSaysWhy converts an interlaced
// PNG past a lowered MaxImagePixels: it cannot be read by rows, so it is
// left out as before, and the warning says why.
func TestConvert_InterlacedPNGPastThePixelCapSaysWhy(t *testing.T) {
	t.Parallel()
	var file bytes.Buffer
	if err := png.Encode(&file, testPicture(40, 30)); err != nil {
		t.Fatal(err)
	}
	data := file.Bytes()
	data[8+8+12] = 1 // IHDR's interlace method; the IDAT data is not read
	binary.BigEndian.PutUint32(data[8+8+13:], crc32.ChecksumIEEE(data[8+4:8+8+13]))
	for name, conv := range reducedPictureConversions(t, data, models.Limits{MaxImagePixels: 100}) {
		if name == "image" {
			continue // the picture is the document: the conversion fails
		}
		rep, err := conv().WriteTo(context.Background(), &bytes.Buffer{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		said := false
		for _, w := range rep.Warnings {
			said = said || w.Effect == models.EffectOmitted && strings.Contains(w.Message, "interlaced")
		}
		if !said {
			t.Errorf("%s: no omitted warning saying the PNG is interlaced in %+v", name, rep.Warnings)
		}
	}
}
