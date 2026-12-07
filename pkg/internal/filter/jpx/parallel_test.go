package jpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/panicerr"
)

func TestForEach_RunsEveryItemOnce(t *testing.T) {
	t.Parallel()

	for _, nw := range []int{1, 2, 7} {
		const n = 1000
		var counts [n]atomic.Int32
		err := forEach(context.Background(), n, nw, func(w, i int) error {
			if w < 0 || w >= nw {
				t.Errorf("worker index %d outside [0, %d)", w, nw)
			}
			counts[i].Add(1)
			return nil
		})
		if err != nil {
			t.Fatalf("%d workers: %v", nw, err)
		}
		for i := range counts {
			if c := counts[i].Load(); c != 1 {
				t.Fatalf("%d workers: item %d ran %d times", nw, i, c)
			}
		}
	}
}

// TestForEach_BoundsHelpersAcrossCallers runs sixteen callers that each ask
// for a worker per processor at once, as a caller decoding images on every
// core does, and checks no more than the callers and GOMAXPROCS - 1 helpers
// work at a time: a bound per call would let sixteen times GOMAXPROCS run.
func TestForEach_BoundsHelpersAcrossCallers(t *testing.T) {
	t.Parallel()

	procs := runtime.GOMAXPROCS(0)
	if procs < 2 {
		t.Skip("one processor: forEach starts no helper")
	}
	const callers = 16
	var running, peak atomic.Int64
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			err := forEach(context.Background(), 4*procs, procs, func(_, _ int) error {
				n := running.Add(1)
				for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
				}
				time.Sleep(2 * time.Millisecond)
				running.Add(-1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if p, limit := peak.Load(), int64(callers+procs-1); p > limit {
		t.Fatalf("%d items ran at once, want at most %d callers and %d helpers", p, callers, procs-1)
	}
}

// TestWorkersFor_SharesOfMinSamples checks the share rule: no second worker
// for fewer than two shares of minSamplesPerWorker, one a share above, never
// more than the items or the processors.
func TestWorkersFor_SharesOfMinSamples(t *testing.T) {
	t.Parallel()

	procs := runtime.GOMAXPROCS(0)
	for _, tc := range []struct {
		items   int
		samples int64
		want    int
	}{
		{1000, 0, 1},
		{1000, 2*minSamplesPerWorker - 1, 1},
		{1000, 2 * minSamplesPerWorker, min(2, procs)},
		{1000, 5*minSamplesPerWorker + 1, min(5, procs)},
		{3, 100 * minSamplesPerWorker, min(3, procs)},
		{1, 100 * minSamplesPerWorker, 1},
		{1 << 30, 1 << 50, procs},
	} {
		if got := workersFor(tc.items, tc.samples); got != tc.want {
			t.Errorf("workersFor(%d, %d) = %d, want %d", tc.items, tc.samples, got, tc.want)
		}
	}
}

// TestForEach_ReturnsTheFirstFailure checks the error is the serial loop's,
// that of the lowest failing item, however the workers are scheduled.
func TestForEach_ReturnsTheFirstFailure(t *testing.T) {
	t.Parallel()

	for range 200 {
		err := forEach(context.Background(), 500, 8, func(_, i int) error {
			if i == 37 || i == 41 || i == 400 {
				return fmt.Errorf("item %d", i)
			}
			return nil
		})
		if err == nil || err.Error() != "item 37" {
			t.Fatalf("got %v, want the error of item 37", err)
		}
	}
}

func TestForEach_RecoversAWorkerPanic(t *testing.T) {
	t.Parallel()

	for _, nw := range []int{2, 4} {
		err := forEach(context.Background(), 64, nw, func(_, i int) error {
			if i == 9 {
				panic("boom")
			}
			return nil
		})
		if !errors.Is(err, panicerr.ErrInternalPanic) {
			t.Fatalf("%d workers: got %v, want ErrInternalPanic", nw, err)
		}
		var pe *panicerr.Error
		if !errors.As(err, &pe) || len(pe.Stack) == 0 || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("%d workers: the panic lost its value or stack: %v", nw, err)
		}
	}
}

func TestForEach_StopsOnCancellation(t *testing.T) {
	t.Parallel()

	for _, nw := range []int{1, 4} {
		ctx, cancel := context.WithCancel(context.Background())
		// A worker checks ctx before each item, so once cancel has returned
		// each starts at most the one item it had already checked.
		var canceled atomic.Bool
		var late atomic.Int32
		err := forEach(ctx, 100000, nw, func(_, i int) error {
			if canceled.Load() {
				late.Add(1)
			}
			if i == 10 {
				cancel()
				canceled.Store(true)
			}
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("%d workers: got %v, want context.Canceled", nw, err)
		}
		if n := late.Load(); n > int32(nw) { //nolint:gosec // nw is a single-digit worker count.
			t.Errorf("%d workers: %d items started after the cancellation", nw, n)
		}
	}
}

// TestDecode_ParallelMatchesSerial decodes every test codestream on one
// worker, then on several, and requires the same samples and the same error:
// the fixtures are too small for the default share to fan out, so the test
// forces it. It does not run in parallel, since it sets the package's worker
// count.
func TestDecode_ParallelMatchesSerial(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.j2k")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no test codestreams: %v", err)
	}
	decode := func(workers int, data []byte) (*Image, error) {
		forcedWorkers.Store(int32(workers)) //nolint:gosec // the test's worker counts are single digits.
		defer forcedWorkers.Store(0)
		return Decode(context.Background(), data, DefaultMaxSamples)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// A truncated codestream exercises the error and partial-data paths.
		for _, input := range [][]byte{data, data[:len(data)*2/3]} {
			want, wantErr := decode(1, input)
			for _, workers := range []int{2, 3, 8} {
				got, gotErr := decode(workers, input)
				if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
					t.Fatalf("%s (%d bytes) on %d workers: error %v, want %v", path, len(input), workers, gotErr, wantErr)
				}
				if wantErr != nil {
					continue
				}
				for c := range want.Components {
					if !slices.Equal(got.Components[c].Samples, want.Components[c].Samples) {
						t.Fatalf("%s (%d bytes) on %d workers: component %d differs from the serial decode", path, len(input), workers, c)
					}
				}
			}
		}
	}
}

