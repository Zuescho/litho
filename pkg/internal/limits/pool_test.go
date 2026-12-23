package limits_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

const mib = 1 << 20

// convert is a conversion that holds size MiB at most, font of them shared
// under key, that waits for a server now and then, and starts again as often
// as the pool stops it.
func convert(ctx context.Context, p *limits.Pool, size, font int, key any, again bool, r *rand.Rand) error {
	l := p.Conversion(ctx)
	defer l.End()
	for {
		err := grow(ctx, l, size-font, font, key, again, r)
		if stopped := l.End(); err == nil || !stopped || ctx.Err() != nil {
			return err
		}
	}
}

func grow(ctx context.Context, l *limits.Lease, size, font int, key any, again bool, r *rand.Rand) error {
	ctx, b, end := limits.WithBudget(ctx, models.Limits{})
	defer end()
	ctx, err := b.Lease(ctx, l, again)
	if err != nil {
		return err
	}
	for i := range size {
		if i == size/2 && font > 0 {
			if err := b.ChargeOnce(key, int64(font)*mib, "fonts"); err != nil {
				return err
			}
		}
		if err := b.Charge(mib, "test"); err != nil {
			return err
		}
		if i%9 == 8 {
			b.Release(5 * mib)
			if err := b.Charge(5*mib, "test"); err != nil {
				return err
			}
		}
		if i%20 == 10 {
			back := limits.Outside(ctx)
			time.Sleep(time.Duration(r.IntN(2000)) * time.Millisecond)
			back()
		}
		time.Sleep(time.Duration(r.IntN(30)) * time.Millisecond)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return l.Commit()
}

// drawPages draws pages that hold pictures that hold masks, one page after
// the other.
func drawPages(ctx context.Context, r *rand.Rand) {
	ctx = limits.ContextWithPlace(ctx, new(limits.Place))
	for range 1 + r.IntN(4) {
		page, release, err := limits.HoldPage(ctx, 1<<10, 1+r.Int64N(1<<10), r.Int64N(1<<20))
		if err != nil {
			return
		}
		for range 3 {
			picture, releasePicture, err := limits.HoldImage(page, 1<<10, 1+r.Int64N(16<<10), limits.PaintCost)
			if err != nil {
				break
			}
			if _, mask, err := limits.HoldImage(picture, 1<<10, 1+r.Int64N(2<<10), limits.PaintCost); err == nil {
				time.Sleep(time.Duration(r.IntN(300)) * time.Millisecond)
				mask()
			}
			releasePicture()
		}
		release()
	}
}

// TestPool_NoDeadlock runs conversions that grow, share fonts and wait for
// servers, and pages that draw pictures, together several times what the
// pool holds, some cancelled as they wait. All end, in a bubble that reports
// a deadlock, and give everything back.
func TestPool_NoDeadlock(t *testing.T) {
	t.Parallel()
	for seed := range uint64(4) {
		synctest.Test(t, func(t *testing.T) {
			p := limits.NewPool(100*mib, 3+int(seed)*3, nil)
			pooled := limits.ContextWithPool(t.Context(), p)
			fonts := [3]*int{new(int), new(int), new(int)}
			var wg sync.WaitGroup
			for i := range 200 {
				wg.Go(func() {
					r := rand.New(rand.NewPCG(seed, uint64(i)))
					time.Sleep(time.Duration(r.IntN(20000)) * time.Millisecond)
					ctx := pooled
					if i%5 == 0 {
						var cancel context.CancelFunc
						ctx, cancel = context.WithTimeout(ctx, time.Duration(1+r.IntN(5000))*time.Millisecond)
						defer cancel()
					}
					if i%3 == 0 {
						drawPages(ctx, r)
						return
					}
					n := i % len(fonts)
					size, font := 20+r.IntN(80), 5*n
					if err := convert(ctx, p, size, font, fonts[n], i%7 != 0, r); err != nil && ctx.Err() == nil {
						t.Errorf("conversion of %d MiB: %v", size, err)
					}
				})
			}
			wg.Wait()
			time.Sleep(time.Second) // what a page leaves for the next
			s := p.Stats()
			if s.Held != 0 || s.Waits == 0 || s.Restarts == 0 || s.Refusals != 0 {
				t.Errorf("%+v, want nothing held after waits and restarts", s)
			}
			// One that cannot be stopped, and a page with its picture passing.
			if peak := p.Peak(); peak > 230*mib {
				t.Errorf("held %d at the most", peak)
			}
			t.Logf("%+v", s)
		})
	}
}

// TestPool_CancelledWaitGivesBack pins that a wait ends with its context and
// leaves nothing held.
func TestPool_CancelledWaitGivesBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*mib, 2, nil)
		ctx := limits.ContextWithPool(t.Context(), p)
		_, release, err := limits.HoldImage(ctx, 1, 80*mib, 1)
		if err != nil {
			t.Fatal(err)
		}
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if _, _, err := limits.HoldImage(short, 1, 80*mib, 1); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a wait past its deadline: %v", err)
		}
		_, b, end := lease(short, t, p)
		if err := b.Charge(80*mib, "test"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a charge past its deadline: %v", err)
		}
		end()
		release()
		release()
		if _, release, err = limits.HoldImage(ctx, 1, 80*mib, 1); err != nil {
			t.Fatal(err)
		}
		release()
		if s := p.Stats(); s.Held != 0 {
			t.Errorf("%+v, want nothing held", s)
		}
	})
}

