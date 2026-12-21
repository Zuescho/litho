package recolor

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/models"
)

// convertUnder converts the page's image to DeviceCMYK on the document
// opened under lim, and returns the outcome, the error and every object
// the conversion queued, serialized in object order.
func (p *testPage) convertUnder(t *testing.T, lim models.Limits) (ImageOutcome, error, []byte) {
	t.Helper()
	ctx := context.Background()
	raw := p.bytes(t)
	doc, err := document.NewDocument(ctx, bytes.NewReader(raw), int64(len(raw)), nil, document.WithLimits(lim))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil || len(pages) != 1 {
		t.Fatalf("ResolvePages: %d pages, %v", len(pages), err)
	}
	alloc := writer.NewObjAllocator(doc.HighestObjectNumber(ctx))
	cfg := deviceTarget(familyCMYK)
	cfg.Colors = deviceColors{tc: 4}
	im, err := NewImages(doc, alloc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	outcome, convErr := im.ConvertXObject(ctx, imageRef, pages[0].Resources, pages[0].Dict)
	var out bytes.Buffer
	pending := alloc.Pending()
	for _, n := range slices.Sorted(func(yield func(int) bool) {
		for n := range pending {
			if !yield(n) {
				return
			}
		}
	}) {
		if _, err := writer.SerializeIndirect(ctx, &out, n, 0, pending[n]); err != nil {
			t.Fatal(err)
		}
	}
	return outcome, convErr, out.Bytes()
}

// gradient returns w x h pixels of comps components at bpc bits, every
// pixel a different mix of its coordinates.
func gradient(w, h, comps, bpc int) []byte {
	rowBytes := (w*comps*bpc + 7) / 8
	out := make([]byte, rowBytes*h)
	for y := range h {
		for i := range rowBytes {
			out[y*rowBytes+i] = byte(i*7 + y*13 + (i*y)%5)
		}
	}
	return out
}

// deflated returns data compressed under FlateDecode.
func deflated(t *testing.T, data []byte) []byte {
	t.Helper()
	out, _, err := filter.CompressFlate(data, -1)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestConvertPixelsByRows_WritesTheWholeConversionsBytes is the proof of
// the conversion by rows: on images under the pixel budget, the conversion
// forced by rows by a budget just below the image queues the bytes the
// whole conversion queues, image, its parameters and its stencil mask
// alike. The images cover unfiltered, streamed Flate, predicted Flate
// decoded whole, short data, data past the rows, 16 bits, and a colour key.
func TestConvertPixelsByRows_WritesTheWholeConversionsBytes(t *testing.T) {
	const w, h = 37, 23
	rgb := gradient(w, h, 3, 8)
	predicted, err := filter.EncodePNGPredictor(gradient(w, h, 3, 16), 3, 16, w)
	if err != nil {
		t.Fatal(err)
	}
	for name, img := range map[string]ast.PdfStream{
		"unfiltered RGB":  imageStream(w, h, familyRGB, 8, rgb, nil),
		"Flate RGB":       imageStream(w, h, familyRGB, 8, deflated(t, rgb), ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}),
		"short Flate RGB": imageStream(w, h, familyRGB, 8, deflated(t, rgb[:w*3*10+40]), ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}),
		"long RGB":        imageStream(w, h, familyRGB, 8, append(slices.Clone(rgb), rgb...), nil),
		"predicted RGB16": imageStream(w, h, familyRGB, 16, deflated(t, predicted), ast.PdfDict{"Filter": ast.PdfName("FlateDecode"), "DecodeParms": ast.PdfDict{"Predictor": ast.PdfInt(15), "Colors": ast.PdfInt(3), "BitsPerComponent": ast.PdfInt(16), "Columns": ast.PdfInt(w)}}),
		"keyed RGB": imageStream(w, h, familyRGB, 8, rgb, ast.PdfDict{"Mask": ast.PdfArray{
			ast.PdfInt(0), ast.PdfInt(120), ast.PdfInt(0), ast.PdfInt(255), ast.PdfInt(0), ast.PdfInt(255),
		}}),
		"unkeyed RGB": imageStream(w, h, familyRGB, 8, rgb, ast.PdfDict{"Mask": ast.PdfArray{
			ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(0),
		}}),
		"2-bit gray to Indexed": imageStream(w, h, familyGray, 2, deflated(t, gradient(w, h, 1, 2)), ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}),
		"empty RGB":             imageStream(w, h, familyRGB, 8, deflated(t, nil), ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}),
	} {
		p := newTestPage(w, h, img)
		wantOutcome, wantErr, want := p.convertUnder(t, models.Limits{})
		gotOutcome, gotErr, got := p.convertUnder(t, models.Limits{MaxImagePixels: w*h - 1})
		if gotOutcome != wantOutcome || (gotErr == nil) != (wantErr == nil) || !bytes.Equal(got, want) {
			t.Errorf("%s: by rows %v, %v, %d bytes; whole %v, %v, %d bytes", name, gotOutcome, gotErr, len(got), wantOutcome, wantErr, len(want))
		}
		if wantErr == nil && name != "empty RGB" && wantOutcome != ImageConverted {
			t.Errorf("%s: whole conversion %v, want converted", name, wantOutcome)
		}
	}
}

