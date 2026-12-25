package limits

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotenberg/litho/pkg/models"
)

// Pool is the memory the conversions and the PDF operations of a process
// share. It decides when work runs and never what it writes: the limits of
// each document do that ([models.Limits]).
//
// Work takes a [Lease]. A conversion's lease grows with its account
// ([Budget.Charge]); a decoded picture or a drawn page takes its bytes at
// once ([HoldImage], [HoldPage]); an operation on PDF documents takes what
// their objects need before it starts ([HoldDocuments]), and more as it goes
// ([HoldMore], [HoldContent], [HoldGlyphs]). Leases are ordered by the arrival
// of the work, and of the request it is for ([Place]), and four rules hold:
//
//   - A lease starts only when what it needs fits beside what is held, or
//     when no other lease holds memory.
//   - A lease that holds memory grows when that fits. Otherwise it waits,
//     unless it is the oldest that holds memory.
//   - When the oldest does not fit, newer conversions are stopped, and it
//     waits only until they have given back and what cannot be stopped has
//     ended or waits. They start again from their source once it has ended,
//     keeping their place in the order. One lease at a time passes the pool,
//     and keeps the right to until it ends.
//   - A conversion that alone passes the pool by an eighth is refused, the
//     only thing the pool refuses.
//
// A lease that waits for something outside the process ([Outside]), or that
// writes its file ([Lease.Commit]), asks for nothing meanwhile. The oldest of
// the others then stops newer conversions in its place, but does not pass
// the pool: it waits for the older one.
//
// No wait deadlocks. Some lease always has passed the pool, or is the oldest
// that holds memory. It waits only for leases that do not wait themselves,
// or whose wait ended as they were stopped, so it runs to its end, and then
// the next one is the oldest. Leases that hold nothing wait for the others
// to end. This asks of the code that holds a lease that it never waits for
// another lease: a goroutine holds one lease at a time, and no lock two
// documents share is held as it asks for more. The pages and pictures of an
// operation on documents are the exception: several goroutines may work on
// them at once, each under a lease of its own that names the operation's
// ([Lease.parent]). They take the operation's turn, and it counts as waiting
// while one of them does.
//
// # What it counts
//
// An open document counts for what it keeps, its index and the objects
// parsed so far ([Resident]), but as no lease: nothing waits for it, so one
// nobody closes blocks nothing. Opening one waits instead ([HoldOpening]),
// since a request holds the documents it opened while it opens the next.
// Open documents take at most half the pool while others work, and where they
// leave no room, the request that opened the first of them goes on alone, past
// the pool if it must, until it has given them back.
//
// The fonts several conversions draw with are counted once, though each
// conversion's own account is charged for all of them ([Budget.ChargeOnce]):
// the fonts of a script such as Han outweigh the rest of a small document,
// and counting them once a conversion would leave most of the pool unused.
// They stay counted until the last conversion that draws with them ends. A
// conversion is still refused for its whole account, so what else runs
// does not decide it.
//
// Memory kept only for later work, a cache, is not counted: it gives way
// whenever what is held leaves it no room, before anything waits, is stopped
// or is refused.
type Pool struct {
	size        int64
	slots       int
	trimCaches  TrimFunc
	mu          sync.Mutex
	held        int64           // the bytes of every lease, of shared and of resident
	shared      map[any]*shared // by the key of [Budget.ChargeOnce]
	sharedBytes int64           // the part of held in shared
	conversions int             // those that hold memory
	seq         uint64
	holders     []*Lease               // the leases that started, oldest first
	waiting     []*Lease               // the leases that wait, oldest first
	passer      *Lease                 // the lease that passed the pool, until it ends
	stats       models.MemoryPoolStats // but Held, which held is
	peak        int64                  // the most held was

	resident int64     // the part of held open documents keep
	small    int64     // the part of resident of small ones
	owners   []*Place  // the places with open documents, the first to open one first
	ended    time.Time // when a lease last ended
	timed    bool      // a timer is to look at the waiting leases again
}

// shared is memory several conversions hold together.
type shared struct {
	bytes int64
	users int
}

