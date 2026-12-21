package dct

import (
	"context"
	"fmt"
)

// minBitsPerBlock is the fewest bits of coded data one block of a scan
// takes: a Huffman code is at least one bit long (ITU-T T.81, C.2), and every
// block of a scan that codes its DC coefficient spends one. A frame that
// declares more blocks than its data holds bits cannot code them, so
// [DecodeDC] refuses it before allocating a plane by its declared size.
// Anti-DoS guard, not spec-mandated.
const minBitsPerBlock = 1

// DC is what [DecodeDC] returns: the image an eighth of the size in each
// direction.
type DC struct {
	// Samples holds Components bytes a pixel, in rows of Width pixels, as
	// [Decode] hands its samples on: three components converted from YCbCr
	// to RGB and four from YCCK to CMYK when the colour transform says so,
	// CMYK not inverted.
	Samples []byte
	// Components is the frame's component count, 1, 3 or 4.
	Components int
	// Width and Height are the reduced size, ceil(X / 8) by ceil(Y / 8) of
	// the frame's X by Y; FullWidth and FullHeight are X and Y.
	Width, Height, FullWidth, FullHeight int
	// Adobe reports an Adobe APP14 marker, which marks CMYK samples stored
	// inverted (Adobe Technical Note #5116).
	Adobe bool
}

// DecodeDC decodes a JPEG as [Decode] does, baseline or progressive
// Huffman-coded, keeping of each 8 x 8 block its DC coefficient alone. The
// DC coefficient is eight times the mean of the block's samples (T.81,
// A.3.3: the inverse DCT of a block whose AC coefficients are zero is
// F(0,0) / 8 at every sample), so the image it gives is the full image
// averaged over 8 x 8 boxes, the IDCT's rounding and clamping aside, at an
// eighth of its size in each direction. A subsampled component's block
// covers as many pixels as it does in the full image.
//
// The decoder holds two bytes a block and a component for the coefficients
// and one for the reduced planes, never the full image: maxSamples caps the
// blocks of every component together, and a frame that declares more blocks
// than its coded data could hold ([minBitsPerBlock]) fails with [ErrLimit]
// before anything is allocated. A progressive frame's AC scans are skipped
// unread. It tolerates the damage [Decode] does and fails as it does on a
// coding it lacks.
func DecodeDC(ctx context.Context, data []byte, colorTransform int, maxSamples int64) (DC, error) {
	d := &decoder{data: data, maxSamples: maxSamples, dcOnly: true}
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return DC{}, fmt.Errorf("%w: no start-of-image marker", ErrMalformed)
	}
	if err := d.decodeSegments(ctx); err != nil {
		return DC{}, err
	}
	if !d.sawScan {
		return DC{}, fmt.Errorf("%w: no scan", ErrMalformed)
	}
	if err := ctx.Err(); err != nil {
		return DC{}, err
	}
	out, w, h := d.dcPixels(colorTransform)
	return DC{Samples: out, Components: len(d.comps), Width: w, Height: h, FullWidth: d.width, FullHeight: d.height, Adobe: d.adobe}, nil
}

// dcFrame allocates the DC planes of a DC-only decode, one coefficient a
// block, once the frame has laid out its components.
func (d *decoder) dcFrame() error {
	var blocks int64
	for _, c := range d.comps {
		blocks += int64(c.bw) * int64(c.bh)
	}
	if blocks > d.maxSamples || blocks > int64(len(d.data))*8/minBitsPerBlock {
		return fmt.Errorf("%w: %dx%d image of %d blocks for %d bytes", ErrLimit, d.width, d.height, blocks, len(d.data))
	}
	for _, c := range d.comps {
		c.coeffs = make([]int16, c.bw*c.bh) // fits int: at most maxSamples blocks, checked above
	}
	return nil
}

// dcOnlyBlock decodes one block of a scan of a DC-only decode into the
// block buffer, carrying its DC coefficient in and out of the component's
// plane: a baseline block whole, its AC coefficients dropped, or the DC
// scan of a progressive one, first or refining.
func (d *decoder) dcOnlyBlock(r *bitReader, s scanComp, bx, by, ah, al int) error {
	i := by*s.c.bw + bx
	coef := d.dcBlock[:]
	clear(coef)
	coef[0] = s.c.coeffs[i]
	var err error
	switch {
	case !d.progressive:
		err = d.baseline(r, s, coef)
	case ah == 0:
		err = d.dcFirst(r, s, coef, al)
	default:
		coef[0] |= int16(r.bit() << al) //nolint:gosec // al is at most 13.
	}
	s.c.coeffs[i] = coef[0]
	return err
}

// dcPixels assembles the reduced image of a DC-only decode and returns its
// samples, width and height.
func (d *decoder) dcPixels(colorTransform int) ([]byte, int, int) {
	planes := make([][]byte, len(d.comps))
	for ci, c := range d.comps {
		q := int(d.quant[c.tq][0])
		plane := make([]byte, len(c.coeffs))
		for i, v := range c.coeffs {
			// round(v x q / 8 + 128), half up, in integers: (t + 4) / 8
			// with t = v x q + 1024, clamped to a byte.
			t := int(v)*q + 1024
			plane[i] = byte(min(max(t+4, 0)/8, 255)) //nolint:gosec // clamped to a byte
		}
		planes[ci] = plane
	}
	n := len(d.comps)
	w, h := ceilDiv(d.width, 8), ceilDiv(d.height, 8)
	transform := d.transform(colorTransform)
	out := make([]byte, w*h*n) // fits int: w, h <= 8192 (16-bit frame size / 8), n <= 4 checked in frame
	sample := make([]byte, n)
	for y := range h {
		for x := range w {
			for ci, c := range d.comps {
				// The block of the component under the pixel's box, as a
				// replicating upsampler reads it.
				sample[ci] = planes[ci][(y*c.v/d.vmax)*c.bw+x*c.h/d.hmax]
			}
			putPixel(out[(y*w+x)*n:], sample, transform)
		}
	}
	return out, w, h
}
