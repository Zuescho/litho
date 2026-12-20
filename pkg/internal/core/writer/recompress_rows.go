package writer

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/models"
)

// errSamplesDiffer reports a re-encoding that does not decode to the
// samples it encodes.
var errSamplesDiffer = errors.New("the re-encoding decodes to other samples")

// sampleSource opens the decoded samples of an image. The reader fails
// rather than end on salvaged data, so a source read to its end without an
// error and closed without one is whole.
type sampleSource func(ctx context.Context) (io.ReadCloser, error)

// soundSource returns the [sampleSource] of the image whose dictionary,
// its filter keys made direct, is source and whose data raw returns.
func soundSource(dec *filter.Decoder, source ast.PdfDict, raw func(context.Context) ([]byte, error)) sampleSource {
	if dec == nil {
		dec = filter.NewDecoder(nil, models.Limits{})
	}
	return func(ctx context.Context) (io.ReadCloser, error) {
		return dec.NewSoundStreamReader(ctx, ast.NewLazyStream(source, raw))
	}
}

// copySamples writes the samples src opens to w and returns how many it
// wrote, failing when the samples are salvaged.
func copySamples(ctx context.Context, src sampleSource, w io.Writer) (int64, error) {
	rc, err := src(ctx)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, rc)
	if closeErr := rc.Close(); err == nil {
		err = closeErr
	}
	return n, err
}

// encodeByRows returns the samples src opens compressed with FlateDecode at
// zlib's best level, after PNG prediction under layout when it is not nil:
// the bytes [encodeCandidate] returns for the same samples held whole.
func encodeByRows(ctx context.Context, src sampleSource, layout *predictorLayout) ([]byte, error) {
	var buf bytes.Buffer
	if err := compressByRows(ctx, src, layout, zlib.BestCompression, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// compressByRows writes to out the samples src opens compressed with
// FlateDecode at the zlib level given, after PNG prediction under layout
// when it is not nil.
func compressByRows(ctx context.Context, src sampleSource, layout *predictorLayout, level int, out io.Writer) error {
	zw, err := zlib.NewWriterLevel(out, level)
	if err != nil {
		return err
	}
	var w io.Writer = zw
	var pw *filter.PNGPredictorWriter
	if layout != nil {
		if pw, err = filter.NewPNGPredictorWriter(zw, layout.colors, layout.bpc, layout.columns); err != nil {
			return err
		}
		w = pw
	}
	if _, err := copySamples(ctx, src, w); err != nil {
		return err
	}
	if pw != nil {
		if err := pw.Close(); err != nil {
			return err
		}
	}
	return zw.Close()
}

// planRecompressionByRows is [planRecompression] for an image past the
// image budget, which it never holds decoded where the decoder streams its
// chain: the samples are read through a stream, from a decoder that fails
// on salvaged data as [DecodeWhole] refuses it, once for each candidate
// encoding, compressed as they come and only counted, then once for each
// form at the best level, and once more beside the decoding of the output
// kept, which must give them back. The colours of an Indexed form
// ([indexedForm]) are gathered in one more reading, which stops at the
// first colour past those an Indexed space holds. A chain the decoder does
// not stream is decoded whole under the stream budget, as [DecodeWhole]
// decodes it.
//
// The forms, their candidates and the choice are those of
// planRecompression, so the re-encoding is the one it writes under a larger
// budget. An image whose FlateDecode a plugin claims is left as it is: the
// check decodes the re-encoding with the built-in decoder.
func planRecompressionByRows(
	ctx context.Context,
	pending map[int]ast.PdfObject,
	s ast.PdfStream,
	source ast.PdfDict,
	dec *filter.Decoder,
	width, height int64,
) (recompressionPlan, bool, error) {
	if dec.Handles("FlateDecode") || dec.Handles("Fl") {
		return recompressionPlan{}, false, nil
	}
	src := soundSource(dec, source, s.Bytes)
	// Every error but the context's leaves the image as it is: damaged,
	// salvaged or past the stream budget.

	var plain byteCount
	n, err := countCompressed(ctx, src, nil, &plain)
	if err != nil {
		return recompressionPlan{}, false, ctx.Err()
	}
	before, err := serializedSize(ctx, s)
	if err != nil {
		return recompressionPlan{}, false, ctx.Err()
	}
	forms := []rowForm{{
		src:      src,
		dict:     s.Dict,
		layout:   samplePredictorLayout(pending, s.Dict, width, height, intconv.Clamp(n)),
		screened: plain.n,
	}}
	if f, ok, err := indexedFormByRows(ctx, pending, s.Dict, src, n, width, height); err != nil {
		return recompressionPlan{}, false, err
	} else if ok {
		forms = append(forms, f)
	}

	var (
		best  rowForm
		kept  []byte
		dict  ast.PdfDict
		after int64 = -1
	)
	for _, f := range forms {
		layout, screened, err := f.screen(ctx)
		if err != nil {
			return recompressionPlan{}, false, err
		}
		if screened < 0 || screened > before+before/screenSlack {
			continue
		}
		encoded, err := encodeByRows(ctx, f.src, layout)
		if err != nil {
			return recompressionPlan{}, false, ctx.Err()
		}
		d := candidateDict(f.dict, layout)
		size, err := serializedSize(ctx, ast.NewStream(d, encoded))
		if err != nil {
			return recompressionPlan{}, false, ctx.Err()
		}
		if size < before && (after < 0 || size < after) {
			best, kept, dict, after = f, encoded, d, size
			best.layout = layout
		}
	}
	if after < 0 {
		return recompressionPlan{}, false, nil
	}
	if err := checkByRows(ctx, best.src, kept, best.layout); err != nil {
		return recompressionPlan{}, false, ctx.Err()
	}
	return recompressionPlan{
		source: source, dict: dict, encoded: kept, saved: before - after,
		layout: best.layout, indexed: best.indexed, streamed: true,
	}, true, nil
}

// rowForm is a [sampleForm] whose samples are read through a stream:
// [planRecompressionByRows] weighs it. screened is the size of its samples
// compressed at zlib's default level without a predictor, or -1 when not
// yet counted.
type rowForm struct {
	src      sampleSource
	dict     ast.PdfDict
	layout   *predictorLayout
	indexed  *indexedPalette
	screened int64
}

// screen is [screenLayouts] for f: the layout under which f's samples
// compress smallest at zlib's default level, nil for no predictor, and that
// size, or -1 when no layout encodes. The error is only ever the context's.
func (f rowForm) screen(ctx context.Context) (*predictorLayout, int64, error) {
	var (
		best     *predictorLayout
		screened = f.screened
	)
	if screened < 0 {
		var plain byteCount
		if _, err := countCompressed(ctx, f.src, nil, &plain); err == nil {
			screened = plain.n
		} else if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, -1, ctxErr
		}
	}
	if f.layout != nil {
		var predicted byteCount
		if _, err := countCompressed(ctx, f.src, f.layout, &predicted); err == nil {
			if screened < 0 || predicted.n < screened {
				best, screened = f.layout, predicted.n
			}
		} else if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, -1, ctxErr
		}
	}
	return best, screened, nil
}

