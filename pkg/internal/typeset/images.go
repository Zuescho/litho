package typeset

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/filter/dct"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// EncodeImage returns img as an [ImageSource] of Flate-compressed 8-bit
// samples, lossless: DeviceGray for an [*image.Gray], DeviceRGB otherwise,
// with its alpha, when any pixel is not opaque, as a separate stream for
// the soft mask. Colours are stored straight, not premultiplied, as the
// soft mask expects (ISO 32000-1, 11.6.5.3).
//
// It reads img row by row and keeps nothing of it: the caller may drop img
// once it returns. It releases what img was charged to the conversion's
// memory budget ([ChargeImage]) and charges the compressed samples the
// document holds in memory, the ones a [PictureStore] on ctx does not take
// to its file; a refused charge fails with the budget's error, and a store
// that cannot write its file fails with that error. It returns an error
// wrapping [ErrInvalidImage] for an
// empty picture, one wrapping [ErrLimitExceeded] for a picture past the
// pixels a source may hold, and one wrapping ctx.Err() when ctx ends
// first.
func EncodeImage(ctx context.Context, img image.Image) (*ImageSource, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: nil picture", ErrInvalidImage)
	}
	defer ReleaseImage(ctx, img)
	src, err := encodeImage(ctx, img)
	if err != nil {
		return nil, err
	}
	if err := keep(ctx, src); err != nil {
		return nil, fmt.Errorf("encoding image: %w", err)
	}
	return src, nil
}

// encodeImage is [EncodeImage] without the budget, for a picture that is
// not nil.
func encodeImage(ctx context.Context, img image.Image) (*ImageSource, error) {
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()
	if err := checkPixels(width, height); err != nil {
		return nil, err
	}
	if p, ok := img.(*image.Paletted); ok && width*height > maxRGBPaletted { // fits int: w*h <= maxImagePixels (<= MaxInt/4), checkPixels above
		return encodePaletted(ctx, p)
	}
	src := &ImageSource{Width: width, Height: height}
	if gray, ok := img.(*image.Gray); ok {
		src.Gray = true
		samples, err := deflateRows(ctx, height, func(y int, put func([]byte) error) error {
			off := gray.PixOffset(b.Min.X, b.Min.Y+y)
			return put(gray.Pix[off : off+width])
		})
		if err != nil {
			return nil, fmt.Errorf("encoding image: %w", err)
		}
		src.Samples = samples
		return src, nil
	}

	// A picture that says it is opaque skips the alpha stream: Opaque is
	// true only when every alpha is at its maximum, which straight alpha
	// keeps at 0xFF.
	opaque := false
	if o, ok := img.(interface{ Opaque() bool }); ok {
		opaque = o.Opaque()
	}
	rgb := make([]byte, 3*width) // fits int: width is at most maxImagePixels, checked above
	alphaRow := make([]byte, width)
	translucent := false
	row := func(y int) {
		y += b.Min.Y
		if n, ok := img.(*image.NRGBA); ok {
			pix := n.Pix[n.PixOffset(b.Min.X, y):]
			for x := range width {
				copy(rgb[3*x:3*x+3], pix[4*x:4*x+3])
				alphaRow[x] = pix[4*x+3]
			}
		} else {
			for x := range width {
				c := straight(img, b.Min.X+x, y)
				rgb[3*x], rgb[3*x+1], rgb[3*x+2] = c.R, c.G, c.B
				alphaRow[x] = c.A
			}
		}
		if !translucent {
			for _, a := range alphaRow {
				if a != 0xFF {
					translucent = true
					break
				}
			}
		}
	}

	var alpha bytes.Buffer
	var az *zlib.Writer
	if !opaque {
		az = newZlib(&alpha)
		defer releaseZlib(az)
	}
	samples, err := deflateRows(ctx, height, func(y int, put func([]byte) error) error {
		row(y)
		if az != nil {
			if _, err := az.Write(alphaRow); err != nil {
				return fmt.Errorf("compressing: %w", err)
			}
		}
		return put(rgb)
	})
	if err != nil {
		return nil, fmt.Errorf("encoding image: %w", err)
	}
	src.Samples = samples
	if az != nil && translucent {
		if err := az.Close(); err != nil {
			return nil, fmt.Errorf("encoding image mask: compressing: %w", err)
		}
		src.Alpha = bytes.Clone(alpha.Bytes())
	}
	return src, nil
}

