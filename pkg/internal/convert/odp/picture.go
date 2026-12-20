package odp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	imgcolor "image/color"
	_ "image/gif"  // registers GIF with image.Decode
	_ "image/jpeg" // registers JPEG with image.Decode
	_ "image/png"  // registers PNG with image.Decode
	"strings"

	_ "golang.org/x/image/bmp"  // registers BMP with image.Decode
	_ "golang.org/x/image/tiff" // registers TIFF with image.Decode

	"github.com/gotenberg/litho/pkg/internal/chart"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/metafile"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/shape"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// picResult is one decoded picture, nil when it is not drawn.
type picResult struct {
	pic *layout.Picture
	// pdfErr, set when pic is nil, is why an embedded PDF file does not
	// draw: its frame then draws its replacement picture.
	pdfErr error
}

// picture decodes the picture an element holds through xlink:href or
// office:binary-data (ODF 1.3, Part 3, 10.4.4 draw:image, 16.42.6
// draw:fill-image, 16.34 text:list-level-style-image), nil with a
// warning for one it does not draw. A package entry is decoded once.
func (r *reader) picture(el *odf.Element) *layout.Picture {
	key := el.A(odf.NSXLink, "href")
	if key == "" {
		key = fmt.Sprintf("binary:%p", el)
	}
	if res, ok := r.pics[key]; ok {
		return res.pic
	}
	if len(r.pics) >= limits.MaxConvertPictures {
		r.warn("too-many-pictures", warn.LimitReached, warn.Omitted, fmt.Sprintf("pictures past %d are not drawn", limits.MaxConvertPictures))
		return nil
	}
	res := &picResult{pic: r.decodePicture(el)}
	res.pdfErr, r.pdfErr = r.pdfErr, nil
	r.pics[key] = res
	return res.pic
}

// pdfFailure returns why the picture of el, an embedded PDF file, does not
// draw, nil for any other picture or one that draws.
func (r *reader) pdfFailure(el *odf.Element) error {
	key := el.A(odf.NSXLink, "href")
	if key == "" {
		key = fmt.Sprintf("binary:%p", el)
	}
	if res, ok := r.pics[key]; ok {
		return res.pdfErr
	}
	return nil
}

// decodePicture reads and decodes one picture: PNG, JPEG, GIF, BMP, TIFF,
// SVG, EMF or WMF; the StarView metafile is not drawn.
func (r *reader) decodePicture(el *odf.Element) *layout.Picture {
	data, err := r.pkg.PictureBytes(r.ctx, el)
	switch {
	case errors.Is(err, odf.ErrExternalPicture):
		r.warn("external-picture", warn.PictureMissing, warn.Omitted, "a linked picture outside the package is not fetched")
		return nil
	case r.stop(err):
		return nil
	case err != nil:
		r.warn("missing-picture", warn.PictureMissing, warn.Omitted, fmt.Sprintf("a picture is not read: %v", err))
		return nil
	}
	if odf.IsPDF(data) {
		// LibreOffice prints an embedded PDF's first page as the page
		// itself, its text text, ahead of the frame's bitmap replacement.
		src, err := typeset.PDFPageImage(r.ctx, data, 0)
		if err != nil {
			if r.stop(err) {
				return nil
			}
			// The frame warns, drawing its replacement picture if it has
			// one (see [reader.frame]).
			r.pdfErr = err
			return nil
		}
		return &layout.Picture{Width: float64(src.Width), Height: float64(src.Height), Source: src}
	}
	if name := metafile.Format(data); name != "" {
		mf, err := metafile.Parse(r.ctx, data, metafile.Options{Fonts: r.fonts, Fallback: text.FallbackLibreOffice})
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("picture-"+strings.ToLower(name), warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture is not drawn: %v", name, err))
			return nil
		}
		svg.Collect(r.ctx, mf, metafile.Label(data, el.A(odf.NSXLink, "href")))
		return &layout.Picture{Width: max(mf.Width, minMetafileSide), Height: max(mf.Height, minMetafileSide), Vector: mf.Draw, Held: &mf.Held}
	}
	if name := vectorFormat(data); name != "" {
		r.warn("picture-"+strings.ToLower(name), warn.PictureFormatUnsupported, warn.Omitted, fmt.Sprintf("%s pictures are not drawn", name))
		return nil
	}
	if imagefile.Sniff(data) == imagefile.SVG {
		doc, err := svg.Parse(r.ctx, data, svg.Options{Fonts: r.fonts})
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("svg", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("an SVG picture is not drawn: %v", err))
			return nil
		}
		svg.Collect(r.ctx, doc, svg.PictureLabel(el.A(odf.NSXLink, "href")))
		s := doc.Size()
		w, h := s.Width, s.Height
		if !s.HasWidth || !s.HasHeight || w <= 0 || h <= 0 {
			w, h = 300*css.Pt, 150*css.Pt
			if !numeric.Positive(s.Ratio) {
				// A drawing of neither size nor viewBox Impress fits by
				// its content's bounds, which the drawing does not give:
				// it fills the frame as the SVG viewport rules place it.
				return &layout.Picture{Width: w, Height: h, Vector: doc.Draw}
			}
			h = w / s.Ratio
		}
		return stretchedSVG(doc, w, h)
	}
	if name := odf.UndrawnFormat(data); name != "" {
		r.warn("picture-"+strings.ToLower(name), warn.PictureFormatUnsupported, warn.Omitted, fmt.Sprintf("%s pictures are not drawn", name))
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		r.warn("picture-format", warn.PictureFormatUnsupported, warn.Omitted, "a picture in an unknown format is not drawn")
		return nil
	}
	tooLarge := limits.BudgetFrom(r.ctx).CheckPicture(cfg.Width, cfg.Height)
	pic := &layout.Picture{Width: float64(cfg.Width) * css.Pt, Height: float64(cfg.Height) * css.Pt}
	if dx, dy, ok := office.Density(data); ok {
		pic.Width, pic.Height = float64(cfg.Width)*72/dx, float64(cfg.Height)*72/dy
	}
	if limits.Stops(tooLarge) {
		// Strict limits: the picture is not read reduced.
		r.stop(fmt.Errorf("%s: %w", odf.PictureLabel(el.A(odf.NSXLink, "href")), tooLarge))
		return nil
	}
	if tooLarge != nil {
		pic, _ = r.reducedPicture(pic, data, tooLarge)
		return pic
	}
	if format == "jpeg" && (cfg.ColorModel == imgcolor.GrayModel || cfg.ColorModel == imgcolor.YCbCrModel || cfg.ColorModel == imgcolor.CMYKModel) {
		src, err := typeset.JPEGImage(r.ctx, data)
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, "a jpeg picture does not decode")
			return nil
		}
		pic.Source = src
		return pic
	}
	if format == "png" {
		src, ok, err := typeset.PNGImage(r.ctx, data, nil)
		if err != nil {
			if r.stop(err) {
				return nil
			}
			r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a png picture does not encode: %v", err))
			return nil
		}
		if ok {
			pic.Source = src
			return pic
		}
	}
	if !imagefile.DecodeFits(r.ctx, data, cfg) {
		if pic, done := r.reducedPicture(pic, data, nil); done {
			return pic
		}
	}
	im, err := imagefile.Decode(r.ctx, data)
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture does not decode", format))
		return nil
	}
	src, err := typeset.EncodeImage(r.ctx, im)
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a %s picture does not encode: %v", format, err))
		return nil
	}
	pic.Source = src
	return pic
}

