package limits

import (
	"context"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// residentGrain is the least change of what an open document keeps that
	// its pool hears of, so that most objects parsed take no lock.
	residentGrain = 1 << 20

	// openShare is the part of the pool, one in so many, open documents take
	// at most before work that has some open opens another. The rest is for the
	// operations on them: a pool full of documents would have room to work on
	// none. Work that has none open yet leaves half of that part to the
	// others, which cannot give back what they opened before they have all.
	openShare = 2

	// smallDocumentShare is the part of the pool, one in so many, opening a
	// document takes at most for it to count as small. Small ones may
	// together keep what small pages may ([smallShare]) while larger work fills
	// the pool.
	smallDocumentShare = 256

	// smallOperationShare is the part of the pool, one in so many, an
	// operation on documents takes at most to count as small.
	smallOperationShare = 64

	// idleTime is how long nothing starts past a pool that open documents
	// fill, but for the oldest work that opened some. It is longer than a
	// caller takes between two calls on a document, which gives them back
	// once it is done, and short enough that documents nobody closes do not
	// hold up the others for long.
	idleTime = 100 * time.Millisecond
)

// Resident is the memory an open document keeps between the operations on
// it: its index and the objects parsed so far. The pool counts it, and nothing
// waits for it: a document nobody closes takes room, and never blocks. Its
// methods do nothing on a nil Resident, that of a document opened without a
// pool, and are safe for concurrent use.
type Resident struct {
	pool  *Pool
	place *Place
	small bool         // a small document
	now   atomic.Int64 // what the document last said it keeps

	// Guarded by pool.mu.

	counted int64 // the part of pool.resident that is of this document
	covered int   // the operations at work whose leases count what it parses
	closed  bool
}

// Set tells the pool that the document keeps n bytes.
func (r *Resident) Set(n int64) {
	if r == nil {
		return
	}
	if d := n - r.now.Load(); -residentGrain < d && d < residentGrain {
		return
	}
	r.pool.mu.Lock()
	defer r.pool.mu.Unlock()
	r.now.Store(n)
	r.settle()
}

// Close gives back what the document keeps. The pool counts nothing of it
// from then on.
func (r *Resident) Close() {
	if r == nil {
		return
	}
	p := r.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	r.count(-r.counted)
	if r.place.documents--; r.place.documents == 0 {
		p.owners = slices.DeleteFunc(p.owners, func(pl *Place) bool { return pl == r.place })
	}
	p.serve()
}

// settle counts what the document keeps now, unless an operation at work
// counts it. The caller holds the pool's mutex.
func (r *Resident) settle() {
	if r.closed || r.covered > 0 {
		return
	}
	n := r.now.Load() - r.counted
	r.count(n)
	if n < 0 {
		r.pool.serve()
	}
}

// count counts n bytes more. The caller holds the pool's mutex.
func (r *Resident) count(n int64) {
	r.counted += n
	r.pool.resident += n
	if r.small {
		r.pool.small += n
	}
	r.pool.hold(n)
}

// HoldOpening waits until the pool of ctx has room for a document whose index
// takes about n bytes to read. Inside other work, which holds its memory
// already, it does not wait. opened ends the hold: with the bytes the
// document keeps it returns what counts them from then on, for as long as
// owner is reachable or until [Resident.Close], and with a nil owner, for a
// document that did not open, nil. It may be called again with a nil owner,
// which does nothing. It fails only when ctx ends first.
func HoldOpening[T any](ctx context.Context, n int64) (opened func(owner *T, bytes int64) *Resident, err error) {
	p := PoolFrom(ctx)
	if p == nil {
		return func(*T, int64) *Resident { return nil }, nil
	}
	outer, inside := ctx.Value(leaseKey{}).(*Lease)
	var l *Lease
	if !inside {
		l = p.lease(ctx, false)
		l.opening, l.small = true, n <= p.size/smallDocumentShare
		if err := l.take(ctx, min(max(n, 1), p.size), nil); err != nil {
			return nil, err
		}
	}
	return func(owner *T, bytes int64) *Resident {
		var r *Resident
		if owner != nil {
			pl := placeOf(ctx)
			r = &Resident{pool: p, place: pl, small: n <= p.size/smallDocumentShare}
			r.now.Store(bytes)
			p.mu.Lock()
			if pl.documents++; pl.documents == 1 {
				p.owners = append(p.owners, pl)
			}
			if l != nil {
				p.add(l, -l.held) // what the document keeps takes its place
			}
			r.settle()
			if inside && outer.document {
				outer.cover(r)
			}
			p.mu.Unlock()
			// The cleanup must not reach owner, which r does not.
			runtime.AddCleanup(owner, (*Resident).Close, r)
		}
		if l != nil {
			l.End() // nothing the second time
		}
		return r
	}, nil
}

// HoldDocuments waits until the pool of ctx has room for an operation that
// takes n bytes with what docs, the documents it reads, keep already, which it
// counts from then on. It returns the context to run the operation under and
// the function that ends the hold. An operation inside another one adds what it
// needs past what the first asked for, and one inside a conversion, whose
// account counts it, nothing. Without a pool HoldDocuments returns at once.
// It fails only when ctx ends first.
func HoldDocuments(ctx context.Context, n int64, docs ...*Resident) (context.Context, func(), error) {
	p := PoolFrom(ctx)
	if p == nil {
		return ctx, func() {}, nil
	}
	if l, ok := ctx.Value(leaseKey{}).(*Lease); ok {
		return ctx, func() {}, l.reserve(ctx, n)
	}
	l := p.lease(ctx, false)
	l.document, l.turn = true, make(chan struct{}, 1)
	l.small = n <= p.size/smallOperationShare
	l.asked = n

	p.mu.Lock()
	var kept int64
	for _, r := range docs {
		if r != nil && !r.closed {
			kept += r.counted
		}
	}
	p.mu.Unlock()
	if n > p.size-p.size/smallShare {
		n = p.size // it runs alone, as a page of that size
	}
	if err := l.take(ctx, max(n-kept, 1), nil); err != nil {
		return ctx, nil, err
	}

	p.mu.Lock()
	for _, r := range docs {
		if r != nil {
			l.cover(r)
		}
	}
	p.mu.Unlock()
	return context.WithValue(ctx, leaseKey{}, l), sync.OnceFunc(func() { l.End() }), nil
}