// lease starts a conversion and returns its context, its budget and what
// ends it. A conversion whose ctx ended starts too, to fail as it is charged.
func lease(ctx context.Context, t *testing.T, p *limits.Pool) (context.Context, *limits.Budget, func()) {
	t.Helper()
	l := p.Conversion(ctx)
	ctx, b, cancel := limits.WithBudget(ctx, models.Limits{})
	leased, err := b.Lease(ctx, l, true)
	if err != nil && ctx.Err() == nil {
		t.Errorf("starting a conversion: %v", err)
	}
	return leased, b, func() { l.End(); cancel() }
}

// TestPool_SmallPassesLarge pins that a small picture does not wait behind a
// large one that waits for another.
func TestPool_SmallPassesLarge(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := limits.ContextWithPool(t.Context(), limits.NewPool(1000*limits.PaintCost, 2, nil))
		_, large, err := limits.HoldImage(ctx, 1, 700, limits.PaintCost)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if _, release, err := limits.HoldImage(ctx, 1, 600, limits.PaintCost); err != nil {
				t.Error(err)
			} else {
				release()
			}
		}()
		synctest.Wait()
		_, small, err := limits.HoldImage(ctx, 1, 100, limits.PaintCost)
		if err != nil {
			t.Fatal(err)
		}
		small()
		large()
		<-done
	})
}

// TestPool_SharedOnce pins that memory conversions share is counted once in
// the pool and in full in each account, that what caches keep gives way to
// it, and that a conversion is refused for all it draws with, whatever
// another holds of it.
func TestPool_SharedOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		font := new(int)
		room, cached := int64(-1), false
		p := limits.NewPool(100*mib, 3, func(n int64, used func(key any) bool) {
			room, cached = n, !used(font)
		})
		_, first, endFirst := lease(t.Context(), t, p)
		_, second, endSecond := lease(t.Context(), t, p)
		for _, b := range []*limits.Budget{first, second, second} {
			if err := b.ChargeOnce(font, 70*mib, "fonts"); err != nil {
				t.Fatal(err)
			}
		}
		if s := p.Stats(); s.Held != 70*mib || second.Held() != 70*mib {
			t.Errorf("held %d in the pool and %d in an account, want the font in both", s.Held, second.Held())
		}
		if room != 30*mib || cached {
			t.Errorf("caches left %d bytes, the font not used: %t", room, cached)
		}
		endFirst()
		if s := p.Stats(); s.Held != 70*mib {
			t.Errorf("held %d once one of two ended", s.Held)
		}
		if err := second.Charge(43*mib, "boxes"); !errors.Is(err, limits.ErrMemoryBudget) || second.Err() == nil {
			t.Errorf("past the pool by an eighth: %v", err)
		}
		endSecond()
		if s := p.Stats(); s.Held != 0 || s.Refusals != 1 {
			t.Errorf("%+v, want nothing held after one refusal", s)
		}
	})
}

// TestPool_PlaceKept pins that the pages of a document that waited go on
// before work that came after it, and only for as long as it waited.
func TestPool_PlaceKept(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*limits.PaintCost, 2, nil)
		pooled := limits.ContextWithPool(t.Context(), p)
		var mu sync.Mutex
		var order []string
		draw := func(ctx context.Context, name string, d time.Duration) {
			_, release, err := limits.HoldImage(ctx, 1, 100, limits.PaintCost)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			time.Sleep(d)
			release()
		}
		var wg sync.WaitGroup
		wg.Go(func() { draw(pooled, "first", 5*time.Second) })
		time.Sleep(time.Second)
		wg.Go(func() {
			ctx := limits.ContextWithPlace(pooled, new(limits.Place))
			for range 5 {
				draw(ctx, "page", 1500*time.Millisecond) // the first waits 4 s, for three pages
			}
		})
		time.Sleep(3500 * time.Millisecond)
		wg.Go(func() { draw(pooled, "other", time.Second) })
		wg.Wait()
		want := []string{"first", "page", "page", "page", "other", "page", "page"}
		for i := range want {
			if len(order) != len(want) || order[i] != want[i] {
				t.Fatalf("drawn in the order %v, want %v", order, want)
			}
		}
	})
}

// TestPool_OutsideLeavesTheOthers pins that a conversion that waits for a
// server does not keep the others from going on: the oldest of them stops a
// newer one for room, and does not wait for the server.
func TestPool_OutsideLeavesTheOthers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*mib, 3, nil)
		ctx, slow, endSlow := lease(t.Context(), t, p)
		_, older, endOlder := lease(t.Context(), t, p)
		_, newer, endNewer := lease(t.Context(), t, p)
		for _, b := range []*limits.Budget{slow, older, newer} {
			if err := b.Charge(30*mib, "test"); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error)
		go func() { done <- older.Charge(30*mib, "test") }()
		synctest.Wait()
		if s := p.Stats(); s.Restarts != 0 {
			t.Fatalf("%+v: stopped one while the oldest works", s)
		}
		back := limits.Outside(ctx)
		synctest.Wait()
		if newer.Err() == nil {
			t.Fatal("the newer conversion was not stopped")
		}
		endNewer()
		if err := <-done; err != nil {
			t.Error(err)
		}
		back()
		endOlder()
		endSlow()
	})
}
