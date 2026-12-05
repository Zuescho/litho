package compliance

import (
	"container/list"
	"sync"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// maxPageReadingBytes bounds the memory [pageReadings] keeps for the readings
// of the pages of one run, counted as [readingBytes] counts it. Anti-DoS
// guard, not spec-mandated: a page's operations take five to ten times its
// decoded content, so keeping every page's for the run held about 12 MiB of
// live heap a megabyte of dense content, past a gigabyte for a hundred dense
// pages. A page past the bound is decoded and parsed again when a check asks
// for it, which costs time and changes nothing the check reads.
//
// 128 MiB holds every page of a document of 13 to 25 MB of decoded content,
// so the long text documents a service validates are parsed once a page, and
// leaves the check groups, which walk the pages in order side by side, reading
// the same few pages of a larger one. Past the bound, each pass a check group
// makes over the pages reads again the pages the others have not just read: a
// validation of dense pages then takes about twice the time.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100171.pdf: 1,283 text pages of 17.5 MB of
//     decoded content read to 97 MiB; validating it at PDF/A-2b took twice
//     the time under a bound of 96 MiB.
//   - pdfjs pdf.pdf: 1,310 pages of 22.3 MB read to 80 MiB.
//   - probe, pdf: 30 pages of 1 MB of decoded content, 157,000 operations
//     each, held 355 MiB of live heap at PDF/A-2b and 367 MiB at PDF/UA-1
//     when each page kept its operations, and 100 such pages passed 1.4 GiB.
const maxPageReadingBytes = 128 << 20

// operationBytes and operandBytes are what one [content.Operation] and one of
// its operands take in a reading's slices, the values an operand boxes aside:
// the parser shares the operands a stream repeats ([content.ParseStreamData]),
// so those are a small part of what a reading holds.
const (
	operationBytes = int64(unsafe.Sizeof(content.Operation{}))
	operandBytes   = int64(unsafe.Sizeof(ast.PdfObject(nil)))
)

// readingBytes returns the memory [pageReadings] counts for r.
func readingBytes(r partContent) int64 {
	n := int64(len(r.ops)) * operationBytes
	for i := range r.ops {
		n += int64(len(r.ops[i].Operands)) * operandBytes
	}
	n += int64(len(r.overflows)) * int64(unsafe.Sizeof(float64(0)))
	n += int64(len(r.format)) * int64(unsafe.Sizeof(content.FormatViolation{}))
	return n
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
type pageReadings struct {
	mu    sync.Mutex
	byKey map[string]*list.Element
	// order holds the *pageReading of byKey, the one asked for last at its
	// back.
	order list.List
	held  int64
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
func (c *pageReadings) seed(key string, data []byte) {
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
func (c *pageReadings) reading(key string, read func(seed []byte) partContent) partContent {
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
		c.mu.Lock()
		seed := entry.seed
		entry.seed = nil
		c.mu.Unlock()

		r := read(seed)
		size := readingBytes(r)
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