// HoldMore waits until the operation of ctx may hold n bytes more, which it
// keeps until [GiveBack] or its end. It does nothing when no [HoldDocuments]
// holds memory for ctx, and fails only when ctx ends first.
func HoldMore(ctx context.Context, n int64) error {
	l, ok := ctx.Value(leaseKey{}).(*Lease)
	if !ok || !l.document || n <= 0 {
		return nil
	}
	return l.inTurn(ctx, func() error { return l.grow(ctx, min(n, l.pool.size)) })
}

// grow waits until l may hold n bytes more. Once past what a small operation
// takes, l no longer counts as one, so that it leaves their room to them.
func (l *Lease) grow(ctx context.Context, n int64) error {
	l.pool.mu.Lock()
	l.small = l.small && l.held+n <= l.pool.size/smallOperationShare
	l.pool.mu.Unlock()
	return l.take(ctx, n, nil)
}

// HoldContent waits until the operation of ctx may hold n bytes for the
// operations of one page's content. It keeps them for the contents it parses
// next, since it works on one page after another. Like [HoldMore], it does
// nothing outside an operation and fails only when ctx ends first.
func HoldContent(ctx context.Context, n int64) error {
	return holdMost(ctx, n, func(l *Lease) *atomic.Int64 { return &l.content })
}

// HoldGlyphs is [HoldContent] for the glyphs extracted from one page.
func HoldGlyphs(ctx context.Context, n int64) error {
	return holdMost(ctx, n, func(l *Lease) *atomic.Int64 { return &l.glyphs })
}

// holdMost has the operation of ctx hold n bytes in all of what most counts.
func holdMost(ctx context.Context, n int64, most func(*Lease) *atomic.Int64) error {
	if n < residentGrain {
		return nil
	}
	l, ok := ctx.Value(leaseKey{}).(*Lease)
	if !ok || !l.document || n <= most(l).Load() {
		return nil
	}
	return l.inTurn(ctx, func() error {
		more := min(n, l.pool.size) - most(l).Load()
		if more <= 0 {
			return nil
		}
		if err := l.grow(ctx, more); err != nil {
			return err
		}
		most(l).Add(more)
		return nil
	})
}

// GiveBack gives back n bytes that [HoldMore] took for the operation of ctx.
func GiveBack(ctx context.Context, n int64) {
	if l, ok := ctx.Value(leaseKey{}).(*Lease); ok && l.document && n > 0 {
		l.give(n)
	}
}

// reserve has l, when it is of an operation on documents, hold n bytes in
// all for the operations inside it, which run one after another.
func (l *Lease) reserve(ctx context.Context, n int64) error {
	if !l.document {
		return nil
	}
	return l.inTurn(ctx, func() error {
		more := min(n, l.pool.size) - l.asked
		if more <= 0 {
			return nil
		}
		if err := l.grow(ctx, more); err != nil {
			return err
		}
		l.asked += more
		return nil
	})
}

// inTurn runs ask, which waits for more memory, once no other goroutine of
// the operation does.
func (l *Lease) inTurn(ctx context.Context, ask func() error) error {
	select {
	case l.turn <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-l.turn }()
	return ask()
}

// cover has l count what the document of r parses, until l ends. The caller
// holds the pool's mutex.
func (l *Lease) cover(r *Resident) {
	r.covered++
	l.covers = append(l.covers, r)
}

// uncover ends what [Lease.cover] began. The caller holds the pool's mutex.
func (l *Lease) uncover() {
	covers := l.covers
	l.covers = nil
	for _, r := range covers {
		r.covered--
		r.settle()
	}
}

// mayStartAlone reports whether l may start while no lease holds memory. It
// may, unless open documents leave it no room: their callers then go first,
// the one that opened the first of them before the others, since each gives
// its documents back once it is done.
func (p *Pool) mayStartAlone(l *Lease) bool {
	room := p.size
	if l.opening {
		room = p.openRoom(l)
	}
	if p.resident == 0 || p.held+l.need <= room || l.place == p.owners[0] {
		return true
	}
	if rest := idleTime - time.Since(p.ended); rest > 0 {
		if !p.timed {
			p.timed = true
			time.AfterFunc(rest, func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.timed = false
				p.serve()
			})
		}
		return false
	}
	return true
}

// openRoom returns what the open documents may take together for l to open one
// more.
func (p *Pool) openRoom(l *Lease) int64 {
	room := p.size / openShare
	if l.place.documents == 0 {
		room /= 2
	}
	return room
}

// mayOpen reports whether l, for a document to open, may start beside the
// large rasters and operations at work, which hold large.
func (p *Pool) mayOpen(l *Lease, q *queue, large int64) bool {
	open, small := p.resident, p.small
	for _, h := range p.holders {
		if h.opening {
			open += h.held
			if h.small {
				small += h.held
			}
		}
	}
	switch {
	case l.small && small+l.need <= p.size/smallShare && max(large, q.large) < p.size:
		return true
	case (l.place.documents > 0 || !q.opening) && q.large == 0 && p.held+l.need <= p.size && open+l.need <= p.openRoom(l):
		return true
	}
	q.opening = q.opening || l.place.documents == 0
	return false
}