// indexedFormByRows is [indexedForm] for samples read through src, n bytes
// of them: the Indexed form, its samples read through a stream that maps
// each row of src to its indices, or false when the image does not qualify.
// The error is only ever the context's.
func indexedFormByRows(
	ctx context.Context,
	pending map[int]ast.PdfObject,
	dict ast.PdfDict,
	src sampleSource,
	n, width, height int64,
) (rowForm, bool, error) {
	basis, ok := indexedBasisOf(pending, dict)
	if !ok || n != width*height*rgbComponents {
		return rowForm{}, false, nil
	}
	set := newColorSet()
	if err := eachRow(ctx, src, width*rgbComponents, func(row []byte) error {
		if !set.add(row) {
			return errTooManyColors
		}
		return nil
	}); err != nil {
		return rowForm{}, false, ctx.Err()
	}
	form := basis.form(dict, set.colors(), width)
	return rowForm{
		src:      indexSource(src, form.indexed),
		dict:     form.dict,
		layout:   form.layout,
		indexed:  form.indexed,
		screened: -1,
	}, true, nil
}

// errTooManyColors stops the gathering of an image's colours at the first
// colour past those an Indexed space holds.
var errTooManyColors = errors.New("more colours than an Indexed space holds")

// eachRow calls fn with each row of rowLen bytes of the samples src opens,
// and fails when they are not whole rows, when fn fails, or when they are
// salvaged.
func eachRow(ctx context.Context, src sampleSource, rowLen int64, fn func(row []byte) error) error {
	rc, err := src(ctx)
	if err != nil {
		return err
	}
	row := make([]byte, rowLen) // at most MaxStreamBytes: the samples decoded to n of them
	err = func() error {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			switch _, err := io.ReadFull(rc, row); {
			case err == io.EOF:
				return nil
			case err != nil:
				return err
			}
			if err := fn(row); err != nil {
				return err
			}
		}
	}()
	if closeErr := rc.Close(); err == nil {
		err = closeErr
	}
	return err
}

