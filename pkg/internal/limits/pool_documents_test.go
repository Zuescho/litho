package limits_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// file is what an open document stands for in these tests: the owner its
// memory is counted for.
type file struct{ kept *limits.Resident }

// files keeps the documents the tests open reachable: one that is not is given
// back from outside the bubble of its test.
var files sync.Map

// open opens a document whose index takes size MiB to read and half as much
// once open.
func open(ctx context.Context, size int64) (*file, error) {
	opened, err := limits.HoldOpening[file](ctx, size*mib)
	if err != nil {
		return nil, err
	}
	time.Sleep(10 * time.Millisecond)
	f := &file{}
	f.kept = opened(f, size*mib/2)
	files.Store(f, nil)
	return f, nil
}

// merge opens as many documents as sizes, one after the other, and runs an
// operation on them that takes cost MiB, works on several pictures at once and
// grows, as a request does. leave leaves the first document open.
func merge(ctx context.Context, r *rand.Rand, cost int64, leave bool, sizes ...int64) error {
	kept := make([]*limits.Resident, 0, len(sizes))
	for i, size := range sizes {
		f, err := open(ctx, size)
		if err != nil {
			return err
		}
		if i > 0 || !leave {
			defer f.kept.Close()
		}
		kept = append(kept, f.kept)
		time.Sleep(time.Duration(r.IntN(20)) * time.Millisecond)
	}
	ctx, release, err := limits.HoldDocuments(ctx, cost*mib, kept...)
	if err != nil {
		return err
	}
	defer release()
	var wg sync.WaitGroup
	for range 3 {
		width, wait := 1+r.Int64N(20), time.Duration(r.IntN(200))*time.Millisecond
		wg.Go(func() {
			page, done, err := limits.HoldPage(ctx, width, 1<<10, 0)
			if err != nil {
				return
			}
			defer done()
			time.Sleep(wait)
			if _, done, err := limits.HoldImage(page, width, 1<<20, 1); err == nil {
				time.Sleep(wait)
				done()
			}
		})
	}
	for range 5 {
		kept[0].Set(int64(r.IntN(30)) * mib)
		if err := limits.HoldMore(ctx, r.Int64N(4*mib)); err != nil {
			break
		}
		time.Sleep(time.Duration(r.IntN(50)) * time.Millisecond)
	}
	wg.Wait()
	// An operation inside this one, larger than it.
	_, inner, err := limits.HoldDocuments(ctx, (cost+5)*mib)
	if err != nil {
		return err
	}
	inner()
	return ctx.Err()
}

// TestPool_DocumentsNoDeadlock runs requests that open several documents one
// after the other and work on them, with conversions that grow and pages that
// hold pictures, together many times what the pool holds. Some are cancelled
// as they wait, and some documents are never closed. All end, in a bubble that
// reports a deadlock.
func TestPool_DocumentsNoDeadlock(t *testing.T) {
	t.Parallel()
	for seed := range uint64(6) {
		synctest.Test(t, func(t *testing.T) {
			p := limits.NewPool(100*mib, 4, nil)
			var wg sync.WaitGroup
			for i := range 200 {
				wg.Go(func() {
					r := rand.New(rand.NewPCG(seed, uint64(i)))
					time.Sleep(time.Duration(r.IntN(5000)) * time.Millisecond)
					ctx := limits.ContextWithPool(t.Context(), p)
					if i%7 == 0 {
						var cancel context.CancelFunc
						ctx, cancel = context.WithTimeout(ctx, time.Duration(1+r.IntN(5000))*time.Millisecond)
						defer cancel()
					}
					var err error
					switch i % 4 {
					case 0:
						err = convert(ctx, p, 10+r.IntN(80), 0, nil, i%8 != 0, r)
					case 1:
						drawPages(ctx, r)
					default:
						sizes := make([]int64, 1+r.IntN(5))
						for j := range sizes {
							sizes[j] = 1 + r.Int64N(12)
						}
						err = merge(ctx, r, 1+r.Int64N(120), seed%2 == 1 && i%10 == 3, sizes...)
					}
					if err != nil && ctx.Err() == nil {
						t.Errorf("request %d: %v", i, err)
					}
				})
			}
			wg.Wait()
			time.Sleep(time.Second)
			s := p.Stats()
			if seed%2 == 0 && s.Held != 0 {
				t.Errorf("%+v, want nothing held", s)
			}
			if s.Waits == 0 {
				t.Errorf("%+v, want waits", s)
			}
			t.Logf("%+v, %d MiB at the most", s, p.Peak()/mib)
		})
	}
}

