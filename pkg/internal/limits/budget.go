package limits

import (
	"context"
	"fmt"
	"image/color"
	"io"
	"sync"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/models"
)

// Budget is the memory one conversion may hold, as litho accounts it: each
// site that takes memory a document asks for charges what it takes before
// it takes it, and the site that gives it back releases it. A charge past
// the limit is refused with an error wrapping [ErrMemoryBudget] that names
// what was being held, and the refusal sticks: every later charge fails
// too, and the context [WithBudget] returned is cancelled with the same
// error, so every checkpoint of the conversion stops at its next
// ctx.Err().
//
// The account is an estimate, not a measure of the heap: each site charges
// a cost per unit it documents (a byte of source, a decoded pixel, a box
// and its computed style), and the garbage collector holds memory a while
// after it is released. The heap a conversion adds peaks at about twice
// the limit, a refused conversion included, and to about three times it,
// beside the source as it is read, which holds up to three times its size
// while its buffer grows. TestConvert_RefusedPeakWithinTwiceTheBudget in
// pkg/pdf holds twice on the documents it measures.
//
// A Budget is safe for the goroutines of one conversion. The nil *Budget
// is unlimited: its charges always succeed, so code that runs without a
// budget never fails a charge.
type Budget struct {
	limits models.Limits
	limit  int64
	held   atomic.Int64
	peak   atomic.Int64
	// effectPixels counts the pixels of the surfaces the conversion's
	// effects painted ([Budget.TakeEffectPixels]).
	effectPixels atomic.Int64
	// outLimit is l.MaxConvertOutputBytes; made counts the output bytes
	// [Budget.ChargeOutput] accounted.
	outLimit int64
	made     atomic.Int64

	mu     sync.Mutex
	err    error
	cancel context.CancelCauseFunc

	// tags is the part of held [Budget.ChargeTags] accounted; noTags is set
	// once it was given back, and tagsRefused when a charge past the limit
	// took it.
	tags                int64
	noTags, tagsRefused bool

	// once holds the keys [Budget.ChargeOnce] charged.
	once map[any]struct{}

	// trace, nil unless [Budget.Trace] turned it on, follows the account
	// by what it holds.
	trace *Trace

	// strict, set by [Budget.SetStrict] before the conversion starts,
	// fails a document past a limit instead of lowering what it writes.
	strict bool

	// lease, nil outside a [Pool], is what the conversion holds of it, set
	// by [Budget.Lease] before the conversion starts: leased bytes for what
	// is held, and shared for what [Budget.ChargeOnce] charged. A budget
	// with a lease is charged by one goroutine at a time.
	lease          *Lease
	leased, shared int64
	// ctx is the conversion's, which ends a wait for the pool.
	ctx context.Context //nolint:containedctx // set for the one conversion the budget serves: Charge has none to take
}

// budgetKey addresses the Budget [WithBudget] installs on a context.
type budgetKey struct{}

// WithBudget returns a context that carries a new Budget of
// l.MaxConvertMemoryBytes bytes (its default when zero) and the budgets l
// sets, which [Budget.Limits] returns to the code the conversion runs; the
// Budget; and the function that releases the context's resources, which
// the caller defers. The context is cancelled, with the refusal as its
// cause, when a charge passes the limit.
func WithBudget(ctx context.Context, l models.Limits) (context.Context, *Budget, func()) {
	l = WithDefaults(l)
	ctx, cancel := context.WithCancelCause(ctx)
	b := &Budget{limits: l, limit: l.MaxConvertMemoryBytes, outLimit: l.MaxConvertOutputBytes, cancel: cancel}
	ctx = context.WithValue(ctx, budgetKey{}, b)
	return ctx, b, func() { cancel(nil) }
}

// Lease makes what b holds count in the pool of l too, a new lease or one
// that ended, and returns once the pool lets the conversion start, with the
// context to convert under. again is whether the source can be read again,
// without which the pool never stops the conversion. It fails when ctx ends
// first. A charge may then wait for the pool, and fails for a conversion the
// pool stopped, or refuses because it does not hold it alone; both stick as
// a refusal does.
func (b *Budget) Lease(ctx context.Context, l *Lease, again bool) (context.Context, error) {
	var stop func()
	if again {
		stop = func() { _ = b.refuse(errStopped) } // the conversion returns it
	}
	b.lease, b.ctx = l, ctx
	if err := l.start(ctx, stop); err != nil {
		return nil, b.refuse(err)
	}
	return context.WithValue(ctx, leaseKey{}, l), nil
}