// TrimFunc drops what the caches of the process keep past room bytes, not
// counting what a key used reports names, which a [Pool] counts already.
type TrimFunc func(room int64, used func(key any) bool)

const (
	// limitShare is the part of the Go memory limit, in eighths, a pool sized
	// from it holds. The rest is for what no account counts: buffers, and
	// what the collector has yet to free.
	limitShare = 7

	// smallShare is the part of the pool, one in so many, a raster takes at
	// most to count as small. Small ones may together hold as much while
	// larger work fills the pool, so that a thumbnail does not wait for a
	// poster.
	smallShare = 8

	// startPercent is the share of the pool that is free when a conversion
	// starts, in percent. Its size is unknown until it has run: less has
	// conversions started only to be stopped, more leaves the pool unused.
	startPercent = 40

	// poolGrain is the least a conversion asks for at once, so that most
	// charges take no lock. It gives back past four times as much.
	poolGrain = 1 << 20

	// restartCost stands for what stopping a conversion costs beside the
	// work it did, so that one that just started is not always the cheapest
	// to stop.
	restartCost = 50 * time.Millisecond

	// parkTime is how long the memory of a page waits for the next page of
	// its document ([Lease.park]): longer than a caller that draws pages in
	// a loop takes between two, and too short to hold up the others.
	parkTime = 20 * time.Millisecond
)

// errStopped is why a conversion the pool stopped ended.
var errStopped = errors.New("stopped to make room, to start again")

// NewPool returns a pool of size bytes that runs slots conversions at once.
// A size of zero or less is seven eighths of the Go memory limit, and no
// bound when there is none. A slots of zero or less is one a CPU, at least
// two, so that a long conversion does not hold up the others on one CPU.
// trim, which may be nil, is called with the pool locked.
func NewPool(size int64, slots int, trim TrimFunc) *Pool {
	// A sum of a few sizes does not overflow below this.
	const unbounded = math.MaxInt64 / 4
	if size <= 0 {
		size = debug.SetMemoryLimit(-1) / 8 * limitShare
	}
	if slots <= 0 {
		slots = max(runtime.GOMAXPROCS(0), 2)
	}
	return &Pool{size: min(size, unbounded), slots: slots, trimCaches: trim, shared: make(map[any]*shared)}
}

type (
	poolKey  struct{}
	leaseKey struct{}
	placeKey struct{}
)

// ContextWithPool returns a copy of ctx whose work shares p and takes its turn
// there at a new [Place].
func ContextWithPool(ctx context.Context, p *Pool) context.Context {
	return context.WithValue(context.WithValue(ctx, poolKey{}, p), placeKey{}, new(Place))
}

// PoolFrom returns the pool of ctx, nil when it has none.
func PoolFrom(ctx context.Context) *Pool {
	p, _ := ctx.Value(poolKey{}).(*Pool) // a type assertion, nil when absent
	return p
}

// Stats returns what p did and holds.
func (p *Pool) Stats() models.MemoryPoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.stats
	s.Held = p.held
	return s
}

// Peak returns the most bytes p held at once.
func (p *Pool) Peak() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.peak
}

// Place is the turn of a request among those that share a pool. A request
// that has waited may work for as long as it waited before it queues as new
// work again: its operations and its pages then do not each queue behind all
// the others, and however many it has, it lets the others go in between.
// The zero value is the place of a request that has not waited. It is safe
// for concurrent use.
type Place struct {
	// parked is a lease the request's next page takes over, guarded by the
	// mutex of its pool.
	parked *Lease
	// documents is how many documents of the place are open, guarded by the
	// mutex of their pool.
	documents int

	mu               sync.Mutex
	waiting, holding int // its leases
	since            time.Time
	credit           time.Duration // waited, less what it has worked since
}

// rank returns what orders new work of pl, the earliest first.
func (pl *Place) rank() time.Time {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.settle()
	return pl.since.Add(-pl.credit)
}

// count records that waiting more leases of pl wait and holding more hold
// memory.
func (pl *Place) count(waiting, holding int) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.settle()
	pl.waiting += waiting
	pl.holding += holding
}

