package compliance

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// sharedPageContents holds, for one validation run, the page contents that
// more than one page reads: pages whose /Contents is the same indirect
// object, or arrays naming the same indirect objects in the same order. ISO
// 32000-1, 7.7.3.3 lets pages share a content stream, and its bytes and its
// operators are the same on each page, so each is decoded once and parsed
// once for the run, where decoding and parsing it for each page, and in each
// check that reads it, took time and memory in the pages times the stream.
// A content no other page reads is read as before, by each check, and kept
// by none.
//
// [collectPageContexts] fills it on the goroutine that builds the run, before
// the check groups start; the groups then read it, and each content's own
// once guards its decoding and parsing.
//
// # Corpus evidence
//
//   - probe, pdf: 10,000 pages sharing one content stream of 1 MB took 53 s
//     and 76 GB of allocations at PDF/A-2b, each page decoding and parsing it
//     anew, and 300 such pages 8.9 s at PDF/UA-1.
type sharedPageContents struct {
	byKey map[string]*sharedPageContent

	mu     sync.RWMutex
	byData map[*byte]*sharedPageContent

	// parts holds, by object number, the streams that more than one page's
	// /Contents names, whole or in an array, when some page names one in an
	// array ([pagePart]).
	parts map[int]*pagePart

	// composed holds the operations of the pages that read a part of parts
	// ([composedContents]).
	composed composedContents
}

// sharedPageContent is one content several pages read.
type sharedPageContent struct {
	decode sync.Once
	data   []byte
	err    error

	// ops and failed are what [pageCtx.parsedOps] reads,
	// [content.ParseStreamDataWithOverflows]'s operations.
	opsOnce sync.Once
	ops     []content.Operation
	failed  bool

	// plain and plainErr are [content.ParseStreamData]'s, which the checks
	// that read a page's content without its [pageCtx] parse.
	plainOnce sync.Once
	plain     []content.Operation
	plainErr  error
}

type sharedPageContentsKey struct{}

// withSharedPageContents returns ctx carrying a new, empty set of shared page
// contents for one validation run.
func withSharedPageContents(ctx context.Context) context.Context {
	return context.WithValue(ctx, sharedPageContentsKey{}, &sharedPageContents{})
}

// shareContents records, in the run's set, every content more than one of
// pages reads, and every stream more than one of pages names, whole or in a
// /Contents array. Call it once, before the check groups start.
func shareContents(ctx context.Context, doc *document.Document, pages []pageObject) {
	set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
	if set == nil {
		return
	}
	counts := make(map[string]int)
	for _, p := range pages {
		if key, ok := pageContentKey(p.dict["Contents"]); ok {
			counts[key]++
		}
	}
	shareParts(ctx, doc, set, pages)
	for key, n := range counts {
		if n < 2 {
			continue
		}
		if set.byKey == nil {
			set.byKey = make(map[string]*sharedPageContent)
			set.byData = make(map[*byte]*sharedPageContent)
		}
		set.byKey[key] = &sharedPageContent{}
	}
}

// pageContentKey names the content a page's /Contents entry reads, the same
// for every page whose entry is the same indirect object or an array naming
// the same indirect objects in the same order, and false for an entry no
// other page can share, such as an array holding a direct object.
func pageContentKey(contents ast.PdfObject) (string, bool) {
	switch v := contents.(type) {
	case ast.PdfIndirectRef:
		return strconv.Itoa(v.ObjectNum), true
	case ast.PdfArray:
		var b strings.Builder
		b.WriteByte('[')
		for _, item := range v {
			ref, ok := item.(ast.PdfIndirectRef)
			if !ok {
				return "", false
			}
			b.WriteString(strconv.Itoa(ref.ObjectNum))
			b.WriteByte(' ')
		}
		return b.String(), true
	}
	return "", false
}