// TestConvertPixelsByRows_RefusesWhatItCannotStream pins what stays refused
// past the pixel budget, with the budget named: a JPEG, a JBIG2 and a CCITT
// image, whose codecs decode the whole image, a matted soft mask, and
// converted samples past the stream budget.
func TestConvertPixelsByRows_RefusesWhatItCannotStream(t *testing.T) {
	const w, h = 40, 30
	jpeg := imageStream(w, h, familyRGB, 8, []byte{0xFF, 0xD8, 0xFF, 0xD9}, ast.PdfDict{"Filter": ast.PdfName("DCTDecode")})
	matted := newTestPage(w, h, imageStream(w, h, familyRGB, 8, gradient(w, h, 3, 8), ast.PdfDict{"SMask": ast.PdfIndirectRef{ObjectNum: 8}}))
	matted.objs[8] = imageStream(w, h, familyGray, 8, gradient(w, h, 1, 8), ast.PdfDict{"Matte": ast.PdfArray{ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(0)}})
	for name, c := range map[string]struct {
		p   *testPage
		lim models.Limits
	}{
		"JPEG":          {newTestPage(w, h, jpeg), models.Limits{MaxImagePixels: 100}},
		"JBIG2":         {newTestPage(w, h, imageStream(w, h, familyGray, 1, []byte{0}, ast.PdfDict{"Filter": ast.PdfName("JBIG2Decode")})), models.Limits{MaxImagePixels: 100}},
		"CCITT":         {newTestPage(w, h, imageStream(w, h, familyGray, 1, []byte{0}, ast.PdfDict{"Filter": ast.PdfName("CCITTFaxDecode")})), models.Limits{MaxImagePixels: 100}},
		"matted":        {matted, models.Limits{MaxImagePixels: 100}},
		"stream budget": {newTestPage(w, h, imageStream(w, h, familyRGB, 8, gradient(w, h, 3, 8), nil)), models.Limits{MaxImagePixels: 100, MaxStreamBytes: w*h*4 - 1}},
	} {
		outcome, err, _ := c.p.convertUnder(t, c.lim)
		if outcome != ImageUnchanged || !errors.Is(err, ErrImageNotConverted) || !strings.Contains(err.Error(), "past the image budget") {
			t.Errorf("%s: %v, %v; want unchanged, ErrImageNotConverted", name, outcome, err)
		}
	}
	outcome, err, _ := newTestPage(w, h, imageStream(w, h, familyRGB, 8, gradient(w, h, 3, 8), nil)).convertUnder(t, models.Limits{MaxImagePixels: 100, MaxStreamBytes: w * h * 4})
	if outcome != ImageConverted || err != nil {
		t.Errorf("converted samples at the stream budget: %v, %v; want converted", outcome, err)
	}
}

// TestConvertPixelsByRows_NeverHoldsTheImage pins that an image past the
// pixel budget converts allocating less than its converted samples, which
// the whole conversion holds beside its raw samples, and less than a
// quarter of what the whole conversion allocates.
func TestConvertPixelsByRows_NeverHoldsTheImage(t *testing.T) {
	const w, h = 1500, 1000
	p := newTestPage(w, h, imageStream(w, h, familyRGB, 8, deflated(t, gradient(w, h, 3, 8)), ast.PdfDict{"Filter": ast.PdfName("FlateDecode")}))
	measure := func(lim models.Limits) uint64 {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		outcome, err, _ := p.convertUnder(t, lim)
		runtime.ReadMemStats(&after)
		if outcome != ImageConverted || err != nil {
			t.Fatalf("%v, %v; want converted", outcome, err)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	whole, rows := measure(models.Limits{}), measure(models.Limits{MaxImagePixels: w*h - 1})
	t.Logf("allocated %d bytes whole, %d by rows", whole, rows)
	if rows > w*h*4 || rows > whole/4 {
		t.Errorf("by rows allocated %d bytes, want under the %d converted bytes and a quarter of the whole conversion's", rows, w*h*4)
	}
}

// TestConvertPixels_HoldsNoWholeImagePastTheStreamBudget pins that an image
// within the pixel budget whose samples, padded to its rows, or converted
// ones would pass the stream budget is converted by rows, which holds them
// to it: a 1,024 by 1,024 RGB image of 16 bits and one byte of data once
// padded to 6 MiB and converted to 8 MiB under a stream budget of 1 MiB,
// and twelve colorants of 16 bits at the default pixel budget to 2.4 GB.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestConvertPixels_HoldsNoWholeImagePastTheStreamBudget(t *testing.T) {
	const w, h = 1024, 1024
	p := newTestPage(w, h, imageStream(w, h, familyRGB, 16, []byte{0x80}, nil))
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	outcome, err, _ := p.convertUnder(t, models.Limits{MaxStreamBytes: 1 << 20})
	runtime.ReadMemStats(&after)
	if outcome != ImageUnchanged || !errors.Is(err, ErrImageNotConverted) || !strings.Contains(err.Error(), "held whole past the stream budget") {
		t.Errorf("%v, %v; want unchanged, ErrImageNotConverted past the stream budget", outcome, err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("refusing it allocated %d bytes", n)
	}
}