// JPEGImage returns the JPEG file data as an [ImageSource] written as it
// is, decoded by DCTDecode (ISO 32000-1, 7.4.8). It reads the frame header
// alone and keeps data, which the caller must not modify, or copies it to
// the file of a [PictureStore] on ctx, as [EncodeImage] keeps samples: data
// kept in memory is charged to the conversion's memory budget, and a
// refused charge fails with the budget's error. It returns an error
// wrapping [ErrInvalidImage] for a header it cannot read or a colour model
// DCTDecode does not take, and one wrapping [ErrLimitExceeded] for a
// picture past the pixels a source may hold.
//
// An Adobe-marked CMYK or YCCK JPEG stores its samples inverted, which
// DCTDecode hands on unchanged ([dct.AdobeMarked]): its source has a layout
// that inverts them back. A CMYK JPEG without the marker is read as it is.
func JPEGImage(ctx context.Context, data []byte) (*ImageSource, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: JPEG header: %w", ErrInvalidImage, err)
	}
	if _, err := jpegColorSpace(cfg.ColorModel); err != nil {
		return nil, err
	}
	if err := checkPixels(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	src := &ImageSource{Width: cfg.Width, Height: cfg.Height, JPEG: data}
	if cfg.ColorModel == color.CMYKModel && dct.AdobeMarked(data) {
		src.Layout = &ImageLayout{Components: 4, Invert: true}
	}
	if err := keep(ctx, src); err != nil {
		return nil, fmt.Errorf("reading JPEG: %w", err)
	}
	return src, nil
}

// Decode returns the pixels of s: an [*image.Gray] for gray samples, an
// [*image.NRGBA] for colour ones, its alpha 0xFF where s has none, and
// what image/jpeg decodes for a JPEG. The picture is new on every call and
// belongs to the caller. It returns an error wrapping [ErrInvalidImage]
// for bytes that do not decode to the source's size, and one wrapping
// ctx.Err() when ctx ends first. The picture is charged to the
// conversion's memory budget before it is made, by the layout of its colour
// model ([limits.PixelCost]), and a refused charge fails
// with the budget's error: the caller gives the charge back with
// [EncodeImage] or [ReleaseImage] once it drops the picture.
func (s *ImageSource) Decode(ctx context.Context) (image.Image, error) {
	if err := checkPixels(s.Width, s.Height); err != nil {
		return nil, err
	}
	if l := s.Layout; l != nil && !s.predicted && !l.indexed() && !l.cmyk() && !l.adobe() {
		return nil, fmt.Errorf("%w: a source with a layout is written, not decoded", ErrInvalidImage)
	}
	if s.page != nil {
		return nil, fmt.Errorf("%w: an embedded PDF page is written, not decoded", ErrInvalidImage)
	}
	model := color.NRGBAModel
	switch {
	case s.IsJPEG():
		// image/jpeg decodes to the layout of the frame's components:
		// gray, Y'CbCr or CMYK.
		cfg, err := jpeg.DecodeConfig(s.jpegReader())
		if err != nil {
			return nil, fmt.Errorf("%w: JPEG header: %w", ErrInvalidImage, err)
		}
		model = cfg.ColorModel
	case s.Gray:
		model = color.GrayModel
	}
	if err := ChargeImage(ctx, s.Width, s.Height, model); err != nil {
		return nil, err
	}
	var scratch int64
	if s.IsJPEG() {
		// A progressive JPEG's coefficients live beside the picture
		// while it decodes ([DecoderScratch]).
		scratch = jpegScratch(bufio.NewReader(s.jpegReader()))
	}
	mem := limits.BudgetFrom(ctx)
	if err := mem.Charge(scratch, "picture decoders"); err != nil {
		mem.Release(int64(s.Width) * int64(s.Height) * limits.PixelCost(model))
		return nil, fmt.Errorf("decoding image: %w", err)
	}
	img, err := s.decode(ctx)
	mem.Release(scratch)
	if err != nil {
		limits.BudgetFrom(ctx).Release(int64(s.Width) * int64(s.Height) * limits.PixelCost(model))
		return nil, err
	}
	return img, nil
}