// sharedContentOf returns the shared content page reads, nil when no other
// page reads it or ctx carries no run's set.
func sharedContentOf(ctx context.Context, page ast.PdfDict) (*sharedPageContents, *sharedPageContent) {
	set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
	if set == nil || set.byKey == nil {
		return nil, nil
	}
	key, ok := pageContentKey(page["Contents"])
	if !ok {
		return nil, nil
	}
	return set, set.byKey[key]
}

// sharedContentData returns the shared content whose decoded bytes are data,
// nil for bytes no shared content decoded to.
func sharedContentData(ctx context.Context, data []byte) *sharedPageContent {
	set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
	if set == nil || len(data) == 0 {
		return nil
	}
	set.mu.RLock()
	shared := set.byData[&data[0]]
	set.mu.RUnlock()
	if shared == nil || len(shared.data) != len(data) {
		return nil
	}
	return shared
}

// resolvePageContentBytes is [readPageContentBytes], which a content that
// several pages read runs once for the run (see [sharedPageContents]). The
// bytes a shared content returns are shared: a caller does not change them.
//
// A composed page's content ([pagePart]) is joined for the caller and kept
// by none.
func resolvePageContentBytes(ctx context.Context, doc *document.Document, page ast.PdfDict) ([]byte, error) {
	if parts, composed, err := composedParts(ctx, doc, page); composed {
		if err != nil {
			return nil, err
		}
		return joinParts(parts), nil
	}
	set, shared := sharedContentOf(ctx, page)
	if shared == nil {
		return readPageContentBytes(ctx, doc, page)
	}
	shared.decode.Do(func() {
		shared.data, shared.err = readPageContentBytes(ctx, doc, page)
		if len(shared.data) > 0 {
			set.mu.Lock()
			set.byData[&shared.data[0]] = shared
			set.mu.Unlock()
		}
	})
	return shared.data, shared.err
}

// parsePageContent is [content.ParseStreamData] for the bytes of a page's
// content, from [resolvePageContentBytes]: a content several pages read is
// parsed once for the run. The operations it returns for one are shared: a
// caller does not change them.
func parsePageContent(ctx context.Context, data []byte) ([]content.Operation, error) {
	shared := sharedContentData(ctx, data)
	if shared == nil {
		return content.ParseStreamData(ctx, data)
	}
	shared.plainOnce.Do(func() {
		shared.plain, shared.plainErr = content.ParseStreamData(ctx, data)
	})
	return shared.plain, shared.plainErr
}

// parsePageOps is [content.ParseStreamDataWithOverflows]'s operations for the
// bytes of a page's content, and whether parsing failed, which
// [pageCtx.parsedOps] reads: a content several pages read is parsed once for
// the run.
func parsePageOps(ctx context.Context, data []byte) ([]content.Operation, bool) {
	parse := func() ([]content.Operation, bool) {
		ops, _, err := content.ParseStreamDataWithOverflows(ctx, data)
		return ops, err != nil
	}
	shared := sharedContentData(ctx, data)
	if shared == nil {
		return parse()
	}
	shared.opsOnce.Do(func() {
		shared.ops, shared.failed = parse()
	})
	return shared.ops, shared.failed
}

// resolvePageOps returns the operations of page's content, as
// [parsePageContent] reads the bytes [resolvePageContentBytes] returns, with
// no copy of a composed page's content ([pagePart]). present is false for a
// page with no content to read, readErr is [resolvePageContentBytes]'s and
// parseErr [parsePageContent]'s.
func resolvePageOps(ctx context.Context, doc *document.Document, page ast.PdfDict) (ops []content.Operation, present bool, readErr, parseErr error) {
	if parts, composed, err := composedParts(ctx, doc, page); composed {
		if err != nil {
			return nil, false, err, nil
		}
		if len(parts) == 0 {
			return nil, false, nil, nil
		}
		read := composedReading(ctx, page["Contents"], parts)
		return read.ops, true, nil, read.err
	}
	data, err := resolvePageContentBytes(ctx, doc, page)
	if err != nil {
		return nil, false, err, nil
	}
	if len(data) == 0 {
		return nil, false, nil, nil
	}
	ops, err = parsePageContent(ctx, data)
	return ops, true, nil, err
}