// settle makes the lease of b follow held, what b holds after a charge of n
// bytes, shared under key when it is not nil, or a release.
func (b *Budget) settle(held, n int64, key any) error {
	if b.lease == nil {
		return nil
	}
	if key != nil {
		if err := b.lease.take(b.ctx, n, key); err != nil {
			return err
		}
		b.shared += n
		return nil
	}
	switch own := held - b.shared; {
	case own > b.leased:
		more := max(own-b.leased, poolGrain)
		if err := b.lease.take(b.ctx, more, nil); err != nil {
			return err
		}
		b.leased += more
	case b.leased-own > 4*poolGrain:
		less := b.leased - own - poolGrain
		b.leased -= less
		b.lease.give(less)
	}
	return nil
}

// BudgetFrom returns the Budget ctx carries, nil when it carries none.
func BudgetFrom(ctx context.Context) *Budget {
	b, _ := ctx.Value(budgetKey{}).(*Budget) // a type assertion, nil when absent
	return b
}

// Limits returns the budgets of the conversion b accounts, every field
// filled in, or the defaults for a nil b.
func (b *Budget) Limits() models.Limits {
	if b == nil {
		return Default()
	}
	return b.limits
}

// SetStrict makes the conversion fail past a limit instead of lowering
// what it writes. A document whose structure tree passes its cap or the
// limit is refused, not written without tags. A picture past a limit fails instead
// of being read reduced: [Budget.CheckPicture] refuses a picture past
// [models.Limits.MaxImagePixels] for the whole conversion, and
// [Budget.PictureDecodeFits] lets every picture be decoded whole, so the
// account refuses one the budget cannot hold. The caller calls it once,
// before the conversion's goroutines start. A nil b is left as it is.
func (b *Budget) SetStrict() {
	if b != nil {
		b.strict = true
	}
}

// Strict reports whether [Budget.SetStrict] was called on b.
func (b *Budget) Strict() bool {
	return b != nil && b.strict
}

// CheckPicture checks a picture of w by h pixels against
// [models.Limits.MaxImagePixels], failing with an error wrapping
// [ErrPictureTooLarge] past it or for a side that is not positive. A
// picture written as it is (a JPEG) is checked and costs nothing more; a
// decoded one is charged by [Budget.ChargePicture].
//
// Under [Budget.SetStrict] the error past the cap wraps [ErrPictureLimit]
// too, which stops the conversion ([Stops]), and the refusal sticks as a
// refused charge does: a site that leaves the picture out still fails the
// conversion.
func (b *Budget) CheckPicture(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: a %d by %d picture", ErrPictureTooLarge, w, h)
	}
	if capPx := b.Limits().MaxImagePixels; int64(w)*int64(h) > capPx {
		if b.Strict() {
			return b.refuse(fmt.Errorf("%w: %w: a %d by %d picture, past the limit of %d pixels", ErrPictureLimit, ErrPictureTooLarge, w, h, capPx))
		}
		return fmt.Errorf("%w: a %d by %d picture, past %d pixels", ErrPictureTooLarge, w, h, capPx)
	}
	return nil
}

// ReducedPicturePixels returns the most pixels a picture read reduced
// keeps: [models.Limits.MaxImagePixels], and no more than half of
// [models.Limits.MaxConvertMemoryBytes] at [DecodedPixelCost] a pixel, so
// that the reduced picture leaves the conversion room for the rest of the
// document. A function of b's limits alone, never of what b holds.
func (b *Budget) ReducedPicturePixels() int64 {
	l := b.Limits()
	return max(min(l.MaxImagePixels, l.MaxConvertMemoryBytes/2/DecodedPixelCost), 1)
}

// PictureDecodeFits reports whether a picture whose decode charges cost
// bytes, its pixels and what its decoder holds beside them, fits
// [models.Limits.MaxConvertMemoryBytes] by itself. One that does not would
// fail the conversion whatever else it holds, so a converter reads it
// reduced instead; one that fits is decoded whole, as the budget may hold
// it. A function of b's limits alone, never of what b holds, so the same
// file gives the same bytes whatever is decoded beside it. Under
// [Budget.SetStrict] it reports true: every picture is decoded whole,
// and the account refuses one it cannot hold.
func (b *Budget) PictureDecodeFits(cost int64) bool {
	if b.Strict() {
		return true
	}
	return cost >= 0 && cost <= b.Limits().MaxConvertMemoryBytes
}

// ChargePicture checks a picture of w by h pixels of colour model m, the model
// its header names, against [models.Limits.MaxImagePixels], failing with an
// error wrapping [ErrPictureTooLarge] past it or for a side that is not
// positive, and charges its decoded pixels ([PixelCost] each) before it is
// decoded. It returns what it charged, for the caller to release once the
// decoded picture is dropped.
func (b *Budget) ChargePicture(w, h int, m color.Model) (int64, error) {
	if err := b.CheckPicture(w, h); err != nil {
		return 0, err
	}
	px := int64(w) * int64(h)
	cost := PixelCost(m)
	if err := b.ChargeUnits(px, cost, "decoded pictures"); err != nil {
		return 0, err
	}
	if b == nil {
		return 0, nil
	}
	return px * cost, nil
}