// decode is [ImageSource.Decode] without the budget.
func (s *ImageSource) decode(ctx context.Context) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("decoding image: %w", err)
	}
	if s.page != nil {
		return nil, fmt.Errorf("%w: an embedded PDF page is written, not decoded", ErrInvalidImage)
	}
	if err := checkPixels(s.Width, s.Height); err != nil {
		return nil, err
	}
	if s.IsJPEG() {
		img, err := jpeg.Decode(s.jpegReader())
		if err != nil {
			return nil, fmt.Errorf("%w: JPEG: %w", ErrInvalidImage, err)
		}
		return img, nil
	}
	rect := image.Rect(0, 0, s.Width, s.Height)
	if s.Gray {
		img := image.NewGray(rect)
		var err error
		if s.predicted {
			err = unfilter(s.samplesReader(), s.Height, s.Width, 1, func(y int, row []byte) error {
				copy(img.Pix[y*img.Stride:], row) // fits int: y < Height: < 4*W*H <= 4*maxImagePixels, checkPixels
				return nil
			})
		} else {
			err = inflateInto(s.samplesReader(), img.Pix)
		}
		if err != nil {
			return nil, err
		}
		return img, nil
	}
	img := image.NewNRGBA(rect)
	if l := s.Layout; l != nil && l.cmyk() {
		return img, decodeCMYK(s, img)
	} else if l != nil {
		return img, decodeIndexed(s, l, img)
	}
	// The samples are read a row at a time into the picture, which is
	// the memory charged for the decode: a scratch copy of every sample
	// would be three more bytes a pixel, charged to nothing.
	rgb := func(y int, row []byte) error {
		pix := img.Pix[y*img.Stride:] // fits int: y < Height: < 4*W*H <= 4*maxImagePixels, checkPixels
		for x := range s.Width {
			copy(pix[4*x:4*x+3], row[3*x:3*x+3])
			pix[4*x+3] = 0xFF
		}
		return nil
	}
	var err error
	if s.predicted {
		err = unfilter(s.samplesReader(), s.Height, 3*s.Width, 3, rgb)
	} else {
		err = inflateRows(s.samplesReader(), s.Height, 3*s.Width, rgb)
	}
	if err != nil {
		return nil, err
	}
	if s.hasAlpha() {
		err := inflateRows(s.alphaReader(), s.Height, s.Width, func(y int, row []byte) error {
			pix := img.Pix[y*img.Stride:] // fits int: y < Height: < 4*W*H <= 4*maxImagePixels, checkPixels
			for x, a := range row {
				pix[4*x+3] = a
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return img, nil
}

// inflateRows decompresses the zlib stream z, the given rows of stride bytes,
// handing each row to use in one buffer of its own, which use may not
// keep; the stream must hold exactly those rows.
func inflateRows(z io.Reader, rows, stride int, use func(y int, row []byte) error) error {
	r, err := zlib.NewReader(z)
	if err != nil {
		return fmt.Errorf("%w: samples: %w", ErrInvalidImage, err)
	}
	defer r.Close() // Close reports nothing a read did not
	row := make([]byte, stride)
	for y := range rows {
		if _, err := io.ReadFull(r, row); err != nil {
			return fmt.Errorf("%w: samples: %w", ErrInvalidImage, err)
		}
		if err := use(y, row); err != nil {
			return err
		}
	}
	var one [1]byte
	if n, _ := r.Read(one[:]); n > 0 { // only the count matters: a byte past the size is the fault
		return fmt.Errorf("%w: samples past %d bytes", ErrInvalidImage, int64(rows)*int64(stride))
	}
	return nil
}

// decodeIndexed decodes the samples of s, indices into the palette of its
// layout l, and the 8-bit alpha beside them, into img.
func decodeIndexed(s *ImageSource, l *ImageLayout, img *image.NRGBA) error {
	if !l.indexed() {
		return fmt.Errorf("%w: a layout of %d components of %d bits is written, not decoded", ErrInvalidImage, l.Components, l.BitsPerComponent)
	}
	stride := int(l.rowBytes(s.Width)) // fits int: at most the samples of maxImagePixels pixels
	bits := l.BitsPerComponent
	colors := len(l.Palette) / 3
	row := func(y int, row []byte) error {
		pix := img.Pix[y*img.Stride:] // fits int: y < Height: < 4*W*H <= 4*maxImagePixels, checkPixels
		for x := range s.Width {
			// By whole bytes of eight samples: x*bits passes a 32-bit
			// int on a row of more than 2^28 samples of 8 bits.
			bit := x % 8 * bits
			v := int(row[x/8*bits+bit/8]>>(8-bits-bit%8)) & (1<<bits - 1)
			if v >= colors {
				return fmt.Errorf("%w: index %d past a palette of %d colours", ErrInvalidImage, v, colors)
			}
			copy(pix[4*x:4*x+3], l.Palette[3*v:3*v+3])
			pix[4*x+3] = 0xFF
		}
		return nil
	}
	var err error
	if s.predicted {
		err = unfilter(s.samplesReader(), s.Height, stride, 1, row)
	} else {
		err = inflateRows(s.samplesReader(), s.Height, stride, row)
	}
	if err != nil || l.AlphaBits == 0 || !s.hasAlpha() {
		return err
	}
	return inflateRows(s.alphaReader(), s.Height, s.Width, func(y int, row []byte) error {
		pix := img.Pix[y*img.Stride:] // fits int: y < Height: < 4*W*H <= 4*maxImagePixels, checkPixels
		for x, a := range row {
			pix[4*x+3] = a
		}
		return nil
	})
}

// cmyk reports whether l lays out opaque 8-bit CMYK samples, which
// [ImageSource.Decode] converts as image/color does those of a JPEG.
func (l *ImageLayout) cmyk() bool {
	return l.Components == 4 && l.BitsPerComponent == 8 && !l.Invert && !l.JPX && l.AlphaBits == 0
}

// adobe reports whether l is the layout [JPEGImage] gives an Adobe-marked CMYK
// JPEG, whose samples image/jpeg inverts back as it decodes them.
func (l *ImageLayout) adobe() bool {
	return l.Components == 4 && l.Invert && l.BitsPerComponent == 0 && !l.JPX && l.ICC == nil
}

// decodeCMYK decodes the CMYK samples of s ([ImageLayout.cmyk]) into img.
func decodeCMYK(s *ImageSource, img *image.NRGBA) error {
	return inflateRows(s.samplesReader(), s.Height, int(s.Layout.rowBytes(s.Width)), func(y int, row []byte) error { // fits int: at most 4*maxImagePixels, checkPixels
		pix := img.Pix[y*img.Stride:] // fits int: y < Height: < 4*W*H <= 4*maxImagePixels, checkPixels
		for x := 0; x < len(row); x += 4 {
			pix[x], pix[x+1], pix[x+2] = color.CMYKToRGB(row[x], row[x+1], row[x+2], row[x+3])
			pix[x+3] = 0xFF
		}
		return nil
	})
}

// indexed reports whether l lays out indices into an RGB palette, with an
// 8-bit alpha or none, which [ImageSource.Decode] reads back.
func (l *ImageLayout) indexed() bool {
	return l.Palette != nil && l.Components == 1 && l.ICC == nil && !l.Invert && l.BitsPerComponent <= 8 && (l.AlphaBits == 0 || l.AlphaBits == 8)
}

// checkPixels checks that a picture of width by height pixels has pixels
// and stays within [maxImagePixels].
func checkPixels(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("%w: %d by %d pixels", ErrInvalidImage, width, height)
	}
	// Dividing keeps the comparison free of the overflow width*height
	// risks on a 32-bit int.
	if width > maxImagePixels/height {
		return fmt.Errorf("%w: image of %d by %d pixels, at most %d pixels", ErrLimitExceeded, width, height, maxImagePixels)
	}
	return nil
}

// deflateRows compresses the rows put hands on, rows calls in all, and
// returns the zlib stream in a slice of its own length. ctx is checked
// once a row.
func deflateRows(ctx context.Context, rows int, row func(y int, put func([]byte) error) error) ([]byte, error) {
	var buf bytes.Buffer
	z := newZlib(&buf)
	defer releaseZlib(z)
	put := func(p []byte) error {
		if _, err := z.Write(p); err != nil {
			return fmt.Errorf("compressing: %w", err)
		}
		return nil
	}
	for y := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := row(y, put); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, fmt.Errorf("compressing: %w", err)
	}
	// The source outlives the conversion's other buffers: the clone drops
	// the spare capacity the buffer grew.
	return bytes.Clone(buf.Bytes()), nil
}

// inflateInto decompresses the zlib stream z into dst, which it must fill
// exactly.
func inflateInto(z io.Reader, dst []byte) error {
	r, err := zlib.NewReader(z)
	if err != nil {
		return fmt.Errorf("%w: samples: %w", ErrInvalidImage, err)
	}
	defer r.Close() // Close reports nothing a read did not
	if _, err := io.ReadFull(r, dst); err != nil {
		return fmt.Errorf("%w: samples: %w", ErrInvalidImage, err)
	}
	var one [1]byte
	if n, _ := r.Read(one[:]); n > 0 { // only the count matters: a byte past the size is the fault
		return fmt.Errorf("%w: samples past %d bytes", ErrInvalidImage, len(dst))
	}
	return nil
}

// image returns the XObject of src, writing it on first use: a source
// placed several times, on one page or many, is written once.
func (w *docWriter) image(ctx context.Context, src *ImageSource) (ast.PdfIndirectRef, error) {
	if ref, ok := w.images[src]; ok {
		return ref, nil
	}
	var stream ast.PdfStream
	switch {
	case src.page != nil:
		s, err := w.pageXObject(ctx, src)
		if err != nil {
			return ast.PdfIndirectRef{}, err
		}
		// The form is shared, so spill passes over it; a picture's bytes
		// were counted when it was encoded.
		if err := w.mem.ChargeOutput(s.DataSize(), "embedded pages"); err != nil {
			return ast.PdfIndirectRef{}, err
		}
		stream = s
	case src.Layout != nil:
		s, err := w.layoutXObject(src)
		if err != nil {
			return ast.PdfIndirectRef{}, err
		}
		stream = s
	case src.IsJPEG():
		s, err := jpegXObject(src)
		if err != nil {
			return ast.PdfIndirectRef{}, err
		}
		stream = s
	default:
		stream = w.pictureXObject(src)
	}
	ref := w.alloc.Alloc(stream)
	w.shared[ref.ObjectNum] = true
	w.images[src] = ref
	return ref, nil
}

// jpegXObject wraps the JPEG file of src as an image XObject decoded by
// DCTDecode (ISO 32000-1, 7.4.8 and 8.9.5), its bytes as they are, read
// from a [PictureStore]'s file when it keeps them. Width, height and colour
// space come from the frame header.
func jpegXObject(src *ImageSource) (ast.PdfStream, error) {
	cfg, err := jpeg.DecodeConfig(src.jpegReader())
	if err != nil {
		return ast.PdfStream{}, fmt.Errorf("%w: JPEG header: %w", ErrInvalidImage, err)
	}
	cs, err := jpegColorSpace(cfg.ColorModel)
	if err != nil {
		return ast.PdfStream{}, err
	}
	return src.stream(ast.PdfDict{
		"Type":             ast.PdfName("XObject"),
		"Subtype":          ast.PdfName("Image"),
		"Width":            ast.PdfInt(cfg.Width),
		"Height":           ast.PdfInt(cfg.Height),
		"ColorSpace":       cs,
		"BitsPerComponent": ast.PdfInt(8),
		"Filter":           ast.PdfName("DCTDecode"),
	}, src.JPEG, func(st *storedPicture) writer.Blob { return st.jpeg }), nil
}

// jpegColorSpace maps the colour model image/jpeg reads from a frame's
// component count to the device space of that count (ISO 32000-1, 8.6.4):
// 1 to DeviceGray, 3 to DeviceRGB, 4 to DeviceCMYK.
func jpegColorSpace(m color.Model) (ast.PdfName, error) {
	switch m {
	case color.GrayModel:
		return "DeviceGray", nil
	case color.YCbCrModel, color.RGBAModel:
		return "DeviceRGB", nil
	case color.CMYKModel:
		return "DeviceCMYK", nil
	default:
		return "", fmt.Errorf("%w: JPEG colour model %T", ErrInvalidImage, m)
	}
}

// pictureXObject writes src's samples as an 8-bit FlateDecode image
// XObject (ISO 32000-1, 8.9.5), DeviceGray or DeviceRGB, under the PNG
// predictors for a source of [PNGImage] (7.4.4.4), with its alpha,
// when it has one, as a DeviceGray soft mask (11.6.5.3) the image names in
// /SMask. The streams share the source's bytes, nothing copied, or read
// them from a [PictureStore]'s file as the file is written.
func (w *docWriter) pictureXObject(src *ImageSource) ast.PdfStream {
	dict := func(cs ast.PdfName) ast.PdfDict {
		return ast.PdfDict{
			"Type":             ast.PdfName("XObject"),
			"Subtype":          ast.PdfName("Image"),
			"Width":            ast.PdfInt(src.Width),
			"Height":           ast.PdfInt(src.Height),
			"ColorSpace":       cs,
			"BitsPerComponent": ast.PdfInt(8),
			"Filter":           ast.PdfName("FlateDecode"),
		}
	}
	samples := func(st *storedPicture) writer.Blob { return st.samples }
	if src.Gray {
		gray := dict("DeviceGray")
		if src.predicted {
			gray["DecodeParms"] = predictorParms(src.Width, 1, 8)
		}
		return src.stream(gray, src.Samples, samples)
	}
	main := dict("DeviceRGB")
	if src.predicted {
		main["DecodeParms"] = predictorParms(src.Width, 3, 8)
	}
	if src.hasAlpha() {
		mask := w.alloc.Alloc(src.stream(dict("DeviceGray"), src.Alpha, func(st *storedPicture) writer.Blob { return st.alpha }))
		w.shared[mask.ObjectNum] = true
		main["SMask"] = mask
	}
	return src.stream(main, src.Samples, samples)
}

// NRGBAAt returns the pixel of img at (x, y) as color.NRGBAModel converts
// the colour At returns, without the colour boxed: a picture of millions of
// pixels read through At allocates one value a pixel.
func NRGBAAt(img image.Image, x, y int) color.NRGBA {
	switch p := img.(type) {
	case *image.NRGBA:
		return p.NRGBAAt(x, y)
	case *image.Gray:
		v := p.GrayAt(x, y).Y
		return color.NRGBA{R: v, G: v, B: v, A: 0xFF}
	case *image.Paletted:
		// The model returns an entry that is a color.NRGBA as it is.
		return color.NRGBAModel.Convert(p.At(x, y)).(color.NRGBA) //nolint:forcetypeassert // NRGBAModel returns color.NRGBA
	}
	return straight(img, x, y)
}

// straight returns the pixel of img at (x, y) with straight alpha. It
// reads a picture that offers it through RGBA64At, the value At's colour
// gives without the colour boxed: a picture of millions of pixels read
// through At allocates one value a pixel.
func straight(img image.Image, x, y int) color.NRGBA {
	if p, ok := img.(image.RGBA64Image); ok {
		c := p.RGBA64At(x, y)
		return unpremultiply(uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A))
	}
	return unpremultiply(img.At(x, y).RGBA())
}

// unpremultiply returns the 16-bit premultiplied channels of a colour, as
// color.Color's RGBA returns them, with straight alpha at 8 bits.
func unpremultiply(r, g, b, a uint32) color.NRGBA {
	if a == 0 {
		return color.NRGBA{}
	}
	// RGBA returns 16-bit premultiplied channels; dividing by alpha
	// restores straight ones, each at most 0xFFFF, so the shift leaves a
	// byte.
	un := func(c uint32) uint8 {
		return uint8((c * 0xFFFF / a) >> 8) //nolint:gosec // G115: c <= a, so the quotient is at most 0xFFFF and the shift leaves 8 bits
	}
	return color.NRGBA{R: un(r), G: un(g), B: un(b), A: uint8(a >> 8)} //nolint:gosec // G115: a is at most 0xFFFF, so the shift leaves 8 bits
}
