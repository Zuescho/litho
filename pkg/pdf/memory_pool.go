package pdf

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// MemoryPool is the memory the work of a process shares, so that conversions
// and PDF operations running at once do not together take more than the
// process has. Make one with [NewMemoryPool], keep it for the life of the
// process, and pass it to every call with [ContextWithMemoryPool]. It holds
// no resource to release, and is safe for concurrent use.
//
// The pool decides when work runs, never what it writes: a call gives the
// same bytes with and without one, alone and under load. The limits of each
// document ([models.Limits]) stay what they are.
//
// # What it does
//
// Work waits when it does not fit beside what runs, the oldest first, and a
// small page or picture passes a large one that waits. A call that waits
// ends with the error of its ctx when that ends first.
//
//   - A [Conversion] starts when memory is free, and takes more as it grows.
//     When the oldest does not fit, the pool stops newer ones, which start
//     again from their source once there is room, without the caller seeing
//     it but for the time.
//   - Drawing a page ([Reader.RenderPage], [WithOCREngine], flattening
//     transparency) and working on a decoded picture (recompressing,
//     redacting or converting its colours) take what their pixels need
//     before they start.
//   - The fonts conversions keep loaded between them leave as other work
//     needs the room.
//
// # Conversions that start again
//
// A conversion starts again only before it has written a byte, and only when
// its source is an [io.Seeker], such as an [os.File] or a [bytes.Reader],
// which is read again from where it stood. A conversion of another source
// is never stopped: the others wait for it. Prefer a source that seeks.
//
// A conversion that starts again reads its resources again
// ([WithResources]), and fetches those of the network again
// ([WithHTTPClient]): a server sees the requests twice, and an answer that
// changed in between changes the output, as it does between two
// conversions.
//
// # What it refuses
//
// A conversion that needs more than the pool by an eighth, alone, fails with
// [ErrConvertMemoryBudget], as one past
// [models.Limits.MaxConvertMemoryBytes] does. It depends on the document and
// the size of the pool, not on what else runs. The pool refuses nothing
// else: a page or a picture larger than the pool runs alone.
//
// # What it does not count
//
// The pool counts the memory litho accounts for: that of conversions, pages
// and decoded pictures. It does not count the file a [Reader] is opened on,
// its parsed objects, extracted text or what the caller holds. Leave room
// for them beside it.
type MemoryPool struct {
	pool *limits.Pool
}

// MemoryPoolOption configures [NewMemoryPool].
type MemoryPoolOption func(*memoryPoolOpts)

type memoryPoolOpts struct {
	conversions int
}

// WithMaxConversions sets how many conversions run at once at most, when the
// memory allows them. The default, also for n below 1, is one a CPU, and at
// least two, so that a long conversion does not hold up a short one.
//
// More conversions than CPUs finish no more documents that need the CPU:
// each takes longer and holds its memory longer. They help when conversions
// wait for the network ([WithHTTPClient]): one that waits for a server
// leaves the CPU to others, and does not keep them from the memory it does
// not hold.
func WithMaxConversions(n int) MemoryPoolOption {
	return func(o *memoryPoolOpts) { o.conversions = n }
}

// NewMemoryPool returns a pool of size bytes, all of which the work sharing
// it may take. A size of zero or less stands for seven eighths of the Go
// memory limit (GOMEMLIMIT or [debug.SetMemoryLimit]) as it is now, which
// leaves an eighth for what the pool does not count; without a limit the pool
// then bounds only the conversions at once ([WithMaxConversions]).
func NewMemoryPool(size int64, opts ...MemoryPoolOption) *MemoryPool {
	var o memoryPoolOpts
	for _, opt := range opts {
		opt(&o)
	}
	return &MemoryPool{pool: limits.NewPool(size, o.conversions, trimConvertFonts)}
}

// Stats returns what p holds now and what it did since it was made, for the
// metrics of a server. It is cheap, and safe while work runs.
func (p *MemoryPool) Stats() models.MemoryPoolStats {
	return p.pool.Stats()
}

// ContextWithMemoryPool returns a copy of ctx whose work shares p: pass it to
// [Conversion.WriteTo], [Pipeline.WriteTo], [Writer.WriteTo],
// [Reader.RenderPage] and the other calls that take a ctx. A nil p returns
// ctx, whose work waits for nothing.
func ContextWithMemoryPool(ctx context.Context, p *MemoryPool) context.Context {
	if p == nil {
		return ctx
	}
	return limits.ContextWithPool(ctx, p.pool)
}