// Charge accounts n more bytes held for what, a short name of the memory
// ("decoded pictures", "boxes"), and fails with an error wrapping
// [ErrMemoryBudget] when the account would pass the limit or an earlier
// charge already failed. A refused charge is not accounted. A charge of
// zero or less bytes accounts nothing and fails only after a refusal.
//
// A charge that would pass the limit first takes what [Budget.ChargeTags]
// accounted, and is refused only when it does not fit without it.
func (b *Budget) Charge(n int64, what string) error {
	return b.charge(n, what, nil)
}

// charge is [Budget.Charge] for memory other conversions share under key,
// when it is not nil.
func (b *Budget) charge(n int64, what string, key any) error {
	if b == nil {
		return nil
	}
	if err := b.Err(); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	held := b.held.Add(n)
	if (held > b.limit || held < 0) && b.refuseTags() {
		held = b.held.Load()
	}
	if held > b.limit || held < 0 {
		b.held.Add(-n)
		return b.refuse(fmt.Errorf("%w: holding %d more bytes of %s would pass the limit of %d bytes", ErrMemoryBudget, n, what, b.limit))
	}
	if err := b.settle(held, n, key); err != nil {
		b.held.Add(-n)
		return b.refuse(err)
	}
	if b.trace != nil {
		b.trace.add(what, n, held)
	}
	for {
		p := b.peak.Load()
		if held <= p || b.peak.CompareAndSwap(p, held) {
			return nil
		}
	}
}

// ChargeUnits charges count units of cost bytes each, what naming them,
// saturating the product instead of overflowing.
func (b *Budget) ChargeUnits(count, cost int64, what string) error {
	if b == nil || count <= 0 || cost <= 0 {
		return b.Charge(0, what)
	}
	if count > b.limit/cost {
		return b.Charge(b.limit+1, what)
	}
	return b.Charge(count*cost, what)
}

// ChargeOnce is [Budget.Charge] for memory the conversion shares: n bytes
// are charged the first time it is called with key, and nothing after. The
// budget keeps key reachable as long as it is itself, so a key that points
// at the memory it is charged for is held as long as the account says.
//
// Several conversions may share the memory of one key: each is charged for
// all of it, whether another holds it or a cache does. What a conversion is
// refused then depends on its document and its limits alone, and the
// accounts of the conversions running together never sum to less than what
// they hold.
func (b *Budget) ChargeOnce(key any, n int64, what string) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	_, charged := b.once[key]
	if !charged {
		if b.once == nil {
			b.once = make(map[any]struct{})
		}
		b.once[key] = struct{}{}
	}
	b.mu.Unlock()
	if charged {
		return b.Err()
	}
	return b.charge(n, what, key)
}

// ChargeTags charges count structure elements of cost bytes each, the part
// of a document a conversion gives up before it is refused: when this
// charge or a later one, of anything, would pass the limit, the budget
// takes back all that ChargeTags accounted and [Budget.TagsRefused] reports
// true from then on, for the conversion to go on without tags. From then
// on, and after [Budget.ReleaseTags], it accounts nothing. It fails when an
// earlier charge failed and, under [Budget.SetStrict], as
// [Budget.ChargeUnits] does. What decides is the order of the charges
// alone, so one goroutine makes every charge of a conversion that calls it.
func (b *Budget) ChargeTags(count, cost int64) error {
	if b == nil || count <= 0 || cost <= 0 {
		return b.Charge(0, tagsName)
	}
	n := b.limit + 1
	if count <= b.limit/cost {
		n = count * cost
	}
	b.mu.Lock()
	if b.noTags {
		n = 0
	}
	b.tags += n
	b.mu.Unlock()
	return b.Charge(n, tagsName)
}

// tagsName is what a refusal and a [Trace] call the bytes of
// [Budget.ChargeTags].
const tagsName = "structure elements"

// ReleaseTags gives back what [Budget.ChargeTags] accounted, for a
// document that goes on without tags.
func (b *Budget) ReleaseTags() {
	if b == nil {
		return
	}
	b.mu.Lock()
	n := b.tags
	b.tags, b.noTags = 0, true
	b.mu.Unlock()
	b.Release(n)
}

