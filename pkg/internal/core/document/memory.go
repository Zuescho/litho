package document

import (
	"bytes"
	"io"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

const (
	// indexEntryBytes is what the index of an open document takes an object:
	// its cross-reference entry and its places in the offset tables, as the
	// heap alive once files of 3,000 to 334,000 objects opened, 122 to 144
	// bytes an object for all but the smallest.
	indexEntryBytes = 135

	// openEntryBytes is what reading that index takes an object at its peak,
	// 198 to 251 bytes in the same files.
	openEntryBytes = 230

	// probeBytes is how much of the end of a file, and of its
	// cross-reference section, [OpeningBytes] reads. A trailer or the
	// dictionary of a cross-reference stream takes a few hundred bytes.
	probeBytes = 1024
)

// OpeningBytes returns about what opening the file r of size bytes takes, for
// a memory pool to find room for before it opens. It goes by the /Size of the
// trailer at the end of the file and of the cross-reference stream startxref
// names, whichever is larger. A file that states neither there is damaged, and
// opens by a scan for its objects, whose number is not known: it counts one
// for each 100 bytes. No file counts more than one for each 20 bytes, about the
// least a compressed object takes, whatever it states.
func OpeningBytes(r io.ReaderAt, size int64) int64 {
	objects := statedSize(r, max(size-probeBytes, 0))
	if at, err := FindStartXRef(r, size); err == nil && at >= 0 && at < size {
		objects = max(objects, statedSize(r, at))
	}
	if objects == 0 {
		objects = size / 100
	}
	return min(objects, size/20) * openEntryBytes
}

// statedSize returns the last /Size in the [probeBytes] of r at offset, 0 for
// none.
func statedSize(r io.ReaderAt, offset int64) int64 {
	buf := make([]byte, probeBytes)
	n, _ := r.ReadAt(buf, offset) // what it read is all there is to look at
	buf = buf[:n]
	for {
		i := bytes.LastIndex(buf, []byte("/Size"))
		if i < 0 {
			return 0
		}
		digits := bytes.TrimLeft(buf[i+len("/Size"):], "\x00\t\n\f\r ")
		end := bytes.IndexFunc(digits, func(c rune) bool { return c < '0' || c > '9' })
		if end < 0 {
			end = len(digits)
		}
		if stated, err := strconv.ParseInt(string(digits[:end]), 10, 64); err == nil {
			return stated
		}
		buf = buf[:i]
	}
}

// CountIn has the memory pool count returns the count of keep d for what it
// keeps in memory: its index, the objects parsed so far, and the data of their
// streams once read. count is given what that is now. It must be called before
// d is used concurrently. A fork is not counted (see [Document.Fork]): the
// operation that reads it is.
func (d *Document) CountIn(count func(d *Document, bytes int64) *limits.Resident) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resident = count(d, d.keptLocked())
	if d.resident != nil {
		d.keptValues.Store(d.keptLocked())
	}
}

// Resident returns what counts d in a memory pool, nil when none does.
func (d *Document) Resident() *limits.Resident { return d.resident }

// Objects returns how many objects the cross-reference index lists.
func (d *Document) Objects() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.xrefEntries)
}

// keptLocked returns what d keeps but for the data of streams. The caller
// holds [Document.mu].
func (d *Document) keptLocked() int64 {
	return int64(len(d.xrefEntries))*indexEntryBytes + d.objectCache.held - d.objectCache.data + int64(d.objStmCacheBytes)
}

// countKeptLocked tells the pool what d keeps, after the object cache
// changed. The caller holds the write lock of [Document.mu], and d.resident is
// not nil.
func (d *Document) countKeptLocked() {
	if d.objectCache.read > 0 {
		d.keptStreams.Add(-d.objectCache.read)
		d.objectCache.read = 0
	}
	kept := d.keptLocked()
	d.keptValues.Store(kept)
	// Streams read before [Document.CountIn] leave without having been added.
	d.resident.Set(kept + max(d.keptStreams.Load(), 0))
}

// streamKept tells the pool of n bytes more of stream data d keeps. It takes
// no lock of d, which a caller that reads a stream may hold.
func (d *Document) streamKept(n int64) {
	d.resident.Set(d.keptValues.Load() + d.keptStreams.Add(n))
}