// settle brings credit up to now. The caller holds pl.mu.
func (pl *Place) settle() {
	now := time.Now()
	switch d := now.Sub(pl.since); {
	case pl.holding > 0:
		pl.credit = max(pl.credit-d, 0)
	case pl.waiting > 0:
		pl.credit += d
	}
	pl.since = now
}

// Lease is what one conversion, one operation on documents, or one page or
// picture and what is drawn inside it, holds of a [Pool]. One goroutine at a
// time uses it, but for that of an operation, whose goroutines ask for more
// in turn.
type Lease struct {
	pool       *Pool
	place      *Place
	rank       time.Time
	seq        uint64 // orders leases of one rank
	conversion bool
	opening    bool   // reads the index of a document
	document   bool   // an operation on documents
	parent     *Lease // the operation a page or a picture is part of
	spare      int64  // the part of held no picture inside the page uses yet

	// turn is held by the goroutine of an operation on documents that asks for
	// more memory, and guards asked, what the operation asked for in all but
	// for [HoldMore], [HoldContent] and [HoldGlyphs], and the changes of
	// content and glyphs, what it asked the last two for.
	turn            chan struct{}
	asked           int64
	content, glyphs atomic.Int64

	// The fields below are guarded by pool.mu.

	small     bool  // a raster, an operation or a document that counts as small
	held      int64 // of its own, beside keys
	keys      []any // what it shares, sharing bytes together
	sharing   int64
	peak      int64 // the most it held and shared at once
	started   bool
	began     time.Time
	outside   bool   // waits for something outside the process
	committed bool   // writes its file
	stop      func() // stops the conversion; nil when it cannot start again
	stopped   bool
	after     *Lease // what it was stopped for, which it waits for
	covers    []*Resident

	// What it waits for: need bytes, those of key when it is not nil.
	need  int64
	key   any
	ready chan struct{}
}

// lease returns a lease that holds nothing, at the place of ctx.
func (p *Pool) lease(ctx context.Context, conversion bool) *Lease {
	pl := placeOf(ctx)
	l := &Lease{pool: p, place: pl, rank: pl.rank(), conversion: conversion}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seq++
	l.seq = p.seq
	return l
}

// placeOf returns the place of ctx, a new one when it has none.
func placeOf(ctx context.Context) *Place {
	if pl, ok := ctx.Value(placeKey{}).(*Place); ok {
		return pl
	}
	return &Place{}
}

// Conversion returns the lease of a conversion run under ctx.
func (p *Pool) Conversion(ctx context.Context) *Lease { return p.lease(ctx, true) }

// compareAge orders leases, the oldest first.
func compareAge(a, b *Lease) int {
	return cmp.Or(a.rank.Compare(b.rank), cmp.Compare(a.seq, b.seq))
}

// insertByAge inserts l into leases, which are ordered.
func insertByAge(leases []*Lease, l *Lease) []*Lease {
	at, _ := slices.BinarySearchFunc(leases, l, compareAge)
	return slices.Insert(leases, at, l)
}

// start waits until the conversion may run. stop stops it; nil for one that
// cannot start again. After [Lease.End] it may be called again: the lease
// then waits until twice what it held at most before fits, so that one
// conversion is stopped a few times at most.
func (l *Lease) start(ctx context.Context, stop func()) error {
	l.pool.mu.Lock()
	l.stop, l.stopped = stop, false
	need := min(2*l.peak, l.pool.size)
	l.pool.mu.Unlock()
	return l.take(ctx, need, nil)
}

// Commit makes the conversion one that is never stopped, as it writes its
// file. It fails when it was stopped already.
func (l *Lease) Commit() error {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if l.stopped {
		return errStopped
	}
	if !l.committed {
		l.stop, l.committed = nil, true
		p.serve()
	}
	return nil
}

// park ends l, a page or a picture, but for a moment keeps what it holds
// when others wait and its request may still go before them.
func (l *Lease) park() {
	p, pl := l.pool, l.place
	p.mu.Lock()
	defer p.mu.Unlock()
	if pl.parked != nil || len(p.waiting) == 0 || !time.Now().After(pl.rank()) {
		l.end()
		return
	}
	pl.parked = l
	time.AfterFunc(parkTime, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if pl.parked == l {
			pl.parked = nil
			l.end()
		}
	})
}

