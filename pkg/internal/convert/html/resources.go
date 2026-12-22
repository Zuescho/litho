package html

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/formula"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// rootPrefix is the path every URL of the document resolves under: the
// document sits at the root of [Options.Resources], and a URL is resolved
// as an absolute path below this prefix. A reference that leaves the root
// with ".." resolves outside the prefix, where RFC 3986, 5.2.4 would
// otherwise clamp it silently at the root, and is refused. The prefix is a
// dot segment no real directory under the root is reached through.
const rootPrefix = "/.litho-root/"

// documentURL is the URL the document itself resolves as.
const documentURL = rootPrefix + "index.html"

// Errors a resource reference fails with. They end up in warning messages.
var (
	errNoResources  = errors.New("no resources are given to read it from")
	errAbsoluteURL  = errors.New("absolute URLs are not fetched")
	errOutsideRoot  = errors.New("the path leaves the resources root")
	errNotAFile     = errors.New("the path names no regular file")
	errBadDataURL   = errors.New("malformed data: URL")
	errTooLarge     = fmt.Errorf("the resource is larger than %d bytes", maxResourceBytes)
	errBudget       = fmt.Errorf("the conversion already read %d bytes of resources", maxTotalResourceBytes)
	errTooManyImgs  = fmt.Errorf("the document holds more than %d distinct images", limits.MaxConvertPictures)
	errTooManyPx    = errors.New("the image holds too many pixels")
	errEmptyPicture = errors.New("the image has no pixels")
)

// pictureDataError marks an error as the fault of a picture's own data,
// which was read whole: it has no pixels, or its bytes do not decode or
// parse. Its message is its cause's.
type pictureDataError struct{ err error }

func (e pictureDataError) Error() string { return e.err.Error() }

func (e pictureDataError) Unwrap() error { return e.err }

// warningCode returns the warning code a resource error stands for.
func warningCode(err error) warn.Code {
	if code, ok := networkCode(err); ok {
		return code
	}
	var fault pictureDataError
	switch {
	case errors.Is(err, errNoResources), errors.Is(err, errAbsoluteURL), errors.Is(err, errOutsideRoot), errors.Is(err, errNotAFile):
		return warn.ResourceRefused
	case errors.Is(err, errTooLarge), errors.Is(err, errBudget), errors.Is(err, errTooManyImgs),
		errors.Is(err, errTooManyPx), errors.Is(err, svg.ErrTooLarge), errors.Is(err, svg.ErrEntityDeclarations):
		return warn.LimitReached
	case errors.Is(err, image.ErrFormat):
		// Bytes no decoder knows: a format litho does not decode.
		return warn.PictureFormatUnsupported
	case errors.As(err, &fault):
		return warn.PictureUnreadable
	default:
		return warn.ResourceFailed
	}
}

// displayURL returns u as a warning names it: relative to the resources
// root.
func displayURL(u string) string {
	return strings.ReplaceAll(u, rootPrefix, "")
}

