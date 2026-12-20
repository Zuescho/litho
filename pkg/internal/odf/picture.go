package odf

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/imagefile"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// ErrExternalPicture reports a picture linked outside the package, which
// a converter does not fetch.
var ErrExternalPicture = errors.New("odf: the picture is linked outside the package")

// PictureBytes returns the bytes of the picture a draw:image holds (ODF
// 1.3, Part 3, 10.4.4): the package entry its xlink:href names, else its
// office:binary-data child in base64 (10.4.5), which a flat document uses.
// It fails with [ErrExternalPicture] for an href with a scheme, an error
// [IsNotExist] reports for an entry the package does not hold, the
// errors of [Package.ReadFile], and office.ErrMalformed for base64 that
// does not decode or a draw:image with neither.
func (p *Package) PictureBytes(ctx context.Context, img *Element) ([]byte, error) {
	return p.embeddedBytes(ctx, img, "picture")
}

// PictureLabel names a picture in a message: "picture " and the entry
// href names, or "an embedded picture" for one held as base64 data.
func PictureLabel(href string) string {
	if href == "" {
		return "an embedded picture"
	}
	return "picture " + warn.Shown(href)
}

// FontBytes returns the font program an svg:font-face-uri embeds (ODF
// 1.3, Part 3, 16.23): the package entry its xlink:href names, else its
// office:binary-data child in base64, which a flat document uses. It
// fails as [Package.PictureBytes] does, [ErrExternalPicture] for an href
// with a scheme.
func (p *Package) FontBytes(ctx context.Context, uri *Element) ([]byte, error) {
	return p.embeddedBytes(ctx, uri, "font")
}

// embeddedBytes returns the bytes el holds, a picture or a font, what,
// by its xlink:href or its office:binary-data child.
func (p *Package) embeddedBytes(ctx context.Context, img *Element, what string) ([]byte, error) {
	if href := img.A(NSXLink, "href"); href != "" {
		if strings.Contains(href, "://") || strings.HasPrefix(href, "data:") {
			return nil, ErrExternalPicture
		}
		if p.Flat {
			return nil, fmt.Errorf("%w: %s", errNoEntry, warn.Shown(href))
		}
		return p.ReadFile(ctx, href)
	}
	bin := img.Child(NSOffice, "binary-data")
	if bin == nil {
		return nil, fmt.Errorf("%w: a %s with neither an href nor binary data", office.ErrMalformed, what)
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(bin.TextContent()), ""))
	if err != nil {
		return nil, fmt.Errorf("%w: a %s's binary data does not decode: %w", office.ErrMalformed, what, err)
	}
	return data, nil
}

// UndrawnFormat names the raster formats LibreOffice keeps in a document
// and prints as its broken-picture placeholder, which the converters
// leave out with a warning naming the format: "ICO" (the Windows icon
// directory) and "JPEG 2000", told by their signatures; "" for any other.
func UndrawnFormat(data []byte) string {
	switch imagefile.Sniff(data) {
	case imagefile.ICO:
		return "ICO"
	case imagefile.JPEG2000:
		return "JPEG 2000"
	case imagefile.Unknown, imagefile.PNG, imagefile.JPEG, imagefile.GIF, imagefile.WebP, imagefile.BMP, imagefile.TIFF, imagefile.SVG:
	}
	return ""
}

// IsPDF reports whether data is a PDF file by its header (ISO 32000-1,
// 7.5.2): LibreOffice stores a PDF a document embeds as a picture as the
// file itself, a draw:image beside its bitmap replacement.
func IsPDF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("%PDF-"))
}

// MediaType returns the manifest's media type of the entry or directory
// name, "" when the manifest does not list it (ODF 1.3, Part 2, 4.3): an
// embedded object's directory, "Object 1/", is listed with its document's
// media type, application/vnd.oasis.opendocument.chart for a chart.
func (p *Package) MediaType(name string) string {
	name = cleanName(name)
	for _, e := range p.Manifest {
		if cleanName(e.FullPath) == name {
			return e.MediaType
		}
	}
	return ""
}

// MimeChart is the media type of an OpenDocument chart (ODF 1.3, Part 3,
// Appendix C).
const MimeChart = "application/vnd.oasis.opendocument.chart"