// TestRender_TilesOnWorkersMatchSerial renders every test codestream on one
// worker, then on several, and requires the same bytes and the same error:
// tiles are then rendered at once into one output, through one conv.
func TestRender_TilesOnWorkersMatchSerial(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.j2k")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no test codestreams: %v", err)
	}
	conv := func(v int32, _ int, _ bool) byte { return byte(v) }
	render := func(workers int, data []byte) ([]byte, error) {
		forcedWorkers.Store(int32(workers)) //nolint:gosec // the test's worker counts are single digits.
		defer forcedWorkers.Store(0)
		img, err := Describe(data, DefaultMaxSamples)
		if err != nil {
			return nil, err
		}
		chs, err := img.Channels()
		if err != nil {
			return nil, err
		}
		return img.Render(context.Background(), chs, conv)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, input := range [][]byte{data, data[:len(data)*2/3]} {
			want, wantErr := render(1, input)
			for _, workers := range []int{2, 3, 8} {
				got, gotErr := render(workers, input)
				if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
					t.Fatalf("%s (%d bytes) on %d workers: error %v, want %v", path, len(input), workers, gotErr, wantErr)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("%s (%d bytes) on %d workers: the rendering differs from the serial one", path, len(input), workers)
				}
			}
		}
	}
}

// tiledImage describes a one-component codestream of width x height samples
// in tiles of tileW x tileH, every tile present with no coded data.
func tiledImage(t *testing.T, width, height, tileW, tileH uint32) *Image {
	t.Helper()
	main := slices.Concat(seg(markerSIZ, sizBody(width, height, tileW, tileH, 1)...), seg(markerCOD, codBody...), seg(markerQCD, qcdBody...))
	n := ((width + tileW - 1) / tileW) * ((height + tileH - 1) / tileH)
	var parts [][]byte
	for i := range n {
		parts = append(parts, tilePart(uint16(i), 0, nil, nil)) //nolint:gosec // the test's tile counts fit 16 bits.
	}
	img, err := Describe(codestreamOf(main, parts...), DefaultMaxSamples)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestTileShare_StartsEachTileAtTheSerialBudget checks that an image of four
// tiles of 512 x 512 samples is shared among workers, a tile each, and that
// each tile starts from the code-block budget the serial loop has used before
// it, so a tile past the budget fails as it does serially.
func TestTileShare_StartsEachTileAtTheSerialBudget(t *testing.T) {
	t.Parallel()

	img := tiledImage(t, 1024, 1024, 512, 512)
	tiles, starts, nw := img.tileShare()
	if want := min(4, runtime.GOMAXPROCS(0)); nw != want {
		t.Fatalf("%d workers, want %d", nw, want)
	}
	if nw < 2 {
		return
	}
	budget := &blockBudget{}
	for i, tl := range img.cs.tiles {
		if tiles[i] != tl || starts[i] != budget.used {
			t.Fatalf("tile %d starts at %d, want tile %d at %d", tiles[i].index, starts[i], tl.index, budget.used)
		}
		if _, err := img.cs.newTileDecoder(tl, budget); err != nil {
			t.Fatal(err)
		}
	}
}

// TestTileShare_KeepsSmallAndLargeTilesSerial checks the two images decoded
// tile after tile: one of too few samples to share, which is not laid out
// twice, and one whose tiles each hold more than maxTileSamplesInFlight
// samples, of which one at a time is held.
func TestTileShare_KeepsSmallAndLargeTilesSerial(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name                        string
		width, height, tileW, tileH uint32
	}{
		{"small image", 256, 256, 128, 128},
		{"large tiles", 4096, 2048, 2048, 2048},
	} {
		tiles, starts, nw := tiledImage(t, tc.width, tc.height, tc.tileW, tc.tileH).tileShare()
		if nw != 1 {
			t.Errorf("%s: %d workers, want 1", tc.name, nw)
		}
		if tc.name == "small image" && (tiles != nil || starts != nil) {
			t.Errorf("%s: laid out %d tiles to share none", tc.name, len(tiles))
		}
	}
}
