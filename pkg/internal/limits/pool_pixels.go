package limits

import (
	"context"
	"sync"
)

// What a pixel of a picture or a page costs a [Pool] while it is worked on,
// in bytes. An estimate for three 8-bit components, as the heap alive at the
// peak: the pool only orders work by it, and a picture of other components
// costs within twice as much.
const (
	RecompressCost = 9  // the samples, a filtered copy and the compressor
	ReencodeCost   = 11 // the samples, the picture read and its new samples
	PaintCost      = 8  // the samples and the picture read
	pageCost       = 20 // the page's planes and those of a group on it
)

// HoldImage waits until the pool of ctx has room for a picture of
// width x height pixels that cost perPixel bytes each. It returns the
// context to work on it under, whose own holds add to this one, and the
// function that gives it back. It fails only when ctx ends first, or inside
// a conversion the pool refuses. Without a pool it returns at once.
func HoldImage(ctx context.Context, width, height, perPixel int64) (context.Context, func(), error) {
	return hold(ctx, saturatedBytes(width, height, perPixel), 0)
}

// HoldPage is [HoldImage] for a page drawn whole, with its largest picture,
// of picture pixels, so that drawing it asks for no more while it holds the
// page.
func HoldPage(ctx context.Context, width, height, picture int64) (context.Context, func(), error) {
	spare := saturatedBytes(picture, 1, PaintCost)
	return hold(ctx, saturatedBytes(width, height, pageCost)+spare, spare)
}

// hold holds n bytes, spare of which the holds inside this one use before
// they ask for more.
func hold(ctx context.Context, n, spare int64) (context.Context, func(), error) {
	p := PoolFrom(ctx)
	if p == nil || n <= 0 {
		return ctx, func() {}, nil
	}
	outer, inside := ctx.Value(leaseKey{}).(*Lease)
	if l := outer; inside && !l.document {
		if n <= l.spare {
			l.spare -= n
			return ctx, sync.OnceFunc(func() { l.spare += n }), nil
		}
		n = min(n, p.size)
		if err := l.take(ctx, n, nil); err != nil {
			if l.conversion {
				// It ends the conversion, whatever the drawing makes of it.
				err = BudgetFrom(ctx).refuse(err)
			}
			return ctx, nil, err
		}
		return ctx, sync.OnceFunc(func() { l.give(n) }), nil
	}
	if n > p.size-p.size/smallShare {
		// What the small ones may hold beside it does not fit: it runs alone.
		n = p.size
	}
	if inside {
		// The operation works on several at once: each has a lease of its own.
		l := p.lease(ctx, false)
		l.parent, l.rank = outer, outer.rank
		l.small, l.spare = n <= p.size/smallShare, spare
		if err := l.take(ctx, n, nil); err != nil {
			return ctx, nil, err
		}
		return context.WithValue(ctx, leaseKey{}, l), sync.OnceFunc(func() { l.End() }), nil
	}
	l := p.unpark(ctx, n)
	if l == nil {
		l = p.lease(ctx, false)
		l.small = n <= p.size/smallShare
		if err := l.take(ctx, n, nil); err != nil {
			return ctx, nil, err
		}
	}
	l.spare = spare
	return context.WithValue(ctx, leaseKey{}, l), sync.OnceFunc(l.park), nil
}

// saturatedBytes returns width x height x perPixel, at most 2^50, and 0 for
// a side that is not positive.
func saturatedBytes(width, height, perPixel int64) int64 {
	const most = 1 << 50
	if width <= 0 || height <= 0 {
		return 0
	}
	if width > most/perPixel/height {
		return most
	}
	return width * height * perPixel
}