// unpark gives n bytes to the next page of the request of ctx from what
// the last one left, and returns its lease, nil when that is not enough.
func (p *Pool) unpark(ctx context.Context, n int64) *Lease {
	pl, ok := ctx.Value(placeKey{}).(*Place)
	if !ok {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	last := pl.parked
	if last == nil || last.pool != p {
		return nil
	}
	pl.parked = nil
	if last.held < n {
		last.end()
		return nil
	}
	p.add(last, n-last.held)
	p.serve()
	return last
}

// End gives back all l holds and reports whether the pool stopped it.
func (l *Lease) End() (stopped bool) {
	l.pool.mu.Lock()
	defer l.pool.mu.Unlock()
	return l.end()
}

// end is [Lease.End] for a caller that holds the pool's mutex.
func (l *Lease) end() (stopped bool) {
	p := l.pool
	if !l.started {
		return l.stopped
	}
	l.started = false
	if p.passer == l {
		p.passer = nil
	}
	p.holders = slices.DeleteFunc(p.holders, func(o *Lease) bool { return o == l })
	if l.conversion {
		p.conversions--
	}
	for _, k := range l.keys {
		s := p.shared[k]
		if s.users--; s.users == 0 {
			delete(p.shared, k)
			p.held -= s.bytes
			p.sharedBytes -= s.bytes
		}
	}
	l.keys, l.sharing = nil, 0
	p.add(l, -l.held)
	l.uncover()
	p.ended = time.Now()
	l.place.count(0, -1)
	p.serve()
	return l.stopped
}

// Outside tells the pool of ctx that the work under ctx waits for something
// outside the process, a server or the caller, until it calls the function
// returned. What it holds stays held.
func Outside(ctx context.Context) (back func()) {
	l, ok := ctx.Value(leaseKey{}).(*Lease)
	if !ok {
		return func() {}
	}
	set := func(outside bool) {
		l.pool.mu.Lock()
		defer l.pool.mu.Unlock()
		l.outside = outside
		l.pool.serve()
	}
	set(true)
	return func() { set(false) }
}

// take waits until l may hold n bytes more, those key names when it is not
// nil. It fails when ctx ends first or the pool stops l, and for a conversion
// past the pool by itself.
func (l *Lease) take(ctx context.Context, n int64, key any) error {
	p := l.pool
	p.mu.Lock()
	switch {
	case l.stopped:
		p.mu.Unlock()
		return errStopped
	case l.conversion && l.started && l.held+l.sharing+n > p.size+p.size/8:
		p.stats.Refusals++
		p.mu.Unlock()
		return fmt.Errorf("%w: %d bytes, past the memory conversions share", ErrMemoryBudget, l.held+l.sharing+n)
	}
	l.need, l.key = n, key
	if !l.started {
		l.place.count(1, 0)
	}
	if l.started && p.held+p.missing(l) <= p.size {
		p.grant(l)
		p.mu.Unlock()
		return nil
	}
	l.ready = make(chan struct{})
	p.waiting = insertByAge(p.waiting, l)
	p.serve()
	p.mu.Unlock()
	select {
	case <-l.ready:
		return nil
	default:
	}
	began := time.Now()
	select {
	case <-l.ready:
	case <-ctx.Done():
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.Waits++
	p.stats.Waited += time.Since(began)
	select {
	case <-l.ready:
		return nil // granted as ctx ended: the work sees that by itself
	default:
	}
	p.waiting = slices.DeleteFunc(p.waiting, func(o *Lease) bool { return o == l })
	if !l.started {
		l.place.count(-1, 0)
	}
	p.serve()
	if l.stopped {
		return errStopped
	}
	return ctx.Err()
}

// give takes n bytes back.
func (l *Lease) give(n int64) {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	p.add(l, -n)
	p.serve()
}

// The caller of the methods below holds p.mu.

// missing returns the bytes l waits for that nobody holds yet.
func (p *Pool) missing(l *Lease) int64 {
	if l.key != nil && p.shared[l.key] != nil {
		return 0
	}
	return l.need
}

// add counts n bytes more for l.
func (p *Pool) add(l *Lease, n int64) {
	l.held += n
	l.small = l.small && l.held <= p.size/smallShare
	p.count(l, n)
}

// share counts n bytes l holds together with the other users of key.
func (p *Pool) share(l *Lease, key any, n int64) {
	s := p.shared[key]
	if s == nil {
		s = &shared{bytes: n}
		p.shared[key] = s
		p.sharedBytes += n
	} else {
		n = 0
	}
	s.users++
	l.keys, l.sharing = append(l.keys, key), l.sharing+s.bytes
	p.count(l, n)
}

// count records n bytes more held, some of them l's.
func (p *Pool) count(l *Lease, n int64) {
	l.peak = max(l.peak, l.held+l.sharing)
	p.hold(n)
}

// hold records n bytes more held, and has the caches give way.
func (p *Pool) hold(n int64) {
	p.held += n
	p.peak = max(p.peak, p.held)
	if n > 0 && p.trimCaches != nil {
		p.trimCaches(max(p.size-p.held, 0), func(key any) bool { return p.shared[key] != nil })
	}
}

// grant gives l what it waits for.
func (p *Pool) grant(l *Lease) {
	if !l.started {
		l.started, l.began = true, time.Now()
		l.place.count(-1, 1)
		p.holders = insertByAge(p.holders, l)
		if l.conversion {
			p.conversions++
			return // it takes what it needed as it grows
		}
	}
	if l.key != nil {
		p.share(l, l.key, l.need)
	} else {
		p.add(l, l.need)
	}
}

// serve lets the waiting leases that may go on do so, oldest first.
func (p *Pool) serve() {
	var q queue
	kept := p.waiting[:0]
	for _, l := range p.waiting {
		if q.oldest = len(kept) == 0; !p.may(l, &q) {
			kept = append(kept, l)
			continue
		}
		p.grant(l)
		close(l.ready)
	}
	clear(p.waiting[len(kept):])
	p.waiting = kept
}

// queue is what the leases older than the one [Pool.may] looks at wait for.
type queue struct {
	oldest      bool  // nothing older waits
	small       bool  // a small raster or operation waits
	large       int64 // the bytes of the first large one
	opening     bool  // work with no document open waits to open one
	conversions int
	first       bool // a conversion older than all that is held waits
}

// may reports whether l may go on.
//
// Conversions and large rasters each leave the other half the pool: past it,
// a large raster starts only alone or beside no conversion, and conversions
// start only in what the large rasters at work, or the next one, leave.
func (p *Pool) may(l *Lease, q *queue) bool {
	need := p.missing(l)
	fits := p.held+need <= p.size
	switch {
	case len(p.holders) == 0:
		return p.mayStartAlone(l)
	case fits && (l.started || l.parent != nil):
		return true
	}
	converting := p.sharedBytes
	var large, small int64
	for _, h := range p.holders {
		switch {
		case h.opening:
		case h.conversion:
			converting += h.held
		case h.small:
			small += h.held
		default:
			large += h.held
		}
	}
	lane := small+need <= p.size/smallShare
	switch {
	case l.started || l.parent != nil:
		if l.small && lane || p.mayPass(l, need) {
			return true
		}
		if !l.conversion {
			// Nothing large starts in the room it waits for.
			q.large = max(q.large, need)
		}
		return false
	case l.opening:
		return p.mayOpen(l, q, large)
	case l.conversion:
		return p.mayConvert(l, q, converting, large)
	case l.small:
		// Not beside a raster that asks for the whole pool, to be alone.
		ok := !q.small && (lane && max(large, q.large) < p.size || fits && q.large == 0)
		q.small = q.small || !ok
		return ok
	}
	if q.large > 0 {
		return false
	}
	if fits && !q.first && (large == 0 || large+need <= p.size/2 || p.conversions+q.conversions == 0) {
		return true
	}
	q.large = need
	return false
}

// mayConvert reports whether l, a conversion, may start beside others that
// hold converting bytes and large rasters that hold large.
func (p *Pool) mayConvert(l *Lease, q *queue, converting, large int64) bool {
	q.conversions++
	if p.conversions >= p.slots || q.first || l.after != nil && l.after.started {
		return false
	}
	room := p.size - p.resident - large
	if q.large > 0 {
		room = p.size - p.resident - max(large, q.large) - p.size/smallShare
	}
	if p.held+l.need <= p.size && converting+max(l.need, room/100*startPercent) <= room {
		return true
	}
	// Nothing large that is newer starts before the oldest of all.
	q.first = q.oldest && compareAge(l, p.holders[0]) < 0
	return false
}

// mayPass reports whether l, which holds memory, may hold need bytes more
// though they do not fit, after stopping the conversions that let them.
func (p *Pool) mayPass(l *Lease, need int64) bool {
	// A page or a picture has the turn of the operation it is part of, and an
	// operation that of the others on its documents, which may wait for it.
	own := func(h *Lease) bool { return h != nil && (h == l || h == l.parent || h.reads(l)) }
	if p.passer != nil && !own(p.passer) && !l.committed {
		return false // one at a time
	}
	// The oldest that may ask for memory.
	at := slices.IndexFunc(p.holders, func(h *Lease) bool { return own(h) || !h.outside && !h.committed })
	last := own(p.passer) || l.committed
	if !own(p.holders[at]) && !last {
		return false
	}
	behind := !own(p.holders[0]) && !last // an older one that asks for nothing
	if behind {
		// Stopping others is for nothing when it still does not fit.
		over := p.held + need - p.leaving() - p.size
		for _, h := range p.holders[at+1:] {
			if h.stop != nil && !h.stopped {
				over -= p.frees(h)
			}
		}
		if over > 0 {
			return false
		}
	}
	for p.held+need-p.leaving() > p.size {
		v := p.victim(p.holders[at+1:])
		if v == nil {
			break
		}
		v.stopped, v.after = true, l
		p.stats.Restarts++
		v.stop()
	}
	if p.leaving() > 0 || behind {
		return false // until they have given back, or the older one ends
	}
	// Nothing is left to stop. The rasters and operations at work, and the
	// conversions that cannot start again, end by themselves or come to wait.
	for _, h := range p.holders {
		idle := (h.conversion || h.document) && (h.outside || h.committed)
		if !own(h) && !idle && !p.waits(h) {
			return false
		}
	}
	if !l.committed && p.passer == nil {
		p.passer = l
	}
	return true
}

// reads reports whether l and o are operations that read a document in common.
func (l *Lease) reads(o *Lease) bool {
	return slices.ContainsFunc(l.covers, func(r *Resident) bool { return slices.Contains(o.covers, r) })
}

// waits reports whether l waits for memory, or a page or picture that is part
// of it does.
func (p *Pool) waits(l *Lease) bool {
	return slices.ContainsFunc(p.waiting, func(w *Lease) bool { return w == l || w.parent == l })
}

// victim returns the conversion among holders to stop, nil for none: the one
// that frees the most bytes for each second of work lost.
func (p *Pool) victim(holders []*Lease) *Lease {
	var best *Lease
	var most float64
	for _, v := range slices.Backward(holders) {
		if v.stop == nil || v.stopped || v == p.passer {
			continue
		}
		if rate := float64(p.frees(v)) / (time.Since(v.began) + restartCost).Seconds(); rate > most {
			best, most = v, rate
		}
	}
	return best
}

// frees returns the bytes l gives back when it ends.
func (p *Pool) frees(l *Lease) int64 {
	n := l.held
	for _, k := range l.keys {
		if s := p.shared[k]; s.users == 1 {
			n += s.bytes
		}
	}
	return n
}

// leaving returns the bytes the conversions that were stopped have yet to
// give back.
func (p *Pool) leaving() int64 {
	var n int64
	for _, h := range p.holders {
		if h.stopped {
			n += p.frees(h)
		}
	}
	return n
}
