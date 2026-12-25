package compliance

import (
	"container/list"
	"context"
	"sync"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// maxPageReadingBytes bounds the memory [pageReadings] keeps for the readings
// of the pages of one run, counted as [readingBytes] counts it: every value an
// operand holds, a string's bytes and an array's elements included, so that a
// page of a few operations over megabytes of strings counts what it holds.
// Anti-DoS guard, not spec-mandated: a page's operations take four to twelve
// times its decoded content, so keeping every page's for the run held about
// 12 MiB of live heap a megabyte of dense content, past a gigabyte for a
// hundred dense pages. A page past the bound is decoded and parsed again when
// a check asks for it, which costs time and changes nothing the check reads.
//
// The count stays within a tenth of the live heap the readings hold, so the
// bound holds the cache to about 210 MiB of live heap. 192 MiB holds every
// page of the long documents a service validates, so they are parsed once a
// page, and leaves the check groups, which walk the pages in order side by
// side, reading the same few pages of a larger one. Past the bound, each pass
// a check group makes over the pages reads again the pages the others have not
// just read: a validation of dense pages then takes about twice the time.
//
// # Corpus evidence
//
//   - pdfjs pdf.pdf: 1,310 pages of 22.3 MB of decoded content count 182 MiB.
//   - govdocs/pdf thread_100_100171.pdf: 1,283 text pages of 17.5 MB count
//     125 MiB; validating it at PDF/A-2b took twice the time while its
//     readings did not fit.
//   - govdocs/pdf thread_400_400936.pdf: 244 pages of 51 MB count 390 MiB;
//     123 MiB of them kept held 116 MiB of live heap, and pdf.pdf's 127 MiB
//     held 135 MiB.
//   - probe, pdf: 30 pages of 1 MB of decoded content, 157,000 operations
//     each, held 355 MiB of live heap at PDF/A-2b and 367 MiB at PDF/UA-1
//     when each page kept its operations, and 100 such pages passed 1.4 GiB.
//   - probe, pdf: pages of four Tj over 1 MB strings each, or of one TJ array
//     of 4 MB of short strings, counted almost nothing when only operation
//     headers and slots were counted, and kept 3.8 and 17 MiB of live heap a
//     page past any bound.
const maxPageReadingBytes = 192 << 20

// operationBytes, operandBytes and the sizes beside them are what one
// [content.Operation], one operand slot and the values an operand boxes take,
// which [readingBytes] adds up.
const (
	operationBytes = int64(unsafe.Sizeof(content.Operation{}))
	operandBytes   = int64(unsafe.Sizeof(ast.PdfObject(nil)))
	stringBytes    = int64(unsafe.Sizeof(""))
	sliceBytes     = int64(unsafe.Sizeof(ast.PdfArray(nil)))
	scalarBytes    = int64(unsafe.Sizeof(ast.PdfInt(0)))
	// mapEntryBytes is what one entry of a dictionary takes beside its key's
	// bytes and its value: the key's header, the value's slot and the share
	// of the map's buckets and control bytes, rounded up.
	mapEntryBytes = 48
	// mapBytes is what a dictionary takes before its entries.
	mapBytes = 48
	// violationBytes is what a format violation's error takes beside its
	// message: the error value and the wrapper around it, rounded up.
	violationBytes = 64
)

// readingBytes returns the memory the reading r keeps alive, which
// [pageReadings] counts: its operation headers and operand slots, every value
// an operand holds, a string's bytes and an array's or a dictionary's
// elements in full, its overflows and its format violations with their
// messages. A value the parser shares between operands is counted at each use:
// the count is above what the reading holds, never below it.
func readingBytes(r partContent) int64 {
	n := int64(len(r.ops)) * operationBytes
	for i := range r.ops {
		n += operandsBytes(r.ops[i].Operands)
	}
	return n + extrasBytes(r)
}

// extrasBytes returns what r's overflows and format violations keep alive.
func extrasBytes(r partContent) int64 {
	n := int64(len(r.overflows)) * int64(unsafe.Sizeof(float64(0)))
	for _, v := range r.format {
		n += int64(unsafe.Sizeof(content.FormatViolation{})) + violationBytes + int64(len(v.Key))
		if v.Err != nil {
			n += int64(len(v.Err.Error()))
		}
	}
	return n
}

// operandsBytes returns what operands keep alive: a slot each and the value
// each holds ([valueBytes]).
func operandsBytes(operands []ast.PdfObject) int64 {
	n := int64(len(operands)) * operandBytes
	for _, o := range operands {
		n += valueBytes(o)
	}
	return n
}

// valueBytes returns what the value o boxes keeps alive beside the slot that
// holds it. The walk descends as deeply as the parser nests arrays and
// dictionaries, which it bounds.
func valueBytes(o ast.PdfObject) int64 {
	switch v := o.(type) {
	case nil, ast.PdfNull:
		return 0
	case ast.PdfString:
		return stringBytes + int64(len(v))
	case ast.PdfName:
		return stringBytes + int64(len(v))
	case ast.PdfArray:
		return sliceBytes + operandsBytes(v)
	case ast.PdfDict:
		n := int64(mapBytes)
		for k, e := range v {
			n += mapEntryBytes + int64(len(k)) + valueBytes(e)
		}
		return n
	}
	return scalarBytes
}

// pageReadings keeps the readings of the pages of one run that the checks
// asked for last, plain and composed pages alike, by the key of the content
// they read ([pageCtx.readKey]), within [maxPageReadingBytes]. No page keeps
// its decoded content or its operations: the check groups walk the pages in
// order side by side, so the pages they read at once stay here while the
// others are read again when a check asks for them.
//
// A content [collectPageContexts] decoded is handed to it as a seed while it
// fits, so that the first reading of a page parses the bytes the collection
// decoded rather than decoding them again.
//
// A memory pool counts what it keeps: how much the pages of a document hold
// parsed is not known before they are, so a run waits for it as it reads them
// ([limits.HoldMore]).
type pageReadings struct {
	mu    sync.Mutex
	byKey map[string]*list.Element
	// order holds the *pageReading of byKey, the one asked for last at its
	// back.
	order list.List
	held  int64
	// pooled is the most held was, as the memory pool of the run counts it.
	pooled int64
}

// pooledGrain is the least a run asks its memory pool for at once.
const pooledGrain = 1 << 20

// waitForRoom waits until the memory pool of ctx, if any, has room for what c
// holds. A ctx that ends first fails the run, which looks at it by itself.
func (c *pageReadings) waitForRoom(ctx context.Context) {
	c.mu.Lock()
	more := c.held - c.pooled
	if more < pooledGrain {
		c.mu.Unlock()
		return
	}
	c.pooled += more // before the wait, so that no other goroutine asks for it
	c.mu.Unlock()
	if limits.HoldMore(ctx, more) != nil {
		c.mu.Lock()
		c.pooled -= more
		c.mu.Unlock()
	}
}

// releasePageReadings gives back what the memory pool of ctx counts for the
// readings of the run of ctx, once the run ends.
func releasePageReadings(ctx context.Context) {
	set, _ := ctx.Value(sharedPageContentsKey{}).(*sharedPageContents)
	set.readings.mu.Lock()
	defer set.readings.mu.Unlock()
	limits.GiveBack(ctx, set.readings.pooled)
	set.readings.pooled = 0
}

// pageReading is one page's reading, made once while it stays in its
// [pageReadings].
type pageReading struct {
	key  string
	once sync.Once
	read partContent
	// seed is the decoded content the reading parses, nil once taken or when
	// none was handed over.
	seed []byte
	// counted is what the cache counts for the entry: its seed's length,
	// then its reading's [readingBytes].
	counted int64
}

// seed hands data, the decoded content of the page read by key, to the
// reading that parses it first, when no reading of key is kept and data fits
// within [maxPageReadingBytes] beside what is kept.
func (c *pageReadings) seed(ctx context.Context, key string, data []byte) {
	defer c.waitForRoom(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byKey[key] != nil || c.held+int64(len(data)) > maxPageReadingBytes {
		return
	}
	if c.byKey == nil {
		c.byKey = make(map[string]*list.Element)
	}
	entry := &pageReading{key: key, seed: data, counted: int64(len(data))}
	c.byKey[key] = c.order.PushBack(entry)
	c.held += entry.counted
}

// reading returns the reading of the page read by key, kept or made by read
// from the seed handed over for it, nil for none.
func (c *pageReadings) reading(ctx context.Context, key string, read func(seed []byte) partContent) partContent {
	c.mu.Lock()
	var entry *pageReading
	if el := c.byKey[key]; el != nil {
		c.order.MoveToBack(el)
		entry = el.Value.(*pageReading) //nolint:forcetypeassert // order holds nothing else.
	} else {
		entry = &pageReading{key: key}
		if c.byKey == nil {
			c.byKey = make(map[string]*list.Element)
		}
		c.byKey[key] = c.order.PushBack(entry)
	}
	c.mu.Unlock()

	entry.once.Do(func() {
		defer c.waitForRoom(ctx)
		c.mu.Lock()
		seed := entry.seed
		entry.seed = nil
		c.mu.Unlock()

		r := read(seed)
		size := r.kept
		c.mu.Lock()
		defer c.mu.Unlock()
		entry.read = r
		if el := c.byKey[key]; el == nil || el.Value != entry {
			return
		}
		c.held += size - entry.counted
		entry.counted = size
		for c.held > maxPageReadingBytes && c.order.Len() > 1 {
			oldest := c.order.Front()
			if oldest.Value == entry {
				c.order.MoveToBack(oldest)
				continue
			}
			old := c.order.Remove(oldest).(*pageReading) //nolint:forcetypeassert // order holds nothing else.
			c.held -= old.counted
			old.seed = nil
			delete(c.byKey, old.key)
		}
	})
	return entry.read
}
