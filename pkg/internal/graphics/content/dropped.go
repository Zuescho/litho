package content

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// DroppedPart is a part of a page's content that [ParsePageContent] left
// out, a viewer leaving it out too: Object is its object number, 0 for a
// stream written directly, and Err why it did not read.
type DroppedPart struct {
	Object int
	Err    error
}

// droppedPartsKey carries, in the context of a [ParsePageContent] call made
// through [DroppedParts], the list each part it leaves out is appended to.
type droppedPartsKey struct{}

// DroppedParts reads the content of node, a page or form XObject, as
// [ParsePageContent] reads it under opts, and returns the parts that read
// leaves out, in their order. The error is ParsePageContent's.
func DroppedParts(ctx context.Context, doc *document.Document, node ast.PdfObject, opts ...Option) ([]DroppedPart, error) {
	var dropped []DroppedPart
	if _, err := ParsePageContent(context.WithValue(ctx, droppedPartsKey{}, &dropped), doc, node, opts...); err != nil {
		return nil, err
	}
	return dropped, nil
}

// noteDroppedPart records a part left out in the list ctx carries, if any.
// [ParsePageContent] reads one page on one goroutine, so the list needs no
// lock.
func noteDroppedPart(ctx context.Context, object int, err error) {
	if list, ok := ctx.Value(droppedPartsKey{}).(*[]DroppedPart); ok {
		*list = append(*list, DroppedPart{Object: object, Err: err})
	}
}