// resolveRef resolves ref, an attribute value, against base, a URL under
// [rootPrefix] or the document's absolute <base>. Leading and trailing
// ASCII whitespace is stripped (HTML Standard, 2.4.1). It returns "" for a
// reference that does not parse.
func resolveRef(base, ref string) string {
	ref = strings.Trim(ref, "\t\n\f\r ")
	b, err := url.Parse(base)
	if err != nil {
		return ""
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	return b.ResolveReference(r).String()
}

// resources reads the files the document names. It lives for one
// [Convert] call; the mutex makes it safe for the layout engine to call
// from any goroutine.
type resources struct {
	fsys   fs.FS
	client *http.Client

	// resourceAccount is what the document reads, which the documents of
	// its frames share ([resources.forFrame]).
	*resourceAccount
	// svg is what the SVG pictures share.
	svg svgState
	// formulas lays the formulas of a document holding MathML out, nil
	// for a document without.
	formulas *formula.Setter
	// stop ends the conversion at a required resource that does not load
	// ([Options.stop]), nil when resources are not required.
	stop context.CancelCauseFunc
	// pdf14 writes pictures for PDF 1.4, which reads no ICC profile of a
	// major version past 2 (ISO 32000-1, Table 67).
	pdf14 bool
	// sealed, when set, makes these the resources of an SVG image's own
	// content, which loads data: URLs alone ([resources.sealedOut]); it is
	// called on each load refused.
	sealed func()
}

// resourceAccount counts and caches what a document and the documents of
// its frames read, under one mutex: the bytes against
// [maxTotalResourceBytes], the decoded pictures against
// limits.MaxConvertPictures, the HTTP requests against
// [maxNetworkRequests].
type resourceAccount struct {
	mu       sync.Mutex
	read     int64
	pictures map[string]pictureResult
	// requests counts the HTTP requests sent; network caches their
	// results by URL.
	requests int
	network  map[string]networkResult
	// reduced holds the warnings of the pictures read reduced, read once
	// every page is laid out.
	reduced warnSink
}

// pictureResult is a decoded picture or why it failed.
type pictureResult struct {
	pic *layout.Picture
	err error
}

func newResources(fsys fs.FS) *resources {
	return &resources{fsys: fsys, resourceAccount: newResourceAccount(0)}
}

// newResourceAccount returns an account that has read the given bytes, bounded
// to [maxTotalResourceBytes], and decoded nothing.
func newResourceAccount(read int64) *resourceAccount {
	return &resourceAccount{read: min(max(read, 0), maxTotalResourceBytes), pictures: map[string]pictureResult{}, network: map[string]networkResult{}}
}

// forFrame returns the resources of the document of a frame of r's
// document: the same files, client and stop, and the same account, so the
// frames read within the bounds of the conversion, with SVG pictures and
// formulas of their own.
func (r *resources) forFrame() *resources {
	return &resources{fsys: r.fsys, client: r.client, resourceAccount: r.resourceAccount, stop: r.stop, pdf14: r.pdf14, sealed: r.sealed}
}

// errSealed refuses a load an SVG image's own content asks for: an SVG
// document used as an image loads no external resource, only data: URLs
// (SVG 2, Conformance Criteria, secure static mode).
var errSealed = errors.New("an SVG image loads nothing from outside itself")

// sealedOut reports a load of u that r, the resources of an SVG image's
// own content, refuses: any URL but a data: one. It reports the refusal
// to r.sealed, which warns once.
func (r *resources) sealedOut(u string) bool {
	if r.sealed == nil || isDataURL(u) {
		return false
	}
	r.sealed()
	return true
}

// isDataURL reports a data: URL (RFC 2397).
func isDataURL(u string) bool {
	u = strings.TrimLeft(u, "\t\n\f\r ")
	return len(u) >= 5 && strings.EqualFold(u[:5], "data:")
}

// fetch returns the bytes u names: a data: URL's payload (RFC 2397), an
// http or https resource fetched through the client, or a file of the
// resources below [rootPrefix].
func (r *resources) fetch(ctx context.Context, u string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.sealedOut(u) {
		return nil, errSealed
	}
	if len(u) >= 5 && strings.EqualFold(u[:5], "data:") {
		return decodeDataURL(u)
	}
	p, err := url.Parse(u)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", shownURL(u), shownErr(err))
	}
	if p.Scheme != "" || p.Host != "" {
		return r.fetchAbsolute(ctx, p)
	}
	if r.fsys == nil {
		return nil, errNoResources
	}
	rel, ok := strings.CutPrefix(p.Path, rootPrefix)
	if !ok || rel == "" || !fs.ValidPath(rel) {
		return nil, errOutsideRoot
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.read >= maxTotalResourceBytes {
		return nil, errBudget
	}
	if err := regular(r.fsys, rel); err != nil {
		return nil, fmt.Errorf("opening %s: %w", warn.Shown(rel), shownErr(err))
	}
	f, err := r.fsys.Open(rel)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", warn.Shown(rel), shownErr(err))
	}
	defer f.Close() // read-only: a close error loses nothing
	data, err := io.ReadAll(io.LimitReader(f, maxResourceBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", warn.Shown(rel), shownErr(err))
	}
	if len(data) > maxResourceBytes {
		return nil, errTooLarge
	}
	if r.read+int64(len(data)) > maxTotalResourceBytes {
		r.read = maxTotalResourceBytes
		return nil, errBudget
	}
	// A resource's bytes are held as long as what is built from them: a
	// JPEG is written as it is, a stylesheet's rules live with the cascade.
	if err := limits.BudgetFrom(ctx).ChargeUnits(int64(len(data)), 1, "resources"); err != nil {
		return nil, err
	}
	r.read += int64(len(data))
	return data, nil
}

// ResourcePath returns the path in [Options.Resources] that ref names, read
// as a relative URL of a document at the root: the path a stylesheet or a
// picture of that document with the same URL reads. It fails for a URL
// that does not parse, an absolute URL, a data: URL, a root-relative path
// and a path that leaves the root through "..". A query and a fragment
// name no other file (RFC 3986, 3.3).
func ResourcePath(ref string) (string, error) {
	if isDataURL(ref) {
		return "", errAbsoluteURL
	}
	u := resolveRef(documentURL, ref)
	if u == "" {
		return "", fmt.Errorf("the URL %q does not parse", shownURL(ref))
	}
	p, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("the URL %q does not parse: %w", shownURL(ref), shownErr(err))
	}
	if p.Scheme != "" || p.Host != "" {
		return "", errAbsoluteURL
	}
	rel, ok := strings.CutPrefix(p.Path, rootPrefix)
	if !ok || rel == "" || !fs.ValidPath(rel) {
		return "", errOutsideRoot
	}
	return rel, nil
}

