package image

import (
	"errors"

	"github.com/gotenberg/litho/pkg/internal/filter"
)

// Sentinel errors of image decoding.
var (
	// ErrImageNotFound reports that a page shows no image under the requested
	// name.
	ErrImageNotFound = errors.New("image not found")

	// ErrImageTooLarge reports an image past the document's pixel budget,
	// models.Limits.MaxImagePixels: its Width x Height, the size its
	// codestream declares, or its decoded samples past four bytes a pixel of
	// it. pkg/pdf re-exports it as
	// pdf.ErrImageTooLarge.
	ErrImageTooLarge = filter.ErrImageTooLarge

	// ErrUnsupportedColorSpace reports a colour space [NewSampleColor] cannot
	// convert: an unknown family, an indexed space with no readable colour
	// table, or a tinted space whose tint transform or alternate cannot be
	// read.
	ErrUnsupportedColorSpace = errors.New("colour space cannot be converted")

	// ErrDataSoftMask reports a soft mask in the JPEG 2000 data of a
	// JPXDecode image (ISO 32000-1, Table 89 /SMaskInData) that
	// [ReadSMaskInData] cannot read as one soft mask over the image.
	ErrDataSoftMask = errors.New("unusable /SMaskInData soft mask")
)