// TestPool_RequestsOpenInTurn pins that requests that open several documents
// before they work on them do not fill the pool with documents none of them
// can use.
func TestPool_RequestsOpenInTurn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*mib, 2, nil)
		var wg sync.WaitGroup
		for i := range 100 {
			wg.Go(func() {
				r := rand.New(rand.NewPCG(1, uint64(i)))
				ctx := limits.ContextWithPool(t.Context(), p)
				kept := make([]*limits.Resident, 0, 8)
				for range 8 {
					f, err := open(ctx, 4)
					if err != nil {
						t.Error(err)
						return
					}
					defer f.kept.Close()
					kept = append(kept, f.kept)
					time.Sleep(time.Duration(r.IntN(10)) * time.Millisecond)
				}
				_, release, err := limits.HoldDocuments(ctx, 30*mib, kept...)
				if err != nil {
					t.Error(err)
					return
				}
				time.Sleep(100 * time.Millisecond)
				release()
			})
		}
		wg.Wait()
		// 100 requests keep 1600 MiB of documents open if none waits.
		if peak := p.Peak(); peak > 125*mib {
			t.Errorf("held %d MiB at the most", peak/mib)
		}
	})
}

// TestPool_OpenDocumentBlocksNothing pins that a document left open counts and
// does not keep larger work from running, that it is given back when it is
// closed, and that one nothing refers to any more is given back too.
func TestPool_OpenDocumentBlocksNothing(t *testing.T) {
	t.Parallel()
	p := limits.NewPool(100*mib, 2, nil)
	ctx := limits.ContextWithPool(t.Context(), p)
	document, err := open(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	document.kept.Set(90 * mib)
	if held := p.Stats().Held; held != 90*mib {
		t.Errorf("held %d MiB with a document open, want 90", held/mib)
	}
	for range 2 {
		// The first waits for the document for a moment.
		_, release, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), p), 80*mib)
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	document.kept.Close()
	document.kept.Set(50 * mib)
	document.kept.Close()
	if held := p.Stats().Held; held != 0 {
		t.Errorf("held %d MiB once closed", held/mib)
	}

	dropped, err := open(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	files.Delete(dropped)
	for range 100 {
		runtime.GC()
		if p.Stats().Held == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("held %d MiB for a document nothing refers to", p.Stats().Held/mib)
}

// TestPool_OperationsOnOneDocument pins that operations on the same document,
// one of which waits for the other to be done with it, both end when the other
// grows past the pool.
func TestPool_OperationsOnOneDocument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*mib, 2, nil)
		f, err := open(limits.ContextWithPool(t.Context(), p), 1)
		if err != nil {
			t.Fatal(err)
		}
		defer f.kept.Close()
		turn := make(chan struct{}, 1)
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				ctx, release, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), p), 30*mib, f.kept)
				if err != nil {
					t.Error(err)
					return
				}
				defer release()
				turn <- struct{}{}
				defer func() { <-turn }()
				time.Sleep(time.Millisecond)
				if err := limits.HoldMore(ctx, 40*mib); err != nil {
					t.Error(err)
				}
				limits.GiveBack(ctx, 40*mib)
			})
		}
		wg.Wait()
	})
}

