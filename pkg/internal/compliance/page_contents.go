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

	// readings keeps the readings of the pages the checks asked for last
	// ([pageReadings]).
	readings pageReadings

	// plainPages holds, by the key of the content it reads
	// ([pageContentKey]), the first page of the run that reads a plain
	// content: one that decodes to some bytes and is no composed page.
	// [collectPageContexts] fills it before the check groups start, and
	// [resolvePageOps] reads such a content through that page's reading.
	plainPages map[string]*pageCtx
}

// sharedPageContent is one content several pages read.
type sharedPageContent struct {
	decode sync.Once
	data   []byte
	err    error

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

// plainReading returns the page of the run that reads the plain content
// page's /Contents names ([sharedPageContents.plainPages]), nil when page
// reads no such content or ctx carries no run.
func plainReading(ctx context.Context, page ast.PdfDict) *pageCtx {
	set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
	if set == nil || set.plainPages == nil {
		return nil
	}
	key, ok := pageContentKey(page["Contents"])
	if !ok {
		return nil
	}
	return set.plainPages[key]
}

// resolvePageOps returns the operations of page's content, as
// [parsePageContent] reads the bytes [resolvePageContentBytes] returns, with
// no copy of a composed page's content ([pagePart]). present is false for a
// page with no content to read, readErr is [resolvePageContentBytes]'s and
// parseErr [parsePageContent]'s.
//
// A plain content the run collected is read through its page's reading
// ([plainReading]), which the run's [pageReadings] keeps for the other checks
// that read the page, rather than decoded and parsed again for each walk
// that calls this. That reading is [content.ParseStreamDataForCompliance]'s,
// whose operations and error are [content.ParseStreamData]'s: its format
// checking records violations without changing what the parse reads, and it
// differs only where veraPDF gives up on the stream, where it returns nothing
// and the plain parse may return an error. A reading with neither operations
// nor an error, which a stream veraPDF gives up on and a stream of white
// space alone both give, is decoded and parsed by [parsePageContent].
//
// # Corpus evidence
//
//   - pdfjs bug956965.pdf: at PDF/UA-1 the accessibility checks decoded and
//     parsed its 63 page content streams four times each beside the reading
//     the run keeps. Read through that reading, its validation takes 0.22 s
//     and allocates 193 MB, where it took 0.56 to 0.60 s and 490 MB.
//   - pdfjs pdf.pdf: at PDF/UA-1 its 1,309 page content streams were decoded
//     six times each, and are decoded once through the readings: the
//     validation takes 9.2 to 9.5 s and allocates 6.9 GB, where it took 10.6
//     to 11.3 s and 8.8 to 9.0 GB.
//   - verapdf, litho/pdf, facturx, pdfjs, govdocs/pdf: the violations of
//     every file at PDF/A-1b, PDF/A-2b, PDF/A-4 and PDF/UA-1 are the same,
//     their order included.
//   - verapdf, litho/pdf, facturx, pdfjs: every remediation at PDF/A-1b,
//     PDF/A-2b and PDF/UA-1, default and aggressive, writes the same bytes,
//     fixes and residual rules.
func resolvePageOps(ctx context.Context, doc *document.Document, page ast.PdfDict) (ops []content.Operation, present bool, readErr, parseErr error) {
	if p := plainReading(ctx, page); p != nil {
		if read := p.reading(ctx); read.ops != nil || read.err != nil {
			return read.ops, true, nil, read.err
		}
	}
	if parts, composed, err := composedParts(ctx, doc, page); composed {
		if err != nil {
			return nil, false, err, nil
		}
		if len(parts) == 0 {
			return nil, false, nil, nil
		}
		read := composedReading(ctx, doc, page["Contents"], parts)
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
