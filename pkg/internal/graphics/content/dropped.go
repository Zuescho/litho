package content

import (
	"context"
	"errors"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/models"
)

// droppedPartsKey carries, in the context of a [ParsePageContent] call made
// through [DroppedParts], the list each part it leaves out is appended to.
type droppedPartsKey struct{}

// DroppedParts reads the content of node, a page or form XObject, as
// [ParsePageContent] reads it under opts, and returns the parts that read
// leaves out, in their order, a viewer leaving them out too. Each part's
// [models.SkippedContent.Page] is 0, for the caller to set. The error is
// ParsePageContent's.
func DroppedParts(ctx context.Context, doc *document.Document, node ast.PdfObject, opts ...Option) ([]models.SkippedContent, error) {
	var dropped []models.SkippedContent
	if _, err := ParsePageContent(context.WithValue(ctx, droppedPartsKey{}, &dropped), doc, node, opts...); err != nil {
		return nil, err
	}
	return dropped, nil
}

// noteDroppedPart records a part left out in the list ctx carries, if any,
// with the reason err stands for. [ParsePageContent] reads one page on one
// goroutine, so the list needs no lock.
func noteDroppedPart(ctx context.Context, object int, err error) {
	if list, ok := ctx.Value(droppedPartsKey{}).(*[]models.SkippedContent); ok {
		*list = append(*list, models.SkippedContent{ObjectNum: object, Reason: droppedPartReason(err)})
	}
}

// droppedPartReasons maps the errors a part left out fails with to the
// stable sentence [models.SkippedContent.Reason] gives, the first that err
// matches winning. An error's own text names object numbers, filters and the
// decoder's own words, which vary with the file.
var droppedPartReasons = []struct {
	err    error
	reason string
}{
	{errPartNotAStream, "/Contents element is not a stream"},
	{errPartPastUndecodableFilter, errPartPastUndecodableFilter.Error()},
	{document.ErrObjectTooLarge, document.ErrObjectTooLarge.Error()},
	{document.ErrCircularRef, document.ErrCircularRef.Error()},
	{document.ErrObjectNotFound, document.ErrObjectNotFound.Error()},
	{filter.ErrDecompressionBomb, filter.ErrDecompressionBomb.Error()},
	{filter.ErrUnsupportedFilter, filter.ErrUnsupportedFilter.Error()},
}

// droppedPartReason returns the reason a part left out with err is listed
// with: that of the first sentinel of [droppedPartReasons] err matches, else
// that its data is damaged ([filter.ErrSalvagedStream]).
func droppedPartReason(err error) string {
	for _, r := range droppedPartReasons {
		if errors.Is(err, r.err) {
			return r.reason
		}
	}
	return filter.ErrSalvagedStream.Error()
}
