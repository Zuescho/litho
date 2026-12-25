package limits

import (
	"context"
	"errors"
	"fmt"
)

// Sentinel errors for resource budgets.
var (
	// ErrInvalid is returned by [Validate] when a budget is negative
	// or above its ceiling. pkg/pdf re-exports it as pdf.ErrInvalidLimits.
	ErrInvalid = errors.New("invalid resource limits")

	// ErrPageContentTooLarge is returned, wrapped in an error naming the
	// bound, when the decoded content of one page or form XObject, summed
	// across its /Contents array, passes [MaxPageContentBytes]. Every
	// reader of page content's operators refuses such a page with it, and
	// the form XObject that draws a page past MaxStreamBytes. pkg/pdf
	// re-exports it as pdf.ErrPageContentTooLarge.
	ErrPageContentTooLarge = errors.New("page content exceeds the page content limit")

	// ErrInputTooLarge is returned, wrapped in an error naming the cap, by
	// every converter for a source past one of its size caps: its bytes,
	// its package entries, its elements, its cells, its boxes, the memory
	// it would hold. It names no format: pkg/pdf names the format and
	// re-exports it as pdf.ErrConvertInputTooLarge.
	ErrInputTooLarge = errors.New("conversion input too large")

	// ErrTooManyPages is returned, wrapped in an error naming the cap, by
	// every converter whose layout needs more pages than
	// [models.Limits.MaxConvertPages]. pkg/pdf re-exports it as
	// pdf.ErrConvertTooManyPages.
	ErrTooManyPages = errors.New("too many pages")

	// ErrMemoryBudget is returned, wrapped in an error naming what was being
	// held, when a charge would take a conversion's [Budget] past its limit.
	// It wraps [ErrInputTooLarge]: a source the budget cannot hold is too
	// large.
	ErrMemoryBudget = fmt.Errorf("%w: memory budget exceeded", ErrInputTooLarge)

	// ErrOutputTooLarge is returned, wrapped in an error naming what was
	// being written, when a conversion's file would pass
	// [models.Limits.MaxConvertOutputBytes] ([Budget.ChargeOutput],
	// [Budget.LimitOutput]). It wraps [ErrInputTooLarge]: a source whose
	// file passes the bound is too large. pkg/pdf re-exports it as
	// pdf.ErrConvertOutputTooLarge.
	ErrOutputTooLarge = fmt.Errorf("%w: output limit exceeded", ErrInputTooLarge)

	// ErrPictureTooLarge is returned, wrapped in an error naming the size, by
	// [Budget.ChargePicture] for a picture past [models.Limits.MaxImagePixels]
	// or without a positive side. A converter leaves such a picture out with a
	// warning.
	ErrPictureTooLarge = errors.New("picture too large")

	// ErrImageTooLarge reports an image past [models.Limits.MaxImagePixels].
	// pkg/pdf re-exports it as pdf.ErrImageTooLarge.
	ErrImageTooLarge = errors.New("image exceeds the pixel budget")

	// ErrPictureLimit is returned, wrapped in an error naming the picture's
	// size and the limit, for a picture past the pixels of a conversion whose
	// [Budget.SetStrict] forbids reading it reduced. It wraps
	// [ErrInputTooLarge], so it stops the conversion ([Stops]), and
	// [ErrImageTooLarge], which tells it from the other caps.
	ErrPictureLimit = fmt.Errorf("%w: %w", ErrInputTooLarge, ErrImageTooLarge)
)

// Stops reports whether err ends a conversion wherever it surfaces: the
// context ended, or the input passed a cap, the memory budget or the
// output bound ([ErrInputTooLarge], which [ErrMemoryBudget] and
// [ErrOutputTooLarge] wrap). A converter returns
// such an error. Any other error one construct causes, a picture that does
// not decode, a part that does not parse, a header that passes the pages a
// sub-layout may take, becomes a warning and the conversion goes on
// without the construct.
func Stops(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrInputTooLarge)
}
