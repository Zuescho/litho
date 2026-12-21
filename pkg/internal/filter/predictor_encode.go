package filter

import (
	"bytes"
	"fmt"
	"io"
	"math"
)

// maxPredictorColors caps the Colors a predictor encode accepts. Not a DoS
// guard: it is the largest component count a colour space has, the 32
// colorants ISO 32000-1, Annex C.2 lets a DeviceN space hold, and a reader is
// entitled to reject more.
const maxPredictorColors = 32

// EncodePNGPredictor applies PNG prediction to data, the encoding a
// /FlateDecode /DecodeParms with /Predictor 15 undoes (ISO 32000-1, 7.4.4.4
// and Table 8). Each row of data gains a leading filter-type byte, and the
// filter of every row is chosen on its own, which /Predictor 15 allows: a
// decoder reads the type from the byte and ignores the predictor value beyond
// "PNG".
//
// A row is columns samples of colors components of bpc bits each, padded to a
// whole byte as Table 8 states. data must hold a whole number of rows, since a
// partial final row is where decoders disagree: litho's decoder drops it, and
// another reader may pad it. It returns [ErrPredictorLayout] otherwise, and for
// a bpc, colors or columns Table 8 does not allow.
//
// The filter of each row is the one whose output has the least sum of absolute
// values as signed bytes, the heuristic the PNG specification recommends
// (ISO/IEC 15948, 12.8), with ties going to the lowest filter type so the output
// depends on data alone.
func EncodePNGPredictor(data []byte, colors, bpc, columns int) ([]byte, error) {
	rowBytes, err := predictorRowBytes(len(data), colors, bpc, columns)
	if err != nil {
		return nil, err
	}
	out := bytes.NewBuffer(make([]byte, 0, len(data)+len(data)/rowBytes))
	if err := writePNGPredicted(out, data, colors, bpc, rowBytes); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// WritePNGPredictor writes to w what [EncodePNGPredictor] returns for the
// same arguments, a row at a time, and stops at the first error w returns,
// which it returns as it is: a writer that refuses more bytes stops the
// prediction with it, so a caller that needs the output only while it stays
// small pays for no more of it.
func WritePNGPredictor(w io.Writer, data []byte, colors, bpc, columns int) error {
	rowBytes, err := predictorRowBytes(len(data), colors, bpc, columns)
	if err != nil {
		return err
	}
	return writePNGPredicted(w, data, colors, bpc, rowBytes)
}

// predictorRowBytes checks the layout of n bytes of samples for PNG
// prediction and returns the bytes a row takes.
func predictorRowBytes(n, colors, bpc, columns int) (int, error) {
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		return 0, fmt.Errorf("%w: BitsPerComponent %d", ErrPredictorLayout, bpc)
	}
	if colors < 1 || colors > maxPredictorColors {
		return 0, fmt.Errorf("%w: Colors %d", ErrPredictorLayout, colors)
	}
	if columns < 1 {
		return 0, fmt.Errorf("%w: Columns %d", ErrPredictorLayout, columns)
	}
	// A row is at most n bytes, so columns is at most 8*n over colors*bpc
	// (at most 512). The row's bytes are counted by whole bytes of eight
	// columns: its bits, like 8*n, pass a 32-bit int for a row of 256 MiB.
	cb := colors * bpc // fits int: at most 512, checked above
	if columns > n/cb*8+8 {
		return 0, fmt.Errorf("%w: %d columns over %d bytes", ErrPredictorLayout, columns, n)
	}
	rowBytes := columns/8*cb + (columns%8*cb+7)/8 // fits int: about n + 2*cb, checked above
	if n == 0 || n%rowBytes != 0 {
		return 0, fmt.Errorf("%w: %d bytes are not whole rows of %d", ErrPredictorLayout, n, rowBytes)
	}
	return rowBytes, nil
}

// writePNGPredicted writes the predicted rows of data, whose layout
// predictorRowBytes checked, to w.
func writePNGPredicted(w io.Writer, data []byte, colors, bpc, rowBytes int) error {
	p := newRowPredictor(colors, bpc, rowBytes)
	prev := make([]byte, rowBytes)
	for r := range len(data) / rowBytes {
		cur := data[r*rowBytes : (r+1)*rowBytes]
		if err := p.write(w, cur, prev); err != nil {
			return err
		}
		prev = cur
	}
	return nil
}