// stretchedSVG returns the SVG drawing doc of natural size w by h as a
// picture that, placed in an area, fills it whatever its proportions, as
// Impress stretches an SVG graphic to its frame like any other picture:
// the drawing laid out at its natural size, then scaled to the area.
//
// # Corpus evidence
//
//   - libreoffice/odp: sd/tdf105362's master frame of 28.3 by 21.1 cm holding a
//     square SVG of a viewBox alone prints black over the whole slide.
func stretchedSVG(doc *svg.Document, w, h float64) *layout.Picture {
	return &layout.Picture{Width: w, Height: h, NoRatio: true, Vector: func(ctx context.Context, area typeset.Rect) []typeset.Fragment {
		if w <= 0 || h <= 0 {
			return nil
		}
		m := typeset.Matrix{A: area.Width / w, D: area.Height / h, E: area.X, F: area.Y}
		return []typeset.Fragment{&typeset.Group{Transform: m, Opacity: 1, Content: doc.Draw(ctx, typeset.Rect{Width: w, Height: h})}}
	}}
}

// minMetafileSide is the smallest side a metafile picture takes, in
// points: the layout refuses a picture without a positive size.
const minMetafileSide = 1e-3

// vectorFormat names the StarView metafile, which is not drawn: "SVM", ""
// for anything else. The Windows metafiles, EMF and WMF, are drawn by
// package metafile.
func vectorFormat(d []byte) string {
	if bytes.HasPrefix(d, []byte("VCLMTF")) {
		return "SVM"
	}
	return ""
}