// ReadResource reads the file at path, a path [ResourcePath] returned, from
// fsys, ahead of a conversion that is given fsys as [Options.Resources]
// and already read before bytes of it: the conversion's reads and this one
// share [maxResourceBytes] a file and [maxTotalResourceBytes] in all, and
// the caller passes what it read in [Options.ResourcesRead]. Past either
// cap it fails with an error wrapping limits.ErrInputTooLarge. Its errors
// leave path for the caller to name. It charges nothing to the
// conversion's budget.
func ReadResource(ctx context.Context, fsys fs.FS, path string, before int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fsys == nil {
		return nil, errNoResources
	}
	if err := regular(fsys, path); err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	f, err := fsys.Open(path)
	if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
		return nil, fmt.Errorf("%s: %w", pe.Op, pe.Err)
	} else if err != nil {
		return nil, err
	}
	defer f.Close() // read-only: a close error loses nothing
	data, err := io.ReadAll(io.LimitReader(f, maxResourceBytes+1))
	if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
		return nil, fmt.Errorf("%s: %w", pe.Op, pe.Err)
	} else if err != nil {
		return nil, fmt.Errorf("reading: %w", err)
	}
	if len(data) > maxResourceBytes {
		return nil, fmt.Errorf("%w: %w", limits.ErrInputTooLarge, errTooLarge)
	}
	if before+int64(len(data)) > maxTotalResourceBytes {
		return nil, fmt.Errorf("%w: %w", limits.ErrInputTooLarge, errBudget)
	}
	return data, nil
}

// regular fails with [errNotAFile] when path names a file of fsys that is
// not a regular file: a directory, a named pipe whose opening would wait
// for a writer past the conversion's deadline, a device. It stats the file
// without opening it where fsys can ([fs.StatFS], as [os.DirFS] and
// [os.Root.FS] can), and leaves any other error to the opening.
func regular(fsys fs.FS, path string) error {
	sf, ok := fsys.(fs.StatFS)
	if !ok {
		return nil
	}
	if st, err := sf.Stat(path); err == nil && !st.Mode().IsRegular() {
		return errNotAFile
	}
	return nil
}

