package typeset

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// Sentinel errors [Document.Validate] and [Write] wrap. Match them with
// [errors.Is]; the wrapping message names the page, fragment or element at
// fault.
var (
	// ErrNoPages is returned for a document without a page.
	ErrNoPages = errors.New("document has no page")
	// ErrInvalidPage is returned for a nil page, or a page whose width or
	// height is not a finite number in (0, 14400] points.
	ErrInvalidPage = errors.New("invalid page")
	// ErrInvalidFragment is returned for a nil fragment, or a fragment
	// whose type is not one of the model's.
	ErrInvalidFragment = errors.New("invalid fragment")
	// ErrInvalidText is returned for a text run with a nil face, a size that
	// is not a positive finite number, or a glyph or origin that is not
	// finite.
	ErrInvalidText = errors.New("invalid text run")
	// ErrInvalidImage is returned for an image with a nil source, a source
	// holding neither or both of Image and JPEG, a picture without pixels, a
	// JPEG whose header does not decode, or a rectangle that is not finite.
	ErrInvalidImage = errors.New("invalid image")
	// ErrInvalidPath is returned for a path or a clip whose operators hold a
	// point that is not finite, whose first operator is not a MoveTo, whose
	// operator kind is unknown, or whose stroke parameters are out of range,
	// and for a fill holding both a shading and a tiling pattern, or a
	// tiling pattern whose cell size or steps are not positive and finite
	// or whose transform is not finite and invertible.
	ErrInvalidPath = errors.New("invalid path")
	// ErrInvalidGroup is returned for a group whose opacity falls outside
	// [0, 1], whose transform is not finite, whose blend mode, colour space
	// or mask kind is unknown, or whose mask holds a fragment that hangs
	// from a structure element.
	ErrInvalidGroup = errors.New("invalid group")
	// ErrInvalidLink is returned for a link holding neither or both of URI
	// and Dest, or whose rectangle is not finite.
	ErrInvalidLink = errors.New("invalid link")
	// ErrInvalidComment is returned for a comment mark without a comment,
	// a line box or a point box that is not finite and positive, a reply
	// that has replies of its own, or a text that is not UTF-8.
	ErrInvalidComment = errors.New("invalid comment")
	// ErrInvalidField is returned for a form field of an unknown kind, a
	// rectangle that is not finite or not positive, a text that is not
	// UTF-8, an on state named Off, a selection out of order or outside
	// its options, or a negative maximum length or font size.
	ErrInvalidField = errors.New("invalid form field")
	// ErrInvalidDest is returned for a destination naming a page outside
	// 1..len(Pages), or a position that is not finite.
	ErrInvalidDest = errors.New("invalid destination")
	// ErrInvalidShading is returned for a shading of an unknown kind,
	// with fewer than two stops, stops out of order or not spanning 0 to
	// 1, every stop fully transparent, coordinates or a transform that are
	// not finite, a transform that is not invertible, an axial shading
	// whose ends coincide, or a radial one whose radii are negative or
	// whose circles are equal.
	ErrInvalidShading = errors.New("invalid shading")
	// ErrInvalidColor is returned for a colour channel outside [0, 1].
	ErrInvalidColor = errors.New("invalid color")
	// ErrDetachedElement is returned for a structure element a fragment or a
	// link names as its parent that doc.Structure does not reach.
	ErrDetachedElement = errors.New("structure element not in the structure tree")
	// ErrInvalidElement is returned for a structure element that is nil, or
	// whose role is empty or holds a NUL byte.
	ErrInvalidElement = errors.New("invalid structure element")
	// ErrNotATree is returned for a structure tree or an outline that
	// reaches one of its nodes twice, through a cycle or a shared node.
	ErrNotATree = errors.New("structure or outline is not a tree")
	// ErrLimitExceeded is returned when the document passes one of the
	// package's anti-DoS caps: pages, fragments per page, glyphs per run,
	// operators per path, dash entries, shading stops, group nesting,
	// outline entries, form fields, their options and texts, structure
	// elements, tree depth or image pixels. It wraps
	// limits.ErrInputTooLarge: the model grows with the source, and a
	// source that takes it past a cap is too large.
	ErrLimitExceeded = fmt.Errorf("%w: past a cap of the PDF model", limits.ErrInputTooLarge)
	// ErrInvalidFont is returned by [Write] for a face whose program does
	// not load, or a glyph the program does not hold.
	ErrInvalidFont = errors.New("invalid font")
	// ErrInvalidVersion is returned by [Write] for an [Options.Version]
	// that is not one of the [Version] values.
	ErrInvalidVersion = errors.New("invalid PDF version")
)

// ErrInvalidOptions is returned, wrapped in an error naming the option, by
// every converter for options out of range or excluding each other, and
// for a nil font index. It names no format: pkg/pdf names the format and
// re-exports it as pdf.ErrInvalidConvertOptions.
var ErrInvalidOptions = errors.New("invalid conversion options")

// ErrMarginsTooLarge is the [ErrInvalidOptions] of page margins that leave no
// room for the content on a page.
var ErrMarginsTooLarge = fmt.Errorf("%w: margins too large", ErrInvalidOptions)

// errStreamDone is the error of a [Stream] used after it ended.
var errStreamDone = errors.New("the stream is closed")