// cropped returns pic cut to fo:clip, "rect(top, right, bottom, left)"
// (ODF 1.3, Part 3, 20.186; XSL 1.0, 7.21.1): the insets in the
// picture's natural size; the picture keeps its frame's box and shows
// the rest. pic itself for no clip or one that does not parse.
func (r *reader) cropped(pic *layout.Picture, clip string) *layout.Picture {
	inner, ok := strings.CutPrefix(strings.TrimSpace(clip), "rect(")
	if !ok {
		return pic
	}
	inner = strings.TrimSuffix(inner, ")")
	parts := strings.FieldsFunc(inner, func(r rune) bool { return r == ',' || r == ' ' })
	if len(parts) != 4 {
		return pic
	}
	var in [4]float64
	for i, p := range parts {
		v, ok := odf.Length(p)
		if !ok && p != "auto" {
			return pic
		}
		in[i] = max(v, 0)
	}
	w := pic.Width - in[css.Left] - in[css.Right]
	h := pic.Height - in[css.Top] - in[css.Bottom]
	if w <= 0 || h <= 0 || in == [4]float64{} {
		return pic
	}
	src := pic
	return &layout.Picture{Width: w, Height: h, Vector: func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		sx, sy := rect.Width/w, rect.Height/h
		full := typeset.Rect{X: rect.X - float64(in[css.Left]*sx), Y: rect.Y - float64(in[css.Top]*sy), Width: src.Width * sx, Height: src.Height * sy}
		var content []typeset.Fragment
		if src.Vector != nil {
			content = src.Vector(ctx, full)
		} else {
			content = []typeset.Fragment{&typeset.Image{Rect: full, Source: src.Source}}
		}
		return []typeset.Fragment{&typeset.Group{Clip: &typeset.Path{Ops: shape.RectOps(rect)}, Content: content}}
	}}
}

// object returns the chart a draw:object embeds (ODF 1.3, Part 3,
// 10.4.6.2): the object directory its xlink:href names whose manifest
// media type is a chart's, or the inline office:document of a flat
// document that says it is one; nil for any other object, whose
// replacement picture is drawn instead.
func (r *reader) object(obj *odf.Element) *chart.Chart {
	var (
		c   *chart.Chart
		err error
	)
	if inline := obj.Child(odf.NSOffice, "document"); inline != nil {
		if inline.A(odf.NSOffice, "mimetype") != odf.MimeChart {
			r.warn("object", warn.ContentUnsupported, warn.Approximated, "embedded objects other than charts are drawn as their replacement picture")
			return nil
		}
		c, err = odf.ChartFromDocument(r.ctx, inline, inline)
	} else {
		dir := strings.TrimSuffix(strings.TrimPrefix(obj.A(odf.NSXLink, "href"), "./"), "/")
		if dir == "" || strings.Contains(dir, "://") || r.pkg.Flat {
			return nil
		}
		if r.pkg.MediaType(dir+"/") != odf.MimeChart && r.pkg.MediaType(dir) != odf.MimeChart {
			r.warn("object", warn.ContentUnsupported, warn.Approximated, "embedded objects other than charts are drawn as their replacement picture")
			return nil
		}
		c, err = odf.ParseChart(r.ctx, r.pkg, dir)
	}
	if err != nil {
		if r.stop(err) {
			return nil
		}
		r.warn("chart-malformed", warn.PartMalformed, warn.Approximated, "a chart does not parse and is drawn as its replacement picture: "+err.Error())
		return nil
	}
	for _, w := range c.Warnings {
		r.warn(chartWarning(w.Code), w.Code, w.Effect, w.Message)
	}
	return c
}

// translucent returns pic painted at opacity op, in [0, 1) (ODF 1.3, Part
// 3, 20.140 draw:image-opacity), as a picture that draws pic in a group
// of that opacity.
func translucent(pic *layout.Picture, op float64) *layout.Picture {
	if op <= 0 {
		return &layout.Picture{Width: pic.Width, Height: pic.Height, Vector: func(context.Context, typeset.Rect) []typeset.Fragment { return nil }}
	}
	src := pic
	return &layout.Picture{Width: pic.Width, Height: pic.Height, Vector: func(ctx context.Context, rect typeset.Rect) []typeset.Fragment {
		var content []typeset.Fragment
		if src.Vector != nil {
			content = src.Vector(ctx, rect)
		} else {
			content = []typeset.Fragment{&typeset.Image{Rect: rect, Source: src.Source}}
		}
		return []typeset.Fragment{&typeset.Group{Opacity: op, Content: content}}
	}}
}

// reducedPicture reads the picture data reduced into pic
// (imagefile.ReducedPicture): one past the pixel cap, which tooLarge
// reports, or else one the memory budget cannot hold decoded. It returns
// pic with a warning, or nil when the picture is left out with a warning
// or stops the conversion; done is false only for a picture the budget
// cannot hold that cannot be read reduced, which the caller decodes as
// before, so that the budget refuses it.
func (r *reader) reducedPicture(pic *layout.Picture, data []byte, tooLarge error) (_ *layout.Picture, done bool) {
	src, note, err := imagefile.ReducedPicture(r.ctx, data, tooLarge != nil)
	switch {
	case err == nil:
		pic.Source = src
		r.warn("picture-reduced", warn.LimitReached, warn.Approximated, note)
		return pic, true
	case r.stop(err):
	case tooLarge == nil && errors.Is(err, imagefile.ErrUnreducible):
		return nil, false
	case tooLarge != nil:
		r.warn("picture-pixels", warn.LimitReached, warn.Omitted, fmt.Sprintf("a picture is not drawn: %v: %v", tooLarge, err))
	default:
		r.warn("picture-decode", warn.PictureUnreadable, warn.Omitted, fmt.Sprintf("a picture does not decode: %v", err))
	}
	return nil, true
}