// admit counts n bytes the caller gave, a user stylesheet, as a resource
// read: [errTooLarge] past [maxResourceBytes], [errBudget] past
// [maxTotalResourceBytes], and charged to the conversion's budget, since
// what is built from them lives with the cascade.
func (r *resources) admit(ctx context.Context, n int) error {
	if n > maxResourceBytes {
		return errTooLarge
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.read+int64(n) > maxTotalResourceBytes {
		r.read = maxTotalResourceBytes
		return errBudget
	}
	if err := limits.BudgetFrom(ctx).ChargeUnits(int64(n), 1, "resources"); err != nil {
		return err
	}
	r.read += int64(n)
	return nil
}

// decodeDataURL returns the payload of a data: URL (RFC 2397, 3):
// base64 when the media type part ends in ";base64", percent-encoded
// otherwise. The payload is no larger than the URL, which the source cap
// bounds.
func decodeDataURL(u string) ([]byte, error) {
	// A fragment is not part of the resource (Fetch Standard, 4.2).
	body, _, _ := strings.Cut(u[5:], "#")
	meta, payload, ok := strings.Cut(body, ",")
	if !ok {
		return nil, errBadDataURL
	}
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(meta)), ";base64") {
		// Whitespace inside base64 data is common in hand-written markup
		// and dropped by every browser (Fetch Standard, forgiving-base64
		// decode).
		clean := strings.Map(func(c rune) rune {
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
				return -1
			}
			return c
		}, payload)
		if un, err := url.PathUnescape(clean); err == nil {
			clean = un
		}
		clean = strings.TrimRight(clean, "=")
		data, err := base64.RawStdEncoding.DecodeString(clean)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errBadDataURL, err)
		}
		return data, nil
	}
	data, err := url.PathUnescape(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errBadDataURL, err)
	}
	return []byte(data), nil
}

// picture returns the decoded picture u names, decoding it once per URL.
func (r *resources) picture(ctx context.Context, u string) (*layout.Picture, error) {
	if r.sealedOut(u) {
		// Checked before the cache, which the page's own pictures share.
		return nil, errSealed
	}
	r.mu.Lock()
	if res, ok := r.pictures[u]; ok {
		r.mu.Unlock()
		return res.pic, res.err
	}
	full := len(r.pictures) >= limits.MaxConvertPictures
	r.mu.Unlock()
	if full {
		return nil, errTooManyImgs
	}
	pic, err := r.decodePicture(ctx, u)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	r.mu.Lock()
	r.pictures[u] = pictureResult{pic: pic, err: err}
	r.mu.Unlock()
	return pic, err
}

