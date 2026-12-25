package models

import "time"

// MemoryPoolStats is what a [github.com/gotenberg/litho/pkg/pdf.MemoryPool]
// holds, and what it did since it was made: read it to size the pool.
//
//   - Work that waits long and often, for a pool that is often full, asks for
//     a larger pool, or for less work at once.
//   - Conversions that start again often do their work twice, for the same
//     reason.
//   - A refusal is a document too large for the pool: no retry helps it.
type MemoryPoolStats struct {
	// Held is the memory held now, in bytes, open documents included. It can
	// pass the size of the pool: a document, a page or a picture larger than
	// the pool runs alone.
	Held int64 `json:"held"`
	// Waits counts the times work waited for memory, or for its turn among
	// the conversions that run at once. A wait counts once it ends.
	Waits int64 `json:"waits"`
	// Waited is how long these waits lasted, added together: work that waits
	// at the same time counts each its own.
	Waited time.Duration `json:"waited"`
	// Restarts counts the conversions stopped to make room, which start again
	// from their source. One may be stopped more than once.
	Restarts int64 `json:"restarts"`
	// Refusals counts the times the pool refused memory to a conversion that
	// needs more than the pool by itself, which fails with
	// [github.com/gotenberg/litho/pkg/pdf.ErrConvertMemoryBudget].
	Refusals int64 `json:"refusals"`
}