// refuseTags gives back the tags for a charge past the limit and reports
// whether there were any to give.
func (b *Budget) refuseTags() bool {
	b.mu.Lock()
	ok := !b.strict && b.tags > 0
	if ok {
		b.tagsRefused = true
	}
	b.mu.Unlock()
	if ok {
		b.ReleaseTags()
	}
	return ok
}

// TagsRefused reports whether a charge past the limit took back what
// [Budget.ChargeTags] accounted: the document's tags do not fit the budget.
func (b *Budget) TagsRefused() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tagsRefused
}

// Take is [Budget.ChargeUnits] for a site that returns no error: it
// reports whether the charge was accounted. A refusal sticks and cancels
// the conversion's context, so the conversion stops at its next
// checkpoint and reports the refusal.
func (b *Budget) Take(count, cost int64, what string) bool {
	return b.ChargeUnits(count, cost, what) == nil
}

// Release gives back n bytes an earlier charge accounted.
func (b *Budget) Release(n int64) {
	if b == nil || n <= 0 {
		return
	}
	_ = b.settle(b.held.Add(-n), -n, nil) // giving back never fails
	if b.trace != nil {
		b.trace.release(n)
	}
}

// Err returns the refusal that stopped the budget, nil while charges
// succeed.
func (b *Budget) Err() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

// Held returns the bytes the account holds now.
func (b *Budget) Held() int64 {
	if b == nil {
		return 0
	}
	return b.held.Load()
}

// Peak returns the most bytes the account has held at once.
func (b *Budget) Peak() int64 {
	if b == nil {
		return 0
	}
	return b.peak.Load()
}

// refuse records err as the budget's refusal, unless one is recorded
// already, cancels the conversion's context with it and returns the
// recorded refusal.
func (b *Budget) refuse(err error) error {
	b.mu.Lock()
	if b.err == nil {
		b.err = err
	}
	err = b.err
	b.mu.Unlock()
	b.cancel(err)
	return err
}

// ChargeOutput accounts n more bytes of output the conversion has made,
// what naming them ("encoded pictures", "the output streams"), and fails
// with an error wrapping [ErrOutputTooLarge] when the bytes made would
// pass [models.Limits.MaxConvertOutputBytes] or an earlier charge, of
// memory or output, already failed. A refusal sticks and cancels the conversion's
// context, as a refused memory charge does. Output is never given back:
// what a conversion made stays made, in its file or in the intermediate
// files it keeps until the file is written. Each byte charged becomes a
// byte of the file, or of a picture the file would hold were its page
// written, so the account never refuses a file within the bound for which
// every picture made is written.
func (b *Budget) ChargeOutput(n int64, what string) error {
	if b == nil {
		return nil
	}
	if err := b.Err(); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	if made := b.made.Add(n); made > b.outLimit || made < 0 {
		return b.refuse(fmt.Errorf("%w: writing %d more bytes of %s would pass the limit of %d bytes", ErrOutputTooLarge, n, what, b.outLimit))
	}
	return nil
}

// LimitOutput returns a writer that passes the bytes of the conversion's
// file to w and fails with an error wrapping [ErrOutputTooLarge], writing
// nothing of the write that would carry them past
// [models.Limits.MaxConvertOutputBytes], so w receives at most the bound.
// The refusal sticks and cancels the conversion's context. It counts on
// its own, apart from [Budget.ChargeOutput], since the file repeats the
// bytes that account charged. A nil Budget returns w.
func (b *Budget) LimitOutput(w io.Writer) io.Writer {
	if b == nil {
		return w
	}
	return &outputWriter{w: w, b: b}
}

// outputWriter is the writer [Budget.LimitOutput] returns. n counts the
// bytes written to w.
type outputWriter struct {
	w io.Writer
	b *Budget
	n int64
}

func (o *outputWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > o.b.outLimit-o.n {
		return 0, o.b.refuse(fmt.Errorf("%w: the file passes the limit of %d bytes", ErrOutputTooLarge, o.b.outLimit))
	}
	n, err := o.w.Write(p)
	o.n += int64(n)
	return n, err
}

// TakeEffectPixels accounts n more pixels of the surfaces the conversion's
// effects paint and reports true, or reports false, accounting nothing,
// when the conversion's surfaces together would pass limit or n is not
// positive. It bounds the work of a document's effects as a whole, where a
// page's bound holds one page: a refused effect falls back to what its
// caller draws without the surface. A nil Budget takes every positive n.
func (b *Budget) TakeEffectPixels(n, limit int64) bool {
	if n <= 0 {
		return false
	}
	if b == nil {
		return true
	}
	for {
		used := b.effectPixels.Load()
		if n > limit-used {
			return false
		}
		if b.effectPixels.CompareAndSwap(used, used+n) {
			return true
		}
	}
}
