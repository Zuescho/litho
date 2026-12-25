package document

import (
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// objectCache holds the objects [Document.resolveWith] parsed, by object
// number, up to a count the caller gives at each insertion. Once full, an
// insertion replaces one object, chosen by a clock: each object carries a bit
// a lookup sets, and the hand passes over the objects in insertion order,
// clearing the bits it finds set and replacing the first object whose bit is
// clear. An object read since the hand last passed it therefore stays for
// another turn, and one nothing read leaves first.
//
// The callers walk a document in two ways. Validation, rewriting and
// splitting sweep every object in object-number order, several times for a
// validation, and between and during the sweeps they walk the page tree, the
// structure tree, fonts and resources, which a few objects many of the
// others reference. A sweep larger than the cache gains nothing from any
// order that keeps what was read last, since each object comes back only
// after every other one: emptying the cache when full, or replacing the least
// recently read object, then parse the same objects again. What an order can
// keep is the objects the walks read again and again. The clock keeps them
// as a least-recently-read order would, and a lookup that hits only sets a
// bit, so hits stay under the document's read lock while concurrent check
// groups resolve.
//
// The zero value is empty and ready. The caller holds [Document.mu]: a read
// lock for [objectCache.lookup], the write lock for the other methods.
//
// # Corpus evidence
//
//   - pdfjs pdf.pdf: 334,092 objects. Its resolutions, recorded and
//     replayed against a cache of 50,000 objects: emptying the cache when
//     full parses 3,167,812 objects for a PDF/A-2b validation, 2,686,207 for
//     PDF/UA-1, 588,374 for splitting half the pages and 356,689 for a full
//     rewrite. The clock parses 3,115,799, 2,633,694, 575,606 and 356,689; a
//     least-recently-read order 3,126,714, 2,650,217, 576,355 and 356,689.
//     An order that knew every future lookup would still parse 2,581,729,
//     2,098,580, 372,439 and 334,089. Admitting an object only when it was
//     read more often than the one it replaces parses more on both
//     validations, 3,226,417 and 3,136,215, and a segmented order that
//     protects objects read twice 387,320 on the rewrite.
type objectCache struct {
	index map[int]int32 // slot of each cached object number
	slots []cacheSlot
	hand  int // next slot the clock examines
	// free lists the slots an eviction emptied, which the next insertions
	// take before the slots grow.
	free []int32
	// held is what the cached objects hold, the sum of the slots' sizes
	// ([cachedBytes]).
	held int64
	// data is the part of held that is the data of streams, read or not, and
	// read what those evicted had read of it.
	data, read int64
	// refused holds, by object number, the error of each object whose
	// parse passed the bound on what one object holds: every resolution of
	// it fails the same way, and parsing it again up to the bound each time
	// would cost what the bound lets one parse cost, as often as the object
	// is named. Each entry stands for an object of at least that much.
	refused map[int]error
}

// cacheSlot is one cached object and its clock bit.
type cacheSlot struct {
	num  int
	obj  ast.PdfObject
	size int64 // what obj holds, [cachedBytes]
	used bool  // the slot holds an object, not one an eviction emptied
	// read is set by a lookup and cleared by the passing hand. It is atomic
	// because lookups set it under the read lock, concurrently.
	read atomic.Bool
}

// lookup returns the object cached for num and marks it read. The caller
// holds at least the read lock.
func (c *objectCache) lookup(num int) (ast.PdfObject, bool) {
	i, ok := c.index[num]
	if !ok {
		return nil, false
	}
	s := &c.slots[i]
	if !s.read.Load() {
		s.read.Store(true)
	}
	return s.obj, true
}

// refusal returns the error recorded for num by [objectCache.refuse], or nil.
// The caller holds at least the read lock.
func (c *objectCache) refusal(num int) error {
	return c.refused[num]
}

// refuse records err as what resolving num answers from now on. The caller
// holds the write lock.
func (c *objectCache) refuse(num int, err error) {
	if c.refused == nil {
		c.refused = make(map[int]error)
	}
	c.refused[num] = err
}

// insert caches obj for num, which the cache does not hold and which holds
// size bytes ([cachedBytes]), within maxObjects objects and maxBytes bytes of
// what they hold: while either
// bound would be passed, the clock evicts an object. An object that holds more
// than maxBytes by itself is not cached, and every resolution parses it again,
// which costs time, never a wrong answer. A bound of zero or less bounds
// nothing. The caller holds the write lock.
func (c *objectCache) insert(num int, obj ast.PdfObject, size int64, maxObjects int, maxBytes int64) {
	if maxBytes > 0 && size > maxBytes {
		return
	}
	if c.index == nil {
		c.index = make(map[int]int32)
	}
	for (maxObjects > 0 && len(c.index) >= maxObjects) || (maxBytes > 0 && c.held+size > maxBytes) {
		c.evict()
	}
	var i int32
	if n := len(c.free); n > 0 {
		i = c.free[n-1]
		c.free = c.free[:n-1]
	} else {
		i = int32(len(c.slots)) //nolint:gosec // fits int32: a slot is taken only while the cache holds fewer than MaxCachedObjects, at most MaxCachedObjectsCeiling
		c.slots = append(c.slots, cacheSlot{})
	}
	s := &c.slots[i]
	s.num, s.obj, s.size, s.used = num, obj, size, true
	s.read.Store(false)
	c.index[num] = i
	c.held += size
	c.data += streamData(obj)
}

// evict empties the slot of one cached object, chosen by the clock: the hand
// passes the slots in order, clearing the bits it finds set, and evicts the
// first object whose bit is clear. The cache holds at least one object. The
// caller holds the write lock.
func (c *objectCache) evict() {
	// The hand passes each slot at most once with its bit set, so it stops
	// within two turns.
	for {
		if c.hand >= len(c.slots) {
			c.hand = 0
		}
		s := &c.slots[c.hand]
		c.hand++
		if !s.used {
			continue
		}
		if s.read.Load() {
			s.read.Store(false)
			continue
		}
		delete(c.index, s.num)
		c.held -= s.size
		c.data -= streamData(s.obj)
		if stream, ok := s.obj.(ast.PdfStream); ok && stream.Kept() {
			c.read += stream.DataSize()
		}
		s.obj, s.size, s.used = nil, 0, false
		c.free = append(c.free, int32(c.hand-1)) //nolint:gosec // fits int32: a slot index, below MaxCachedObjectsCeiling
		return
	}
}

// cachedBytes returns what the parsed object obj holds once cached: its slot,
// held, what its values hold as the parser charged them ([ast.ValueBytes]),
// and for a stream its data at the length the file gives it, which its loader
// keeps once read for as long as the stream is cached.
func cachedBytes(obj ast.PdfObject, held int64) int64 {
	return ast.SlotBytes + held + streamData(obj)
}

// streamData returns the length the file gives the data of obj, 0 when it is
// no stream.
func streamData(obj ast.PdfObject) int64 {
	if s, ok := obj.(ast.PdfStream); ok {
		return s.DataSize()
	}
	return 0
}
