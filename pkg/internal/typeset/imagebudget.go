package typeset

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"io"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// A picture costs the conversion's memory budget twice over its life: its
// decoded pixels while they live, [limits.PixelCost] of their colour model a
// pixel, charged before they are allocated
// and released once [EncodeImage] has read them; then its compressed
// samples, charged by [EncodeImage] and held as long as the document, which
// keeps every [ImageSource] until it is written.

// ChargeImage charges ctx's budget for a decoded picture of w by h pixels
// of colour model m, before the caller allocates it, failing with the
// budget's refusal. [EncodeImage] releases the charge, as
// [ReleaseImage] does for a picture dropped without being encoded. A
// converter decoding a document's picture charges it with
// [limits.Budget.ChargePicture] instead, which also applies the picture
// cap.
func ChargeImage(ctx context.Context, w, h int, m color.Model) error {
	if err := limits.BudgetFrom(ctx).ChargeUnits(int64(w)*int64(h), limits.PixelCost(m), "decoded pictures"); err != nil {
		return fmt.Errorf("decoding image: %w", err)
	}
	return nil
}

// ReleaseImage gives back to ctx's budget what the decoded picture img was
// charged, the caller dropping it.
func ReleaseImage(ctx context.Context, img image.Image) {
	if img == nil {
		return
	}
	b := img.Bounds()
	limits.BudgetFrom(ctx).Release(int64(b.Dx()) * int64(b.Dy()) * limits.PixelCost(img.ColorModel()))
}

// DecoderScratch returns the bytes the Go decoder of the PNG or JPEG file
// data allocates beside the w by h picture of colour model m it returns,
// while it decodes, sized by the file's header before any of the bytes
// that fill them is read: for an interlaced PNG, the picture of the
// largest of its seven passes, which image/png holds beside the whole
// picture as it merges it (PNG 3rd edition, 8.2: the seventh pass holds
// every other row); for a progressive JPEG, the DCT coefficients of every
// block of every component, 64 four-byte values a block, which
// image/jpeg allocates at the first scan of each component (ITU-T T.81,
// G.1). It returns 0 for any other file, a header it cannot read
// included, which the decoder refuses or decodes without them.
func DecoderScratch(data []byte, w, h int, m color.Model) int64 {
	switch {
	case len(data) > 28 && string(data[:8]) == pngSignature && string(data[12:16]) == "IHDR" && data[28] == 1:
		// IHDR's interlace method, at its last byte (PNG 3rd edition,
		// 11.2.1): 1 is Adam7.
		return int64(w) * int64((h+1)/2) * limits.PixelCost(m)
	case len(data) > 2 && data[0] == 0xFF && data[1] == 0xD8:
		return jpegScratch(bytes.NewReader(data))
	}
	return 0
}

// jpegScratch returns the bytes of DCT coefficients image/jpeg allocates for
// the JPEG file r reads: those of a progressive frame (SOF2), 0 for any
// other, a file not starting with an SOI marker included. It walks the marker segments
// to the first frame header as image/jpeg walks them, skipping the bytes
// before a marker and its fill bytes (ITU-T T.81, B.1.1.2).
func jpegScratch(r io.ByteReader) int64 {
	next := func() (byte, bool) {
		b, err := r.ReadByte()
		return b, err == nil
	}
	if a, _ := next(); a != 0xFF {
		return 0
	}
	if b, _ := next(); b != 0xD8 {
		return 0
	}
	for {
		a, ok := next()
		if !ok {
			return 0
		}
		b, ok := next()
		if !ok {
			return 0
		}
		for a != 0xFF {
			a = b
			if b, ok = next(); !ok {
				return 0
			}
		}
		marker := b
		if marker == 0 {
			continue
		}
		for marker == 0xFF {
			if marker, ok = next(); !ok {
				return 0
			}
		}
		switch {
		case marker == 0xD9: // EOI
			return 0
		case marker >= 0xD0 && marker <= 0xD7: // RSTn
			continue
		}
		hi, ok1 := next()
		lo, ok2 := next()
		if !ok1 || !ok2 {
			return 0
		}
		n := int(hi)<<8 | int(lo) - 2
		if n < 0 {
			return 0
		}
		switch marker {
		case 0xC0, 0xC1:
			return 0
		case 0xC2:
			return progressiveCoefficients(r, n)
		case 0xDA: // SOS before any frame header: image/jpeg refuses it
			return 0
		}
		for range n {
			if _, ok := next(); !ok {
				return 0
			}
		}
	}
}

// progressiveCoefficients returns the bytes of the coefficient blocks of
// the progressive frame whose header of n bytes r reads (ITU-T T.81,
// B.2.2), sized as image/jpeg sizes them: per component, its sampling
// factors times the frame's minimum coded units, a single component
// counted at factors of one. A header image/jpeg refuses costs 0.
func progressiveCoefficients(r io.ByteReader, n int) int64 {
	head := make([]byte, 0, 6+3*4)
	for range min(n, cap(head)) {
		b, err := r.ReadByte()
		if err != nil {
			return 0
		}
		head = append(head, b)
	}
	if len(head) < 6 {
		return 0
	}
	height, width, comps := int64(head[1])<<8|int64(head[2]), int64(head[3])<<8|int64(head[4]), int(head[5])
	if comps != 1 && comps != 3 && comps != 4 || n != 6+3*comps || len(head) < n {
		return 0
	}
	var hs, vs [4]int64
	maxH, maxV := int64(1), int64(1)
	for i := range comps {
		hv := head[6+3*i+1]
		h, v := int64(hv>>4), int64(hv&0x0F)
		if h < 1 || h > 4 || v < 1 || v > 4 {
			return 0
		}
		if comps == 1 {
			h, v = 1, 1
		}
		hs[i], vs[i] = h, v
		maxH, maxV = max(maxH, h), max(maxV, v)
	}
	mxx := (width + 8*maxH - 1) / (8 * maxH)
	myy := (height + 8*maxV - 1) / (8 * maxV)
	var blocks int64
	for i := range comps {
		blocks += mxx * myy * hs[i] * vs[i]
	}
	// A block is 64 int32 coefficients (image/jpeg's block type).
	return blocks * 64 * 4
}