// indexSource returns the [sampleSource] of the indices into palette of the
// samples src opens, a row at a time. A row of a colour missing from the
// palette, or that the indices do not map back to, fails the read.
func indexSource(src sampleSource, palette *indexedPalette) sampleSource {
	return func(ctx context.Context) (io.ReadCloser, error) {
		index, ok := palette.index()
		if !ok {
			return nil, errSamplesDiffer
		}
		rc, err := src(ctx)
		if err != nil {
			return nil, err
		}
		return &indexReader{
			ReadCloser: rc, palette: palette, index: index,
			row: make([]byte, palette.width*rgbComponents),
		}, nil
	}
}

// indexReader reads the indices of the rows of samples its ReadCloser
// reads, as [indexSource] describes.
type indexReader struct {
	io.ReadCloser
	palette *indexedPalette
	index   map[rgbColor]byte
	row     []byte
	pending []byte
}

// Read reads the next indices, mapping the next row when the last is read.
func (r *indexReader) Read(p []byte) (int, error) {
	for len(r.pending) == 0 {
		switch _, err := io.ReadFull(r.ReadCloser, r.row); {
		case err == io.EOF:
			return 0, io.EOF
		case err == io.ErrUnexpectedEOF:
			return 0, errSamplesDiffer
		case err != nil:
			return 0, err
		}
		indices, ok := r.palette.indicesWith(r.index, r.row)
		if !ok || !bytes.Equal(r.palette.expand(indices, 1), r.row) {
			return 0, errSamplesDiffer
		}
		r.pending = indices
	}
	k := copy(p, r.pending)
	r.pending = r.pending[k:]
	return k, nil
}

// countCompressed counts into c the bytes [compressByRows] writes at zlib's
// default level, and returns how many samples it read.
func countCompressed(ctx context.Context, src sampleSource, layout *predictorLayout, c *byteCount) (int64, error) {
	var samples int64
	counted := func(ctx context.Context) (io.ReadCloser, error) {
		rc, err := src(ctx)
		if err != nil {
			return nil, err
		}
		return &countingReader{ReadCloser: rc, n: &samples}, nil
	}
	err := compressByRows(ctx, counted, layout, zlib.DefaultCompression, c)
	return samples, err
}

// checkByRows decodes encoded, FlateDecode data after PNG prediction under
// layout when it is not nil, a row at a time, and compares it with the
// samples src opens, read beside it: it fails unless they are the same
// bytes, as many.
func checkByRows(ctx context.Context, src sampleSource, encoded []byte, layout *predictorLayout) error {
	rc, err := src(ctx)
	if err != nil {
		return err
	}
	cmp := &compareWriter{r: rc}
	err = func() error {
		zr, err := zlib.NewReader(bytes.NewReader(encoded))
		if err != nil {
			return err
		}
		var w io.Writer = cmp
		var uw *filter.PNGUnpredictWriter
		if layout != nil {
			if uw, err = filter.NewPNGUnpredictWriter(cmp, layout.colors, layout.bpc, layout.columns); err != nil {
				return err
			}
			w = uw
		}
		if _, err := io.Copy(w, zr); err != nil { //nolint:gosec // The data is litho's own re-encoding, and the comparison fails it past the source's samples, which the stream budget bounds.
			return err
		}
		if uw != nil {
			if err := uw.Close(); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// The samples end where the decoding does.
		var one [1]byte
		switch k, err := io.ReadFull(rc, one[:]); {
		case k != 0:
			return errSamplesDiffer
		case err != io.EOF:
			return err
		}
		return nil
	}()
	if closeErr := rc.Close(); err == nil {
		err = closeErr
	}
	return err
}

// compareWriter fails a write whose bytes are not the next bytes of r.
type compareWriter struct {
	r       io.Reader
	scratch []byte
}

// Write compares p with the next len(p) bytes of r.
func (c *compareWriter) Write(p []byte) (int, error) {
	if cap(c.scratch) < len(p) {
		c.scratch = make([]byte, len(p))
	}
	got := c.scratch[:len(p)]
	if _, err := io.ReadFull(c.r, got); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return 0, errSamplesDiffer
		}
		return 0, fmt.Errorf("reading the samples to compare: %w", err)
	}
	if !bytes.Equal(got, p) {
		return 0, errSamplesDiffer
	}
	return len(p), nil
}

// countingReader counts into n the bytes read through it.
type countingReader struct {
	io.ReadCloser
	n *int64
}

// Read reads the next bytes and counts them.
func (c *countingReader) Read(p []byte) (int, error) {
	k, err := c.ReadCloser.Read(p)
	*c.n += int64(k)
	return k, err
}

// byteCount is an io.Writer that counts what it is given.
type byteCount struct {
	n int64
}

// Write counts p.
func (c *byteCount) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}
