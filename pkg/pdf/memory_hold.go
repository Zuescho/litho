package pdf

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// documentCost is what an operation on a document takes for each of its
// objects, in bytes: what a [MemoryPool] finds room for before the operation
// starts.
type documentCost int64

const (
	// updateCost is that of an incremental update, which parses the objects
	// it reaches and copies the file through.
	updateCost documentCost = 1000

	// rewriteCost is that of an operation that copies the objects to a new
	// file: it holds each as parsed and as staged, and the data of the streams
	// it keeps, about what they take in the file.
	rewriteCost documentCost = 1500

	// checkCost is that of a validation, but for the pages, whose operations
	// count as they are read.
	checkCost documentCost = 1700
)

// of returns what an operation of cost c on docs takes, in bytes.
func (c documentCost) of(docs []*document.Document) int64 {
	var n int64
	for _, doc := range docs {
		n += int64(doc.Objects()) * int64(c)
		if c == rewriteCost {
			n += min(doc.FileSize(), doc.Limits().MaxStreamBytes)
		}
	}
	return n
}

// holdDocuments waits until the [MemoryPool] of ctx has room for an operation
// on docs that takes cost for each object. It returns the context to work
// under, whose pages and pictures add to the hold, and the function that ends
// it. An operation inside another one asks for what the first did not already.
// It fails only when ctx ends first, and does nothing without a pool.
func holdDocuments(ctx context.Context, cost documentCost, docs ...*document.Document) (context.Context, func(), error) {
	if limits.PoolFrom(ctx) == nil {
		return ctx, func() {}, nil
	}
	kept := make([]*limits.Resident, len(docs))
	for i, doc := range docs {
		kept[i] = doc.Resident()
	}
	return limits.HoldDocuments(ctx, cost.of(docs), kept...)
}

// holdCopies is [holdDocuments] for an operation that copies docs to a new
// file from forks of them ([Reader.fork]), which take their memory beside what
// docs keep.
func holdCopies(ctx context.Context, docs ...*document.Document) (context.Context, func(), error) {
	if limits.PoolFrom(ctx) == nil {
		return ctx, func() {}, nil
	}
	return limits.HoldDocuments(ctx, rewriteCost.of(docs))
}

// hold is [holdDocuments] for an operation of w: on the document it edits, and
// on those the queued insertions copy pages from.
func (w *Writer) hold(ctx context.Context, cost documentCost) (context.Context, func(), error) {
	return holdDocuments(ctx, cost, append(w.pageSources(), w.reader.doc)...)
}

// readPage returns the operations of the content of page, once the
// [MemoryPool] of ctx has room for them, with the context to work on them
// under and the function that ends the hold.
func (r *Reader) readPage(ctx context.Context, page *document.Page) (context.Context, []content.Operation, func(), error) {
	// The parse asks for the rest once it knows the size of the content.
	ctx, release, err := limits.HoldDocuments(ctx, 1, r.doc.Resident())
	if err != nil {
		return ctx, nil, nil, err
	}
	ops, err := r.parsePageOperations(ctx, page)
	if err != nil {
		release()
		return ctx, nil, nil, err
	}
	return ctx, ops, release, nil
}

// openCounted opens a document with open once the [MemoryPool] of ctx has room
// for it, and has the pool count what the document keeps until it is closed.
// bytes is about what opening it takes, asked for with a pool only.
func openCounted(ctx context.Context, bytes func() int64, open func() (*document.Document, error)) (*document.Document, error) {
	if limits.PoolFrom(ctx) == nil {
		return open()
	}
	opened, err := limits.HoldOpening[document.Document](ctx, bytes())
	if err != nil {
		return nil, err
	}
	defer func() { opened(nil, 0) }()
	doc, err := open()
	if err != nil {
		return nil, err
	}
	doc.CountIn(opened)
	return doc, nil
}
