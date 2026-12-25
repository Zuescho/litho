package pdf

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/mutations"
)

// splitSource is what the [Split] calls on one [Reader] share, read by the
// first of them: writing each page of a long document to a file of its own then
// reads the document once, not once a page.
type splitSource struct {
	// reader is the Reader each split forks: its document numbers every page
	// and has a whole cross-reference index.
	reader *Reader
	// document is what a split reads of all of it.
	document *mutations.SplitSource
}

// splitCache holds the [splitSource] of a Reader and the signatures its
// document holds, each once a call read it to its end.
type splitCache struct {
	mu         sync.Mutex
	source     atomic.Pointer[splitSource]
	signatures atomic.Pointer[droppedRecord]
}

// splitSource returns what a split of r reads of the whole document.
func (r *Reader) splitSource(ctx context.Context) (*splitSource, error) {
	if found := r.split.source.Load(); found != nil {
		return found, nil
	}
	r.split.mu.Lock()
	defer r.split.mu.Unlock()
	if found := r.split.source.Load(); found != nil {
		return found, nil
	}
	src := r.fork()
	// A page the copy writes directly in /Kids is numbered there, so the split
	// reaches it as it reaches any other (see [Writer.promotePageTree]).
	if err := src.doc.PromoteDirectKids(ctx); err != nil {
		return nil, fmt.Errorf("numbering the source pages written in /Kids: %w", err)
	}
	pages, err := src.resolvePages(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving source pages: %w", err)
	}
	// Forks of a document whose index is whole share it (see
	// [document.Document.Fork]).
	if err := src.doc.AugmentXRef(ctx); err != nil {
		return nil, fmt.Errorf("completing the cross-reference index: %w", err)
	}
	// Every split asks this of its source, and a fork answers as src does.
	src.doc.StoresObjectStreams()
	// A fork leaves behind the objects these walks cached.
	src = src.fork()
	found := &splitSource{reader: src, document: mutations.NewSplitSource(src.doc, pages)}
	r.split.source.Store(found)
	return found, nil
}

// droppedBySplit returns the signatures a split of r leaves out: all of them.
func (r *Reader) droppedBySplit(ctx context.Context) droppedRecord {
	if found := r.split.signatures.Load(); found != nil {
		return found.clone()
	}
	found := droppedSignaturesOf(ctx, r.doc.Fork())
	if ctx.Err() == nil {
		r.split.signatures.Store(&found)
	}
	return found.clone()
}