// decodePicture reads and decodes the picture u names. A JPEG whose colour
// model the backend writes as DCTDecode is kept as its bytes; every other
// picture is decoded and encoded at once, keeping no decoded pixels.
func (r *resources) decodePicture(ctx context.Context, u string) (*layout.Picture, error) {
	f, err := r.fetchTyped(ctx, u)
	if err != nil {
		r.failLoad("picture", u, err)
		return nil, err
	}
	data := f.data
	if isSVG(u, data) || f.mediaType == "image/svg+xml" {
		return r.decodeSVG(ctx, u, data)
	}
	if imagefile.Sniff(data) == imagefile.ICO {
		return r.decodeIcon(ctx, data)
	}
	if name := unsupportedFormat(data, f.mediaType); name != "" {
		return nil, fmt.Errorf("%w: %s", errFormatUnsupported, name)
	}
	cfg, format, err := imagefile.DecodeConfig(data)
	if err != nil {
		return nil, pictureDataError{fmt.Errorf("decoding the image header: %w", err)}
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, pictureDataError{errEmptyPicture}
	}
	mem := limits.BudgetFrom(ctx)
	tooLarge := mem.CheckPicture(cfg.Width, cfg.Height)
	if limits.Stops(tooLarge) {
		// Strict limits: the picture is not read reduced.
		return nil, fmt.Errorf("the image %s: %w", shownURL(u), tooLarge)
	}
	if tooLarge != nil && !errors.Is(tooLarge, limits.ErrPictureTooLarge) {
		return nil, tooLarge
	}
	pic := &layout.Picture{Width: float64(cfg.Width) * css.Pt, Height: float64(cfg.Height) * css.Pt}
	orient := 1
	switch format {
	case "jpeg":
		orient = imagefile.JPEGOrientation(data)
	case "png":
		orient = imagefile.PNGOrientation(data)
	}
	if orient >= 5 {
		// Orientations 5 to 8 turn the picture a quarter.
		pic.Width, pic.Height = pic.Height, pic.Width
	}
	var icc []byte
	switch format {
	case "jpeg":
		icc = imagefile.Profile(data, imagefile.JPEG)
	case "png":
		icc = imagefile.Profile(data, imagefile.PNG)
	case "tiff":
		if cfg.ColorModel == color.CMYKModel {
			icc = imagefile.Profile(data, imagefile.TIFF)
		}
	}
	var img image.Image
	note := ""
	// reduce reads the picture reduced, past the pixel cap or past what
	// the budget holds decoded (imagefile.ReadReduced); a picture the
	// budget cannot hold that cannot be read reduced is decoded as
	// before, and the budget refuses it.
	reduce := func(pastCap bool) error {
		reduced, red, _, err := imagefile.ReadReduced(ctx, data)
		switch {
		case err == nil:
			img, note = reduced, fmt.Sprintf("the image %s is drawn reduced: %s", shownURL(u), red.Note(ctx, pastCap))
			return nil
		case limits.Stops(err):
			return err
		case pastCap:
			return fmt.Errorf("%w: %w: %w", errTooManyPx, tooLarge, err)
		case errors.Is(err, imagefile.ErrUnreducible):
			return nil
		}
		return pictureDataError{fmt.Errorf("reading the %s image reduced: %w", format, err)}
	}
	if tooLarge != nil {
		if err := reduce(true); err != nil {
			return nil, err
		}
		return r.encodePicture(ctx, pic, img, format, orient, icc, note)
	}
	if format == "jpeg" && orient == 1 && dctModel(cfg.ColorModel) && icc != nil {
		// A JPEG that embeds a colour profile is kept as its bytes, its
		// colours read through the profile, as the image file import
		// reads it.
		_, err := imagefile.Read(ctx, data, imagefile.JPEG, imagefile.Options{PDF14: r.pdf14}, func(p *imagefile.Picture) error {
			pic.Source = p.Source
			return nil
		})
		if err != nil {
			return nil, pictureDataError{fmt.Errorf("reading the JPEG image: %w", err)}
		}
		return pic, nil
	}
	if format == "jpeg" && orient == 1 && dctModel(cfg.ColorModel) {
		src, err := typeset.JPEGImage(ctx, data)
		if err != nil {
			return nil, pictureDataError{fmt.Errorf("reading the JPEG image: %w", err)}
		}
		pic.Source = src
		return pic, nil
	}
	if format == "png" && orient == 1 {
		// An upright PNG keeps its compressed scanlines where
		// typeset.PNGImage writes them as they are, its profile as
		// EncodeProfiled below keeps it.
		src, ok, err := imagefile.PNGImage(ctx, data, icc, r.pdf14)
		if err != nil {
			return nil, fmt.Errorf("reading the PNG image: %w", err)
		}
		if ok {
			pic.Source = src
			return pic, nil
		}
	}
	if !imagefile.DecodeFits(ctx, data, cfg) {
		if err := reduce(false); err != nil {
			return nil, err
		}
	}
	if img == nil {
		img, err = imagefile.Decode(ctx, data)
		if err != nil {
			if limits.Stops(err) {
				return nil, err
			}
			return nil, pictureDataError{fmt.Errorf("decoding the %s image: %w", format, err)}
		}
	}
	return r.encodePicture(ctx, pic, img, format, orient, icc, note)
}

