package dct

import (
	"context"
	"fmt"
)

// RowDecoder decodes a JPEG a row of MCUs at a time (ITU-T T.81, A.2),
// holding none of the image but the row under way. Only a sequential frame
// whose one scan codes every component, what baseline encoders write, codes
// its rows in order: a progressive frame, and one that codes its components
// in scans of their own, need every coefficient held. It serves one Decode.
type RowDecoder struct {
	// Components is the frame's component count, 1, 3 or 4.
	Components int
	// Width and Height are the frame's size, its lines bounded by the
	// height the image states as [Decode] bounds them.
	Width, Height int

	d              *decoder
	colorTransform int
}

// NewRowDecoder reads the headers of data. colorTransform and statedHeight
// are what [Decode] is given. It fails with [ErrUnsupported] for a coding
// Decode lacks, with [ErrRowOrder] for one that does not code its rows in
// order, and with [ErrLimit] for a frame that declares more blocks than its data holds bits
// ([minBitsPerBlock]). No image budget applies: a row of MCUs, at most 65535
// by 32 pixels, bounds what the decoder holds.
func NewRowDecoder(ctx context.Context, data []byte, colorTransform, statedHeight int) (*RowDecoder, error) {
	d := &decoder{data: data, statedHeight: statedHeight, checkOnly: true, rows: func(int) error { return nil }}
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, fmt.Errorf("%w: no start-of-image marker", ErrMalformed)
	}
	if err := d.decodeSegments(ctx); err != nil {
		return nil, err
	}
	if !d.sawScan {
		return nil, fmt.Errorf("%w: no scan", ErrMalformed)
	}
	return &RowDecoder{
		Components: len(d.comps), Width: d.width, Height: d.height, colorTransform: colorTransform,
		d: &decoder{data: data, statedHeight: statedHeight},
	}, nil
}

// Decode calls emit for each row of the image from the top, y its index and
// row its pixels, Components bytes each, as Decode, the function, hands them
// on: emit must not keep row. An error of emit ends the decode and is
// returned. Data that is damaged or ends early leaves the rows it lacks as
// Decode leaves them.
func (r *RowDecoder) Decode(ctx context.Context, emit func(y int, row []byte) error) error {
	d := r.d
	var planes [][]byte
	var out []byte
	var transform bool
	rowBytes := r.Width * r.Components // fits int: at most 65535 x 4
	d.rows = func(my int) error {
		if planes == nil {
			planes, transform = d.rowPlanes(), d.transform(r.colorTransform)
			out = make([]byte, 8*d.vmax*rowBytes) // fits int: at most 32 x 65535 x 4
		}
		d.mcuRow(my, 0, planes, transform, out)
		for _, c := range d.comps {
			clear(c.coeffs)
		}
		first := my * 8 * d.vmax // fits int: at most the frame's 65535 lines
		for y := first; y < min(first+8*d.vmax, d.height); y++ {
			if err := emit(y, out[(y-first)*rowBytes:(y-first+1)*rowBytes]); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	return d.decodeSegments(ctx)
}

// rowFrame allocates the coefficients of one row of MCUs, once the frame has
// laid out its components.
func (d *decoder) rowFrame() error {
	if d.progressive {
		return fmt.Errorf("%w: progressive frame", ErrRowOrder)
	}
	var blocks int64
	for _, c := range d.comps {
		blocks += int64(c.bw) * int64(c.bh)
	}
	if blocks > int64(len(d.data))*8/minBitsPerBlock {
		return fmt.Errorf("%w: %dx%d image of %d blocks for %d bytes", ErrLimit, d.width, d.height, blocks, len(d.data))
	}
	if d.checkOnly {
		return nil
	}
	for _, c := range d.comps {
		c.coeffs = make([]int16, c.bw*c.v*64) // fits int: a row of at most 65535 x 4 samples, padded, by 32
	}
	return nil
}
