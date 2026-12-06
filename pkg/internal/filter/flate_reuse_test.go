package filter

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// zlibOf returns the zlib stream of data.
func zlibOf(t testing.TB, data []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatalf("building the stream: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("closing the writer: %v", err)
	}
	return buf.Bytes()
}

// sampleText returns n bytes of content-stream-like text that differ with
// seed.
func sampleText(seed, n int) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "BT /F%d %d Tf %d %d Td (line %d of %d) Tj ET\n", seed%7, 9+i%5, i*3, seed+i, i, seed)
	}
	return b.Bytes()[:n]
}

// TestDecodeFlate_ReusedDecompressorDecodesEachStreamAlone pins that a
// decompressor reused across streams decodes each as a new one would: a
// stream decoded after one cut short, one with a damaged zlib header and an
// empty one gives every byte of its own data and nothing of theirs, and
// concurrent decodes never share a decompressor.
func TestDecodeFlate_ReusedDecompressorDecodesEachStreamAlone(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	whole := sampleText(1, 200<<10)
	cut := zlibOf(t, sampleText(2, 300<<10))
	cut = cut[:len(cut)/2]
	headerless := zlibOf(t, sampleText(3, 50<<10))[2:]
	empty := zlibOf(t, nil)

	for round := range 3 {
		if got, err := decodeFlateDecode(ctx, cut, limits.DefaultMaxStreamBytes); !errors.Is(err, errDamagedData) || len(got) == 0 {
			t.Fatalf("round %d: cut stream: %d bytes, %v; want its prefix with errDamagedData", round, len(got), err)
		} else if !bytes.HasPrefix(sampleText(2, 300<<10), got) {
			t.Fatalf("round %d: cut stream decoded bytes that are not its prefix", round)
		}
		if got, err := decodeFlateDecode(ctx, headerless, limits.DefaultMaxStreamBytes); !errors.Is(err, errSalvagedData) || !bytes.Equal(got, sampleText(3, 50<<10)) {
			t.Fatalf("round %d: headerless stream: %d bytes, %v; want it whole and salvaged", round, len(got), err)
		}
		if got, err := decodeFlateDecode(ctx, empty, limits.DefaultMaxStreamBytes); err != nil || got == nil || len(got) != 0 {
			t.Fatalf("round %d: empty stream: %v, %v; want no byte and no error", round, got, err)
		}
		if got, err := decodeFlateDecode(ctx, zlibOf(t, whole), limits.DefaultMaxStreamBytes); err != nil || !bytes.Equal(got, whole) {
			t.Fatalf("round %d: whole stream after the others: %d bytes, %v; want its %d bytes", round, len(got), err, len(whole))
		}
	}

	const goroutines, each = 8, 40
	wants := make([][]byte, goroutines*each)
	streams := make([][]byte, len(wants))
	for i := range wants {
		wants[i] = sampleText(i, 1+(i*104729)%(96<<10))
		streams[i] = zlibOf(t, wants[i])
	}
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			for i := range each {
				want := wants[g*each+i]
				got, err := decodeFlateDecode(ctx, streams[g*each+i], limits.DefaultMaxStreamBytes)
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("goroutine %d stream %d: %d bytes, %v; want its %d bytes", g, i, len(got), err, len(want))
					return
				}
			}
		})
	}
	wg.Wait()
}

// TestDecodeFlate_SmallStreamsReuseTheDecompressor pins that decoding many
// small streams does not allocate a decompressor for each: about 40 KiB of
// window and tables a stream, where the decoded bytes are 300.
//
// Not parallel, so no other test allocates while the heap is measured.
func TestDecodeFlate_SmallStreamsReuseTheDecompressor(t *testing.T) {
	const streams = 1000
	data := zlibOf(t, sampleText(5, 300))
	ctx := context.Background()
	if _, err := decodeFlateDecode(ctx, data, limits.DefaultMaxStreamBytes); err != nil {
		t.Fatalf("warming up: %v", err)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range streams {
		if _, err := decodeFlateDecode(ctx, data, limits.DefaultMaxStreamBytes); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	runtime.ReadMemStats(&after)
	// A decompressor a stream would cost 40 KiB; the race detector's pool
	// drops a quarter of what it is given back, about 10 KiB a stream.
	if per := (after.TotalAlloc - before.TotalAlloc) / streams; per > 20<<10 {
		t.Errorf("allocated %d bytes a 300-byte stream, want under %d", per, 20<<10)
	}
}