// rowPredictor chooses and writes the PNG filter of one row at a time.
type rowPredictor struct {
	bpp int
	// Each candidate holds its filter-type byte before the filtered row, so
	// the chosen one is written in one call.
	candidates [5][]byte
}

// newRowPredictor returns a rowPredictor for rows of rowBytes bytes of
// samples of colors components at bpc bits.
func newRowPredictor(colors, bpc, rowBytes int) *rowPredictor {
	p := &rowPredictor{bpp: max((colors*bpc+7)/8, 1)}
	for ft := range p.candidates {
		p.candidates[ft] = make([]byte, rowBytes+1)
		p.candidates[ft][0] = byte(ft) //nolint:gosec // ft ranges over the five PNG filter types.
	}
	return p
}

// write writes to w the row cur, whose previous row is prev, through the
// filter whose output has the least score.
func (p *rowPredictor) write(w io.Writer, cur, prev []byte) error {
	best, bestScore := 0, -1
	for ft := range p.candidates {
		score := predictRow(p.candidates[ft][1:], cur, prev, p.bpp, byte(ft)) //nolint:gosec // ft ranges over the five PNG filter types.
		if bestScore < 0 || score < bestScore {
			best, bestScore = ft, score
		}
	}
	_, err := w.Write(p.candidates[best])
	return err
}

// PNGPredictorWriter predicts the bytes written to it a row at a time and
// writes the result to another writer: the bytes [WritePNGPredictor] writes
// for the same rows, however the writes split them. It holds two rows.
type PNGPredictorWriter struct {
	w         io.Writer
	p         *rowPredictor
	cur, prev []byte
	fill      int
}

// NewPNGPredictorWriter returns a [PNGPredictorWriter] writing to w rows of
// columns samples of colors components at bpc bits, with the layouts
// [EncodePNGPredictor] accepts.
func NewPNGPredictorWriter(w io.Writer, colors, bpc, columns int) (*PNGPredictorWriter, error) {
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		return nil, fmt.Errorf("%w: BitsPerComponent %d", ErrPredictorLayout, bpc)
	}
	if colors < 1 || colors > maxPredictorColors {
		return nil, fmt.Errorf("%w: Colors %d", ErrPredictorLayout, colors)
	}
	// colors*bpc is at most 512, so a row of columns samples overflows no
	// int once columns is held to what one row of 64 bits can count.
	if columns < 1 || int64(columns) > (1<<62)/int64(colors*bpc) { // fits int: colors <= 32 and bpc <= 16, checked above: <= 512
		return nil, fmt.Errorf("%w: Columns %d", ErrPredictorLayout, columns)
	}
	rowBytes64 := (int64(columns)*int64(colors*bpc) + 7) / 8 // fits int: colors <= 32 and bpc <= 16, checked above: <= 512
	if rowBytes64 >= math.MaxInt {
		return nil, fmt.Errorf("%w: Columns %d", ErrPredictorLayout, columns)
	}
	rowBytes := int(rowBytes64) // fits int: below MaxInt, checked above
	return &PNGPredictorWriter{
		w: w, p: newRowPredictor(colors, bpc, rowBytes),
		cur: make([]byte, rowBytes), prev: make([]byte, rowBytes),
	}, nil
}

// Write predicts each row b completes and writes it, and returns the first
// error the underlying writer returns.
func (pw *PNGPredictorWriter) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		k := copy(pw.cur[pw.fill:], b)
		pw.fill += k
		b = b[k:]
		n += k
		if pw.fill < len(pw.cur) {
			break
		}
		if err := pw.p.write(pw.w, pw.cur, pw.prev); err != nil {
			return n, err
		}
		pw.cur, pw.prev = pw.prev, pw.cur
		pw.fill = 0
	}
	return n, nil
}

// Close reports [ErrPredictorLayout] when the bytes written end inside a
// row, which [EncodePNGPredictor] refuses too. It does not close the
// underlying writer.
func (pw *PNGPredictorWriter) Close() error {
	if pw.fill != 0 {
		return fmt.Errorf("%w: %d bytes past the last whole row", ErrPredictorLayout, pw.fill)
	}
	return nil
}