// TestPool_OperationOutside pins that an operation passes the pool without
// waiting for a newer one that waits for a server.
func TestPool_OperationOutside(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*mib, 2, nil)
		ctx, release, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), p), 30*mib)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		time.Sleep(time.Millisecond)
		newer, end, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), p), 60*mib)
		if err != nil {
			t.Fatal(err)
		}
		defer end()
		back := limits.Outside(newer)
		defer back()
		timed, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if err := limits.HoldMore(timed, 40*mib); err != nil {
			t.Errorf("growing beside an operation that waits for a server: %v", err)
		}
	})
}

// TestPool_OperationCountsWhatItParses pins that what a document keeps is not
// counted beside the operation that reads it, which counts it already, but
// is once the operation ends.
func TestPool_OperationCountsWhatItParses(t *testing.T) {
	t.Parallel()
	p := limits.NewPool(100*mib, 2, nil)
	ctx := limits.ContextWithPool(t.Context(), p)
	f, err := open(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	inside, release, err := limits.HoldDocuments(ctx, 40*mib, f.kept)
	if err != nil {
		t.Fatal(err)
	}
	f.kept.Set(30 * mib)
	if held := p.Stats().Held; held != 40*mib {
		t.Errorf("held %d MiB during the operation, want 40", held/mib)
	}
	_, inner, err := limits.HoldDocuments(inside, 25*mib, f.kept)
	if err != nil {
		t.Fatal(err)
	}
	inner()
	if err := limits.HoldMore(inside, 7*mib); err != nil {
		t.Fatal(err)
	}
	if held := p.Stats().Held; held != 47*mib {
		t.Errorf("held %d MiB after it grew, want 47", held/mib)
	}
	release()
	if held := p.Stats().Held; held != 30*mib {
		t.Errorf("held %d MiB once it ended, want 30", held/mib)
	}
	f.kept.Close()
}

// TestPool_SmallOperationPassesLarge pins that a small document is opened and
// worked on while operations on large ones fill the pool and wait.
func TestPool_SmallOperationPassesLarge(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*mib, 2, nil)
		for range 10 {
			go func() {
				r := rand.New(rand.NewPCG(1, 2))
				_ = merge(limits.ContextWithPool(t.Context(), p), r, 60, false, 8, 8)
			}()
		}
		time.Sleep(50 * time.Millisecond)
		if s := p.Stats(); s.Held < 60*mib {
			t.Fatalf("%+v, want a large operation at work", s)
		}
		began := time.Now()
		ctx := limits.ContextWithPool(t.Context(), p)
		opened, err := limits.HoldOpening[file](ctx, mib/10)
		if err != nil {
			t.Fatal(err)
		}
		f := &file{}
		files.Store(f, nil)
		f.kept = opened(f, mib/20)
		_, release, err := limits.HoldDocuments(ctx, mib/2, f.kept)
		if err != nil {
			t.Fatal(err)
		}
		release()
		f.kept.Close()
		if waited := time.Since(began); waited > 0 {
			t.Errorf("a small document waited %v", waited)
		}
		synctest.Wait()
		time.Sleep(time.Minute)
	})
}

// TestPool_DocumentWaitCancelled pins that waiting to open a document, to
// start an operation and to grow one all end with the error of the context,
// and leave nothing held.
func TestPool_DocumentWaitCancelled(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := limits.NewPool(100*mib, 2, nil)
		_, release, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), p), 80*mib)
		if err != nil {
			t.Fatal(err)
		}
		grown, releaseGrown, err := limits.HoldDocuments(limits.ContextWithPool(t.Context(), p), mib)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(limits.ContextWithPool(t.Context(), p), time.Second)
		defer cancel()
		if _, err := open(ctx, 50); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("opening past the deadline: %v", err)
		}
		if _, _, err := limits.HoldDocuments(ctx, 50*mib); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("an operation past the deadline: %v", err)
		}
		short, cancelGrown := context.WithTimeout(grown, time.Second)
		defer cancelGrown()
		if err := limits.HoldMore(short, 30*mib); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("growing past the deadline: %v", err)
		}
		release()
		releaseGrown()
		if held := p.Stats().Held; held != 0 {
			t.Errorf("held %d MiB", held/mib)
		}
	})
}
