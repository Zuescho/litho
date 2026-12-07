package jpx

import (
	"context"
	"math"
	"runtime"
	"runtime/debug"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/panicerr"
)

// minSamplesPerWorker is the fewest samples, or coefficients, a share of
// work handed to a goroutine of its own covers: whole tiles, the code-blocks
// of a tile, or the lines of one filtering pass. An image, tile or pass of
// fewer than two shares runs on the calling goroutine and starts none. A tile
// decodes at about 10 ns a sample on one goroutine, so a share takes a
// millisecond or more, against the tens of microseconds the runtime takes to
// wake an idle thread for a goroutine on a loaded machine. A tuning constant,
// not spec-mandated.
//
// # Corpus evidence
//
//   - pdfjs issue17061.pdf: 840 images of 300 x 300 tiles of three
//     components. Shares of 32 code-blocks or 128 lines started 92,417
//     goroutines that lived 190 µs on average, and the wake-ups took 56 % of
//     the CPU samples. Shares from 32,768 to 262,144 samples decode the
//     corpus's JPEG 2000 documents within the spread of one another; at
//     1,048,576 issue17061 loses half its speed.
const minSamplesPerWorker = 1 << 17

// workersFor returns how many workers share the given items of work, which
// cover the given count of samples in all: one a minSamplesPerWorker share, at
// most one an item and at most GOMAXPROCS, and at least one. How many run is
// bounded again by [takeHelpers], for the whole process.
func workersFor(items int, samples int64) int {
	if w := int(forcedWorkers.Load()); w > 0 {
		return max(1, min(w, items))
	}
	return max(1, min(runtime.GOMAXPROCS(0), items, intconv.Clamp(samples/minSamplesPerWorker)))
}

// helpers counts the goroutines [forEach] runs beside the goroutines that
// called it, over every decode of the process.
var helpers atomic.Int64

// takeHelpers reserves up to k helper goroutines and returns how many it
// reserved: at most GOMAXPROCS - 1 run at once in the process, so a caller
// that decodes images on every core gets no helper and decodes each on its own
// goroutine, where a bound per decode would start cores times cores
// goroutines. A test that forces the worker count reserves all it asks for.
// Each reserved helper is given back with helpers.Add(-1).
func takeHelpers(k int) int {
	if k <= 0 {
		return 0
	}
	if forcedWorkers.Load() > 0 {
		helpers.Add(int64(k))
		return k
	}
	limit := int64(runtime.GOMAXPROCS(0) - 1)
	for {
		busy := helpers.Load()
		take := min(int64(k), limit-busy)
		if take <= 0 {
			return 0
		}
		if helpers.CompareAndSwap(busy, busy+take) {
			return int(take) // fits int: at most k
		}
	}
}

// forcedWorkers, when positive, replaces the share of [workersFor] by that
// many workers, one item each at least. Tests set it to drive the parallel
// paths over images too small to reach them; it is zero otherwise.
var forcedWorkers atomic.Int32

// workerHook, when set, runs in each worker of the parallel path before every
// item. Tests outside the package set it, through [SetWorkerHookForTest], to
// plant a worker panic; it is nil otherwise.
var workerHook atomic.Pointer[func(item int)]

// SetWorkerHookForTest makes every decode share its work among workers, two
// at least, and run hook in each worker before every item, until the restore
// function it returns is called. It exists for tests of the layers above this
// package, which plant a panic in a worker to check how they report it; no
// other code calls it. It affects every decode in the process, so a test that
// calls it must not run in parallel.
func SetWorkerHookForTest(workers int, hook func(item int)) (restore func()) {
	forcedWorkers.Store(int32(max(2, min(workers, maxTestWorkers)))) //nolint:gosec // bounded by maxTestWorkers.
	workerHook.Store(&hook)
	return func() {
		workerHook.Store(nil)
		forcedWorkers.Store(0)
	}
}

// maxTestWorkers bounds the workers [SetWorkerHookForTest] forces.
const maxTestWorkers = 64

// forEach calls work(w, i) for every i in [0, n), on up to nw workers, w
// being the worker's index in [0, nw), so a worker keeps scratch state of its
// own. The calling goroutine is worker 0; the others are helpers
// [takeHelpers] grants, and with none the caller runs every item.
//
// The result is that of the serial loop whatever the schedule: workers take
// the items in increasing order, an item past one that failed is not started,
// and the error returned is that of the lowest item that failed. Every item
// below it has run, so it is the error a serial loop stops at; work must leave
// items independent of one another for the rest to follow.
//
// Per CONTRIBUTING "Goroutine lifecycle", no worker outlives the call: each
// checks ctx before every item, the collection selects on ctx.Done() and then
// waits for the helpers, which stop at their next item, and a worker's panic
// is recovered into a [panicerr.Error] for that item, which carries the stack
// for the caller holding the document logger.
func forEach(ctx context.Context, n, nw int, work func(w, i int) error) error {
	if nw <= 1 || n <= 1 {
		for i := range n {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := work(0, i); err != nil {
				return err
			}
		}
		return nil
	}
	type result struct {
		item int
		err  error
	}
	var next atomic.Int64
	var failed atomic.Int64
	failed.Store(math.MaxInt64)
	lower := func(i int) {
		for {
			f := failed.Load()
			if int64(i) >= f || failed.CompareAndSwap(f, int64(i)) {
				return
			}
		}
	}
	drain := func(w int) (res result) {
		res = result{item: -1}
		item := -1
		defer func() {
			if rec := recover(); rec != nil {
				lower(item)
				res = result{item: item, err: &panicerr.Error{Where: "JPEG 2000 decoding worker", Value: rec, Stack: debug.Stack()}}
			}
		}()
		for {
			item = intconv.Clamp(next.Add(1) - 1)
			if item >= n || int64(item) > failed.Load() {
				return res
			}
			err := ctx.Err()
			if err == nil {
				if hook := workerHook.Load(); hook != nil {
					(*hook)(item)
				}
				err = work(w, item)
			}
			if err != nil {
				lower(item)
				return result{item: item, err: err}
			}
		}
	}
	// With no helper granted the caller runs every item, through drain all
	// the same, so a panic is recovered whatever the other decodes hold.
	extra := takeHelpers(min(nw, n) - 1)
	ch := make(chan result, extra)
	for w := 1; w <= extra; w++ {
		go func() {
			res := drain(w)
			helpers.Add(-1)
			ch <- res
		}()
	}
	first := drain(0)
	for pending := extra; pending > 0; pending-- {
		select {
		case r := <-ch:
			if r.err != nil && (first.err == nil || r.item < first.item) {
				first = r
			}
		case <-ctx.Done():
			// The channel is buffered, so no helper blocks on its send, and
			// each stops at its next item: waiting keeps them from outliving
			// the call.
			for ; pending > 0; pending-- {
				<-ch
			}
			return ctx.Err()
		}
	}
	return first.err
}