// predictRow writes into dst the PNG filter ft applied to cur, whose previous
// row is prev and whose samples are bpp bytes apart, and returns the sum of
// the absolute values of dst as signed bytes. It is the inverse of the cases
// of applyPNGPredictor. Each filter runs a loop of its own, split where the
// left neighbour starts, since this loop is the cost of the prediction.
func predictRow(dst, cur, prev []byte, bpp int, ft byte) int {
	n := len(cur)
	head := min(bpp, n)
	dst, prev = dst[:n], prev[:n]
	score := 0
	switch ft {
	case 0:
		for i, c := range cur {
			dst[i] = c
			score += absInt8(c)
		}
	case 1:
		for i := range head {
			dst[i] = cur[i]
			score += absInt8(cur[i])
		}
		for i := head; i < n; i++ {
			d := cur[i] - cur[i-bpp]
			dst[i] = d
			score += absInt8(d)
		}
	case 2:
		for i, c := range cur {
			d := c - prev[i]
			dst[i] = d
			score += absInt8(d)
		}
	case 3:
		for i := range head {
			d := cur[i] - prev[i]/2
			dst[i] = d
			score += absInt8(d)
		}
		for i := head; i < n; i++ {
			d := cur[i] - byte((int(cur[i-bpp])+int(prev[i]))/2) //nolint:gosec // the average of two bytes is a byte.
			dst[i] = d
			score += absInt8(d)
		}
	default:
		for i := range head {
			d := cur[i] - paethPredictor(0, prev[i], 0)
			dst[i] = d
			score += absInt8(d)
		}
		for i := head; i < n; i++ {
			d := cur[i] - paethPredictor(cur[i-bpp], prev[i], prev[i-bpp])
			dst[i] = d
			score += absInt8(d)
		}
	}
	return score
}

// absInt8 returns the magnitude of b read as a signed byte.
func absInt8(b byte) int {
	v := int(int8(b)) //nolint:gosec // reinterpreting the byte as signed is the heuristic.
	if v < 0 {
		return -v
	}
	return v
}

// PNGUnpredictWriter undoes the PNG prediction of the bytes written to it,
// rows each led by their filter-type byte as [EncodePNGPredictor] writes
// them, and writes the samples to another writer: the samples the
// /FlateDecode filter's /Predictor 15 hands on for the same whole rows
// (ISO 32000-1, 7.4.4.4). It holds two rows.
type PNGUnpredictWriter struct {
	w         io.Writer
	bpp       int
	src       []byte
	cur, prev []byte
	fill      int
}

// NewPNGUnpredictWriter returns a [PNGUnpredictWriter] writing to w rows of
// columns samples of colors components at bpc bits, with the layouts
// [NewPNGPredictorWriter] accepts.
func NewPNGUnpredictWriter(w io.Writer, colors, bpc, columns int) (*PNGUnpredictWriter, error) {
	pw, err := NewPNGPredictorWriter(io.Discard, colors, bpc, columns)
	if err != nil {
		return nil, err
	}
	rowBytes := len(pw.cur)
	return &PNGUnpredictWriter{
		w: w, bpp: pw.p.bpp, src: make([]byte, rowBytes+1),
		cur: make([]byte, rowBytes), prev: make([]byte, rowBytes),
	}, nil
}

// Write undoes the prediction of each row b completes and writes it, and
// returns the first error the underlying writer returns.
func (uw *PNGUnpredictWriter) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		k := copy(uw.src[uw.fill:], b)
		uw.fill += k
		b = b[k:]
		n += k
		if uw.fill < len(uw.src) {
			break
		}
		unpredictPNGRow(uw.cur, uw.src[1:], uw.prev, uw.bpp, uw.src[0])
		if _, err := uw.w.Write(uw.cur); err != nil {
			return n, err
		}
		uw.cur, uw.prev = uw.prev, uw.cur
		uw.fill = 0
	}
	return n, nil
}

// Close reports [ErrPredictorLayout] when the bytes written end inside a
// row. It does not close the underlying writer.
func (uw *PNGUnpredictWriter) Close() error {
	if uw.fill != 0 {
		return fmt.Errorf("%w: %d bytes past the last whole row", ErrPredictorLayout, uw.fill)
	}
	return nil
}