// encodePicture encodes img, a decoded picture of the format named format,
// charged to ctx's budget, into pic: turned by the EXIF orientation orient,
// its colours read through the profile icc when set. A note, when set, is
// the warning that says the picture was read reduced.
func (r *resources) encodePicture(ctx context.Context, pic *layout.Picture, img image.Image, format string, orient int, icc []byte, note string) (*layout.Picture, error) {
	mem := limits.BudgetFrom(ctx)
	oriented := img
	if orient > 1 {
		// A turned picture is encoded from the copy imagefile.OrientImage
		// draws, gray for a gray one and RGBA otherwise, which EncodeImage
		// releases; the decoded picture is given back once it is copied.
		model := color.RGBAModel
		if _, gray := img.(*image.Gray); gray {
			model = color.GrayModel
		}
		b := img.Bounds()
		charged, err := mem.ChargePicture(b.Dx(), b.Dy(), model)
		if err != nil {
			typeset.ReleaseImage(ctx, img)
			return nil, err
		}
		oriented, err = imagefile.OrientImage(ctx, img, orient)
		typeset.ReleaseImage(ctx, img)
		if err != nil {
			mem.Release(charged)
			return nil, err
		}
	}
	var src *typeset.ImageSource
	var err error
	switch {
	case icc != nil:
		// A picture that embeds a colour profile keeps it as the stream of
		// an ICCBased colour space (ISO 32000-1, 8.6.5.5; PNG 3rd edition,
		// 11.3.2.3), bounded and checked as the image file import keeps
		// it: a profile it refuses leaves the colours as sRGB.
		src, _, err = imagefile.EncodeProfiled(ctx, oriented, icc, r.pdf14)
		typeset.ReleaseImage(ctx, oriented)
	case format == "tiff":
		// CMYK samples stay CMYK, as a CMYK JPEG's do.
		src, err = imagefile.EncodeDecoded(ctx, oriented)
	default:
		src, err = typeset.EncodeImage(ctx, oriented)
	}
	if err != nil {
		return nil, fmt.Errorf("encoding the %s image: %w", format, err)
	}
	pic.Source = src
	if note != "" {
		r.reduced.add(typeset.Warning{Code: warn.LimitReached, Effect: warn.Approximated, Message: note})
	}
	return pic, nil
}

// decodeIcon reads an ICO file's largest image, the one Chromium draws
// whatever size the page gives the picture, at its pixel size: an icon
// states no resolution. Its size is checked against the pixel cap before
// it is decoded and its pixels charged to the budget while they decode.
func (r *resources) decodeIcon(ctx context.Context, data []byte) (*layout.Picture, error) {
	var pic *layout.Picture
	_, err := imagefile.Read(ctx, data, imagefile.ICO, imagefile.Options{PDF14: r.pdf14}, func(p *imagefile.Picture) error {
		pic = &layout.Picture{Width: float64(p.Width) * css.Pt, Height: float64(p.Height) * css.Pt, Source: p.Source}
		return nil
	})
	switch {
	case err == nil:
		return pic, nil
	case limits.Stops(err):
		return nil, err
	case errors.Is(err, limits.ErrPictureTooLarge):
		return nil, fmt.Errorf("%w: %w", errTooManyPx, err)
	case errors.Is(err, imagefile.ErrMalformed), errors.Is(err, imagefile.ErrUnsupported):
		return nil, pictureDataError{fmt.Errorf("reading the ICO image: %w", err)}
	default:
		return nil, err
	}
}

// dctModel reports a JPEG colour model the backend writes as a DCTDecode
// stream untouched (ISO 32000-1, 7.4.8): grey, YCbCr and CMYK.
func dctModel(m color.Model) bool {
	return m == color.GrayModel || m == color.YCbCrModel || m == color.CMYKModel
}

// isSVG reports a picture in SVG, by its URL's extension or media type,
// else by its content as [imagefile.Sniff] tells it, as every route
// tells an SVG picture.
func isSVG(u string, data []byte) bool {
	lu := strings.ToLower(u)
	if strings.HasPrefix(lu, "data:image/svg") {
		return true
	}
	if p, err := url.Parse(lu); err == nil && strings.HasSuffix(p.Path, ".svg") {
		return true
	}
	return imagefile.Sniff(data) == imagefile.SVG
}
